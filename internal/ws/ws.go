// SPDX-License-Identifier: Apache-2.0

// Package ws implements `kx ws`: open a WebSocket, send messages, and show
// what comes back until a stop condition, as bounded text.
package ws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/httpget"
	"github.com/christiankakesa/kitnix/internal/query"
)

// closeWait is how long the server gets to answer the close handshake.
const closeWait = time.Second

// Command returns `kx ws`.
func Command() *core.Command {
	return &core.Command{
		Name:    "ws",
		Summary: "send messages over a WebSocket and show the answers (DevTools protocol, live APIs)",
		Args:    []core.Arg{{Name: "url", Usage: "ws or wss URL", Required: true}},
		Flags: []core.Flag{
			{Name: "send", Short: "s", Kind: core.Strings, Verbatim: true, Usage: "text message to send; repeatable, sent in order"},
			{Name: "until", Short: "u", Kind: core.String, Usage: "stop at the first message this jq condition is true for"},
			{Name: "count", Short: "n", Kind: core.Int, Usage: "stop after N messages (default one per --send; 0 = listen until --timeout)"},
			{Name: "jq", Kind: core.String, Usage: "jq query on each message; with --until, on the matching one only"},
			{Name: "raw", Short: "r", Kind: core.Bool, Usage: "with --jq: strings without quotes"},
			{Name: "header", Short: "H", Kind: core.Strings, Usage: "'Name: value' handshake header; repeatable"},
			{Name: "out", Short: "o", Kind: core.String, Usage: "also save every text message to this file, one per line"},
			{Name: "max-size", Kind: core.String, Default: "10MB", Usage: "most bytes received in all"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "30s", Usage: "time limit for everything"},
		},
		Examples: []string{
			`kx ws ws://127.0.0.1:9222/devtools/page/ID -s '{"id":1,"method":"Runtime.evaluate","params":{"expression":"document.title"}}' -u '.id == 1' --jq .result`,
			"kx ws wss://example.com/feed -n 0 -t 5s",
		},
		NoPaging: true, // another page would send the messages again
		Run:      run,
	}
}

// Why a session ended.
const (
	stopCount   = "count"
	stopUntil   = "until"
	stopClosed  = "closed"
	stopTimeout = "timeout"
	stopLimit   = "limit"
	stopError   = "error"
)

type options struct {
	send     []string
	until    func(context.Context, any) bool // nil: no condition
	untilSrc string
	count    int // 0: no limit
	timeout  time.Duration
}

type session struct {
	msgs    []message
	bytes   int64
	sent    int
	matched int // index of the message --until matched, or -1
	stop    string
	err     error // for stopClosed and stopError
	took    time.Duration
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	u, err := parseURL(in.Arg(0))
	if err != nil {
		return nil, err
	}
	o := options{send: in.Strings("send"), untilSrc: in.String("until"), count: in.Int("count"), timeout: in.Duration("timeout")}
	if o.timeout <= 0 {
		return nil, core.UsageErr("use a duration such as -t 5s", "--timeout must be positive")
	}
	if o.count < 0 {
		return nil, core.UsageErr("use --count 0 to listen until --timeout", "--count must not be negative")
	}
	if !in.IsSet("count") && o.untilSrc == "" {
		o.count = max(1, len(o.send))
	}
	maxSize, err := httpget.ParseSize(in.String("max-size"))
	if err != nil {
		return nil, err
	}
	// Both queries are checked now: a message cannot be unsent.
	if o.untilSrc != "" {
		if o.until, err = query.Matcher(o.untilSrc); err != nil {
			return nil, err
		}
	}
	if q := in.String("jq"); q != "" {
		if _, err := query.Matcher(q); err != nil {
			return nil, err
		}
	}
	for _, m := range o.send {
		if !utf8.ValidString(m) {
			return nil, core.UsageErr("send UTF-8 text", "--send is not valid UTF-8")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	start := time.Now()
	c, err := dial(ctx, u, in.Strings("header"), o.timeout, maxSize)
	if err != nil {
		return nil, err
	}
	s := talk(ctx, c, o)
	s.took = time.Since(start)
	return present(in, o, s)
}

func parseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, core.UsageErr("give a full URL, e.g. ws://127.0.0.1:9222/path", "bad URL %q", raw)
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		u.Scheme = strings.Replace(u.Scheme, "http", "ws", 1)
		return nil, core.UsageErr("use "+u.String()+", or kx http to fetch a page", "kx ws takes a ws or wss URL, not %q", raw)
	}
	if (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return nil, core.UsageErr("give a full URL, e.g. ws://127.0.0.1:9222/path", "bad URL %q", raw)
	}
	return u, nil
}

