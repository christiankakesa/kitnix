// SPDX-License-Identifier: Apache-2.0

// Package ws implements `kx ws`: open a WebSocket, send messages, and show
// what comes back until a stop condition, as bounded text.
package ws

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/gate/web"
	"github.com/christiankakesa/kitnix/internal/httpget"
	"github.com/christiankakesa/kitnix/internal/query"
)

// closeWait is how long the server gets to answer the close handshake, and lateWait if the call is over.
const (
	closeWait = time.Second
	lateWait  = closeWait / 10
)

// Command returns `kx ws`.
func Command() *core.Command {
	return &core.Command{
		Name:    "ws",
		Summary: "send messages over a WebSocket and show the answers (DevTools protocol, live APIs)",
		Args:    []core.Arg{{Name: "url", Usage: "ws or wss URL", Required: true}},
		Flags: []core.Flag{
			{Name: "send", Short: "s", Kind: core.Strings, Verbatim: true, Usage: "text message to send; repeatable, sent in order, all at once. With --rawfile name=file it is a jq expression, in which $name is the file's text"},
			// Not in the help: --send names it.
			{Name: "rawfile", Kind: core.Strings, Usage: "name=file: bind $name to the file's text, for --send", Hidden: true},
			{Name: "wait", Kind: core.Bool, Usage: "send each message after the reply to the one before, which has the same id; an error reply ends it, exit 7. --wait-for '2=COND': after --send 2, also wait for a message this jq condition is true for"},
			// Not in the help: --wait names it.
			{Name: "wait-for", Kind: core.Strings, Verbatim: true, Usage: "N=COND: as --wait, and after --send N also wait for a message this jq condition is true for; repeatable", Hidden: true},
			{Name: "until", Short: "u", Kind: core.String, Usage: "stop at the first message this jq condition is true for; use it when events are on"},
			{Name: "count", Short: "n", Kind: core.Int, Usage: "stop after N messages (default one per --send, events count; with --wait, at the last reply; 0 = listen until --timeout)"},
			{Name: "jq", Kind: core.String, Usage: "jq query on each message; with --until, on the matching one only. An error reply exits 0: look at its .error"},
			{Name: "raw", Short: "r", Kind: core.Bool, Usage: "with --jq: strings without quotes"},
			{Name: "header", Short: "H", Kind: core.Strings, Usage: "'Name: value' handshake header; repeatable"},
			{Name: "out", Short: "o", Kind: core.String, Usage: "save the --jq results, whole, to this file (no result or null: nothing saved, exit 1); without --jq, all text messages"},
			{Name: "base64", Kind: core.Bool, Usage: "with --jq and -o: decode the result, one base64 string, to bytes"},
			{Name: "quiet", Short: "q", Kind: core.Bool, Usage: "leave out the status line, unless the exit code is not 0; no --jq result (or null) is exit 1"},
			// Not in the help: the error names it.
			{Name: "max-size", Kind: core.String, Default: "10MB", Usage: "most bytes received in all", Hidden: true},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "30s", Usage: "time limit for everything"},
		},
		Examples: []string{
			`kx ws ws://127.0.0.1:9222/devtools/page/ID -s '{"id":1,"method":"Runtime.evaluate","params":{"expression":"document.title"}}' -u '.id == 1' --jq .result`,
		},
		NoPaging: true, // another page would send the messages again
		Access:   access,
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
	stopReplies = "replies" // --wait: the last message is done
	stopRefused = "refused" // --wait: a reply was an error
)

type options struct {
	send     []string
	turns    *turns                          // --wait, or nil
	until    func(context.Context, any) bool // nil: no condition
	untilSrc string
	count    int  // 0: no limit
	replies  bool // stop when all is sent and answered
	timeout  time.Duration
	quiet    bool
}

type session struct {
	msgs    []message
	bytes   int64
	sent    int
	matched int // index of the message --until matched, or -1
	stop    string
	err     error // for stopClosed and stopError
	took    time.Duration
	over    bool // the call itself has ended, before the time of the session
}

