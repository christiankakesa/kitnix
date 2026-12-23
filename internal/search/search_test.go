// SPDX-License-Identifier: Apache-2.0

package search_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestGolden(t *testing.T) {
	dir := testutil.Sample(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "basic", Args: []string{"search", "TODO"}},
		{Name: "glob", Args: []string{"search", "func", "-g", "*.go"}},
		{Name: "glob_exclude", Args: []string{"search", "func", "-g", "*.go", "-g", "!*_test.go"}},
		{Name: "glob_path", Args: []string{"search", "func", "-g", "util/**"}},
		{Name: "path_arg", Args: []string{"search", "Upper", "util"}},
		{Name: "file_arg_ignored", Args: []string{"search", "TODO", "debug.log"}},
		{Name: "context", Args: []string{"search", "Greet", "-C", "1", "main.go"}},
		{Name: "after", Args: []string{"search", "Greet", "-A", "2", "main.go"}},
		{Name: "before", Args: []string{"search", "Greet", "-B", "1", "main.go"}},
		{Name: "context_override", Args: []string{"search", "Greet", "-C", "2", "-A", "0", "-n", "main.go"}},
		{Name: "files", Args: []string{"search", "TODO", "-l"}},
		{Name: "count", Args: []string{"search", "TODO", "-c"}},
		{Name: "hidden", Args: []string{"search", "secret", "--hidden"}},
		{Name: "no_ignore", Args: []string{"search", "TODO", "--no-ignore", "-l"}},
		{Name: "ignore_case", Args: []string{"search", "greeter", "-i", "-l"}},
		{Name: "fixed", Args: []string{"search", "g.Greet()", "-F"}},
		{Name: "word", Args: []string{"search", "Greet", "-w", "-c"}},
		{Name: "long_line", Args: []string{"search", "NEEDLE"}},
		{Name: "crlf", Args: []string{"search", "second", "crlf.txt"}},
		{Name: "paged", Args: []string{"search", "line", "big.txt", "--limit", "3"}},
		{Name: "paged_offset", Args: []string{"search", "line", "big.txt", "--limit", "3", "--offset", "3"}},
		{Name: "max_per_file", Args: []string{"search", "line", "big.txt", "--max-per-file", "2"}},
		{Name: "all_missing", Args: []string{"search", "x", "nope.go", "nada.go"}},
		{Name: "one_missing", Args: []string{"search", "Greet", "main.go", "nope.go"}},
		{Name: "anchored", Args: []string{"search", "^func", "-g", "*.go"}},
		{Name: "no_match", Args: []string{"search", "zzzqqq"}},
		{Name: "no_match_name", Args: []string{"search", "strings_test"}},
		{Name: "no_match_path", Args: []string{"search", `\.svn/`}},
		{Name: "bad_regex", Args: []string{"search", "(?<=x)y"}},
		{Name: "bad_flag", Args: []string{"search", "x", "--glbo", "*.go"}},
		{Name: "missing_path", Args: []string{"search", "x", "nope"}},
		{Name: "json", Args: []string{"search", "Reverse", "--json", "-g", "*.go"}},
	}, nil)
}

// A line break at the end of a pattern cannot match, so it is dropped: "no
// matches" would be wrong. An inner one gets a hint.
func TestPatternLineBreak(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("int main()\r\nback\\n\nother\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"main\\(\n"}, "1 match "},
		{[]string{`main\(\n`}, "1 match "},
		{[]string{"zzz|main\\(\r\n"}, "1 match "},
		{[]string{"-F", "main()\n"}, "1 match "},
		{[]string{"-F", `back\n`}, "1 match "},
		{[]string{`back\\n`}, "1 match "},
		{[]string{"zzz|\n"}, "no matches"},
		{[]string{"main\nother"}, "cannot span a line break"},
	} {
		out := testutil.Exec(t, app.Registry(), dir, append([]string{"search"}, c.args...)...)
		if !strings.Contains(out.Stdout, c.want) {
			t.Errorf("%q: no %q in:\n%s%s", c.args, c.want, out.Stdout, out.Stderr)
		}
	}
}

// Globs that leave nothing to search are the reason for "no matches", and
// only a pattern that looks like a path gets the hint about file names.
func TestNoMatchHints(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.cpp", "b.cpp", "c.h", "Makefile"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("int x;\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const names = "not at file or directory names"
	for _, c := range []struct {
		args []string
		want string // "" = no hint
	}{
		{[]string{"int", "-g", "*.c"}, "no file passes --glob *.c; files there: .cpp (2), .h (1), Makefile (1)\n"},
		{[]string{"zzz", "-g", "*.cpp"}, ""},
		{[]string{"zzz"}, ""},
		{[]string{`src/.*\.go`}, names},
		{[]string{`\.svn/`}, names},
		{[]string{`#include [<"](X11|sys/)`}, ""},
		{[]string{`</div>`}, ""},
		{[]string{`https://example`}, ""},
	} {
		out := testutil.Exec(t, app.Registry(), dir, append([]string{"search"}, c.args...)...)
		if lines := strings.Count(out.Stdout, "\n"); c.want == "" && lines != 1 || !strings.Contains(out.Stdout, c.want) {
			t.Errorf("%q: want hint %q in:\n%s%s", c.args, c.want, out.Stdout, out.Stderr)
		}
	}
}

// "no matches" is only said of files that were read.
func TestUnreadable(t *testing.T) {
	reg, dir := app.Registry(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hay\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A link to itself cannot be opened, not even by root.
	if err := os.Symlink("loop.txt", filepath.Join(dir, "loop.txt")); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	if err := os.Symlink("gone", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"needle"}, {"hay"}, {"needle", "--json"}, {"hay", "--json"}} {
		o := testutil.Exec(t, reg, dir, append([]string{"search"}, args...)...)
		if !strings.Contains(o.Stdout, "loop.txt") || strings.Contains(o.Stdout, "dangling") {
			t.Errorf("%q should name loop.txt only:\n%s", args, o.Stdout)
		}
	}

	locked := filepath.Join(dir, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "locked.txt"), []byte("needle\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if f, err := os.Open(filepath.Join(dir, "locked.txt")); err == nil {
		_ = f.Close()
		t.Skip("file modes do not stop this user")
	}
	for _, p := range []string{"locked.txt", "locked"} {
		if o := testutil.Exec(t, reg, dir, "search", "needle", p); o.Code != core.ExitNotFound || !strings.Contains(o.Stderr, "permission denied") {
			t.Errorf("%s: exit %d, want %d:\n%s%s", p, o.Code, core.ExitNotFound, o.Stdout, o.Stderr)
		}
	}
	// One bad path does not hide what the others have.
	if o := testutil.Exec(t, reg, dir, "search", "hay", "locked", "a.txt", "locked.txt"); o.Code != core.ExitOK ||
		!strings.Contains(o.Stdout, "1: hay") || strings.Count(o.Stdout, "permission denied") != 2 {
		t.Errorf("several paths: exit %d:\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	if o := testutil.Exec(t, reg, dir, "search", "hay", "locked", "locked.txt"); o.Code != core.ExitNotFound {
		t.Errorf("only bad paths: exit %d, want %d:\n%s%s", o.Code, core.ExitNotFound, o.Stdout, o.Stderr)
	}
	if o := testutil.Exec(t, reg, dir, "search", "needle"); o.Code != core.ExitNoMatch || !strings.Contains(o.Stdout, "locked/") || !strings.Contains(o.Stdout, "locked.txt") {
		t.Errorf("exit %d, want %d and both names:\n%s%s", o.Code, core.ExitNoMatch, o.Stdout, o.Stderr)
	}
}
