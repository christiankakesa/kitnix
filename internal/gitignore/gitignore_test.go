// SPDX-License-Identifier: Apache-2.0

package gitignore

import (
	"strings"
	"testing"
)

func TestIgnored(t *testing.T) {
	cases := []struct {
		name    string
		lines   string
		base    string
		path    string
		isDir   bool
		ignored bool
	}{
		{"basename anywhere", "*.log", "", "a/b/c.log", false, true},
		{"basename no match", "*.log", "", "a/b/c.txt", false, false},
		{"dir only skips file", "build/", "", "build", false, false},
		{"dir only matches dir", "build/", "", "src/build", true, true},
		{"anchored leading slash", "/todo.txt", "", "todo.txt", false, true},
		{"anchored not deeper", "/todo.txt", "", "a/todo.txt", false, false},
		{"inner slash anchors", "doc/frotz", "", "doc/frotz", false, true},
		{"inner slash not deeper", "doc/frotz", "", "a/doc/frotz", false, false},
		{"negation", "*.log\n!keep.log", "", "x/keep.log", false, false},
		{"negation order", "!keep.log\n*.log", "", "keep.log", false, true},
		{"leading doublestar", "**/foo", "", "a/b/foo", true, true},
		{"middle doublestar", "a/**/b", "", "a/x/y/b", false, true},
		{"middle doublestar zero", "a/**/b", "", "a/b", false, true},
		{"trailing doublestar inside", "abc/**", "", "abc/x/y", false, true},
		{"trailing doublestar not self", "abc/**", "", "abc", true, false},
		{"nested base", "*.tmp", "sub", "sub/x.tmp", false, true},
		{"nested base outside", "*.tmp", "sub", "other/x.tmp", false, false},
		{"nested anchored", "/gen", "sub", "sub/gen", true, true},
		{"class negation", "file[!0-9].txt", "", "filea.txt", false, true},
		{"class negation miss", "file[!0-9].txt", "", "file1.txt", false, false},
		{"comment and blank", "# c\n\n*.o", "", "x.o", false, true},
		{"escaped hash", `\#x`, "", "#x", false, true},
		{"crlf", "*.bak\r", "", "a.bak", false, true},
		{"question mark", "?.c", "", "a.c", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var m Matcher
			m.Add(Parse(strings.NewReader(c.lines), c.base)...)
			if got := m.Ignored(c.path, c.isDir); got != c.ignored {
				t.Fatalf("Ignored(%q, dir=%v) with %q = %v, want %v", c.path, c.isDir, c.lines, got, c.ignored)
			}
		})
	}
}

func TestWithDoesNotMutate(t *testing.T) {
	var m Matcher
	m.Add(Parse(strings.NewReader("*.a"), "")...)
	n := m.With(Parse(strings.NewReader("*.b"), ""))
	if m.Len() != 1 || n.Len() != 2 {
		t.Fatalf("lens = %d, %d", m.Len(), n.Len())
	}
	if m.Ignored("x.b", false) || !n.Ignored("x.b", false) {
		t.Fatal("With mutated the parent matcher")
	}
}
