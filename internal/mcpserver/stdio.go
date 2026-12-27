// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// answerGrace is how long calls may go on after the end of the input. That is how
// a client says goodbye, and some end the server 2 seconds later: the programs
// that the calls run should be stopped by then. A client that kills the server
// (SIGKILL, or any way on Windows) within this time leaves them running.
const answerGrace = time.Second

var errInputClosed = errors.New("the input of kx mcp was closed before this call was done, so it was told to stop: what it says may be incomplete; keep the input open until the answer is there")

// serve runs srv on two streams until the input ends or ctx does, and stops its
// calls.
//
// At the end of the input, the SDK cancels the calls it has read and drops their
// answers (modelcontextprotocol/go-sdk issue 1061): requests from a pipe or a
// file got none. So the end is held back until they are answered. A call that
// takes longer than answerGrace is told to stop, and its answer says so.
func serve(ctx context.Context, srv *mcp.Server, in io.ReadCloser, out io.WriteCloser) error {
	calls := track(ctx, srv)
	defer calls.end()
	s := newStdio(in, out)
	s.stop = func() { calls.cancel(errInputClosed) }
	err := srv.Run(ctx, &mcp.IOTransport{Reader: s, Writer: writer{s}})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.left {
		return nil
	}
	return err
}

func newStdio(in io.ReadCloser, out io.WriteCloser) *stdio {
	return &stdio{in: in, out: out, stop: func() {}, open: map[jsonrpc.ID]bool{}, changed: make(chan struct{}, 1), closed: make(chan struct{})}
}

// stdio is the input and the output of a server. It knows which requests were
// read and not answered yet.
type stdio struct {
	in   io.ReadCloser
	out  io.WriteCloser
	stop func() // ends the calls

	line []byte // read so far; used by Read only
	err  error  // of in, once its end is reached

	mu      sync.Mutex
	open    map[jsonrpc.ID]bool
	ended   bool          // the input
	left    bool          // the client closed both ends, which is no error
	changed chan struct{} // open did

	closing sync.Once
	closed  chan struct{}
}

// Read is that of the input, but for its end: see serve.
func (s *stdio) Read(p []byte) (int, error) {
	if s.err == nil {
		n, err := s.in.Read(p)
		s.note(p[:n])
		if s.err = err; err != nil {
			s.request(s.line) // a last line without a newline
			s.mu.Lock()
			s.ended = true
			s.mu.Unlock()
		}
		if n > 0 || err == nil {
			return n, nil
		}
	}
	if !s.wait(answerGrace) {
		s.stop()
		// Every call has an answer after callGrace, which is still to be written.
		s.wait(callGrace + 500*time.Millisecond)
	}
	return 0, s.err
}

// note keeps the requests in what was read. Each message is one line, as MCP
// demands.
func (s *stdio) note(b []byte) {
	for len(b) > 0 {
		line, rest, whole := bytes.Cut(b, []byte("\n"))
		// The SDK refuses a longer message.
		if room := mcp.DefaultMaxLineLength - len(s.line); room > 0 {
			s.line = append(s.line, line[:min(len(line), room)]...)
		}
		if whole {
			s.request(s.line)
			s.line = s.line[:0]
			if cap(s.line) > 1<<20 {
				s.line = nil
			}
		}
		b = rest
	}
}

func (s *stdio) request(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range messages(line) {
		r, ok := m.(*jsonrpc.Request)
		switch {
		case !ok:
		case r.IsCall():
			s.open[r.ID] = true
		case r.Method == "notifications/cancelled": // its answer may be left out
			delete(s.open, cancelled(r.Params))
		}
	}
}

// cancelled is the request that a cancellation names, or the zero ID.
func cancelled(params []byte) jsonrpc.ID {
	var p struct {
		ID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil || p.ID == nil {
		return jsonrpc.ID{}
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(p.ID))
	d.UseNumber() // large ones stay exact
	if d.Decode(&v) != nil {
		return jsonrpc.ID{}
	}
	id, err := jsonrpc.MakeID(v)
	if err != nil {
		return jsonrpc.ID{}
	}
	return id
}

// messages are those of a line as the SDK reads them: one, or a list. It takes
// none of a list with a wrong one.
func messages(line []byte) []jsonrpc.Message {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	var raw []json.RawMessage
	if line[0] != '[' {
		raw = append(raw, line)
	} else if json.Unmarshal(line, &raw) != nil {
		return nil
	}
	list := make([]jsonrpc.Message, len(raw))
	for i, b := range raw {
		var err error
		if list[i], err = jsonrpc.DecodeMessage(b); err != nil {
			return nil
		}
	}
	return list
}

// answered takes note of what was written, or could not be.
func (s *stdio) answered(b []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left = s.left || s.ended && noReader(err)
	for _, m := range messages(b) {
		if r, ok := m.(*jsonrpc.Response); ok {
			delete(s.open, r.ID)
		}
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// wait returns true when no answer can come any more, and false if that takes
// longer than d.
func (s *stdio) wait(d time.Duration) bool {
	late := time.NewTimer(d)
	defer late.Stop()
	for {
		s.mu.Lock()
		done := len(s.open) == 0
		s.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-s.changed:
		case <-s.closed:
			return true
		case <-late.C:
			return false
		}
	}
}

// Close closes the input. The SDK calls it when it is done, also after a signal or
// when nobody reads the output.
func (s *stdio) Close() error {
	s.closing.Do(func() { close(s.closed) })
	return s.in.Close()
}

// writer is the output. The SDK writes each message in one call.
type writer struct{ s *stdio }

func (w writer) Write(p []byte) (int, error) {
	n, err := w.s.out.Write(p)
	w.s.answered(p, err)
	return n, err
}

func (w writer) Close() error { return w.s.out.Close() }

// noReader says whether a write failed because the other end of the pipe is closed.
func noReader(err error) bool {
	return errors.Is(err, syscall.EPIPE) || runtime.GOOS == "windows" &&
		(errors.Is(err, syscall.Errno(109)) || errors.Is(err, syscall.Errno(232))) // ERROR_BROKEN_PIPE, ERROR_NO_DATA
}

// stdout is the standard output, which stays open for what kx says at the end.
type stdout struct{ io.Writer }

func (stdout) Close() error { return nil }