// talk sends the messages while it collects the answers, then closes c.
func talk(ctx context.Context, c *conn, o options) *session {
	s := &session{matched: -1}
	type item struct {
		m   message
		err error
	}
	items := make(chan item)
	go func() {
		defer close(items)
		for {
			m, err := c.next()
			items <- item{m, err}
			if err != nil {
				return
			}
		}
	}()
	// Sent aside, so that a server that answers before it reads on does not
	// block both sides.
	var sent atomic.Int64
	sending := make(chan struct{})
	go func() {
		defer close(sending)
		for _, m := range o.send {
			if c.write(opText, []byte(m)) != nil {
				return // the reader sees the lost connection
			}
			sent.Add(1)
		}
	}()

	open := true // no error from the reader yet
	for s.stop == "" {
		select {
		case <-ctx.Done():
			s.stop = stopTimeout
		case it := <-items:
			if it.err != nil {
				open = false
				s.stop, s.err = stopFor(it.err), it.err
				break
			}
			s.msgs = append(s.msgs, it.m)
			s.bytes += int64(len(it.m.data))
			switch {
			case o.until != nil && matches(ctx, o.until, it.m):
				s.stop, s.matched = stopUntil, len(s.msgs)-1
			case o.count > 0 && len(s.msgs) == o.count:
				s.stop = stopCount
			}
		}
	}

	// What is left to send still goes out, and is read by the server before
	// the connection ends: close, then wait for the answer to it.
	if s.stop == stopCount || s.stop == stopUntil {
	drain:
		for {
			select {
			case <-sending:
				break drain
			case <-ctx.Done():
				break drain
			case it, ok := <-items:
				if !ok || it.err != nil {
					open = false
					break drain
				}
			}
		}
	}
	force := time.AfterFunc(closeWait, func() { _ = c.rwc.Close() })
	defer force.Stop()
	closing := make(chan struct{})
	go func() {
		defer close(closing)
		c.sendClose(closeCode(s.err))
	}()
	if open {
		for it := range items {
			if it.err != nil {
				break
			}
		}
	}
	<-closing
	_ = c.rwc.Close()
	for range items { // lets the reader end
	}
	<-sending
	s.sent = int(sent.Load())
	return s
}

func stopFor(err error) string {
	var closed *closedError
	switch {
	case errors.As(err, &closed), errors.Is(err, io.EOF):
		return stopClosed
	case errors.Is(err, errTooBig):
		return stopLimit
	}
	return stopError
}

func closeCode(err error) uint16 {
	var bad protocolError
	switch {
	case errors.Is(err, errTooBig):
		return closeTooBig
	case errors.As(err, &bad):
		return closeProtocol
	}
	return closeNormal
}

func matches(ctx context.Context, cond func(context.Context, any) bool, m message) bool {
	v, ok := decode(m)
	return ok && cond(ctx, v)
}