// access is the server, and the files of --rawfile and -o. It is nothing for a call that run
// refuses because of its URL. The headers are looked at after the files are read.
func access(in *core.Input) []gate.Access {
	u, err := parseURL(in.Arg(0))
	if err != nil {
		return nil
	}
	var list []gate.Access
	if req, err := request(context.Background(), u, in.Strings("header")); err == nil {
		list = web.Access(in.Arg(0), u, req.Host)
	}
	list = append(list, in.Access(gate.Read, false, query.Files(in.Strings("rawfile"))...)...)
	if out := in.String("out"); out != "" {
		list = append(list, in.Access(gate.Write, false, out)...)
	}
	return list
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	u, err := parseURL(in.Arg(0))
	if err != nil {
		return nil, err
	}
	o := options{send: in.Strings("send"), untilSrc: in.String("until"), count: in.Int("count"), timeout: in.Duration("timeout"), quiet: in.Bool("quiet")}
	if o.timeout <= 0 {
		return nil, core.UsageErr("use a duration such as -t 5s", "--timeout must be positive")
	}
	if o.count < 0 {
		return nil, core.UsageErr("use --count 0 to listen until --timeout", "--count must not be negative")
	}
	session, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	if in.IsSet("rawfile") {
		if o.send, err = expressions(session, in, o.send); err != nil {
			return nil, err
		}
	}
	if in.Bool("wait") || in.IsSet("wait-for") {
		if o.turns, err = newTurns(o.send, in.Strings("wait-for")); err != nil {
			return nil, err
		}
	} else if !in.IsSet("count") && o.untilSrc == "" {
		o.count = max(1, len(o.send))
	}
	o.replies = o.turns != nil && !in.IsSet("count") && o.untilSrc == ""
	if n := len(o.send); in.IsSet("wait-for") && !o.replies && o.turns.conds[n-1] != nil {
		return nil, core.UsageErr("leave one of them out", "--wait-for %d is for the last --send, after which --until or --count decides when to stop", n)
	}
	if in.Bool("base64") && (in.String("jq") == "" || in.String("out") == "") {
		return nil, core.UsageErr("add --jq '.result.data' -o FILE", "--base64 needs --jq and --out")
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

	start := time.Now()
	c, err := dial(session, in.Gate, u, in.Strings("header"), o.timeout, maxSize)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	s, err := talk(ctx, session, c, o)
	if err != nil {
		return nil, err
	}
	s.took = time.Since(start)
	return present(ctx, in, o, s)
}

// expressions makes the messages of --rawfile, for which each --send is a jq
// expression.
func expressions(ctx context.Context, in *core.Input, send []string) ([]string, error) {
	const next = "with --rawfile js=check.js, each --send is a jq expression for one message: -s '{id:1,params:{expression:$js}}', or -s '$js' for the text itself"
	if len(send) == 0 {
		return nil, core.UsageErr(next, "--rawfile needs a --send that uses the name")
	}
	vars, err := query.RawFiles(in, in.Strings("rawfile"))
	if err != nil {
		return nil, err
	}
	sent := make([]string, len(send))
	for i, src := range send {
		if sent[i], err = query.Text(ctx, in.Environ, src, vars, next); err != nil {
			return nil, err
		}
	}
	return sent, nil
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

// talk sends the messages while it collects the answers, then closes c. ctx ends with the
// session, and call with the whole call. The error is a crash: a bug in kx.
func talk(call, ctx context.Context, c *conn, o options) (*session, error) {
	s := &session{matched: -1}
	type item struct {
		m   message
		err error
	}
	items := make(chan item)
	// Each is to be read when its goroutine has ended. Closing the connection then
	// ends the others.
	var readCrash, sendCrash, closeCrash error
	go func() {
		defer close(items)
		for {
			var m message
			var err error
			if readCrash = core.Guard("kx ws (reading)", func() { m, err = c.next() }); readCrash != nil {
				err = readCrash
			}
			items <- item{m, err}
			if err != nil {
				return
			}
		}
	}()
	// Sent aside, so that a server that answers before it reads on does not
	// block both sides.
	var sent atomic.Int64
	var writeErr error // to be read when sending is closed
	sending := make(chan struct{})
	go func() {
		defer close(sending)
		sendCrash = core.Guard("kx ws (sending)", func() {
			for i, m := range o.send {
				if o.turns != nil {
					o.turns.send(i)
				}
				if writeErr = c.write(opText, []byte(m)); writeErr != nil {
					return // the reader sees the lost connection
				}
				sent.Add(1)
				if o.turns != nil && i < o.turns.last() && !o.turns.wait(i) {
					return
				}
			}
		})
		if sendCrash != nil {
			_ = c.rwc.Close() // the reader sees that, too
		}
	}()

	noMore := sync.OnceFunc(func() {
		if o.turns != nil {
			close(o.turns.quit)
		}
	})
	// Neither of the two stays behind, also when this one crashes.
	defer func() {
		noMore()
		_ = c.rwc.Close()
		for range items { // lets the reader end
		}
		<-sending
	}()

	open := true // no error from the reader yet
	var allSent chan struct{}
	if o.replies && !o.turns.awaited(o.turns.last()) {
		allSent = sending // nothing is to come after the last one
	}
	for s.stop == "" {
		select {
		case <-ctx.Done():
			s.stop = stopTimeout
		case <-allSent:
			s.stop = stopReplies
		case it := <-items:
			if it.err != nil {
				open = false
				s.stop, s.err = stopFor(it.err), it.err
				break
			}
			s.msgs = append(s.msgs, it.m)
			s.bytes += int64(len(it.m.data))
			value := it.m.decoded()
			ended := o.turns != nil && o.turns.got(ctx, it.m, value)
			switch {
			case ended && o.turns.refused != "":
				s.stop = stopRefused
			case o.until != nil && matches(ctx, o.until, value):
				s.stop, s.matched = stopUntil, len(s.msgs)-1
			case o.count > 0 && len(s.msgs) == o.count:
				s.stop = stopCount
			case ended && o.replies:
				s.stop = stopReplies
			}
		}
	}

	// What is left to send still goes out, and is read by the server before
	// the connection ends: close, then wait for the answer to it.
	var cut string // why not all of it could be sent
	var cutErr error
	if s.stop == stopCount || s.stop == stopUntil {
	drain:
		for {
			select {
			case <-sending:
				break drain
			case <-ctx.Done():
				cut = stopTimeout
				break drain
			case it := <-items:
				if it.err != nil {
					open = false
					cut, cutErr = stopFor(it.err), it.err
					break drain
				}
				if o.turns != nil && o.turns.got(ctx, it.m, it.m.decoded()) && o.turns.refused != "" {
					cut = stopRefused
					break drain
				}
			}
		}
	}
	noMore()
	s.over = call.Err() != nil
	force := time.AfterFunc(closeWait, func() { // no guard: it only closes the connection
		_ = c.rwc.Close()
	})
	defer force.Stop()
	defer context.AfterFunc(call, func() { // no guard: the call is over, or ends during the wait
		force.Reset(lateWait)
	})()
	closing := make(chan struct{})
	go func() {
		defer close(closing)
		closeCrash = core.Guard("kx ws (closing)", func() { c.sendClose(closeCode(s.err)) })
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
	if err := cmp.Or(readCrash, sendCrash, closeCrash); err != nil {
		return nil, err
	}
	s.sent = int(sent.Load())
	// A step that is missing is not a success, however well the rest went.
	if early := s.stop == stopCount || s.stop == stopUntil || s.stop == stopReplies; early && o.turns != nil && s.sent < len(o.send) {
		switch {
		case cut != "":
			s.stop, s.err = cut, cutErr
		case writeErr != nil:
			s.stop, s.err = stopError, writeErr
		}
	}
	return s, nil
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

func matches(ctx context.Context, cond func(context.Context, any) bool, value func() (any, bool)) bool {
	v, ok := value()
	return ok && cond(ctx, v)
}

// decoded is decode for a message that several may ask for: it is read once,
// when the first one does.
func (m message) decoded() func() (any, bool) {
	return sync.OnceValues(func() (any, bool) { return decode(m) })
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

func present(ctx context.Context, in *core.Input, o options, s *session) (*core.Result, error) {
	head := fmt.Sprintf("sent %d, received %s, %s in %s", s.sent, plural(len(s.msgs), "message"), fsx.HumanSize(s.bytes), s.took.Round(time.Millisecond))
	data := map[string]any{"sent": s.sent, "received": len(s.msgs), "bytes": s.bytes, "ms": s.took.Milliseconds(), "stopped": s.stop}
	res := &core.Result{Data: data}
	res.Exit, res.Footer = verdict(o, s)
	res.Truncated = res.Exit > core.ExitNoMatch // more was to come
	if s.matched >= 0 {
		data["matched"] = s.matched
	}

	path, q := in.String("out"), in.String("jq")
	if path != "" && q == "" {
		var buf bytes.Buffer
		for _, m := range s.msgs {
			if !m.binary {
				buf.Write(m.data)
				buf.WriteByte('\n')
			}
		}
		save(in, res, "messages", buf.Bytes())
	}

	var body []string
	if q != "" {
		msgs := s.msgs
		if o.until != nil {
			msgs = nil
			if s.matched >= 0 {
				msgs = s.msgs[s.matched : s.matched+1]
			}
		}
		limit := jqTime(o.timeout)
		if ctx.Err() != nil { // what has arrived is shown all the same
			ctx, limit = context.WithoutCancel(ctx), lateWait
		}
		out, footer := runJQ(ctx, query.Options{Query: q, Raw: in.Bool("raw") && !in.Bool("base64"), Timeout: limit, All: in.Whole, Environ: in.Environ}, msgs)
		if out.Err != nil {
			res.Partial = fmt.Sprintf("query error after %s: %v", plural(out.Count, "result"), out.Err)
		}
		if out.Capped {
			res.Truncated = true
			res.Notes = append(res.Notes, query.CappedNote())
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
		found := slices.ContainsFunc(body, func(l string) bool { return l != "null" })
		if path != "" && saveResults(in, res, out, found) {
			body = nil
			delete(data, "results")
		}
		switch {
		case len(msgs) == 0:
		case !found:
			body = lines
			delete(data, "results")
			data["messages"] = jsonItems(texts)
			res.Footer = append(res.Footer, "--jq gave no result: the messages are shown instead")
			if o.quiet { // for a script, which must not take them for the result
				res.Exit = max(res.Exit, core.ExitNoMatch)
			}
		case len(footer) > 0 || out.Capped:
			log, err := saveLog(in.Gate, lines)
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

// save writes b to --out and says so. The answers are shown even if they
// cannot be saved: asking again would send the messages again.
func save(in *core.Input, res *core.Result, what string, b []byte) bool {
	out := in.String("out")
	if err := in.Gate.WriteFile(in.Path(out), b, 0o644); err != nil {
		e := core.PathErr(out, err)
		res.Footer = append(res.Footer, "not saved: "+e.Msg)
		res.Exit = max(res.Exit, e.Code)
		return false
	}
	res.Footer = append(res.Footer, fmt.Sprintf("%s saved to %s, %s", what, out, fsx.HumanSize(int64(len(b)))))
	res.Data.(map[string]any)["saved"] = out
	return true
}

// saveResults writes the --jq results to --out. When there is nothing right
// to write, the file is left alone and the exit code is not 0.
func saveResults(in *core.Input, res *core.Result, out *query.Output, found bool) bool {
	switch {
	case !found:
		res.Footer = append(res.Footer, "nothing saved to "+in.String("out"))
		res.Exit = max(res.Exit, core.ExitNoMatch)
		return false
	case out.Err != nil:
		res.Footer = append(res.Footer, "nothing saved to "+in.String("out"))
		return false
	case !in.Bool("base64"):
		return save(in, res, "results", []byte(strings.Join(out.Lines, "\n")+"\n"))
	}
	b, err := decodeBase64(out)
	if err != nil {
		res.Footer = append(res.Footer, "nothing saved to "+in.String("out")+": "+err.Error())
		res.Exit = max(res.Exit, core.ExitPrecondition)
		return false
	}
	return save(in, res, "decoded result", b)
}

// decodeBase64 decodes the only result, a string in either base64 alphabet,
// padded or not.
func decodeBase64(out *query.Output) ([]byte, error) {
	if out.Count != 1 {
		return nil, fmt.Errorf("--base64 takes one result, --jq gave %d", out.Count)
	}
	var s string
	if json.Unmarshal([]byte(strings.Join(out.Lines, "\n")), &s) != nil {
		return nil, errors.New("the --jq result is not a string")
	}
	s = strings.NewReplacer("\n", "", "\r", "", "-", "+", "_", "/").Replace(s)
	b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return nil, errors.New("the --jq result is not base64")
	}
	return b, nil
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
	missing := o.turns != nil && s.sent < len(o.send)
	waiting := "more messages"
	if o.until != nil {
		waiting = "a message matching --until " + core.Quote(o.untilSrc)
	}
	if missing || o.replies {
		waiting = cmp.Or(o.turns.missing(), waiting)
	}
	listening := o.count == 0 && o.until == nil && !o.replies && !missing // the end is up to the server or the clock
	switch s.stop {
	case stopUntil, stopReplies:
	case stopRefused:
		return core.ExitFailed, append(notes, o.turns.refused)
	case stopCount:
		if o.until != nil {
			return core.ExitNoMatch, append(notes, fmt.Sprintf("none of the %s matched --until", plural(len(s.msgs), "message")))
		}
	case stopTimeout:
		if !listening && s.over {
			return core.ExitTimeout, append(notes, "stopped before the end, still waiting for "+waiting)
		}
		if !listening {
			return core.ExitTimeout, append(notes, fmt.Sprintf("timeout after %s, still waiting for %s. next: check what was sent, or raise --timeout", o.timeout, waiting))
		}
	case stopLimit:
		if errors.Is(s.err, errTooMany) {
			return core.ExitLimit, append(notes, fmt.Sprintf("stopped after %d messages. next: ask the server for less, or stop sooner with --until or --count", maxMessages))
		}
		return core.ExitLimit, append(notes, "stopped: the messages are larger than --max-size. next: raise it, or ask the server for less")
	case stopClosed:
		why := "the server closed the connection"
		var closed *closedError
		clean := errors.As(s.err, &closed) && (closed.code == closeNormal || closed.code == closeNoStatus || closed.code == 1001)
		if closed != nil {
			why = closed.Error()
		}
		if !listening || !clean {
			return core.ExitFailed, append(notes, why)
		}
		if !o.quiet {
			notes = append(notes, why)
		}
	default:
		return core.ExitFailed, append(notes, "connection lost: "+s.err.Error())
	}
	return core.ExitOK, notes
}

// jqTime is the time limit of the query. It is not what is left of the
// session's, which may be nothing, and not much more than was asked for.
func jqTime(session time.Duration) time.Duration {
	return min(max(session, 5*time.Second), 30*time.Second)
}

// runJQ runs a query on the messages that are JSON. A query that fails is no
// error of the call: the messages are there, and must be shown.
func runJQ(ctx context.Context, o query.Options, msgs []message) (*query.Output, []string) {
	var vals []any
	for _, m := range msgs {
		if v, ok := decode(m); ok {
			vals = append(vals, v)
		}
	}
	out, err := query.Run(ctx, vals, o)
	if err != nil {
		out = &query.Output{Err: err}
	}
	var footer []string
	if n := len(msgs) - len(vals); n > 0 {
		footer = append(footer, plural(n, "message")+" left out: not JSON")
	}
	if out.Err != nil {
		footer = append(footer, fmt.Sprintf("query error after %s: %v", plural(out.Count, "result"), out.Err))
	}
	return out, footer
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

	if !in.Bool("quiet") || res.Exit != core.ExitOK {
		res.Lines = []string{head}
	}
	res.Lines = append(append(res.Lines, body[:first]...), body[last:]...)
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
	if in.JSON && !in.Unbounded() {
		if shortenJSON(in, data) {
			res.Truncated = true
			if first == last && cutFrom == 0 {
				cutFrom, cutTo, longest = 1, len(body), res.Width
			}
		}
	}
	if first < last && !in.JSON { // --json has the messages themselves, see above
		res.Truncated = true
	}
	if first == last && cutFrom == 0 {
		return
	}
	log, err := saveLog(in.Gate, body)
	if err != nil {
		res.Footer = append(res.Footer, "the rest could not be saved: "+err.Error())
		return
	}
	data["log"] = log
	if first < last {
		omitted := fmt.Sprintf("… %s omitted. next: kx read %s --lines %d:%d", plural(last-first, "line"), core.Quote(log), first+1, min(last, first+in.Limit))
		res.Lines = slices.Insert(res.Lines, len(res.Lines)-(len(body)-last), omitted)
	}
	if cutFrom > 0 {
		res.Footer = append(res.Footer, fmt.Sprintf("long lines are cut at %d characters (-o FILE saves them whole). next: kx read %s --lines %d:%d --width %d",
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

func saveLog(g *gate.Gate, lines []string) (string, error) {
	f, err := g.TempLog("ws")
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
