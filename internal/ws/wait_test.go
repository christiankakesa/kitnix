// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/query"
)

// brokenConn answers the first message with a reply to id 1. Every later write
// fails, while the side that reads stays silent until Close.
type brokenConn struct {
	*io.PipeReader
	answer *io.PipeWriter
	writes int
}

func (b *brokenConn) Write(p []byte) (int, error) {
	if b.writes++; b.writes > 1 {
		return 0, errors.New("broken pipe")
	}
	const reply = `{"id":1,"result":1}`
	go func() { _, _ = fmt.Fprintf(b.answer, "\x81%c%s", len(reply), reply) }()
	return len(p), nil
}

func (b *brokenConn) Close() error { return b.answer.Close() }

// crashConn stays silent until Close. It panics when it is read or written, if
// it is told to.
type crashConn struct {
	*io.PipeReader
	read  bool
	write int // the write that panics, from 1
	n     int
}

func (c *crashConn) Read(p []byte) (int, error) {
	if c.read {
		panic("reading")
	}
	return c.PipeReader.Read(p)
}

func (c *crashConn) Write(p []byte) (int, error) {
	if c.n++; c.n == c.write {
		panic("writing")
	}
	return len(p), nil
}

// A bug in a goroutine is the error of the call. It does not end the program, and
// the call does not wait for its time to be up.
func TestTalkCrash(t *testing.T) {
	t.Parallel()
	const limit = time.Minute
	for _, tt := range []struct {
		name string
		conn crashConn
		most time.Duration // that it may take
		want string        // empty: no crash
	}{
		{"talk_reader_crashes", crashConn{read: true}, closeWait, "kx ws (reading) crashed: reading"},
		{"talk_sender_crashes", crashConn{write: 1}, closeWait, "kx ws (sending) crashed: writing"},
		{"talk_close_crashes", crashConn{write: 2}, limit + closeWait, "kx ws (closing) crashed: writing"},
		{"talk_nothing_crashes", crashConn{}, limit + closeWait, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The clock is not the real one, and a goroutine left behind fails it.
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), limit)
				defer cancel()
				tt.conn.PipeReader, _ = io.Pipe()
				start := time.Now()
				s, err := talk(ctx, ctx, newConn(&tt.conn, 1000), options{send: []string{"hi"}, count: 1})
				if took := time.Since(start); took > tt.most {
					t.Errorf("it took %s, want %s at most", took, tt.most)
				}
				if tt.want == "" {
					if err != nil || s.stop != stopTimeout {
						t.Errorf("stop %v, error %v", s, err)
					}
					return
				}
				var e *core.Error
				if !errors.As(err, &e) || e.Code != core.ExitInternal || e.Msg != tt.want {
					t.Errorf("error %v, want %s", err, tt.want)
				}
			})
		})
	}
}

// A crash of the call itself, here in a condition, leaves no goroutine behind and
// closes the connection. The second message waits for a reply to the first.
func TestTalkOwnCrash(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		send := []string{`{"id":7}`, `{"id":8}`}
		turns, err := newTurns(send, nil)
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		err = core.Guard("kx ws", func() {
			_, _ = talk(t.Context(), t.Context(), newConn(&brokenConn{PipeReader: r, answer: w}, 1000),
				options{send: send, turns: turns, until: func(context.Context, any) bool { panic("asking") }})
		})
		if err == nil {
			t.Error("no crash")
		}
		if _, err := w.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("the connection is open: %v", err)
		}
	})
}

// A message that could not be sent is a failure, however the call ends.
func TestWaitFailedWrite(t *testing.T) {
	t.Parallel()
	isOne, err := query.Matcher(".id == 1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, second string
		o            options
		waitFor      []string
	}{
		{"talk_until_met_early_fails", `{"id":2}`, options{until: isOne, untilSrc: ".id == 1"}, nil},
		{"talk_count_met_early_fails", `{"id":2}`, options{count: 1}, nil},
		{"talk_last_without_id_fails", `{"method":"n"}`, options{replies: true}, nil},
		{"talk_wait_for_met_fails", `{"method":"n"}`, options{replies: true}, []string{"1=.result == 1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			o := c.o
			o.send = []string{`{"id":1}`, c.second}
			var err error
			if o.turns, err = newTurns(o.send, c.waitFor); err != nil {
				t.Fatal(err)
			}
			r, w := io.Pipe()
			s, err := talk(context.Background(), context.Background(), newConn(&brokenConn{PipeReader: r, answer: w}, 1000), o)
			if err != nil {
				t.Fatal(err)
			}
			code, notes := verdict(o, s)
			if text := strings.Join(notes, "\n"); code != core.ExitFailed || s.sent != 1 || !strings.Contains(text, "broken pipe") {
				t.Errorf("exit %d after %d messages, want %d after 1 with the reason:\n%s", code, s.sent, core.ExitFailed, text)
			}
		})
	}
}

func TestIsError(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		`null`: false, `false`: false, `""`: false, `0`: false, `[]`: false, `{}`: false,
		`true`: true, `"no"`: true, `5`: true, `["no"]`: true, `{"code":1}`: true,
	} {
		v, ok := decode(message{data: []byte(text)})
		if !ok {
			t.Fatalf("%s is not JSON", text)
		}
		if got := isError(v); got != want {
			t.Errorf("isError(%s) = %v, want %v", text, got, want)
		}
	}
}
