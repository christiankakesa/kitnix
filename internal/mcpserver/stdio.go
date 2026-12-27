// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// answerGrace is how long calls may go on after the end of the input. That is how
// a client says goodbye, and it may kill the server 2 seconds later: what the
// calls run has to be stopped by then.
const answerGrace = time.Second

var errInputClosed = errors.New("stopped: the input of kx mcp was closed before this call was done; keep it open until the answer is there")

// serve runs srv on two streams until the input ends or ctx does, and stops its
// calls.
//
// At the end of the input, the SDK cancels the calls it has read and drops their
// answers (modelcontextprotocol/go-sdk issue 1061): requests from a pipe or a
// file got none. So the end is held back until they are answered. A call that
// takes longer than answerGrace is stopped, and its answer says so.
func serve(ctx context.Context, srv *mcp.Server, in io.ReadCloser, out io.WriteCloser) error {
	calls := track(ctx, srv)
	defer calls.end()
	s := &stdio{in: in, out: out, open: map[any]bool{}, changed: make(chan struct{}, 1), closed: make(chan struct{}),
		stop: func() { calls.cancel(errInputClosed) }}
	return srv.Run(ctx, &mcp.IOTransport{Reader: s, Writer: writer{s}})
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
	open    map[any]bool  // by request id
	changed chan struct{} // open did

	closing sync.Once
	closed  chan struct{}
}

// Read is that of the input, but for its end: see serve.
func (s *stdio) Read(p []byte) (int, error) {
	if s.err == nil {
		n, err := s.in.Read(p)
		s.note(p[:n])
		s.err = err
		if n > 0 || err == nil {
			return n, nil
		}
		s.request(s.line) // a last line without a newline
	}
	if !s.wait(answerGrace) {
		s.stop()
		s.wait(callGrace)
	}
	return 0, s.err
}

// note keeps the requests in what was read. Each message is one line.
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
		switch {
		case m.Method == "notifications/cancelled": // its answer may be left out
			delete(s.open, m.Params.RequestID)
		case m.Method != "" && m.ID != nil:
			s.open[m.ID] = true
		}
	}
}

// answered takes note of what was written.
func (s *stdio) answered(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range messages(b) {
		if m.Method == "" {
			delete(s.open, m.ID)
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
	w.s.answered(p)
	return n, err
}

func (w writer) Close() error { return w.s.out.Close() }

// message is what tells requests and answers apart.
type message struct {
	ID     any // a string or a number; nil for a notification
	Method string
	Params struct{ RequestID any }
}

// messages are those of a line: one, or a list. What is neither has none.
func messages(line []byte) []message {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	var list []message
	if line[0] != '[' {
		list = make([]message, 1)
		if json.Unmarshal(line, &list[0]) != nil {
			return nil
		}
	} else if json.Unmarshal(line, &list) != nil {
		return nil
	}
	for i := range list {
		// The SDK takes these as an id, and a map takes them as a key.
		switch list[i].ID.(type) {
		case string, float64:
		default:
			list[i].ID = nil
		}
		switch list[i].Params.RequestID.(type) {
		case string, float64:
		default:
			list[i].Params.RequestID = nil
		}
	}
	return list
}

// stdout is the standard output, which stays open for what kx says at the end.
type stdout struct{ io.Writer }

func (stdout) Close() error { return nil }
