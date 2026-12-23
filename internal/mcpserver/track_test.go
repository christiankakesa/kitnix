// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kitnix/internal/core"
)

// The server ends soon after its client or a signal, whatever its calls do,
// and one that stops when told to is waited for.
func TestServerEndsWithCallsRunning(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name            string
		listens, signal bool
	}{
		{"client gone, call that cannot stop", false, false},
		{"client gone, call that stops", true, false},
		{"signal, call that cannot stop", false, true},
		{"signal, call that stops", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			started, release, cleaned := make(chan struct{}), make(chan struct{}), make(chan struct{})
			defer close(release)
			reg := core.NewRegistry(&core.Command{Name: "work", Summary: "work", Run: func(ctx context.Context, _ *core.Input) (*core.Result, error) {
				close(started)
				if tt.listens {
					<-ctx.Done()
					time.Sleep(300 * time.Millisecond) // such as stopping a program
					close(cleaned)
					return nil, ctx.Err()
				}
				<-release
				return &core.Result{}, nil
			}})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			srv := ServerWith(reg, nil, 200)
			calls := track(ctx, srv)
			in, client := io.Pipe()
			defer client.Close()
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				_ = srv.Run(ctx, &mcp.IOTransport{Reader: in, Writer: discard{}})
				calls.end()
			}()
			if _, err := io.WriteString(client, strings.Join([]string{
				`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
				`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
				`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work","arguments":{}}}`, ""}, "\n")); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(20 * time.Second):
				t.Fatal("the call does not start")
			}
			if tt.signal {
				cancel()
			} else {
				client.Close()
			}
			select {
			case <-ended:
			case <-time.After(callGrace + 5*time.Second):
				t.Fatal("the server does not end")
			}
			if tt.listens {
				select {
				case <-cleaned:
				default:
					t.Error("the server ended before its call did")
				}
			}
		})
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
func (discard) Close() error                { return nil }
