// SPDX-License-Identifier: Apache-2.0

package search_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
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
