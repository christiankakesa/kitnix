// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

const (
	begin       = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n"
	initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
)

// call is a tools/call request for a command of testCommands.
func call(id, name string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":%q,"arguments":{}}}`+"\n", id, name)
}

// testCommands are "soon", which answers soon, "long", which goes on until it is
// stopped and fails then, "content", which reports success then, and "deaf", which
// cannot be stopped. begun gets a value when "long" starts.
func testCommands(begun chan struct{}) *core.Registry {
	return core.NewRegistry(
		&core.Command{Name: "soon", Summary: "soon", Run: func(context.Context, *core.Input) (*core.Result, error) {
			time.Sleep(20 * time.Millisecond)
			return &core.Result{Lines: []string{"done"}}, nil
		}},
		&core.Command{Name: "long", Summary: "long", Run: func(ctx context.Context, _ *core.Input) (*core.Result, error) {
			begun <- struct{}{}
			<-ctx.Done()
			return &core.Result{Lines: []string{"half"}, Exit: core.ExitFailed}, nil
		}},
		&core.Command{Name: "content", Summary: "content", Run: func(ctx context.Context, _ *core.Input) (*core.Result, error) {
			<-ctx.Done()
			return &core.Result{Lines: []string{"part"}}, nil
		}},
		&core.Command{Name: "deaf", Summary: "deaf", Run: func(context.Context, *core.Input) (*core.Result, error) {
			time.Sleep(answerGrace + callGrace + 2*time.Second)
			return &core.Result{}, nil
		}})
}

// ids are the answered requests, sorted, as JSON.
func ids(t *testing.T, out string) string {
	t.Helper()
	type answer struct{ ID json.RawMessage }
	var got []string
	for line := range strings.Lines(out) {
		list := make([]answer, 1)
		var err error
		if strings.HasPrefix(line, "[") {
			err = json.Unmarshal([]byte(line), &list)
		} else {
			err = json.Unmarshal([]byte(line), &list[0])
		}
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		for _, m := range list {
			got = append(got, string(m.ID))
		}
	}
	slices.Sort(got)
	return strings.Join(got, " ")
}

// Requests that come from a pipe or a file, with the end right after them, are
// answered.
func TestAnswersAfterEndOfInput(t *testing.T) {
	t.Parallel()
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	batch := "[" + strings.TrimSpace(call("4", "soon")) + "," + strings.TrimSpace(call("5", "soon")) + "]\n"
	for _, c := range []struct{ name, in, want string }{
		{"nothing", "", ""},
		{"list", begin + initialized + list, "1 2"},
		{"calls", begin + initialized + call("2", "soon") + call(`"b"`, "soon") + call("3", "soon"), `"b" 1 2 3`},
		{"no newline at the end", begin + initialized + strings.TrimSpace(call("7", "soon")), "1 7"},
		{"windows line endings", strings.ReplaceAll(begin+initialized+call("7", "soon"), "\n", "\r\n"), "1 7"},
		{"unknown tool", begin + initialized + call("9", "nope"), "1 9"},
		{"unknown method", begin + initialized + `{"jsonrpc":"2.0","id":8,"method":"nope"}` + "\n", "1 8"},
		{"batch", strings.Replace(begin, "2025-06-18", "2025-03-26", 1) + initialized + batch, "1 4 5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for range 20 {
				var out bytes.Buffer
				start := time.Now()
				err := serve(context.Background(), ServerWith(testCommands(nil), nil, 200), io.NopCloser(strings.NewReader(c.in)), stdout{&out})
				if got := ids(t, out.String()); got != c.want || err != nil {
					t.Fatalf("answers to %q, want %q; error %v", got, c.want, err)
				}
				if d := time.Since(start); d >= answerGrace+callGrace {
					t.Errorf("took %v: it waited for an answer that was there", d)
				}
			}
		})
	}
}

// A call that takes long is told to stop, and its answer says so, whatever the
// call makes of it.
func TestLongCallAfterEndOfInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, text string }{{"long", `"half\n"`}, {"content", `"part\n"`}, {"deaf", ""}} {
		for i := range 8 {
			t.Run(fmt.Sprintf("%s_%d", c.name, i), func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				start := time.Now()
				err := serve(context.Background(), ServerWith(testCommands(make(chan struct{}, 1)), nil, 200),
					io.NopCloser(strings.NewReader(begin+initialized+call("2", c.name)+call("3", "soon"))), stdout{&out})
				if d := time.Since(start); d < answerGrace || d > answerGrace+callGrace+5*time.Second {
					t.Errorf("took %v", d)
				}
				if got := ids(t, out.String()); got != "1 2 3" || err != nil {
					t.Errorf("answers to %q, error %v", got, err)
				}
				if s := out.String(); !strings.Contains(s, c.text) || strings.Count(s, errInputClosed.Error()) != 1 {
					t.Errorf("%s", s)
				}
			})
		}
	}
}

