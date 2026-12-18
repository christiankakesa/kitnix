// SPDX-License-Identifier: Apache-2.0

package mcpserver_test

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/core"
	"github.com/christiankakesa/kx/internal/mcpserver"
	"github.com/christiankakesa/kx/internal/testutil"
)

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	srv := mcpserver.Server(app.Registry())
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func text(r *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestListTools(t *testing.T) {
	cs := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("tool %s lacks a description or schema", tool.Name)
		}
	}
	sort.Strings(names)
	var want []string
	for _, n := range app.Registry().Names() {
		if n != "mcp" {
			want = append(want, n)
		}
	}
	if got := strings.Join(names, " "); got != strings.Join(want, " ") {
		t.Errorf("tools = %s, want every command but mcp: %s", got, strings.Join(want, " "))
	}
}

func TestSchemaGolden(t *testing.T) {
	reg := app.Registry()
	b, _ := json.MarshalIndent(mcpserver.Schema(reg.Get("search")), "", "  ")
	testutil.Golden(t, "search_schema", string(b)+"\n")
}

// The same request through CLI and MCP must give the same text.
func TestSameOutputAsCLI(t *testing.T) {
	dir := testutil.Sample(t)
	t.Chdir(dir)
	cs := connect(t)
	ctx := context.Background()
	cases := []struct {
		tool string
		args map[string]any
		cli  []string
	}{
		{"read", map[string]any{"file": []any{"main.go"}, "lines": "1:4"}, []string{"read", "main.go", "--lines", "1:4"}},
		{"search", map[string]any{"pattern": "TODO", "glob": []any{"*.go"}}, []string{"search", "TODO", "-g", "*.go"}},
		{"tree", map[string]any{"depth": 1}, []string{"tree", "--depth", "1"}},
	}
	for _, c := range cases {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		want := core.Exec(ctx, app.Registry(), c.cli, core.Env{})
		if got := text(res); got != want.Stdout {
			t.Errorf("%s: MCP output differs from CLI\n--- cli\n%s--- mcp\n%s", c.tool, want.Stdout, got)
		}
	}
}

func TestCallsAndErrors(t *testing.T) {
	dir := testutil.Sample(t)
	t.Chdir(dir)
	cs := connect(t)
	ctx := context.Background()
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	r := call("read", map[string]any{"file": []any{"big.txt"}, "limit": 2})
	if !strings.Contains(text(r), `next: read {"file":["big.txt"],"limit":2,"lines":"3:4"}`) {
		t.Errorf("next hint should use MCP syntax:\n%s", text(r))
	}
	r = call("search", map[string]any{"pattern": "zzzz"})
	if r.IsError || !strings.HasPrefix(text(r), "no matches") {
		t.Errorf("no match is not an error: %v %q", r.IsError, text(r))
	}
	r = call("edit", map[string]any{"file": "main.go", "old": "fmt.Println", "new": "x"})
	if !r.IsError || !strings.Contains(text(r), "found 2 times") {
		t.Errorf("not-unique edit: %v %q", r.IsError, text(r))
	}
	r = call("search", map[string]any{"pattern": "x", "nonsense": true})
	if !r.IsError {
		t.Errorf("unknown parameter should be rejected: %q", text(r))
	}
	r = call("search", map[string]any{"pattern": "x", "ignore_case": true, "max_per_file": 1})
	if r.IsError {
		t.Errorf("underscore parameters should map to flags: %q", text(r))
	}
	r = call("eval", map[string]any{"code": `os.Exit(2)`})
	if !r.IsError {
		t.Errorf("eval exit should be an error result: %q", text(r))
	}
	// A script writing to os.Stdout must not corrupt the JSON-RPC stream.
	r = call("eval", map[string]any{"code": `fmt.Fprintln(os.Stdout, "direct")`})
	if text(r) != "direct\n" {
		t.Errorf("os.Stdout should be captured: %q", text(r))
	}
	// The server must survive os.Exit in a script.
	r = call("eval", map[string]any{"code": `fmt.Println(40+2)`})
	if text(r) != "42\n" {
		t.Errorf("server did not survive: %q", text(r))
	}
}
