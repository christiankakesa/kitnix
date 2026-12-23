// SPDX-License-Identifier: Apache-2.0

// Package mcpserver is the MCP mode: a stdio server exposing every kx command
// as a tool. Tool output is the same text the CLI prints.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
			if err := ServerWith(reg, set, in.Limit).Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
				return nil, core.Errf(core.ExitInternal, "check that the client speaks MCP over stdio", "mcp server stopped: %v", err)
			}
			return &core.Result{}, nil
		},
	}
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
		s.AddTool(&mcp.Tool{Name: c.Name, Description: description(c), InputSchema: Schema(c, limit)}, handler(c, limit))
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
		if f.NoOp {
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

func handler(c *core.Command, limit int) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
