// SPDX-License-Identifier: Apache-2.0

// Package mcpserver is the MCP mode: a stdio server exposing every kx command
// as a tool. Tool output is the same text the CLI prints.
package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// CoreTools are the tools an agent uses all the time. `--tools core` serves
// only these: about a quarter of the size of all tool descriptions, for
// models with a small context window.
var CoreTools = []string{"read", "search", "tree", "edit", "run"}

// Command returns `kx mcp`.
func Command(reg *core.Registry) *core.Command {
	return &core.Command{
		Name:     "mcp",
		Summary:  "serve every command as an MCP tool over stdio",
		Examples: []string{"claude mcp add kx -- kx mcp", "kx mcp --tools core --limit 60   (small models: fewer tools, shorter output)"},
		Flags: []core.Flag{
			{Name: "tools", Kind: core.Strings, Usage: "serve only these tools, comma-separated or repeated; core = " + strings.Join(CoreTools, ", ") + "; default all"},
			// --limit, a global flag, is the default limit of the served tools.
		},
		NoPaging: true,
		Run: func(ctx context.Context, in *core.Input) (*core.Result, error) {
			set, err := ToolSet(reg, in.Strings("tools"))
			if err != nil {
				return nil, err
			}
			fsx.NoPipes.Store(true)
			// A client that closes only its end of stdout must not end kx at
			// the next write, with the programs it runs left alone: with this,
			// the write fails, and the server stops its calls. A program that kx
			// starts does not inherit it, as it would signal.Ignore.
			broken := make(chan os.Signal, 1)
			signal.Notify(broken, syscall.SIGPIPE)
			defer signal.Stop(broken)
			err = serve(ctx, ServerWith(reg, set, in.Limit), os.Stdin, stdout{os.Stdout})
			if err != nil && ctx.Err() == nil {
				return nil, core.Errf(core.ExitInternal, "check that the client speaks MCP over stdio", "mcp server stopped: %v", err)
			}
			return &core.Result{}, nil
		},
	}
}

// running are the calls that a server works on. The SDK does not end them when
// the server's own context does, and the programs they started would live on.
type running struct {
	ctx    context.Context // ends the calls, whose own context is the SDK's
	cancel context.CancelCauseFunc
	mu     sync.Mutex
	n      sync.WaitGroup
}

// callGrace is how long a cancelled call has to stop what it runs. It is less
// than what kx itself has after a signal.
const callGrace = 2500 * time.Millisecond

// track ends the calls of srv with ctx. The server waits for a cancelled call
// for callGrace at most: some, such as the encoding of a large image, cannot
// be interrupted, and the SDK waits for all calls before it ends.
func track(ctx context.Context, srv *mcp.Server) *running {
	r := &running{}
	r.ctx, r.cancel = context.WithCancelCause(ctx)
	//nolint:contextcheck // a call has the context of its request; this ties it to ctx, too
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			r.mu.Lock()
			if r.ctx.Err() != nil {
				r.mu.Unlock()
				return nil, context.Cause(r.ctx)
			}
			r.n.Add(1)
			r.mu.Unlock()
			defer r.n.Done()
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(r.ctx, cancel)()

			type answer struct {
				res mcp.Result
				err error
			}
			done := make(chan answer, 1) // room for the answer nobody waits for any more
			go func() {
				res, err := next(ctx, method, req)
				done <- answer{res, err}
			}()
			select {
			case a := <-done:
				return because(a.res, a.err, context.Cause(r.ctx))
			case <-ctx.Done():
			}
			late := time.NewTimer(callGrace)
			defer late.Stop()
			select {
			case a := <-done:
				return because(a.res, a.err, context.Cause(r.ctx))
			case <-late.C:
				return nil, cmp.Or(context.Cause(r.ctx), ctx.Err())
			}
		}
	})
	return r
}

