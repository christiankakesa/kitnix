// SPDX-License-Identifier: Apache-2.0

// Package tooldesc describes the commands to a model: what kx mcp publishes as
// its tools, without the MCP server.
package tooldesc

import (
	"fmt"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Description is the command's summary, its notes and its examples, written as MCP
// calls. Flags are left to the schema, which describes each one.
func Description(c *core.Command) string {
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
