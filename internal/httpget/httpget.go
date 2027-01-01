// SPDX-License-Identifier: Apache-2.0

// Package httpget implements `kx http get|head`: fetch a URL with a size
// limit and show the body as bounded text (HTML as readable text, JSON
// indented or queried with jq).
package httpget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/find"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/gate/web"
	"github.com/christiankakesa/kitnix/internal/pdf"
	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
	"github.com/christiankakesa/kitnix/internal/query"
)

// MaxRedirects is the number of redirects followed.
const MaxRedirects = 5

// Command returns `kx http`.
func Command() *core.Command {
	return &core.Command{
		Name:    "http",
		Summary: "fetch a URL (get or head) with a size limit; HTML and PDF as text, JSON via jq",
		Args: []core.Arg{
			{Name: "method", Usage: "get (default) or head", Values: []string{"get", "head"}},
			{Name: "url", Usage: "http or https URL", Required: true},
		},
		Flags: []core.Flag{
			{Name: "header", Short: "H", Kind: core.Strings, Usage: "'Name: value' request header; repeatable"},
			{Name: "jq", Kind: core.String, Usage: "jq query on a JSON body"},
			{Name: "raw", Short: "r", Kind: core.Bool, Usage: "with --jq: strings without quotes"},
			{Name: "find", Kind: core.String, Usage: "only the lines matching this RE2 regex, numbered, with -C N lines around (default 2)"},
			// Not in the help: --find names it.
			{Name: "context", Short: "C", Kind: core.Int, Default: "2", Usage: "with --find: lines around", Hidden: true},
			{Name: "html", Kind: core.Bool, Usage: "show HTML source instead of text; --links: text with the link addresses"},
			// Not in the help: --html names it.
			{Name: "links", Kind: core.Bool, Usage: "text with the address after each link", Hidden: true},
			{Name: "headers", Kind: core.Bool, Usage: "show all response headers"},
			{Name: "out", Short: "o", Kind: core.String, Usage: "save the body to this file (needed for binary bodies)"},
			{Name: "quiet", Short: "q", Kind: core.Bool, Usage: "leave out the status line, unless the exit code is not 0"},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "characters per line"},
			{Name: "max-size", Kind: core.String, Default: "10MB", Usage: "largest body accepted (e.g. 500KB, 50MB)"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "30s", Usage: "whole request time limit"},
		},
		Examples: []string{"kx http get 'https://go.dev/dl/?mode=json' --jq '.[0].version' -r"},
		FixArgs:  defaultGet,
		Access:   access,
		Run:      run,
	}
}

// defaultGet adds the method when only a URL is given.
func defaultGet(pos []string) []string {
	if len(pos) == 1 && strings.Contains(pos[0], "://") {
		return []string{"get", pos[0]}
	}
	return pos
}

// ParseSize reads sizes such as 512, 500KB, 10MB, 1GB (1024-based).
func ParseSize(s string) (int64, error) {
	t := strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		m      int64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(t, u.suffix) {
			t, mult = strings.TrimSpace(strings.TrimSuffix(t, u.suffix)), u.m
			break
		}
	}
	n, err := strconv.ParseFloat(t, 64)
	if err != nil || !(n > 0) || math.IsInf(n, 0) { // not above 0: NaN, too
		return 0, core.UsageErr("use a size like 500KB or 20MB", "bad size %q", s)
	}
	const most = 1 << 50 // no limit, in effect, and far from an overflow
	return max(1, int64(min(n*float64(mult), most))), nil
}

type response struct {
	status    int
	statusTxt string
	final     string
	page      *url.URL // of final
	header    http.Header
	body      []byte
	cut       bool          // body exceeded --max-size
	query     *query.Output // of --jq
	pdf       bool          // its text is shown
	took      time.Duration
}

// access is the server, and the file of -o. It is nothing for a call that run refuses.
func access(in *core.Input) []gate.Access {
	method, u, err := target(in)
	if err != nil {
		return nil
	}
	req, err := request(context.Background(), method, u, in.Strings("header"))
	if err != nil {
		return nil
	}
	list := web.Access(in.Arg(1), u, req.Host)
	if out := in.String("out"); out != "" && method != http.MethodHead {
		list = append(list, in.Access(gate.Write, false, out)...)
	}
	return list
}

