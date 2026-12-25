// SPDX-License-Identifier: Apache-2.0

package edit_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// snapshot returns every file under dir with its content, and every folder.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b.WriteString("[" + filepath.ToSlash(rel) + "]\n")
		if !d.IsDir() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			b.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func patch(dir, text string, args ...string) core.Outcome {
	return core.Exec(context.Background(), app.Registry(), append([]string{"edit", "--stdin"}, args...),
		core.Env{Dir: dir, Stdin: strings.NewReader(text)})
}

const several = `@@@ file main.go
@@@ old
func shout(s string) string {
	return strings.ToUpper(s)
@@@ new
func shout(s string) string {
	s = strings.Trim(s, "\"` + "`" + `\\")
	return strings.ToUpper(s)
@@@ file util/strings.go
@@@ old
// Reverse reverses s byte by byte.
@@@ new
@@@ create docs/new/note.md
# Note

$HOME stays as it is.
`

// A block that starts with # is text like any other. In a batch, the lines
// named are those of the file as it is, though an edit before adds some.
func TestPatchCloseLine(t *testing.T) {
	dir := t.TempDir()
	const text = "all: build\n\n# The engines are a module of their own.\n# One at a time.\nbench:\n"
	write(t, dir, map[string]string{"Makefile": text})
	first := "@@@ file Makefile\n@@@ old\nall: build\n@@@ new\n.PHONY: all\n\nall: build\n"
	o := patch(dir, first+"@@@ old\n# The engines are a module of its own.\n# One at a time.\nbench:\n@@@ new\nx\n")
	want := `error: 1 of 2 edits failed, nothing was written (lines are those of the edits) (in ` + filepath.ToSlash(dir) + `)
  line 8: old text not found in Makefile; L3:5 is close, 1 of 3 lines differs
    L3        # The engines are a module of their own.
    old text  # The engines are a module of its own.
    next: kx read Makefile --lines 1:7 and copy the text exactly
`
	if o.Code != core.ExitPrecondition || !strings.HasPrefix(o.Stderr, want) {
		t.Errorf("exit %d\n%s\nwant\n%s", o.Code, o.Stderr, want)
	}
	o = core.Exec(context.Background(), app.Registry(), []string{"edit", "Makefile", "--edits",
		`[{"old":"all: build","new":".PHONY: all\n\nall: build"},{"old":"# One at one time.","new":"x"}]`}, core.Env{Dir: dir})
	if !strings.Contains(o.Stderr, "edit 2 of 2: --old not found in Makefile; L4 is close") {
		t.Errorf("exit %d\n%s", o.Code, o.Stderr)
	}
	if o = patch(dir, first+"@@@ old\n# The engines are a module of their own.\n# One at a time.\nbench:\n@@@ new\nx\n"); o.Code != 0 {
		t.Errorf("exit %d\n%s", o.Code, o.Stderr)
	}
}

func TestPatchGolden(t *testing.T) {
	for _, c := range []struct {
		name, text string
		args       []string
	}{
		{"patch", several, []string{"--show"}},
		{"patch_dry_run", several, []string{"--dry-run"}},
		{"patch_json", several, []string{"--json"}},
		{"patch_failures", "@@@ file main.go\n@@@ old\nfunc main() {\n@@@ new\nfunc run() {\n@@@ old\n\tfmt.Println(\n@@@ new\nx\n" +
			"@@@ old\n}\n@@@ new\n@@@ file nope.go\n@@@ old\na\n@@@ new\nb\n@@@ create main.go\nx\n", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := testutil.Sample(t)
			before := snapshot(t, dir)
			args := append([]string{"edit", "--stdin"}, c.args...)
			o := patch(dir, c.text, c.args...)
			out := testutil.Transcript(args, o)
			if c.name == "patch" {
				for _, f := range []string{"main.go", "util/strings.go", "docs/new/note.md"} {
					b, err := os.ReadFile(filepath.Join(dir, f))
					if err != nil {
						t.Fatal(err)
					}
					out += "[" + f + " after]\n" + string(b)
				}
			} else if c.name != "patch_json" && snapshot(t, dir) != before {
				t.Error("files changed")
			}
			testutil.Golden(t, c.name, strings.ReplaceAll(out, filepath.ToSlash(dir), "$SAMPLE"))
		})
	}
}