// A client that closes both ends has left, which is no error. A full disk is one.
// The answer of "long" comes only after the end of the input is known.
func TestOutputFailsAfterEndOfInput(t *testing.T) {
	t.Parallel()
	run := func(out io.Writer) error {
		return serve(context.Background(), ServerWith(testCommands(make(chan struct{}, 1)), nil, 200),
			io.NopCloser(strings.NewReader(begin+initialized+call("2", "long"))), stdout{out})
	}
	t.Run("client_gone", func(t *testing.T) {
		t.Parallel()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		go func() {
			_, _ = bufio.NewReader(r).ReadString('\n') // the first answer
			r.Close()
		}()
		if err := run(w); err != nil {
			t.Error(err)
		}
	})
	t.Run("full_disk", func(t *testing.T) {
		t.Parallel()
		if err := run(&broken{}); err == nil {
			t.Error("no error")
		}
	})
}

// broken is an output that nobody reads after the first message.
type broken struct{ n int }

func (b *broken) Write(p []byte) (int, error) {
	if b.n++; b.n > 1 {
		return 0, errors.New("broken pipe")
	}
	return len(p), nil
}

// With nobody to answer, or after a signal, the server does not wait.
func TestNoWaitAfterEndOfInput(t *testing.T) {
	t.Parallel()
	for _, signal := range []bool{false, true} {
		t.Run(fmt.Sprintf("signal_%v", signal), func(t *testing.T) {
			t.Parallel()
			begun := make(chan struct{}, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out io.Writer = &broken{}
			if signal {
				out = io.Discard
				go func() {
					<-begun
					cancel()
				}()
			}
			start := time.Now()
			_ = serve(ctx, ServerWith(testCommands(begun), nil, 200),
				io.NopCloser(strings.NewReader(begin+initialized+call("2", "long")+call("3", "soon"))), stdout{out})
			if d := time.Since(start); d >= answerGrace {
				t.Errorf("took %v", d)
			}
		})
	}
}

// What was read is known however it is cut, and a cancelled call, which may stay
// without an answer, is not waited for.
func TestRequestsRead(t *testing.T) {
	t.Parallel()
	in := call("2", "a") + call(`"x"`, "a") + "[" + strings.TrimSpace(call("3", "a")) + "]\n\n" + "not JSON\n" +
		`{"jsonrpc":"2.0","id":[1],"method":"m"}` + "\n" + // no id
		`{"jsonrpc":"2.0","ID":7,"id":1.5,"method":"m"}` + "\n" + // 1 for the SDK
		call("9007199254740992", "a") + call("9007199254740993", "a") + call("9007199254740995", "a") +
		`{"jsonrpc":"2.0","id":9,"result":{}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9007199254740995}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":[]}` + "\n" +
		`{"jsonrpc":"2.0","id":4,"method":"m","params":[]}` // the last line
	s := newStdio(io.NopCloser(iotest.DataErrReader(iotest.OneByteReader(strings.NewReader(in)))), nil)
	for s.err == nil {
		if _, err := s.Read(make([]byte, 8)); err != nil {
			t.Fatal(err)
		}
	}
	if got := opened(s); got != `"x" 1 3 4 9007199254740992 9007199254740993` {
		t.Errorf("open: %s", got)
	}
	s.answered([]byte(`{"jsonrpc":"2.0","method":"notifications/progress","params":{}}`+"\n"), nil)
	s.answered([]byte(`{"jsonrpc":"2.0","id":9007199254740993,"result":{}}`+"\n"), nil)
	s.answered([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`+"\n"), nil)
	if got := opened(s); got != `"x" 3 4 9007199254740992` || s.wait(time.Millisecond) {
		t.Errorf("open: %s", got)
	}
	list := `[{"jsonrpc":"2.0","id":"x","result":{}},{"jsonrpc":"2.0","id":3,"error":{"code":1,"message":"m"}},` +
		`{"jsonrpc":"2.0","id":4,"result":{}},{"jsonrpc":"2.0","id":9007199254740992,"result":{}}]` + "\n"
	b := []byte(list)
	s.answered(b, nil)
	if string(b) != list {
		t.Errorf("it changes what it reads: %s", b)
	}
	if got := opened(s); got != "" || !s.wait(time.Millisecond) {
		t.Errorf("open: %s", got)
	}
	s.note([]byte(call("4", "a")))
	go s.Close()
	if !s.wait(10 * time.Second) {
		t.Error("closed, and it still waits")
	}
}

// opened are the requests without an answer, sorted.
func opened(s *stdio) string {
	var got []string
	for id := range s.open {
		b, err := json.Marshal(id.Raw())
		if err != nil {
			return err.Error()
		}
		got = append(got, string(b))
	}
	slices.Sort(got)
	return strings.Join(got, " ")
}

// Whatever comes in, how it is cut makes no difference.
func FuzzRequestsRead(f *testing.F) {
	f.Add(begin+initialized+call("2", "a"), 3)
	f.Add("["+strings.TrimSpace(call(`"x"`, "a"))+"]\r\n"+`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"x"}}`, 40)
	f.Add("[\n]{}\n[null]\n", 1)
	f.Fuzz(func(t *testing.T, in string, at int) {
		whole, cut := newStdio(nil, nil), newStdio(nil, nil)
		whole.note([]byte(in + "\n"))
		at = min(max(at, 0), len(in))
		cut.note([]byte(in[:at]))
		cut.note([]byte(in[at:]))
		cut.request(cut.line)
		if a, b := opened(whole), opened(cut); a != b {
			t.Errorf("%q cut at %d: open %s, whole %s", in, at, b, a)
		}
	})
}