// target is the method and the URL of a call.
func target(in *core.Input) (method string, u *url.URL, err error) {
	method = strings.ToUpper(in.Arg(0))
	if strings.Contains(method, "://") {
		return "", nil, core.UsageErr("kx http get <url>, one call per URL", "kx http takes one URL")
	}
	if method != http.MethodGet && method != http.MethodHead {
		return "", nil, core.UsageErr("kx http only reads: kx http get <url> or kx http head <url>", "unsupported method %q", in.Arg(0))
	}
	raw := in.Arg(1)
	if raw == "" {
		return "", nil, core.UsageErr("kx http "+strings.ToLower(method)+" <url>", "missing argument <url>")
	}
	u, err = url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil, core.UsageErr("give a full URL, e.g. https://example.com/path", "bad URL %q", raw)
	}
	return method, u, nil
}

// request makes the request to u, with the headers of -H.
func request(ctx context.Context, method string, u *url.URL, headers []string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, core.UsageErr("", "bad request: %v", err)
	}
	return req, SetHeaders(req, headers)
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	method, u, err := target(in)
	if err != nil {
		return nil, err
	}
	maxSize, err := ParseSize(in.String("max-size"))
	if err != nil {
		return nil, err
	}
	if _, err := in.Width(); err != nil {
		return nil, err
	}
	look, err := newFinder(in, method == http.MethodHead)
	if err != nil {
		return nil, err
	}
	if in.Bool("links") {
		switch {
		case in.Bool("html"):
			return nil, core.UsageErr("leave --links out: the source has the addresses", "--links and --html cannot be combined")
		case in.String("jq") != "", in.String("out") != "", method == http.MethodHead:
			return nil, core.UsageErr("use kx http get <url> --links", "--links is for the text of an HTML page")
		}
	}
	req, err := request(ctx, method, u, in.Strings("header"))
	if err != nil {
		return nil, err
	}
	if in.IsSet("jq") && req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := fetch(ctx, in.Gate, req, in.Duration("timeout"), maxSize, &guard{private: isPrivate, proxy: web.Proxy(in.Environ)})
	if err != nil {
		return nil, err
	}
	res, err := present(ctx, in, resp, maxSize, look)
	if err != nil {
		return nil, err
	}
	res.Truncated = res.Truncated || resp.cut
	if in.Bool("quiet") && res.Exit == core.ExitOK {
		n := 1
		if resp.final != in.Arg(1) {
			n = 2 // the final URL
		}
		res.Lines = res.Lines[n:]
		if res.Page != nil {
			res.Page.Header -= n
			for i := range res.Page.LineEnds {
				res.Page.LineEnds[i] -= n
			}
		}
	}
	switch {
	case resp.pdf && res.Width > 0:
	case resp.query != nil:
		resp.query.Fit(in, res)
	case look == nil || res.Page == nil:
		fitWidth(in, res)
	}
	return res, nil
}

// SetHeaders sets kx's User-Agent and the 'Name: value' headers of -H.
func SetHeaders(req *http.Request, headers []string) error {
	req.Header.Set("User-Agent", "kx/"+core.Version)
	for _, h := range headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok || strings.TrimSpace(k) == "" {
			return core.UsageErr("use -H 'Name: value'", "bad header %q", h)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.EqualFold(k, "Host") {
			req.Host = v // net/http ignores the header
			continue
		}
		req.Header.Set(k, v)
	}
	return nil
}

