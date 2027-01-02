// SPDX-License-Identifier: Apache-2.0

package search_test

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// The hint under a cut line names the width that shows it whole.
func TestWidth(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("é", 2000) + "NEEDLE" + strings.Repeat("y", 3000)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("context "+line+"\n"+line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	search := func(args ...string) string {
		return testutil.Exec(t, app.Registry(), dir, append([]string{"search", "^é+NEEDLE", "-B", "1"}, args...)...).Stdout
	}
	_, hint, _ := strings.Cut(search(), "\nhint: long lines are cut around the match; --width ")
	width, _, _ := strings.Cut(hint, " ")
	if width != "5006" {
		t.Fatalf("the hint names %q", width)
	}
	if out := search("--width", width); !strings.Contains(out, "2: "+line+"\n") || !strings.Contains(out, "1- context "+line+"\n") || strings.Contains(out, "hint: ") {
		t.Errorf("--width %s: %d bytes, not whole or still a hint", width, len(out))
	}
	if out := search("--width", width, "--json"); !strings.Contains(out, `"`+line+`"`) {
		t.Errorf("--width %s --json: not whole", width)
	}
	// All of the data is whole lines, too.
	o := testutil.Exec(t, app.Registry(), dir, "eval", `d, err := kx.Data("search", "NEEDLE"); fmt.Println(len([]rune(kx.Str(d, "matches.1.text"))), err)`)
	if o.Stdout != width+" <nil>\n" {
		t.Errorf("kx.Data: %q %s", o.Stdout, o.Stderr)
	}
	// 15,000 characters, but more bytes than one output shows.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(strings.Repeat("漢", 15000)+"NEEDLE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "search", "NEEDLE"); o.Code != core.ExitOK || strings.Contains(o.Stdout, "--width") || !strings.Contains(o.Stdout, "; -o shows the matches alone\n") {
		t.Errorf("a hint for a line that is never shown whole: %s", o.Stdout)
	}
}

