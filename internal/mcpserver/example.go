// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// ExampleCall rewrites one of a command's CLI examples ("kx img resize
// a.jpg --max 1024 -o b.webp") as the MCP call that does the same
// (`img {"action":"resize","max":1024,"out":"b.webp","path":["a.jpg"]}`),
// keeping a trailing "  (comment)". It reports false for an example that has
// no MCP form: another program's command line, or a shell glob, which the
// shell expands on the CLI but nothing expands over MCP.
func ExampleCall(c *core.Command, example string) (string, bool) {
	line, comment, _ := strings.Cut(example, "  (")
	words, ok := splitWords(line)
	if !ok || len(words) < 2 || words[0] != "kx" || words[1] != c.Name {
		return "", false
	}
	in, err := core.ParseArgs(c, words[2:])
	if err != nil {
		return "", false
	}
	in.Mode = core.ModeMCP
	call := in.Invocation(nil)
	if comment != "" {
		call += "  (" + comment
	}
	return call, true
}

// splitWords splits a command line the way a POSIX shell would for the
// simple quoting kx examples use: '…' is literal, "…" allows \" and \\,
// and a backslash outside quotes escapes the next character. It reports
// false on an unquoted glob character or an unclosed quote.
func splitWords(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == ' ' || ch == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case ch == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, false
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
			inWord = true
		case ch == '"':
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
					i++
				}
				cur.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, false
			}
			inWord = true
		case ch == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			inWord = true
		case ch == '*' || ch == '?' || ch == '[':
			return nil, false
		default:
			cur.WriteByte(ch)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, true
}