// What each patch does to a file f.
func TestPatchText(t *testing.T) {
	for _, c := range []struct{ name, file, patch, want string }{
		{"crlf file", "a\r\nb\r\nc\r\n", "@@@ file f\n@@@ old\na\nb\n@@@ new\n1\n2\n3\n", "1\r\n2\r\n3\r\nc\r\n"},
		{"crlf patch", "a\nb\n", "\ufeff@@@ file f\r\n@@@ old\r\na\r\n@@@ new\r\n1\r\n2\r\n", "1\n2\nb\n"},
		{"mixed endings", "a\r\nb\na\r\n", "@@@ file f\n@@@ old\nb\na\n@@@ new\nx\n", "a\r\nx\r\n"},
		{"no final newline", "a\nb", "@@@ file f\n@@@ old\nb\n@@@ new\nc\nd", "a\nc\nd"},
		{"one line, no newline", "a", "@@@ file f\n@@@ old\na\n@@@ new\nb\nc\n", "b\nc"},
		{"whole lines only", "ab\nb\n", "@@@ file f\n@@@ old\nb\n@@@ new\nc\n", "ab\nc\n"},
		{"all", "a\nb\na\n", "@@@ file f\n@@@ old all\na\n@@@ new\nx\ny\n", "x\ny\nb\nx\ny\n"},
		{"blank lines count", "a\n\nb\n", "@@@ file f\n@@@ old\na\n\n@@@ new\na\n@@@ old\nb\n@@@ new\n\nb\n", "a\n\nb\n"},
		{"same file twice", "a\nb\n", "@@@ file f\n@@@ old\na\n@@@ new\nx\n@@@ file ./f\n@@@ old\nx\nb\n@@@ new\ny\n", "y\n"},
		{"longer marker", "@@@ old\nz\n", "@@@@ file f\n@@@@ old\n@@@ old\n@@@@ new\n@@@ new\n@@@@@\n", "@@@ new\n@@@@@\nz\n"},
		{"diff hunks are text", "a\n", "@@@@ file f\n@@@@ old\na\n@@@@ new\n@@ -1,2 +1 @@\n@@@x\n", "@@ -1,2 +1 @@\n@@@x\n"},
		{"empties the file", "a\n", "@@@ file f\n@@@ old\na\n@@@ new\n", ""},
		{"part of a line", "| a | S1 |\n| b | S2 |\n", "@@@ file f\n@@@ old part\nb | S2 |\n@@@ new\nb | later |\n", "| a | S1 |\n| b | later |\n"},
		{"part, over two lines, crlf", "one two\r\nthree four\r\n", "@@@ file f\n@@@ old part\ntwo\nthree\n@@@ new\n2\n2b\n3\n", "one 2\r\n2b\r\n3 four\r\n"},
		{"part, new lines, crlf", "one two\r\n", "@@@ file f\n@@@ old part\n two\n@@@ new\n\n2\n", "one\r\n2\r\n"},
		{"part, deleted", "one two three", "@@@ file f\n@@@ old part\n two\n@@@ new\n", "one three"},
		{"part, starts with a line break, crlf", "a\r\nb\r\nc\r\n", "@@@ file f\n@@@ old part\n\nb\n@@@ new\n", "a\r\nc\r\n"},
		{"part, starts with a line break, crlf, new lines", "a\r\nb\r\n", "@@@ file f\n@@@ old part\n\nb\n@@@ new\n\nb\nb2\n", "a\r\nb\r\nb2\r\n"},
		{"part, starts with a line break, mixed endings", "a\r\nb\r\nc\n", "@@@ file f\n@@@ old part\n\nb\n@@@ new\n", "a\r\nc\n"},
		{"all, one over the other", "a\na\na\n", "@@@ file f\n@@@ old all\na\na\n@@@ new\nb\n", "b\na\n"},
		{"part, then whole lines", "one two\nx\n", "@@@ file f\n@@@ old part\ntwo\n@@@ new\n2\n@@@ old\none 2\n@@@ new\nz\n", "z\nx\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"f": c.file})
			if o := patch(dir, c.patch); o.Code != 0 {
				t.Fatalf("exit %d: %s", o.Code, o.Stderr)
			}
			if got := snapshot(t, dir); got != "[.]\n[f]\n"+c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Each of these is refused, and leaves the folder as it was.
func TestPatchRefused(t *testing.T) {
	ok := "@@@ file f\n@@@ old\na\n@@@ new\nb\n"
	for _, c := range []struct {
		name, patch string
		args        []string
		code        int
		want        string
	}{
		{"last file fails", ok + "@@@ create d/n\nx\n@@@ file g\n@@@ old\nnot there\n@@@ new\n", nil, 4, "1 of 3 edits failed"},
		{"missing file only", "@@@ file no\n@@@ old\na\n@@@ new\nb\n", nil, 3, "no: no such file"},
		{"not unique", "@@@ file g\n@@@ old\ng\n@@@ new\nb\n", nil, 4, "write old all to replace all 2"},
		{"part of a line", "@@@ file f\n@@@ old\nlong\n@@@ new\nb\n", nil, 4, "only part of the lines at L2"},
		{"part of a line, what to do", "@@@ file f\n@@@ old\nlong\n@@@ new\nb\n", nil, 4, "write old part to replace only that text"},
		{"part, not unique", "@@@ file g\n@@@ old part\ng\n@@@ new\nb\n", nil, 4, "add the text around it so it is unique\n"},
		{"part, not there", "@@@ file g\n@@@ old part\nzz\n@@@ new\nb\n", nil, 4, "old text not found in g"},
		{"part, one over the other", "@@@ file t\n@@@ old part\n| |\n@@@ new\n| S1 |\n", nil, 4, "found 2 times in t, one over the other (L1)"},
		{"part, twice in a line", "@@@ file t\n@@@ old part\n| \n@@@ new\nb\n", nil, 4, "found 4 times in t (L1)"},
		{"lines, one over the other", "@@@ file t\n@@@ old\nr\nr\n@@@ new\nb\n", nil, 4, "found 2 times in t, one over the other (L2)"},
		{"part of lines for all", "@@@ file f\n@@@ old all\nlong\n@@@ new\nb\n", nil, 4, "next: kx edit f --old … --new … --all replaces text inside lines, or kx read f"},
		{"part, blank", "@@@ file g\n@@@ old part\n\n@@@ new\nb\n", nil, 2, "is empty"},
		{"part of all", "@@@ file g\n@@@ old all part\ng\n@@@ new\nb\n", nil, 2, "not a marker"},
		{"create over a file", ok + "@@@ create g\nx\n", nil, 4, "g already exists"},
		{"created twice", "@@@ create n\nx\n@@@ create ./n\ny\n", nil, 4, "created twice"},
		{"a file as a folder", ok + "@@@ create n\nx\n@@@ create n/m\ny\n", nil, 0, "no file was changed"},
		{"unknown marker", ok + "@@@ delete g\n", nil, 2, "@@@@ file PATH"},
		{"bare marker", ok + "@@@\n", nil, 2, "not a marker"},
		{"no new", "@@@ file f\n@@@ old\na\n", nil, 2, "has no @@@ new"},
		{"no new before a file", "@@@ file f\n@@@ old\na\n" + ok, nil, 2, "line 4"},
		{"no old", "@@@ file f\n", nil, 2, "has no @@@ old"},
		{"text before old", "@@@ file f\na\n", nil, 2, "expected @@@ old"},
		{"empty old", "@@@ file f\n@@@ old\n@@@ new\nb\n", nil, 2, "is empty"},
		{"old after create", "@@@ create n\n@@@ old\n", nil, 2, "must follow"},
		{"no path", "@@@ file\n", nil, 2, "needs a path"},
		{"file argument and file line", ok, []string{"f"}, 2, "cannot be combined"},
		{"file argument and create line", "@@@ old\na\n@@@ new\nb\n@@@ create n\nx\n", []string{"f"}, 2, "line 5"},
		{"file argument, missing file", "@@@ old\na\n@@@ new\nb\n", []string{"no"}, 3, "no: no such file"},
		{"old without a file", "@@@ old\na\n@@@ new\nb\n", nil, 2, "must follow @@@ file"},
		{"all flag", ok, []string{"--all"}, 2, "@@@ old all"},
		{"edits and stdin", ok, []string{"--edits", ok}, 2, "cannot be combined"},
		{"json without a file", `[{"old":"a","new":"b"}]`, nil, 2, "missing argument <file>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"f": "a\nlong line\n", "g": "g\ng\n", "t": "| x | | | y |\nr\nr\nr\n"})
			before := snapshot(t, dir)
			o := patch(dir, c.patch, c.args...)
			if o.Code == 0 || (c.code != 0 && o.Code != c.code) || !strings.Contains(o.Stderr, c.want) {
				t.Errorf("exit %d, want %d with %q:\n%s%s", o.Code, c.code, c.want, o.Stdout, o.Stderr)
			}
			if after := snapshot(t, dir); after != before {
				t.Errorf("the folder changed:\n%s", after)
			}
		})
	}
}

// MCP and kx eval pass the text in --edits.
func TestPatchInEdits(t *testing.T) {
	dir := t.TempDir()
	o := testutil.Exec(t, app.Registry(), dir, "edit", "--edits", "@@@ create a/b.txt\nhi\n")
	if o.Code != 0 || snapshot(t, dir) != "[.]\n[a]\n[a/b.txt]\nhi\n" {
		t.Errorf("exit %d %s\n%s", o.Code, o.Stderr, snapshot(t, dir))
	}
}

// A file argument stands for the @@@ file line.
func TestPatchFileArgument(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"f": "a\nb\nc\n"})
	o := patch(dir, "@@@ old\na\n@@@ new\nA\n@@@ old\nc\n@@@ new\nC\n", "f")
	if o.Code != 0 || snapshot(t, dir) != "[.]\n[f]\nA\nb\nC\n" {
		t.Errorf("exit %d %s\n%s", o.Code, o.Stderr, snapshot(t, dir))
	}
}