// because adds to the answer of a call that was told to stop after the end of the
// input that it was, even if the call reports success: some take it for the end
// of their time.
func because(res mcp.Result, err, why error) (mcp.Result, error) {
	if !errors.Is(why, errInputClosed) {
		return res, err
	}
	if err != nil {
		return nil, why
	}
	if r, ok := res.(*mcp.CallToolResult); ok {
		r.Content = append(r.Content, &mcp.TextContent{Text: why.Error() + "\n"})
	}
	return res, nil
}

// end stops the calls and waits for them, which takes callGrace at most.
func (r *running) end() {
	r.cancel(nil)
	r.mu.Lock() // no call begins from here on
	defer r.mu.Unlock()
	r.n.Wait()
}

// ToolSet turns --tools values into the set of tools to serve: names,
// comma-separated or repeated, and "core" for CoreTools. No values means
// every tool (nil). An unknown name is a usage error that lists the valid ones.
func ToolSet(reg *core.Registry, specs []string) (map[string]bool, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	var valid []string
	for _, c := range reg.Commands() {
		if c.Name != "mcp" {
			valid = append(valid, c.Name)
		}
	}
	set := map[string]bool{}
	for _, spec := range specs {
		for _, name := range strings.Split(spec, ",") {
			name = strings.TrimSpace(name)
			switch {
			case name == "":
			case name == "core":
				for _, n := range CoreTools {
					set[n] = true
				}
			case name != "mcp" && reg.Get(name) != nil:
				set[name] = true
			default:
				return nil, core.UsageErr("kx mcp --tools core, or names from: "+strings.Join(valid, ", "),
					"--tools: no tool named %q", name)
			}
		}
	}
	if len(set) == 0 {
		return nil, core.UsageErr("kx mcp --tools core", "--tools lists no tool")
	}
	return set, nil
}

// Server builds the MCP server with one tool per command (except mcp itself).
func Server(reg *core.Registry) *mcp.Server { return ServerWith(reg, nil, core.DefaultLimit) }

// ServerWith builds the MCP server with the tools in set, or every tool when
// set is nil. limit is the number of lines or items a call shows when it has
// no limit of its own.
func ServerWith(reg *core.Registry, set map[string]bool, limit int) *mcp.Server {
	instructions := "kx tools replace ad hoc scripts: read, search and edit files, outline code, " +
		"query JSON/YAML/CSV, fetch URLs, talk to WebSockets, run programs, and handle images, audio, video and SVG. " +
		"eval runs Go code that calls the same tools. Parameters are the CLI flags, with _ for -. " +
		fmt.Sprintf("Output is bounded (%d lines by default); ", limit) + "a cut output ends with the call for the next page, " +
		"and an error ends with what to do next."
	if set != nil {
		var served []string
		for _, c := range reg.Commands() {
			if set[c.Name] {
				served = append(served, c.Name)
			}
		}
		instructions += fmt.Sprintf(" This server has only %s; the other kx commands run from the shell (kx help).",
			strings.Join(served, ", "))
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "kx", Version: core.Version}, &mcp.ServerOptions{Instructions: instructions})
	for _, c := range reg.Commands() {
		if c.Name == "mcp" || (set != nil && !set[c.Name]) {
			continue
		}
		s.AddTool(&mcp.Tool{Name: c.Name, Description: description(c), InputSchema: Schema(c, limit)}, handler(c, limit, progressEvery))
	}
	return s
}

// description is the command's summary, its notes and its examples, written as MCP
// calls. Flags are left to the schema, which describes each one.
func description(c *core.Command) string {
	d := strings.Join(append([]string{c.Summary}, c.Notes...), "\n")
	for _, e := range c.Examples {
		if call, ok := ExampleCall(c, e); ok {
			d += "\ne.g. " + call
		}
	}
	return d
}

// listSchema accepts a list, or one value without the list: small models often
// send "path": "src", and clients check calls against the schema before kx
// sees them. anyOf rather than a list of types: more model APIs accept it.
func listSchema(item map[string]any, usage string) map[string]any {
	return map[string]any{"description": usage, "anyOf": []any{map[string]any{"type": "array", "items": item}, item}}
}

