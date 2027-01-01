// SPDX-License-Identifier: Apache-2.0

package kap

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/tooldesc"
)

// Tool describes a tool to a model.
type Tool struct {
	Name     string
	Summary  string          // one line
	Notes    []string        // what else to know; can be empty
	Examples []string        // calls: the name, then the arguments
	Schema   json.RawMessage // the JSON Schema of the arguments
	// Description is Summary, Notes and Examples in one text, as kx mcp publishes it.
	Description string
}

func describe(c *core.Command, limit int) (Tool, error) {
	schema, err := json.Marshal(tooldesc.Schema(c, limit))
	if err != nil {
		return Tool{}, fmt.Errorf("kap: the schema of %s: %w", c.Name, err)
	}
	t := Tool{Name: c.Name, Summary: c.Summary, Notes: c.Notes, Schema: schema, Description: tooldesc.Description(c)}
	for _, e := range c.Examples {
		if call, ok := tooldesc.ExampleCall(c, e); ok {
			t.Examples = append(t.Examples, call)
		}
	}
	return t, nil
}

// Tools describes the tools of the Box, in the order of its aspects. The caller can
// change what it gets.
func (b *Box) Tools() []Tool {
	list := slices.Clone(b.tools)
	for i, t := range list {
		list[i].Notes, list[i].Examples, list[i].Schema = slices.Clone(t.Notes), slices.Clone(t.Examples), slices.Clone(t.Schema)
	}
	return list
}

// Instructions says how to read what the tools return. It belongs in the system prompt:
// the texts are those of the program kx, which the model may not have.
func (b *Box) Instructions() string {
	return fmt.Sprintf("The tools %s belong together. Their output is bounded (%d lines by default). A cut output ends with "+
		"the call for the next page, and an error ends with what to do next. A hint that begins with kx is not a program to "+
		"start: it names a tool, with the parameters as flags, and - for _. For example, kx tree src --no-ignore stands "+
		`for a call of tree with {"path": ["src"], "no_ignore": true}. If you do not have the tool of a hint, do it in another way.`,
		strings.Join(b.names(), ", "), b.limit)
}

func (b *Box) names() []string {
	names := make([]string, len(b.tools))
	for i, t := range b.tools {
		names[i] = t.Name
	}
	return names
}