func fetch(ctx context.Context, may *gate.Gate, req *http.Request, timeout time.Duration, maxSize int64, g *guard) (*response, error) {
	var p progress
	o := g.options(timeout)
	o.Watch = func(ctx context.Context) context.Context { return p.watch(g.watch(ctx, req)) }
	client := web.New(may, o)
	defer client.Close()
	start := time.Now()
	g.last = req
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		var no *gate.NotAgreed
		asked := errors.As(err, &no)
		if ctx.Err() != nil { // the call itself is over, and not only the time of this request
			what := ""
			if !asked {
				what, _ = p.explain(g.proxied(g.last))
			}
			return nil, overErr(ctx, hop(req, g.last), what)
		}
		if asked {
			return nil, &core.Error{Code: core.ExitPrecondition, Msg: fmt.Sprintf("%s: not followed: it redirects to %s: %v", req.URL, no.URL, no.Err), Err: no.Err}
		}
		var ue *url.Error
		var pe *privateError
		if errors.As(err, &ue) && errors.As(err, &pe) {
			return nil, core.Errf(core.ExitPrecondition, "a server chose that address, on this machine or its network; fetch it by its own URL only if you know what it is",
				"%s: not followed: it redirects to %s, at the private address %s", req.URL, ue.URL, pe.addr)
		}
		if isTimeout(err) {
			what, next := p.explain(g.proxied(g.last))
			return nil, timeoutErr(hop(req, g.last), timeout, what, next)
		}
		return nil, NetErr(req.URL.String(), timeout, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusSwitchingProtocols { // the body is the bare connection, and no context ends that
		return nil, core.Errf(core.ExitFailed, "for a WebSocket, use kx ws", "%s: the server goes on with another protocol than HTTP (status 101)", hop(req, g.last))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	arrived := fmt.Sprintf("%d %s and %s of the body arrived", resp.StatusCode, http.StatusText(resp.StatusCode), fsx.HumanSize(int64(len(body))))
	if err != nil && ctx.Err() != nil {
		return nil, overErr(ctx, hop(req, g.last), arrived)
	}
	if isTimeout(err) {
		return nil, timeoutErr(hop(req, g.last), timeout, arrived, "raise --timeout: the server is slow, or the body has no end")
	}
	if err != nil {
		return nil, NetErr(req.URL.String(), timeout, err)
	}
	r := &response{status: resp.StatusCode, statusTxt: http.StatusText(resp.StatusCode), final: resp.Request.URL.String(), page: resp.Request.URL,
		header: resp.Header, body: body, took: time.Since(start) - client.Waited()}
	if int64(len(body)) > maxSize {
		r.body, r.cut = body[:maxSize], true
	}
	return r, nil
}

// NetErr explains a request to u that got no complete response.
func NetErr(u string, timeout time.Duration, err error) error {
	if isTimeout(err) {
		return timeoutErr(u, timeout, "", "raise --timeout if the server is just slow")
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return core.Errf(core.ExitNotFound, "check the host name and your network", "%s: cannot resolve host %s", u, dns.Name)
	}
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		var no *fs.PathError // of the gate
		if errors.Is(err, gate.ErrRefused) && errors.As(err, &no) {
			return core.Errf(core.ExitPrecondition, "to follow it, make a new call with that address",
				"%s: not followed: it redirects to %s, which this call did not name", u, no.Path)
		}
		msg = ue.Err.Error()
	}
	return core.Errf(core.ExitFailed, "check the URL, the network or a proxy (HTTPS_PROXY)", "%s: %s", u, msg)
}

func present(ctx context.Context, in *core.Input, r *response, maxSize int64, look *find.Finder) (*core.Result, error) {
	ctype := r.header.Get("Content-Type")
	mediaType, params := parseType(ctype)
	status := fmt.Sprintf("%d %s", r.status, r.statusTxt)
	head := []string{fmt.Sprintf("%s, %s, %s in %s", status, orDash(ctype), fsx.HumanSize(int64(len(r.body))), r.took.Round(time.Millisecond))}
	if r.final != in.Arg(1) {
		head = append(head, "final URL: "+r.final)
	}
	if in.Bool("headers") || strings.EqualFold(in.Arg(0), "head") {
		head = append(head, headerLines(r.header)...)
	}
	data := map[string]any{"status": r.status, "url": r.final, "content_type": ctype, "bytes": len(r.body),
		"truncated": r.cut, "ms": r.took.Milliseconds()}
	exit := core.ExitOK
	if r.status >= 400 {
		exit = core.ExitFailed
	}
	if strings.EqualFold(in.Arg(0), "head") {
		data["headers"] = r.header
		return &core.Result{Lines: head, Data: data, Exit: exit}, nil
	}

	if out := in.String("out"); out != "" {
		if r.cut {
			return nil, core.Errf(core.ExitLimit, "raise --max-size to download it all",
				"body is larger than %s; nothing saved", fsx.HumanSize(maxSize))
		}
		if exit != core.ExitOK {
			return nil, core.Errf(core.ExitFailed, "", "%s; body not saved", status)
		}
		if err := in.Gate.WriteFile(in.Path(out), r.body, 0o644); err != nil {
			return nil, core.PathErr(out, err)
		}
		data["saved"] = out
		return &core.Result{Lines: append(head, "saved to "+out), Data: data}, nil
	}

	var footer []string
	if r.cut {
		more := "use -o file with a larger --max-size for all of it"
		if look != nil {
			more = "the rest was not searched; raise --max-size"
		}
		footer = append(footer, fmt.Sprintf("body cut at %s (--max-size); %s", fsx.HumanSize(maxSize), more))
		exit = max(exit, core.ExitLimit)
	}
	isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")

	if q := in.String("jq"); q != "" {
		if r.cut {
			return nil, core.Errf(core.ExitLimit, "raise --max-size", "JSON body is larger than %s", fsx.HumanSize(maxSize))
		}
		var vals []any
		dec := json.NewDecoder(bytes.NewReader(r.body))
		dec.UseNumber()
		for {
			var v any
			err := dec.Decode(&v)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, core.Errf(core.ExitPrecondition, "drop --jq to see the body", "%s: body is not JSON (%s): %v", status, orDash(ctype), err)
			}
			vals = append(vals, v)
		}
		out, err := query.Run(ctx, vals, query.Options{Query: q, Raw: in.Bool("raw"), Width: query.LayoutWidth(in, in.Int("width")), Timeout: in.Duration("timeout"), All: in.Whole, Environ: in.Environ})
		if err != nil {
			return nil, err
		}
		r.query = out
		res, err := out.Result(in, "kx http get "+core.Quote(in.Arg(1)))
		if err != nil {
			return nil, err
		}
		if res.Page != nil {
			res.Page.Header += len(head) // else a byte-capped page skips as many results
			res.Page.Items = "results." + res.Page.Items
		}
		res.Lines = append(head, res.Lines...)
		res.Footer = append(res.Footer, footer...)
		res.Exit = max(res.Exit, exit)
		data["results"] = res.Data
		res.Data = data
		return res, nil
	}

	// Whatever the server calls it. Some send other bytes before the PDF.
	if pdffile.IsPDF(r.body) || mediaType == "application/pdf" && bytes.Contains(r.body[:min(len(r.body), 1024)], []byte("%PDF-")) {
		r.pdf = true
		return presentPDF(ctx, in, r, maxSize, pdf.Source{Data: r.body, Look: look, Head: head, Info: data, Exit: exit})
	}
	if fsx.IsBinary(r.body) || isBinaryType(mediaType) {
		data["binary"] = true
		return &core.Result{Lines: append(head, "binary body; save it with -o <file>"), Data: data,
			Exit: max(exit, core.ExitPrecondition)}, nil
	}
	text := decodeText(r.body, params["charset"])
	var body []string
	switch {
	case isJSON:
		var buf bytes.Buffer
		if json.Indent(&buf, []byte(text), "", " ") == nil {
			text = buf.String()
		}
		body = splitLines(text)
	case (mediaType == "text/html" || mediaType == "application/xhtml+xml") && !in.Bool("html"):
		text = strings.TrimPrefix(text, "\ufeff") // else the parser takes the head for text
		var page *url.URL
		if in.Bool("links") {
			page = r.page
		}
		body = HTMLText(text, page)
		if note := textNote(r, text, body); note != "" {
			data["note"] = note
			if !in.Bool("quiet") || exit != core.ExitOK {
				footer = append(footer, note)
			}
		}
	default:
		body = splitLines(text)
	}
	if look != nil {
		return look.Show(ctx, in, []find.Page{{Lines: body}}, head, footer, data, exit)
	}
	start, end := in.Window(len(body))
	res := &core.Result{Lines: append(head, body[start:end]...), Footer: footer, Exit: exit}
	data["lines"] = body[start:end]
	res.Data = data
	res.Page = core.OffsetPage("lines", start, end, len(body), len(head))
	res.Page.Items = "lines"
	return res, nil
}

