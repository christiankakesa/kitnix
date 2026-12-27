// SPDX-License-Identifier: Apache-2.0

package ws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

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
			s := talk(context.Background(), newConn(&brokenConn{PipeReader: r, answer: w}, 1000), o)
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