// decode reads a message as one JSON value.
func decode(m message) (any, bool) {
	if m.binary {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(m.data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	_, err := dec.Token()
	return v, errors.Is(err, io.EOF)
}

func (m message) text() string {
	if m.binary {
		return fmt.Sprintf("[binary message, %s]", fsx.HumanSize(int64(len(m.data))))
	}
	return strings.ToValidUTF8(string(m.data), "�")
}

func present(in *core.Input, o options, s *session) (*core.Result, error) {
	head := fmt.Sprintf("sent %d, received %s, %s in %s", s.sent, plural(len(s.msgs), "message"), fsx.HumanSize(s.bytes), s.took.Round(time.Millisecond))
	data := map[string]any{"sent": s.sent, "received": len(s.msgs), "bytes": s.bytes, "ms": s.took.Milliseconds(), "stopped": s.stop}
	res := &core.Result{Data: data}
	res.Exit, res.Footer = verdict(o, s)
	if s.matched >= 0 {
		data["matched"] = s.matched
	}

	if out := in.String("out"); out != "" {
		var buf bytes.Buffer
		for _, m := range s.msgs {
			if !m.binary {
				buf.Write(m.data)
				buf.WriteByte('\n')
			}
		}
		// The answers are shown even if they cannot be saved: asking again
		// would send the messages again.
		if err := fsx.WriteFileAtomic(in.Path(out), buf.Bytes(), 0o644); err != nil {
			e := core.PathErr(out, err)
			res.Footer = append(res.Footer, "not saved: "+e.Msg)
			res.Exit = max(res.Exit, e.Code)
		} else {
			res.Footer = append(res.Footer, "messages saved to "+out)
			data["saved"] = out
		}
	}

	var body []string
	if q := in.String("jq"); q != "" {
		msgs := s.msgs
		if o.until != nil {
			msgs = nil
			if s.matched >= 0 {
				msgs = s.msgs[s.matched : s.matched+1]
			}
		}
		out, footer, err := runJQ(q, in.Bool("raw"), msgs)
		if err != nil {
			return nil, err
		}
		res.Footer = append(footer, res.Footer...)
		if out.Err != nil {
			res.Exit = max(res.Exit, core.ExitFailed)
		} else if out.Count == 0 && res.Exit == core.ExitOK {
			res.Exit = core.ExitNoMatch
		}
		body = out.Lines
		data["results"] = jsonItems(body)
		// An error reply has no .result, for example. What the query missed
		// must stay readable: asking again would send the messages again.
		texts, lines := textsOf(msgs)
		switch {
		case len(msgs) == 0:
		case !slices.ContainsFunc(body, func(l string) bool { return l != "null" }):
			body = lines
			delete(data, "results")
			data["messages"] = jsonItems(texts)
			res.Footer = append(res.Footer, "--jq gave no result: the messages are shown instead")
		case len(footer) > 0:
			log, err := saveLog(lines)
			if err != nil {
				res.Footer = append(res.Footer, "the messages could not be saved: "+err.Error())
				break
			}
			data["messages_log"] = log
			res.Footer = append(res.Footer, "next: kx read "+core.Quote(log)+" shows the messages before --jq")
		}
	} else {
		var texts []string
		texts, body = textsOf(s.msgs)
		data["messages"] = jsonItems(texts)
	}
	fit(in, res, head, body)
	return res, nil
}

// textsOf returns the messages as text, and the lines they make.
func textsOf(msgs []message) (texts, lines []string) {
	texts = make([]string, len(msgs))
	for i, m := range msgs {
		texts[i] = m.text()
		lines = append(lines, strings.Split(strings.TrimSuffix(texts[i], "\n"), "\n")...)
	}
	return texts, lines
}

// verdict is the exit code of a session and what to say about its end.
func verdict(o options, s *session) (int, []string) {
	var notes []string
	if s.sent < len(o.send) {
		notes = append(notes, fmt.Sprintf("only %d of %d messages were sent", s.sent, len(o.send)))
	}
	waiting := "more messages"
	if o.until != nil {
		waiting = "a message matching --until " + core.Quote(o.untilSrc)
	}
	listening := o.count == 0 && o.until == nil // the end is up to the server or the clock
	switch s.stop {
	case stopUntil:
	case stopCount:
		if o.until != nil {
			return core.ExitNoMatch, append(notes, fmt.Sprintf("none of the %s matched --until", plural(len(s.msgs), "message")))
		}
	case stopTimeout:
		if !listening {
			return core.ExitTimeout, append(notes, fmt.Sprintf("timeout after %s, still waiting for %s. next: check what was sent, or raise --timeout", o.timeout, waiting))
		}
	case stopLimit:
		return core.ExitLimit, append(notes, "stopped: the messages are larger than --max-size. next: raise it, or ask the server for less")
	case stopClosed:
		why := "the server closed the connection"
		var closed *closedError
		clean := errors.As(s.err, &closed) && (closed.code == closeNormal || closed.code == closeNoStatus || closed.code == 1001)
		if closed != nil {
			why = closed.Error()
		}
		notes = append(notes, why)
		if !listening || !clean {
			return core.ExitFailed, notes
		}
	default:
		return core.ExitFailed, append(notes, "connection lost: "+s.err.Error())
	}
	return core.ExitOK, notes
}

// runJQ runs q on the messages that are JSON.
func runJQ(q string, raw bool, msgs []message) (*query.Output, []string, error) {
	var vals []any
	for _, m := range msgs {
		if v, ok := decode(m); ok {
			vals = append(vals, v)
		}
	}
	// Its own time limit: the session's may be used up.
	out, err := query.Run(context.Background(), vals, query.Options{Query: q, Raw: raw})
	if err != nil {
		return nil, nil, err
	}
	var footer []string
	if n := len(msgs) - len(vals); n > 0 {
		footer = append(footer, plural(n, "message")+" left out: not JSON")
	}
	if out.Capped {
		footer = append(footer, fmt.Sprintf("stopped after %d results", query.MaxResults))
	}
	if out.Err != nil {
		footer = append(footer, fmt.Sprintf("query error after %s: %v", plural(out.Count, "result"), out.Err))
	}
	return out, footer, nil
}

// jsonItems keeps JSON as JSON for --json, and other text as strings.
func jsonItems(texts []string) []any {
	out := make([]any, len(texts))
	for i, t := range texts {
		if json.Valid([]byte(t)) {
			out[i] = json.RawMessage(t)
		} else {
			out[i] = t
		}
	}
	return out
}

// bodyBytes leaves room for the other lines under core.MaxBytes.
const bodyBytes = core.MaxBytes - 4<<10

// fit shows the start and the end of body. What is left out or cut goes to a
// file: calling again would send the messages again.
func fit(in *core.Input, res *core.Result, head string, body []string) {
	width, _, _ := core.FitWidth(in, body)
	res.Width = max(width, core.MaxLineRunes)
	size := func(l string) int { return len(core.ClipLine(l, res.Width)) + 1 }

	// The end matters most: --until stops there.
	room := max(in.Limit-2, 1) // the status and "omitted" lines count too
	if len(body) <= in.Limit-1 {
		room = len(body)
	}
	first, last, used := 0, len(body), 0
	for last > 0 && len(body)-last < room-room/4 && (last == len(body) || used+size(body[last-1]) <= bodyBytes*3/4) {
		last--
		used += size(body[last])
	}
	for first < last && first+len(body)-last < room && used+size(body[first]) <= bodyBytes {
		used += size(body[first])
		first++
	}

	res.Lines = append(append([]string{head}, body[:first]...), body[last:]...)
	cutFrom, cutTo, longest := 0, 0, 0
	for i, l := range body {
		if (i < first || i >= last) && core.Clipped(l, res.Width) {
			if cutFrom == 0 {
				cutFrom = i + 1
			}
			cutTo, longest = i+1, max(longest, utf8.RuneCountInString(l))
		}
	}
	data := res.Data.(map[string]any)
	if in.JSON && in.Mode != core.ModeScript {
		if shortenJSON(in, data) && first == last && cutFrom == 0 {
			cutFrom, cutTo, longest = 1, len(body), res.Width
		}
	}
	if first == last && cutFrom == 0 {
		return
	}
	log, err := saveLog(body)
	if err != nil {
		res.Footer = append(res.Footer, "the rest could not be saved: "+err.Error())
		return
	}
	data["log"] = log
	if first < last {
		omitted := fmt.Sprintf("… %s omitted. next: kx read %s --lines %d:%d", plural(last-first, "line"), core.Quote(log), first+1, min(last, first+in.Limit))
		res.Lines = append(res.Lines[:first+1], append([]string{omitted}, res.Lines[first+1:]...)...)
	}
	if cutFrom > 0 {
		res.Footer = append(res.Footer, fmt.Sprintf("long lines are cut at %d characters. next: kx read %s --lines %d:%d --width %d",
			res.Width, core.Quote(log), cutFrom, cutTo, min(longest, bodyBytes)))
	}
}

// shortenJSON keeps the last items of a --json answer that fit, and reports
// whether it left some out.
func shortenJSON(in *core.Input, data map[string]any) bool {
	for _, k := range []string{"messages", "results"} {
		items, ok := data[k].([]any)
		if !ok {
			continue
		}
		from, used := len(items), 0
		for from > 0 && len(items)-from < in.Limit {
			b, _ := json.Marshal(items[from-1])
			if used += len(b) + 1; used > core.MaxJSONBytes*3/4 && from < len(items) {
				break
			}
			from--
		}
		if from > 0 {
			data[k], data["omitted"] = items[from:], from
			return true
		}
	}
	return false
}

func saveLog(lines []string) (string, error) {
	dir := filepath.Join(os.TempDir(), "kx-runs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "ws-"+time.Now().Format("20060102-150405")+"-*.log")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
	return f.Name(), errors.Join(err, f.Close())
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}