// presentPDF shows the text of a PDF.
func presentPDF(ctx context.Context, in *core.Input, r *response, maxSize int64, src pdf.Source) (*core.Result, error) {
	src.Name = r.final
	if r.status >= 400 {
		src.Name = fmt.Sprintf("%d %s, %s", r.status, r.statusTxt, r.final)
	}
	if r.cut { // the list of its pages is at the end
		next := "raise --max-size"
		if size, err := strconv.ParseInt(r.header.Get("Content-Length"), 10, 64); err == nil && size > maxSize {
			next = fmt.Sprintf("use --max-size %dMB", (size-1)>>20+1)
		}
		return nil, core.Errf(core.ExitLimit, next, "%s: a PDF larger than %s; kx needs all of it to show the text", src.Name, fsx.HumanSize(maxSize))
	}
	src.Again = again
	src.Fewer = "save it with -o <file>.pdf, and kx pdf text <file>.pdf --pages 1:100 shows a part"
	res, err := pdf.Text(ctx, in, src)
	var why *core.Error
	if errors.As(err, &why) && why.Code == core.ExitPrecondition { // encrypted or damaged: what came is still worth knowing
		note := strings.Replace(why.Msg, src.Name, "the PDF", 1)
		src.Info["binary"], src.Info["note"] = true, note
		if src.Exit == core.ExitOK { // else -o does not save it
			note += "; save it with -o <file>.pdf for another program"
		}
		res = &core.Result{Lines: append(src.Head, note), Data: src.Info, Exit: max(src.Exit, core.ExitPrecondition)}
		res.Width, _, _ = core.FitWidth(in, res.Lines)
		return res, nil
	}
	return res, err
}

