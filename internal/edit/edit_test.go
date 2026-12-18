// SPDX-License-Identifier: Apache-2.0

package edit_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/core"
	"github.com/christiankakesa/kx/internal/edit"
	"github.com/christiankakesa/kx/internal/testutil"
)

// Each case gets a fresh sample tree; the golden file holds the transcript
// and the edited file afterwards, so the file content is part of the contract.
func TestGolden(t *testing.T) {
	cases := []struct {
		name, file string
		args       []string
	}{
		{"unique", "main.go", []string{"edit", "main.go", "--old", `Name: "kx"`, "--new", `Name: "agent"`}},
		{"multiline", "main.go", []string{"edit", "main.go", "--old", "func shout(s string) string {\n\treturn strings.ToUpper(s)\n}", "--new", "func shout(s string) string {\n\ts = strings.TrimSpace(s)\n\treturn strings.ToUpper(s)\n}", "--show"}},
		{"delete", "main.go", []string{"edit", "main.go", "--old", " // TODO: localize", "--new", ""}},
		{"not_unique", "main.go", []string{"edit", "main.go", "--old", "fmt.Println", "--new", "println"}},
		{"all", "main.go", []string{"edit", "main.go", "--old", "fmt.Println", "--new", "println", "--all"}},
		{"missing_old", "main.go", []string{"edit", "main.go", "--old", "nothing like this", "--new", "x"}},
		{"already_applied", "main.go", []string{"edit", "main.go", "--old", "Hi, ", "--new", "Hello, "}},
		{"whitespace", "main.go", []string{"edit", "main.go", "--old", "func shout(s string) string {\n    return strings.ToUpper(s)\n}", "--new", "x"}},
		{"first_line", "main.go", []string{"edit", "main.go", "--old", "func shout(s string) string {\n\treturn s\n}", "--new", "x"}},
		{"crlf", "crlf.txt", []string{"edit", "crlf.txt", "--old", "first\nsecond line", "--new", "1st\n2nd line"}},
		{"edits_json", "util/strings.go", []string{"edit", "util/strings.go", "--edits", `[{"old":"Reverse reverses","new":"Reverse flips"},{"old":"func Upper","new":"func ToUpper"}]`}},
		{"edits_atomic", "util/strings.go", []string{"edit", "util/strings.go", "--edits", `[{"old":"Reverse reverses","new":"Reverse flips"},{"old":"not there","new":"x"}]`}},
		{"dry_run", "main.go", []string{"edit", "main.go", "--old", `Name: "kx"`, "--new", `Name: "agent"`, "--dry-run"}},
		{"no_change", "main.go", []string{"edit", "main.go", "--old", "shout", "--new", "shout", "--all"}},
		{"empty_old", "main.go", []string{"edit", "main.go", "--old", "", "--new", "x"}},
		{"no_new", "main.go", []string{"edit", "main.go", "--old", "x"}},
		{"missing_file", "", []string{"edit", "nope.go", "--old", "a", "--new", "b"}},
		{"binary", "", []string{"edit", "image.png", "--old", "PNG", "--new", "GIF"}},
		{"bad_json", "", []string{"edit", "main.go", "--edits", "[{"}},
		{"json", "main.go", []string{"edit", "main.go", "--old", "shout(g", "--new", "yell(g", "--json"}},
	}
	reg := app.Registry()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := testutil.Sample(t)
			out := testutil.Transcript(c.args, testutil.Exec(t, reg, dir, c.args...))
			if c.file != "" {
				b, err := os.ReadFile(filepath.Join(dir, c.file))
				if err != nil {
					t.Fatal(err)
				}
				out += "[" + c.file + " after]\n" + string(b)
			}
			testutil.Golden(t, c.name, out)
		})
	}
}

func TestApplyAllOrNothing(t *testing.T) {
	_, _, err := edit.Apply("f", "a b c", []edit.Edit{{Old: "a", New: "x"}, {Old: "zz", New: "y"}})
	if err == nil || core.AsError(err).Code != core.ExitPrecondition {
		t.Fatalf("want precondition error, got %v", err)
	}
	if !strings.Contains(err.Error(), "edit 2 of 2") {
		t.Fatalf("error should name the failing edit: %v", err)
	}
}

func TestApplySequential(t *testing.T) {
	out, ch, err := edit.Apply("f", "one\ntwo\nthree\n", []edit.Edit{{Old: "two", New: "2\n2b"}, {Old: "three", New: "3"}})
	if err != nil {
		t.Fatal(err)
	}
	if out != "one\n2\n2b\n3\n" {
		t.Fatalf("out = %q", out)
	}
	if ch[0].Lines[0] != 2 || ch[1].Lines[0] != 4 || ch[0].NewLines != 2 {
		t.Fatalf("changes = %+v", ch)
	}
}

func TestKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "s.sh")
	if err := os.WriteFile(p, []byte("echo hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := core.Exec(context.Background(), app.Registry(), []string{"edit", p, "--old", "hi", "--new", "bye"}, core.Env{})
	if o.Code != 0 {
		t.Fatalf("exit %d: %s", o.Code, o.Stderr)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v, want 0755", st.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

func TestStdinEdits(t *testing.T) {
	dir := testutil.Sample(t)
	o := core.Exec(context.Background(), app.Registry(), []string{"edit", "README.md", "--stdin"},
		core.Env{Dir: dir, Stdin: strings.NewReader(`{"edits":[{"old":"tiny","new":"small"}]}`)})
	if o.Code != 0 {
		t.Fatalf("exit %d: %s", o.Code, o.Stderr)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "README.md"))
	if !strings.Contains(string(b), "A small project") {
		t.Fatalf("not edited: %s", b)
	}
}

func TestEditThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	link := filepath.Join(dir, "link.txt")
	if err := os.WriteFile(real, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	o := core.Exec(context.Background(), app.Registry(), []string{"edit", link, "--old", "hello", "--new", "bye"}, core.Env{})
	if o.Code != 0 {
		t.Fatalf("exit %d: %s", o.Code, o.Stderr)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v %v", st.Mode(), err)
	}
	if b, _ := os.ReadFile(real); string(b) != "bye\n" {
		t.Fatalf("target = %q", b)
	}
}