// What --hidden would search, too, is named, as the count of the files reads as if it were all. A
// dot file that is ignored, or that the globs leave out, is not: --hidden does not search it.
func TestHiddenIsNamed(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		".git/config": "word", ".gitignore": ".venv/\n.env\n", ".venv/a.py": "word", ".env": "word", ".agents/rules.md": "word",
		".agents/.more/a.md": "word", "a.go": "word", "sub/.b.md": "word", "sub/.ci/c.md": "word", "sub/d.md": "word",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ args, want string }{
		{"word", "2 matches in 2 files (2 files scanned, 4 skipped without --hidden: .agents/, sub/.ci/, .gitignore, …)\n"},
		{"none", "no matches (2 files scanned, 4 skipped without --hidden: .agents/, sub/.ci/, .gitignore, …)\n"},
		{"word --hidden", "6 matches in 6 files (7 files scanned)\n"},
		{"word sub", "1 match in 1 file (1 file scanned, 2 skipped without --hidden: sub/.ci/, sub/.b.md)\n"},
		{"word .agents", "1 match in 1 file (1 file scanned, 1 skipped without --hidden: .agents/.more/)\n"},
		{"word a.go", "1 match in 1 file (1 file scanned)\n"},
		{"word -g *.md", "1 match in 1 file (1 file scanned, 3 skipped without --hidden: sub/.b.md, .agents/, sub/.ci/)\n"},
		{"word -g !.agents -g !.ci/** -g !.git*", "2 matches in 2 files (2 files scanned, 2 skipped without --hidden: sub/.ci/, sub/.b.md)\n"},
		// What the call names is searched.
		{"word . .agents", "3 matches in 3 files (3 files scanned, 4 skipped without --hidden: sub/.ci/, .agents/.more/, .gitignore, …)\n"},
		{"word . ./.gitignore", "2 matches in 2 files (3 files scanned, 3 skipped without --hidden: .agents/, sub/.ci/, sub/.b.md)\n"},
		// Who asks for a file sees it before the directories, in which there may be none.
		{"word -g .git*", "no matches (0 files scanned, 3 skipped without --hidden: .gitignore, .agents/, sub/.ci/)\n"},
		// A glob that leaves out a part of a directory, and one that fits nothing in it.
		{"word -g !.agents/* -g !*-* -g !?", "2 matches in 2 files (2 files scanned, 4 skipped without --hidden: .agents/, "},
		{"word -g !.agents/* -g !.agents/*/*", "2 matches in 2 files (2 files scanned, 4 skipped without --hidden: .agents/, "},
		{"word -g sub/**", "1 match in 1 file (1 file scanned, 2 skipped without --hidden: sub/.b.md, sub/.ci/)\n"},
		{"word -g sub/.ci/*.md", "no matches (0 files scanned, 1 skipped without --hidden: sub/.ci/)\n"},
		{"word -g **/.ci/*.md", "no matches (0 files scanned, 2 skipped without --hidden: .agents/, sub/.ci/)\n"},
		{"word --no-ignore", "2 matches in 2 files (2 files scanned, 6 skipped without --hidden: .agents/, .venv/, sub/.ci/, …)\n"},
	} {
		if o := testutil.Exec(t, app.Registry(), dir, append([]string{"search"}, strings.Fields(c.args)...)...); !strings.Contains(o.Stdout, c.want) {
			t.Errorf("kx search %s: want %s%s%s", c.args, c.want, o.Stdout, o.Stderr)
		}
	}
	// The same place, once as a whole path and once from here, as a shell gives them: no folder is set.
	t.Chdir(dir)
	for _, paths := range [][]string{{dir, ".agents"}, {".", filepath.Join(dir, ".agents")}} {
		if o := testutil.Exec(t, app.Registry(), "", append([]string{"search", "word"}, paths...)...); !strings.Contains(o.Stdout, "3 files scanned, 4 skipped") {
			t.Errorf("kx search word %s: want 4 skipped\n%s%s", paths, o.Stdout, o.Stderr)
		}
	}
	// The glob fits nothing as seen from .agents, but from here. A file that the call names is searched with any glob.
	for _, c := range []struct{ named, glob, want string }{
		{filepath.Join(dir, ".agents"), ".agents/*.md", "no matches (0 files scanned, 1 skipped without --hidden: .agents/)\n"},
		{".agents", "**/.agents/*", "no matches (0 files scanned, 3 skipped without --hidden: .agents/, sub/.ci/, .agents/.more/)\n"},
		{".agents", "**/*.md", "2 matches in 2 files (2 files scanned, 3 skipped without --hidden: sub/.b.md, sub/.ci/, .agents/.more/)\n"}, // the same from anywhere
		{".agents", "!./**/x.md", "3 matches in 3 files (3 files scanned, 4 skipped without --hidden: sub/.ci/, .agents/.more/, .gitignore, …)\n"},
		{"sub/.b.md", "sub/.b*", "1 match in 1 file (1 file scanned, 1 skipped without --hidden: sub/.ci/)\n"},
	} {
		if o := testutil.Exec(t, app.Registry(), "", "search", "word", ".", c.named, "-g", c.glob); !strings.Contains(o.Stdout, c.want) {
			t.Errorf("kx search word . %s -g %s: want %s%s%s", c.named, c.glob, c.want, o.Stdout, o.Stderr)
		}
	}
	const list = `"skipped":{"hidden":[".agents/","sub/.ci/",".gitignore","sub/.b.md"]}`
	if o := testutil.Exec(t, app.Registry(), dir, "search", "word", "--json"); !strings.Contains(o.Stdout, list) {
		t.Errorf("want %s in %s", list, o.Stdout)
	}
	for i := range 120 {
		if err := os.WriteFile(filepath.Join(dir, "sub", ".x"+strconv.Itoa(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o := testutil.Exec(t, app.Registry(), dir, "search", "word", "--json"); !strings.Contains(o.Stdout, `,"… more: 24"]}`) {
		t.Errorf("a long list is not cut: %s", o.Stdout)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "eval", `d, err := kx.Data("search", "word"); fmt.Println(len(kx.Get(d, "skipped.hidden").([]any)), err)`); o.Stdout != "124 <nil>\n" {
		t.Errorf("kx.Data: %s%s", o.Stdout, o.Stderr)
	}
}

// Text that is piped to kx without the path - is not searched, and a note says
// so. Nothing is read: an agent can leave a pipe there that never ends.
func TestStdinNote(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("in the folder\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe() // w stays open
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	const note = "note: this searched the folder, not the standard input"
	search := func(stdin io.Reader, args ...string) string {
		return core.Exec(t.Context(), app.Registry(), append([]string{"search"}, args...), core.Env{Dir: dir, Stdin: stdin}).Stdout
	}
	if out := search(r, "folder"); runtime.GOOS == "windows" && strings.Contains(out, note) {
		t.Errorf("a note for an empty pipe:\n%s", out)
	}
	if _, err := w.WriteString("in the pipe\n"); err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{"folder", "pipe"} {
		if out := search(r, pattern); strings.Count(out, note) != 1 {
			t.Errorf("%s: no note:\n%s", pattern, out)
		}
	}
	if out := search(r, "folder", "."); strings.Contains(out, "note: ") {
		t.Errorf("a note although a path is given:\n%s", out)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if out := search(null, "folder"); strings.Contains(out, "note: ") {
		t.Errorf("a note without a pipe:\n%s", out)
	}
	_ = w.Close()
	if out := search(r, "pipe", "-"); !strings.HasPrefix(out, "-\n1: in the pipe\n") {
		t.Errorf("the pipe was read before, or is not found:\n%s", out)
	}
}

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
		{Name: "only", Args: []string{"search", "[a-z]+[.][A-Z][a-z]+", "-o", "main.go", "util"}},
		{Name: "only_count", Args: []string{"search", "a", "-o", "-c", "-"}, Stdin: "a b a\nb\na\n"},
		{Name: "only_empty_matches", Args: []string{"search", "x*", "-o", "-"}, Stdin: "axxb x\nab\n"},
		{Name: "only_none", Args: []string{"search", "x*", "-o", "-"}, Stdin: "ab\n"},
		{Name: "only_none_in_file", Args: []string{"search", "q*", "-o", "main.go"}},
		{Name: "only_most_kept", Args: []string{"search", "x", "-o", "-", "--max-per-file", "20000", "--offset", "9998"}, Stdin: strings.Repeat("x", 10_050) + "\n"},
		{Name: "only_json", Args: []string{"search", "é|b", "-o", "--json", "-"}, Stdin: "aéb\r\n"},
		{Name: "only_long", Args: []string{"search", "x+", "-o", "-"}, Stdin: "a" + strings.Repeat("x", 400) + "b\n"},
		{Name: "only_paged", Args: []string{"search", "x", "-o", "--limit", "2", "-"}, Stdin: "xxx\n"},
		{Name: "only_per_file", Args: []string{"search", "x", "-o", "--max-per-file", "2", "-"}, Stdin: "xxx\n"},
		{Name: "only_context", Args: []string{"search", "x", "-o", "-C", "1"}},
		{Name: "past_end", Args: []string{"search", "line", "big.txt", "--max-per-file", "10", "--offset", "5000"}},
		{Name: "long_line", Args: []string{"search", "NEEDLE"}},
		{Name: "long_line_width", Args: []string{"search", "NEEDLE", "--width", "40"}},
		{Name: "width_zero", Args: []string{"search", "NEEDLE", "--width", "0"}},
		{Name: "stdin", Args: []string{"search", "b", "-", "main.go", "-C", "1"}, Stdin: "a\nb\nc\n"},
		{Name: "stdin_no_match", Args: []string{"search", "nothing", "-"}, Stdin: "a\n"},
		{Name: "stdin_twice", Args: []string{"search", "b", "-", "-", "-c"}, Stdin: "a\nb\n"},
		{Name: "stdin_paged", Args: []string{"search", "b", "-", "--limit", "2"}, Stdin: "b1\nb2\nb3\n"},
		{Name: "crlf", Args: []string{"search", "second", "crlf.txt"}},
		{Name: "paged", Args: []string{"search", "line", "big.txt", "--limit", "3"}},
		{Name: "paged_offset", Args: []string{"search", "line", "big.txt", "--limit", "3", "--offset", "3"}},
		{Name: "max_per_file", Args: []string{"search", "line", "big.txt", "--max-per-file", "2"}},
		{Name: "most_kept_json", Args: []string{"search", "x", "-o", "-", "--offset", "9998", "--json"}, Stdin: strings.Repeat("x", 10_050) + "\n"},
		{Name: "max_per_file_json", Args: []string{"search", "line", "big.txt", "--max-per-file", "2", "--json"}},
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

// A glob may start at the working directory, like the paths in the output, or
// at the searched folder.
func TestGlobFromEitherFolder(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"tools/a.txt", "tools/scenes/12/b.txt", "docs/scenes/c.txt"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("ask\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		want string // the files found
	}{
		{[]string{"tools", "-g", "!tools/scenes/12/**"}, "tools/a.txt\n"},
		{[]string{"tools", "-g", "!scenes/12/**"}, "tools/a.txt\n"},
		{[]string{"tools", "docs", "-g", "!tools/scenes/**"}, "docs/scenes/c.txt\ntools/a.txt\n"},
		{[]string{"tools", "docs", "-g", "tools/scenes/**"}, "tools/scenes/12/b.txt\n"},
		{[]string{"tools", "docs", "-g", "!scenes/**"}, "tools/a.txt\n"},
		// A folder above the searched one does not count.
		{[]string{"tools/scenes", "-g", "!**/tools/**"}, "tools/scenes/12/b.txt\n"},
		{[]string{"tools/scenes", "-g", "**/tools/**"}, "no matches (0 files scanned)\n"},
	} {
		out := testutil.Exec(t, app.Registry(), dir, append([]string{"search", "ask", "-l"}, c.args...)...)
		lines := strings.SplitAfter(out.Stdout, "\n")
		lines = lines[:max(0, len(lines)-2)] // without the count
		slices.Sort(lines)
		if got := strings.Join(lines, ""); got != c.want {
			t.Errorf("%q: got\n%swant\n%s", c.args, got, c.want)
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
