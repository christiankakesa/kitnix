// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"strings"
	"testing"
)

func TestSplitWords(t *testing.T) {
	cases := []struct {
		in   string
		want string // words joined by |, or "!" for no MCP form
	}{
		{`kx read a.go b.go`, `kx|read|a.go|b.go`},
		{`kx search 'func \w+' -g '*.go'`, `kx|search|func \w+|-g|*.go`},
		{`kx eval "a \"b\" \\ c"`, `kx|eval|a "b" \ c`},
		{`kx x a\ b`, `kx|x|a b`},
		{`kx x ''`, `kx|x|`},
		{`kx svg render icons/*.svg`, `!`},
		{`kx x 'open`, `!`},
		{`kx x "open`, `!`},
	}
	for _, c := range cases {
		words, ok := splitWords(c.in)
		got := strings.Join(words, "|")
		if !ok {
			got = "!"
		}
		if got != c.want {
			t.Errorf("splitWords(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
