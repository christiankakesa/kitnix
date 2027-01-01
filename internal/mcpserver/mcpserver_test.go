// SPDX-License-Identifier: Apache-2.0

package mcpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/net/websocket"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/mcpserver"
	"github.com/christiankakesa/kitnix/internal/testutil"
	"github.com/christiankakesa/kitnix/internal/tooldesc"
	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/run"
	"github.com/christiankakesa/kitnix/kap/symbols"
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
	for _, name := range []string{"search", "img"} {
		b, _ := json.MarshalIndent(tooldesc.Schema(reg.Get(name), core.DefaultLimit), "", "  ")
		testutil.Golden(t, name+"_schema", string(b)+"\n")
	}
}

// Tool descriptions carry the examples as MCP calls. Every example must have
// one, except those listed here, which only work in a shell.
func TestExamplesAsCalls(t *testing.T) {
	shellOnly := map[string]bool{
		"kx svg render icons/*.svg --width 64 --force": true,
		"git show HEAD:a.go | kx diff - a.go":          true,
	}
	for _, c := range app.Registry().Commands() {
		if c.Name == "mcp" {
			continue
		}
		for _, e := range c.Examples {
			call, ok := tooldesc.ExampleCall(c, e)
			if ok == shellOnly[e] {
				t.Errorf("%s: example %q: MCP form %v, want %v", c.Name, e, ok, !shellOnly[e])
				continue
			}
			if !ok {
				continue
			}
			// The call must parse back into the same command.
			name, args, _ := strings.Cut(call, " ")
			args, _, _ = strings.Cut(args, "  (")
			var params map[string]any
			if err := json.Unmarshal([]byte(args), &params); name != c.Name || err != nil {
				t.Errorf("%s: example %q gave %q: %v", c.Name, e, call, err)
				continue
			}
			if _, err := core.ParseParams(c, params); err != nil {
				t.Errorf("%s: example call %q does not parse: %v", c.Name, call, err)
			}
		}
	}
	img := app.Registry().Get("img")
	call, _ := tooldesc.ExampleCall(img, "kx img resize photo.jpg --max 1024 -o small.webp")
	if want := `img {"action":"resize","max":1024,"out":"small.webp","path":["photo.jpg"]}`; call != want {
		t.Errorf("call = %s, want %s", call, want)
	}
}

// Values are published as an enum: each must be named in the help text and
// accepted by the command.
func TestValuesAccepted(t *testing.T) {
	dir := testutil.Sample(t)
	t.Chdir(dir)
	reg := app.Registry()
	for _, c := range reg.Commands() {
		for i, a := range c.Args {
			for _, v := range a.Values {
				if !strings.Contains(a.Usage, v) {
					t.Errorf("%s %s: usage %q does not name %q", c.Name, a.Name, a.Usage, v)
				}
				// Earlier arguments get a placeholder; the value itself must
				// not be refused as unknown.
				argv := []string{c.Name}
				for range i {
					argv = append(argv, "x")
				}
				argv = append(argv, v, "kx-no-such-file")
				out := core.Exec(context.Background(), reg, argv, core.Env{})
				if strings.Contains(out.Stderr, "unknown action") || strings.Contains(out.Stderr, "unsupported") {
					t.Errorf("kx %s: value %q refused: %s", c.Name, v, out.Stderr)
				}
			}
			// The other way: every action the command lists when it refuses
			// one must be in Values, or the enum would hide it.
			if len(a.Values) > 0 && a.Name == "action" {
				out := core.Exec(context.Background(), reg, []string{c.Name, "kx-bogus", "x"}, core.Env{})
				_, hint, _ := strings.Cut(out.Stderr, "next: actions: ")
				hint, _, _ = strings.Cut(hint, "\n")
				if got, want := hint, strings.Join(a.Values, ", "); got != want {
					t.Errorf("kx %s: refusal lists %q, Values are %q", c.Name, got, want)
				}
			}
		}
		for _, f := range c.Flags {
			for _, v := range f.Values {
				if !strings.Contains(f.Usage, v) {
					t.Errorf("%s --%s: usage %q does not name %q", c.Name, f.Name, f.Usage, v)
				}
			}
		}
	}
}

var durations = regexp.MustCompile(`\b\d+(\.\d+)?(ns|µs|ms|s)\b`)