// Schema builds the JSON Schema of a command's parameters. limit is the
// default limit it announces.
func Schema(c *core.Command, limit int) map[string]any { // any-ok: JSON to encode
	props := map[string]any{}
	var required []string
	for _, a := range c.Args {
		item := map[string]any{"type": "string"}
		if len(a.Values) > 0 {
			item["enum"] = a.Values
		}
		if a.Variadic {
			props[a.Name] = listSchema(item, a.Usage)
		} else {
			item["description"] = a.Usage
			props[a.Name] = item
		}
		if a.Required {
			required = append(required, a.Name)
		}
	}
	for _, f := range c.Flags {
		if f.NoOp || f.CLIOnly {
			continue
		}
		props[strings.ReplaceAll(f.Name, "-", "_")] = flagSchema(f)
	}
	props["json"] = map[string]any{"type": "boolean", "description": "JSON output"}
	props["limit"] = map[string]any{"type": "integer", "description": fmt.Sprintf("max lines/items (default %d)", limit)}
	if !c.NoPaging {
		props["offset"] = map[string]any{"type": "integer", "description": "skip N lines/items"}
	}
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func flagSchema(f core.Flag) map[string]any {
	d := f.Usage
	if f.Default != "" && f.Kind != core.Bool {
		d += " (default " + f.Default + ")"
	}
	m := map[string]any{"description": d}
	switch f.Kind {
	case core.Bool:
		m["type"] = "boolean"
	case core.Int:
		m["type"] = "integer"
	case core.Strings:
		item := map[string]any{"type": "string"}
		if len(f.Values) > 0 {
			item["enum"] = f.Values
		}
		return listSchema(item, d)
	case core.String, core.Duration:
		m["type"] = "string"
	default:
		m["type"] = "string"
	}
	if len(f.Values) > 0 {
		m["enum"] = f.Values
	}
	return m
}

// progressEvery is how often a call that still runs says so. The shortest limit
// known of a client is 30 seconds; whether a message extends it is up to that
// client.
const progressEvery = 10 * time.Second

// stillRunning tells the client, every so often, that its call is being worked
// on, if it asked for that with a progress token: clients drop a call that is
// silent for long, whatever the timeout of the call itself. stop ends it and
// returns once nothing more is sent, as nothing may follow the answer. It waits
// for a message that is being written; a client that does not read blocks the
// answer as well.
func stillRunning(ctx context.Context, req *mcp.CallToolRequest, every time.Duration) (stop func()) {
	token := req.Params.GetProgressToken()
	if token == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		start, tick := time.Now(), time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			took := time.Since(start)
			if req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token,
				Progress: took.Seconds(), Message: fmt.Sprintf("kx %s: running for %s", req.Params.Name, took.Round(time.Second))}) != nil {
				return // the client has gone, or the call has ended
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func handler(c *core.Command, limit int, every time.Duration) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		defer stillRunning(ctx, req, every)()
		params := map[string]any{}
		if len(req.Params.Arguments) > 0 {
			dec := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
			dec.UseNumber()
			if err := dec.Decode(&params); err != nil {
				return errResult(core.UsageErr("pass the arguments as a JSON object", "bad arguments: %v", err)), nil
			}
		}
		in, err := core.ParseParams(c, params)
		if err != nil {
			return errResult(err), nil
		}
		if params["limit"] == nil {
			in.Limit = limit
		}
		out := core.RunInput(ctx, in, core.Env{Mode: core.ModeMCP})
		text := out.Stdout + out.Stderr
		// Text only, never structuredContent: Claude Code gives the model
		// the structured part instead of the text when both are present,
		// which would replace kx's compact output with JSON. See
		// TestTextOnlyResults.
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
		res.IsError = out.Code > core.ExitNoMatch
		return res, nil
	}
}

func errResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: core.RenderError(false, err)}}}
}
