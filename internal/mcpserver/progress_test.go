// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/tooldesc"
)

// A call that runs for long says so to a client that asks for it, and to no
// other; nothing is sent once the answer is there.
func TestProgress(t *testing.T) {
	const every = 20 * time.Millisecond
	enough := make(chan struct{}) // ends the call of the command below
	slow := &core.Command{Name: "slow", Summary: "wait", Run: func(ctx context.Context, _ *core.Input) (*core.Result, error) {
		select {
		case <-enough:
			return &core.Result{Lines: []string{"well"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	srv := mcp.NewServer(&mcp.Implementation{Name: "kx", Version: "1"}, nil)
	srv.AddTool(&mcp.Tool{Name: slow.Name, InputSchema: tooldesc.Schema(slow, 200)}, handler(slow, 200, every))

	var mu sync.Mutex
	var got []*mcp.ProgressNotificationParams
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, r.Params)
			if len(got) == 3 {
				close(enough)
			}
		},
	}).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(token any) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		p := &mcp.CallToolParams{Name: slow.Name}
		if token != nil {
			p.SetProgressToken(token)
		}
		r, err := cs.CallTool(ctx, p)
		if err != nil || r.IsError {
			t.Fatalf("result %+v, error %v", r, err)
		}
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(got)
	}

	call("a-token")
	time.Sleep(5 * every) // what was sent before the answer may still be on its way
	n := count()
	if n < 3 {
		t.Fatalf("%d messages", n)
	}
	time.Sleep(5 * every)
	if m := count(); m != n {
		t.Errorf("%d messages after the answer", m-n)
	}
	for i, p := range got {
		if p.ProgressToken != "a-token" || !strings.HasPrefix(p.Message, "kx slow: running for ") {
			t.Errorf("message %d: %+v", i, p)
		}
		if i > 0 && p.Progress <= got[i-1].Progress {
			t.Errorf("message %d: progress %v after %v", i, p.Progress, got[i-1].Progress)
		}
	}

	// The messages end with stop, not with the context of the call.
	var before, after int
	srv.AddTool(&mcp.Tool{Name: "stopped", InputSchema: tooldesc.Schema(slow, 200)}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stop := stillRunning(ctx, req, every)
		for range 500 { // up to 10 s: a busy computer may need long for the first one
			if count() > n {
				break
			}
			time.Sleep(every)
		}
		stop()
		time.Sleep(10 * every) // for those on their way
		before = count()
		time.Sleep(10 * every)
		after = count()
		return &mcp.CallToolResult{}, nil
	})
	p := &mcp.CallToolParams{Name: "stopped"}
	p.SetProgressToken(7)
	if _, err := cs.CallTool(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if before == n || after != before {
		t.Errorf("%d messages, then %d after stop", before-n, after-before)
	}
	n = count()

	// No token: the call says nothing, however long it takes.
	enough = make(chan struct{})
	time.AfterFunc(10*every, func() { close(enough) })
	call(nil)
	if m := count(); m != n {
		t.Errorf("%d messages without a token", m-n)
	}
}