const again = "it fetches the URL again"

// newFinder reads --find and --context before anything is fetched. It returns nil
// without --find.
func newFinder(in *core.Input, head bool) (*find.Finder, error) {
	if in.String("find") != "" {
		switch {
		case head:
			return nil, core.UsageErr("use kx http get", "--find looks in the body, which kx http head does not fetch")
		case in.String("jq") != "":
			return nil, core.UsageErr(`filter in the query: --jq '.. | strings | select(test("regex"))'`, "--find and --jq cannot be combined")
		case in.String("out") != "":
			return nil, core.UsageErr("leave one out; kx search looks in a saved file", "--find and --out cannot be combined")
		}
	}
	f, err := find.New(in)
	if f != nil {
		f.Again = again
	}
	return f, err
}

// parseType reads a Content-Type header. Some servers send it twice, joined by a
// comma: the last one that can be read counts, as in browsers.
func parseType(s string) (string, map[string]string) {
	mediaType, params, err := mime.ParseMediaType(s)
	if err == nil {
		return mediaType, params
	}
	parts := strings.Split(s, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if t, p, err := mime.ParseMediaType(parts[i]); err == nil && strings.Contains(t, "/") {
			return t, p
		}
	}
	return mediaType, params
}

// fitWidth sets the characters shown per line of res, and says how to see the
// lines that are clipped.
func fitWidth(in *core.Input, res *core.Result) {
	width, longest, clipped := core.FitWidth(in, res.Lines)
	res.Width = width
	switch {
	case longest > 0:
		res.Footer = append(res.Footer, core.WidthHint(longest)+" (it fetches the URL again)")
	case clipped && in.String("find") == "" && !in.Bool("headers") && !strings.EqualFold(in.Arg(0), "head"): // it may be a header
		res.Footer = append(res.Footer, "hint: long lines are clipped; --find REGEX shows the parts that match (it fetches the URL again)")
	case clipped:
		res.Footer = append(res.Footer, "hint: long lines are clipped")
	}
}

// headerLines lists response headers sorted by name.
func headerLines(h http.Header) []string {
	var out []string
	for _, k := range sortedKeys(h) {
		for _, v := range h[k] {
			out = append(out, k+": "+v)
		}
	}
	return out
}

func sortedKeys(h http.Header) []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func isBinaryType(mt string) bool {
	switch {
	case strings.HasPrefix(mt, "image/") && mt != "image/svg+xml",
		strings.HasPrefix(mt, "audio/"), strings.HasPrefix(mt, "video/"), strings.HasPrefix(mt, "font/"):
		return true
	}
	switch mt {
	case "application/octet-stream", "application/zip", "application/gzip", "application/pdf", "application/wasm":
		return true
	}
	return false
}

// decodeText returns body as UTF-8. Latin-1 and Windows-1252 bodies are
// converted; other invalid bytes become U+FFFD.
func decodeText(b []byte, charset string) string {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "latin-1", "windows-1252", "cp1252", "us-ascii":
		if !utf8.Valid(b) {
			rs := make([]rune, len(b))
			for i, c := range b {
				rs[i] = rune(c)
			}
			return string(rs)
		}
	}
	return strings.ToValidUTF8(string(b), "�")
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func orDash(s string) string {
	if s == "" {
		return "no content type"
	}
	return s
}