// The same request through CLI and MCP must give the same text and the same
// error status, for every command. A new command fails here until it has a
// case.
func TestSameOutputAsCLI(t *testing.T) {
	dir, err := filepath.EvalSymlinks(testutil.Sample(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"data/package.json", "data/ci.yml", "data/sales.csv", "img/plain.png", "audio/tone.wav", "svg/badge.svg"} {
		b, err := os.ReadFile(filepath.Join(testutil.RepoRoot(), "testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Where links can be made, the calls for the whole folder meet one that leads out.
	if err := os.Symlink(filepath.Join(testutil.RepoRoot(), "go.mod"), filepath.Join(dir, "leads.go")); err != nil {
		t.Log("without a link:", err)
	}
	t.Chdir(dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"kx","n":3}`)
	}))
	t.Cleanup(srv.Close)
	echoSrv := httptest.NewServer(websocket.Server{Handler: func(c *websocket.Conn) { _, _ = io.Copy(c, c) }})
	t.Cleanup(echoSrv.Close)
	echo := strings.Replace(echoSrv.URL, "http", "ws", 1)
	cs := connect(t)
	ctx := context.Background()
	cases := []struct {
		tool string
		args map[string]any
		cli  []string
	}{
		{"read", map[string]any{"file": []any{"main.go"}, "lines": "1:4"}, []string{"read", "main.go", "--lines", "1:4"}},
		{"read", map[string]any{"file": []any{"main.go"}, "lines": "1:2", "json": true}, []string{"read", "main.go", "--lines", "1:2", "--json"}},
		{"read", map[string]any{"file": []any{"nope.go"}}, []string{"read", "nope.go"}},
		{"search", map[string]any{"pattern": "TODO", "glob": []any{"*.go"}}, []string{"search", "TODO", "-g", "*.go"}},
		{"search", map[string]any{"pattern": "zzzz"}, []string{"search", "zzzz"}},
		{"tree", map[string]any{"depth": 1}, []string{"tree", "--depth", "1"}},
		{"tree", map[string]any{"path": "util"}, []string{"tree", "util"}},
		{"tree", map[string]any{"path": []any{"util/deep", "util"}}, []string{"tree", "util/deep", "util"}},
		{"edit", map[string]any{"file": "main.go", "old": "package main", "new": "package app", "dry_run": true}, []string{"edit", "main.go", "--old", "package main", "--new", "package app", "--dry-run"}},
		{"diff", map[string]any{"a": "main.go", "b": "package.json", "context": 1}, []string{"diff", "main.go", "package.json", "-C", "1"}},
		{"diff", map[string]any{"a": "-", "b": "main.go"}, []string{"diff", "-", "main.go"}},
		{"symbols", map[string]any{"path": []any{"main.go"}}, []string{"symbols", "main.go"}},
		{"symbols", map[string]any{"json": true}, []string{"symbols", "--json"}},
		{"json", map[string]any{"file": "package.json", "query": ".name"}, []string{"json", "package.json", ".name"}},
		{"yaml", map[string]any{"file": "ci.yml"}, []string{"yaml", "ci.yml"}},
		{"csv", map[string]any{"file": "sales.csv", "query": "length"}, []string{"csv", "sales.csv", "length"}},
		{"http", map[string]any{"method": "get", "url": srv.URL, "jq": ".name"}, []string{"http", "get", srv.URL, "--jq", ".name"}},
		{"ws", map[string]any{"url": echo, "send": `{"id":1,"a":[1,"<x>"]}`}, []string{"ws", echo, "--send", `{"id":1,"a":[1,"<x>"]}`}},
		{"ws", map[string]any{"url": echo, "send": []any{`{"id":1}`, `{"id":2}`}, "wait": true}, []string{"ws", echo, "-s", `{"id":1}`, "-s", `{"id":2}`, "--wait"}},
		{"ws", map[string]any{"url": echo, "send": []any{`{"id":1}`, `{"id":2}`}, "wait_for": []any{"1=.id == 1"}}, []string{"ws", echo, "-s", `{"id":1}`, "-s", `{"id":2}`, "--wait-for", "1=.id == 1"}},
		// A JSON list is one message, not a list of messages.
		{"ws", map[string]any{"url": echo, "send": `["REQ","x"]`}, []string{"ws", echo, "--send", `["REQ","x"]`}},
		{"ws", map[string]any{"url": echo, "send": []any{"a", "b"}, "count": 2}, []string{"ws", echo, "-s", "a", "-s", "b", "-n", "2"}},
		{"img", map[string]any{"action": "info", "path": []any{"plain.png"}}, []string{"img", "info", "plain.png"}},
		{"img", map[string]any{"action": "bogus", "path": []any{"plain.png"}}, []string{"img", "bogus", "plain.png"}},
		{"pdf", map[string]any{"action": "info", "path": "plain.png"}, []string{"pdf", "info", "plain.png"}},
		{"pdf", map[string]any{"action": "text", "path": "plain.png", "pages": "2,5:9", "find": "x", "context": 1}, []string{"pdf", "text", "plain.png", "--pages", "2,5:9", "--find", "x", "-C", "1"}},
		{"psd", map[string]any{"action": "info", "path": "plain.png"}, []string{"psd", "info", "plain.png"}},
		{"psd", map[string]any{"action": "write", "path": []any{"new.psd", "gone.png"}}, []string{"psd", "write", "new.psd", "gone.png"}},
		{"psd", map[string]any{"action": "cut", "path": "plain.png", "part": []any{"a=#FF0000", "b=b.png"}, "out": "p"}, []string{"psd", "cut", "plain.png", "--part", "a=#FF0000", "--part", "b=b.png", "-o", "p"}},
		{"audio", map[string]any{"action": "info", "path": []any{"tone.wav"}}, []string{"audio", "info", "tone.wav"}},
		// Without ffprobe both give the same "tool missing" error.
		{"video", map[string]any{"action": "probe", "path": []any{"tone.wav"}}, []string{"video", "probe", "tone.wav"}},
		{"svg", map[string]any{"action": "render", "path": []any{"nope.svg"}}, []string{"svg", "render", "nope.svg"}},
		{"run", map[string]any{"cmd": []any{"kx-no-such-program"}}, []string{"run", "kx-no-such-program"}},
		{"run", map[string]any{"cmd": []any{"go", "version"}}, []string{"run", "--", "go", "version"}},
		{"run", map[string]any{"cmd": "echo a && exit 3", "shell": true}, []string{"run", "--shell", "--", "echo a && exit 3"}},
		{"doctor", map[string]any{"tool": []any{"ffmpeg"}}, []string{"doctor", "ffmpeg"}},
		{"eval", map[string]any{"code": "fmt.Println(40 + 2)"}, []string{"eval", "fmt.Println(40 + 2)"}},
	}
	covered := map[string]bool{"mcp": true}
	type answer struct {
		text   string
		failed bool
	}
	answers := make([]answer, len(cases))
	for i, c := range cases {
		covered[c.tool] = true
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		want := core.Exec(ctx, app.Registry(), c.cli, core.Env{})
		// Durations (http prints its own) differ between the two runs.
		if got, w := durations.ReplaceAllString(text(res), "D"), durations.ReplaceAllString(want.Stdout+want.Stderr, "D"); got != w {
			t.Errorf("kx %s: MCP output differs from CLI\n--- cli\n%s%s--- mcp\n%s", strings.Join(c.cli, " "), want.Stdout, want.Stderr, got)
		}
		if res.IsError != (want.Code > core.ExitNoMatch) {
			t.Errorf("kx %s: MCP error %v, CLI exit %d", strings.Join(c.cli, " "), res.IsError, want.Code)
		}
		answers[i] = answer{text(res), res.IsError}
	}
	for _, n := range app.Registry().Names() {
		if !covered[n] {
			t.Errorf("command %s has no CLI/MCP parity case", n)
		}
	}
	// Package kap gives the same, wherever the program that imports it is.
	t.Chdir(t.TempDir())
	box, err := kap.New(kap.Options{Dir: dir, Check: func(context.Context, kap.Call) error { return nil }}, files.All(), symbols.All(), run.All())
	if err != nil {
		t.Fatal(err)
	}
	same := map[string]bool{}
	for i, c := range cases {
		if !slices.ContainsFunc(box.Tools(), func(tool kap.Tool) bool { return tool.Name == c.tool }) {
			continue
		}
		same[c.tool] = true
		args, err := json.Marshal(c.args)
		if err != nil {
			t.Fatal(err)
		}
		res := box.Do(ctx, c.tool, args)
		if got, want := durations.ReplaceAllString(res.Text, "D"), durations.ReplaceAllString(answers[i].text, "D"); got != want || res.Exit > 1 != answers[i].failed {
			t.Errorf("%s %s: kap differs from MCP, exit %d\n--- mcp\n%s--- kap\n%s", c.tool, args, res.Exit, want, got)
		}
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range box.Tools() {
		if !same[tool.Name] {
			t.Errorf("no case for %s", tool.Name)
		}
		i := slices.IndexFunc(tools.Tools, func(m *mcp.Tool) bool { return m.Name == tool.Name })
		if i < 0 || tools.Tools[i].Description != tool.Description {
			t.Errorf("%s: another description than in MCP: %s", tool.Name, tool.Description)
			continue
		}
		var got any
		schema, err := json.Marshal(tools.Tools[i].InputSchema)
		if err := errors.Join(err, json.Unmarshal(tool.Schema, &got)); err != nil {
			t.Fatal(err)
		}
		if again, err := json.Marshal(got); err != nil || string(again) != string(schema) {
			t.Errorf("%s: another schema than in MCP, %v:\n%s\n%s", tool.Name, err, again, schema)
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
	if !strings.Contains(text(r), `next: read {"file":["big.txt"],"limit":2,"lines":"3:"}`) {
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
	// "path" and "file" name the same thing; each tool has one of them.
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"read", map[string]any{"path": "big.txt"}},
		{"symbols", map[string]any{"file": "main.go"}},
		{"search", map[string]any{"pattern": "main", "file": []any{"main.go"}}},
	} {
		if r := call(c.tool, c.args); r.IsError {
			t.Errorf("%s %v: %q", c.tool, c.args, text(r))
		}
	}
	r = call("read", map[string]any{"file": "big.txt", "path": "main.go"})
	if !r.IsError || !strings.Contains(text(r), `unknown parameter "path"`) {
		t.Errorf("both names at once: %v %q", r.IsError, text(r))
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

// kx answers with text only, even for json: true. Clients disagree on what
// the model sees when a result also has structuredContent (checked
// December 2026): Claude Code shows only the structured part, dropping the
// text, with or without an outputSchema
// (github.com/anthropics/claude-code/issues/117717); Codex shows the text
// unless the tool has an outputSchema; Gemini CLI ignores the structured
// part (github.com/google-gemini/gemini-cli/issues/30545). Adding it would
// turn kx's compact text into JSON in Claude Code. Revisit only when the
// clients agree.
func TestTextOnlyResults(t *testing.T) {
	dir := testutil.Sample(t)
	t.Chdir(dir)
	cs := connect(t)
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"read", map[string]any{"file": []any{"main.go"}, "lines": "1:2"}},
		{"read", map[string]any{"file": []any{"main.go"}, "lines": "1:2", "json": true}},
		{"tree", map[string]any{"json": true}},
		{"read", map[string]any{"file": []any{"nope.go"}, "json": true}},
	}
	for _, c := range calls {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatal(err)
		}
		if res.StructuredContent != nil {
			t.Errorf("%s %v: result has structuredContent; see the comment above", c.tool, c.args)
		}
		if len(res.Content) != 1 || text(res) == "" {
			t.Errorf("%s %v: want one text block, got %d blocks", c.tool, c.args, len(res.Content))
		}
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.OutputSchema != nil {
			t.Errorf("tool %s declares an outputSchema; see the comment above", tool.Name)
		}
	}
}

func TestToolSet(t *testing.T) {
	reg := app.Registry()
	cases := []struct {
		specs []string
		want  string // sorted names, "" for all tools (nil set)
	}{
		{nil, ""},
		{[]string{"core"}, "edit read run search tree"},
		{[]string{"core,json", "symbols"}, "edit json read run search symbols tree"},
		{[]string{" read , search "}, "read search"},
	}
	for _, c := range cases {
		set, err := mcpserver.ToolSet(reg, c.specs)
		if err != nil {
			t.Fatalf("%v: %v", c.specs, err)
		}
		var got []string
		for n := range set {
			got = append(got, n)
		}
		sort.Strings(got)
		if strings.Join(got, " ") != c.want || (c.want == "") != (set == nil) {
			t.Errorf("%v: got %v (nil %v), want %q", c.specs, got, set == nil, c.want)
		}
	}
	for _, bad := range [][]string{{"nope"}, {"core,mcp"}, {","}} {
		_, err := mcpserver.ToolSet(reg, bad)
		if e := core.AsError(err); err == nil || e.Code != core.ExitUsage {
			t.Errorf("%v: want a usage error, got %v", bad, err)
		}
	}
}

// --tools core serves only the core tools, says so in the instructions, and
// stays small: it exists for models with a small context window.
func TestCoreToolsServed(t *testing.T) {
	ctx := context.Background()
	reg := app.Registry()
	set, err := mcpserver.ToolSet(reg, []string{"core"})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpserver.ServerWith(reg, set, core.DefaultLimit).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	size := 0
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		b, _ := json.Marshal(tool)
		size += len(b)
	}
	sort.Strings(names)
	if got := strings.Join(names, " "); got != "edit read run search tree" {
		t.Errorf("tools = %s", got)
	}
	if size > 6000 {
		t.Errorf("core tools take %d bytes of descriptions, want at most 6000", size)
	}
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "only read, search, tree, edit, run") {
		t.Errorf("instructions do not name the served tools: %s", ins)
	}
}

// Calls a small model really sent (ZCode logs): a value without its list, and
// a list as JSON text. The limit of the server holds unless a call has its own.
func TestLenientListsAndLimit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "a.txt"), []byte(strings.Repeat("needle\n", 50)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpserver.ServerWith(app.Registry(), nil, 10).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "10 lines by default") {
		t.Errorf("instructions do not give the limit: %s", ins)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"search", map[string]any{"pattern": "needle", "path": "src", "files": true}, "src/a.txt"},
		{"search", map[string]any{"pattern": "needle", "path": `["src"]`, "glob": "*.txt", "files": true}, "src/a.txt"},
		{"search", map[string]any{"pattern": "needle", "glob": `["*.txt"]`, "files": true}, "src/a.txt"},
		{"search", map[string]any{"pattern": "needle\n", "files": true}, "src/a.txt"},
		{"tree", map[string]any{"path": `["."]`}, "a.txt"},
		{"tree", map[string]any{"path": "[src]"}, "without the brackets"},
		{"read", map[string]any{"file": "src/a.txt"}, "L1-10 of 50"},
		{"read", map[string]any{"file": []any{"src/a.txt"}, "limit": 20}, "L1-20 of 50"},
		{"run", map[string]any{"cmd": `["go","env","GOOS"]`}, "exit 0"},
	} {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Errorf("%s %v: %v", c.tool, c.args, err)
			continue
		}
		if !strings.Contains(text(r), c.want) {
			t.Errorf("%s %v: no %q in:\n%s", c.tool, c.args, c.want, text(r))
		}
	}
}

// Calls run side by side, each with its own answer, and a call that the client
// gives up ends the program that it runs, without harm to the others.
func TestConcurrentCallsAndCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := testutil.Sample(t)
	t.Chdir(dir)
	cs := connect(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	size := func() int64 {
		st, err := os.Stat("alive")
		if err != nil {
			return 0
		}
		return st.Size()
	}
	stopped := make(chan error, 1)
	go func() {
		_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "run", Arguments: map[string]any{
			"cmd": []any{"while true; do echo x >> alive; sleep 0.05; done"}, "shell": true, "timeout": "60s"}})
		stopped <- err
	}()
	for end := time.Now().Add(20 * time.Second); size() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the program does not run")
		}
	}
	var wg sync.WaitGroup
	for i := 1; i <= 40; i++ {
		wg.Go(func() {
			r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{
				"file": []any{"big.txt"}, "lines": fmt.Sprintf("%d:%d", i, i)}})
			if err != nil || r.IsError || !strings.Contains(text(r), fmt.Sprintf("%d\t", i)) {
				t.Errorf("line %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	cancel()
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
	// The server hears of it a moment later.
	for end := time.Now().Add(20 * time.Second); ; {
		before := size()
		time.Sleep(300 * time.Millisecond)
		if size() == before {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the program still runs")
		}
	}
}
