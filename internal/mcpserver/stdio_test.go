// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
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

// testCommands are "soon", which answers soon, and "long", which goes on until it
// is stopped and fails then. begun gets a value when "long" starts.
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
				if d := time.Since(start); d >= answerGrace {
					t.Errorf("took %v: it waited for an answer that was there", d)
				}
			}
		})
	}
}

// A call that takes long is stopped, and says why.
func TestLongCallAfterEndOfInput(t *testing.T) {
	t.Parallel()
	begun := make(chan struct{}, 1)
	var out bytes.Buffer
	start := time.Now()
	err := serve(context.Background(), ServerWith(testCommands(begun), nil, 200),
		io.NopCloser(strings.NewReader(begin+initialized+call("2", "long")+call("3", "soon"))), stdout{&out})
	if d := time.Since(start); d < answerGrace || d > answerGrace+callGrace {
		t.Errorf("took %v", d)
	}
	if got := ids(t, out.String()); got != "1 2 3" || err != nil {
		t.Errorf("answers to %q, error %v", got, err)
	}
	if s := out.String(); !strings.Contains(s, `"half\n"`) || strings.Count(s, "stopped: the input of kx mcp was closed") != 1 {
		t.Errorf("%s", s)
	}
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
	s := &stdio{in: io.NopCloser(nil), open: map[any]bool{}, changed: make(chan struct{}, 1), closed: make(chan struct{})}
	in := call("2", "a") + call(`"x"`, "a") + "[" + strings.TrimSpace(call("3", "a")) + "]\n\n" + `not JSON` + "\n" + `{"id":[1],"method":"m"}` + "\n" +
		`{"id":9,"result":{}}` + "\n" + `{"method":"notifications/cancelled","params":{"requestId":2}}` + "\n"
	for i := range len(in) {
		s.note([]byte(in[i : i+1]))
	}
	if len(s.open) != 2 || !s.open["x"] || !s.open[3.0] {
		t.Errorf("open: %v", s.open)
	}
	s.answered([]byte(`{"jsonrpc":"2.0","method":"notifications/progress","params":{}}` + "\n"))
	if s.wait(time.Millisecond) {
		t.Error("nothing is answered yet")
	}
	s.answered([]byte(`[{"id":"x","result":{}},{"id":3,"error":{}}]` + "\n"))
	if !s.wait(time.Millisecond) {
		t.Errorf("open: %v", s.open)
	}
	s.note([]byte(call("4", "a")))
	go s.Close()
	if !s.wait(10 * time.Second) {
		t.Error("closed, and it still waits")
	}
}
