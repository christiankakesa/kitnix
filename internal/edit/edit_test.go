// SPDX-License-Identifier: Apache-2.0

package edit_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/edit"
	"github.com/christiankakesa/kitnix/internal/testutil"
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
		{"first_line_only", "", []string{"edit", "main.go", "--old", "func main() {\n\tlog.SetFlags(0)\n\tserver := newServer(config)\n\tserver.Run()\n}", "--new", "x"}},
		{"close_line", "", []string{"edit", "main.go", "--old", "return \"Hello, \" + g.Name // TODO: translate", "--new", "x"}},
		{"close_part", "", []string{"edit", "main.go", "--old", "string) string {\n\treturn strings.ToLower(s)\n}\n\nfunc main", "--new", "x"}},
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
			testutil.Golden(t, c.name, strings.ReplaceAll(out, filepath.ToSlash(dir), "$SAMPLE"))
		})
	}
}

// The folder of a relative name shows, so that an edit in another checkout
// than the one meant is noticed.
func TestFolderIsNamed(t *testing.T) {
	dir := t.TempDir()
	abs := filepath.ToSlash(filepath.Join(dir, "a.txt"))
	named := func(s string) bool {
		in := "in " + filepath.ToSlash(dir)
		return strings.Contains(s, "\n"+in+"\n") || strings.Contains(s, " ("+in+")\n")
	}
	for _, c := range []struct {
		name  string
		args  []string
		named bool
		fails bool
	}{
		{"relative", []string{"a.txt", "--old", "a", "--new", "b"}, true, false},
		{"absolute", []string{abs, "--old", "a", "--new", "b"}, false, false},
		{"dry run", []string{"a.txt", "--old", "a", "--new", "b", "--dry-run"}, true, false},
		{"create", []string{"new/c.txt", "--create", "--new", "x"}, true, false},
		{"several, one relative", []string{"--edits", "@@@ file " + abs + "\n@@@ old\na\n@@@ new\nb\n@@@ create d.txt\nx\n"}, true, false},
		{"no such file", []string{"b.txt", "--old", "a", "--new", "b"}, true, true},
		{"no such text", []string{"a.txt", "--old", "z", "--new", "b"}, true, true},
		{"no such text, absolute", []string{abs, "--old", "z", "--new", "b"}, false, true},
		{"text there twice", []string{"a.txt", "--old", "a", "--new", "b"}, false, true},
		{"text there twice, as text", []string{"--edits", "@@@ file a.txt\n@@@ old\na\n@@@ new\nb\n"}, false, true},
		{"several that fail", []string{"--edits", "@@@ file a.txt\n@@@ old\nz\n@@@ new\n@@@ file b.txt\n@@@ old\nz\n@@@ new\n"}, true, true},
		{"several, absolute", []string{"--edits", "@@@ file " + abs + "\n@@@ old\na\n@@@ new\nb\n"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "a\n"
			if strings.HasPrefix(c.name, "text there twice") {
				text = "a\na\n"
			}
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			o := testutil.Exec(t, app.Registry(), dir, append([]string{"edit"}, c.args...)...)
			if (o.Code != 0) != c.fails || named(o.Stdout+o.Stderr) != c.named {
				t.Errorf("exit %d, want the folder named: %v\n%s%s", o.Code, c.named, o.Stdout, o.Stderr)
			}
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

func TestCreate(t *testing.T) {
	reg, dir := app.Registry(), t.TempDir()
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"a/b/new.md", "--new", "# Note\ntext\n", "--dry-run"}, core.ExitOK, "ok (dry run, not written) a/b/new.md: new file, 2 lines"},
		{[]string{"a/b/new.md", "--new", "# Note\ntext\n"}, core.ExitOK, "ok a/b/new.md: new file, 2 lines"},
		{[]string{"a/b/new.md", "--new", "other"}, core.ExitPrecondition, "already exists"},
		{[]string{"a/b/new.md", "--new", "other", "--dry-run"}, core.ExitPrecondition, "already exists"},
		{[]string{"a", "--new", "x"}, core.ExitPrecondition, "already exists"},
		{[]string{"empty", "--new", ""}, core.ExitOK, "0 lines"},
		{[]string{"x", "--new", "x", "--old", "y"}, core.ExitUsage, "cannot be combined"},
		{[]string{"x"}, core.ExitUsage, "missing --new"},
	} {
		out := testutil.Exec(t, reg, dir, append([]string{"edit", "--create"}, c.args...)...)
		if out.Code != c.code || !strings.Contains(out.Stdout+out.Stderr, c.want) {
			t.Errorf("%q: exit %d, want %d with %q:\n%s%s", c.args, out.Code, c.code, c.want, out.Stdout, out.Stderr)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "a/b/new.md")); err != nil || string(b) != "# Note\ntext\n" {
		t.Errorf("content %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("a refused call made a file")
	}
}

// link/.. is the folder that holds the target of the link: the new file and the
// folders on the way to it belong there.
func TestCreateUpFromALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path, too")
	}
	dir := t.TempDir()
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "other", "sub"), 0o755), os.Mkdir(filepath.Join(dir, "ws"), 0o755),
		os.Symlink("../other/sub", filepath.Join(dir, "ws", "link"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"n.txt", "new/n.txt", "patch.txt", "patch/n.txt"} {
		p := filepath.Join(dir, "ws", "link") + "/../" + name
		args := []string{"edit", p, "--create", "--new", "text"}
		if strings.HasPrefix(name, "patch") {
			args = []string{"edit", "--edits", "@@@ create " + p + "\ntext"}
		}
		if o := testutil.Exec(t, app.Registry(), "", args...); o.Code != core.ExitOK {
			t.Errorf("%s: exit %d: %s", name, o.Code, o.Stderr)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "other", name)); err != nil || strings.TrimSpace(string(b)) != "text" {
			t.Errorf("%s: %q, %v", name, b, err)
		}
		if o := testutil.Exec(t, app.Registry(), "", args...); o.Code != core.ExitPrecondition || !strings.Contains(o.Stderr, "already exists") {
			t.Errorf("%s once more: exit %d: %s", name, o.Code, o.Stderr)
		}
	}
	if left, err := os.ReadDir(filepath.Join(dir, "ws")); err != nil || len(left) != 1 {
		t.Errorf("beside the link: %v, %v", left, err)
	}
}

// Where nope does not exist, nope/.. is no folder. A call that fails makes none.
func TestCreateUpFromNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	dir := t.TempDir()
	for _, name := range []string{"nope/../n.txt", "nope/../new/n.txt", "a/../../n.txt", "n.txt/", "q/n.txt/", "q/r/..", "q/r/.",
		strings.Repeat("n/", 5000) + "n.txt", strings.Repeat("n/", 5000) + "../../n.txt"} {
		args := []string{"edit", dir + "/" + name, "--create", "--new", "text"}
		free, held := core.Exec(t.Context(), app.Registry(), args, core.Env{}), testutil.Exec(t, app.Registry(), "", args...)
		if free.Code == core.ExitOK || held.Code != free.Code || held.Stderr != free.Stderr {
			t.Errorf("%s: exit %d: %s\nheld: exit %d: %s", name, free.Code, free.Stderr, held.Code, held.Stderr)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("%s: left behind %v, %v", name, left, err)
		}
	}
}

// A name that ends with a slash is that of a folder, which edit does not make.
func TestCreateNamedAsAFolder(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"edit", "n.txt/", "--create", "--new", "x"}, {"edit", "new/n.txt/", "--create", "--new", "x", "--dry-run"}} {
		if o := testutil.Exec(t, app.Registry(), dir, args...); o.Code != core.ExitNotFound || !strings.Contains(o.Stderr, "is a directory") {
			t.Errorf("%q: exit %d: %s", args, o.Code, o.Stderr)
		}
	}
}

// A name can be empty, and the working folder of another program can be gone.
func TestCreateWithoutAName(t *testing.T) {
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "gone", "too")} {
		if o := core.Exec(t.Context(), app.Registry(), []string{"edit", "", "--create", "--new", "x", "--dry-run"}, core.Env{Dir: dir}); o.Code == core.ExitInternal {
			t.Errorf("in %s: exit %d: %s", dir, o.Code, o.Stderr)
		}
	}
}

// Of several agents making the same file at once, exactly one succeeds.
func TestCreateConcurrent(t *testing.T) {
	reg, dir := app.Registry(), t.TempDir()
	codes := make(chan int)
	for range 8 {
		go func() {
			codes <- core.Exec(context.Background(), reg, []string{"edit", "n.md", "--create", "--new", "x"}, core.Env{Dir: dir}).Code
		}()
	}
	ok := 0
	for range 8 {
		switch c := <-codes; c {
		case core.ExitOK:
			ok++
		case core.ExitPrecondition:
		default:
			t.Errorf("exit %d", c)
		}
	}
	if ok != 1 {
		t.Errorf("%d calls made the file, want 1", ok)
	}
}

// A wrong or missing key must not be read as an empty text: that deletes code.
func TestEditsKeys(t *testing.T) {
	reg, dir := app.Registry(), t.TempDir()
	p := filepath.Join(dir, "f.txt")
	const text = "one\nkeep me\n"
	for _, c := range []struct {
		name, edits string
		code        int
		want        string // in the output, or the new content for exit 0
	}{
		{"both keys", `[{"old":"keep me","new":"better"}]`, core.ExitOK, "one\nbetter\n"},
		{"empty new deletes", `[{"old":"keep me\n","new":""}]`, core.ExitOK, "one\n"},
		{"all", `[{"old":"e","new":"E","all":true}]`, core.ExitOK, "onE\nkEEp mE\n"},
		{"wrapped", `{"edits":[{"old":"one","new":"1"}]}`, core.ExitOK, "1\nkeep me\n"},
		{"other tool's names", `[{"old_string":"keep me","new_string":"better"}]`, core.ExitUsage, "unknown key"},
		{"wrong key for new", `[{"old":"keep me","new_string":"better"}]`, core.ExitUsage, `"new_string"`},
		{"no new", `[{"old":"keep me"}]`, core.ExitUsage, `no "new"`},
		{"no old", `[{"new":"x"}]`, core.ExitUsage, `no "old"`},
		{"null new", `[{"old":"keep me","new":null}]`, core.ExitUsage, `no "new"`},
		{"second edit", `[{"old":"one","new":"1"},{"old":"keep me","neww":"x"}]`, core.ExitUsage, "edit 2"},
		{"wrapped wrong key", `{"edits":[{"old":"keep me","text":"x"}]}`, core.ExitUsage, `"text"`},
		{"wrong wrapper", `{"changes":[{"old":"keep me","new":"x"}]}`, core.ExitUsage, `"changes"`},
		{"one object", `{"old":"keep me","new":"x"}`, core.ExitUsage, "JSON array"},
		{"text after", `[{"old":"keep me","new":"x"}] tail`, core.ExitUsage, "bad edits JSON"},
		{"wrong type", `[{"old":"keep me","new":3}]`, core.ExitUsage, "bad edits JSON"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			o := testutil.Exec(t, reg, dir, "edit", "f.txt", "--edits", c.edits)
			if o.Code != c.code {
				t.Errorf("exit %d, want %d:\n%s%s", o.Code, c.code, o.Stdout, o.Stderr)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if c.code == core.ExitOK {
				if string(b) != c.want {
					t.Errorf("content %q, want %q", b, c.want)
				}
				return
			}
			if string(b) != text {
				t.Errorf("a refused call wrote %q", b)
			}
			if !strings.Contains(o.Stderr, c.want) {
				t.Errorf("the error does not say %s:\n%s", c.want, o.Stderr)
			}
		})
	}
}

// New lines in a file with Windows line endings get them, too.
func TestCRLF(t *testing.T) {
	for _, c := range []struct{ content, old, nw, want string }{
		{"a\r\nb\r\n", "b", "b1\nb2", "a\r\nb1\r\nb2\r\n"},
		{"a\r\nb\r\n", "a\nb", "x\ny", "x\r\ny\r\n"},
		{"a\r\nb\r\n", "b", "b1\r\nb2", "a\r\nb1\r\nb2\r\n"},
		{"a\r\nb\n", "b", "b1\nb2", "a\r\nb1\nb2\n"}, // mixed: as given
		{"a\nb\n", "b", "b1\nb2", "a\nb1\nb2\n"},
	} {
		got, _, err := edit.Apply("f", c.content, []edit.Edit{{Old: c.old, New: c.nw}})
		if err != nil || got != c.want {
			t.Errorf("%q: %q -> %q gives %q, want %q (%v)", c.content, c.old, c.nw, got, c.want, err)
		}
	}
}

// What an edit does to a read-only file and to hard links is said.
func TestFileNotes(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs permissions that hold")
	}
	const patch = "@@@ file ro.txt\n@@@ old\none\n@@@ new\ntwo\n@@@ file a.txt\n@@@ old\none\n@@@ new\ntwo\n"
	for name, calls := range map[string][][]string{
		"one":     {{"edit", "ro.txt", "--old", "one", "--new", "two"}, {"edit", "a.txt", "--old", "one", "--new", "two"}},
		"several": {{"edit", "--edits", patch}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for f, mode := range map[string]os.FileMode{"ro.txt": 0o444, "a.txt": 0o644} {
				if err := os.WriteFile(filepath.Join(dir, f), []byte("one\n"), mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Link(filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")); err != nil {
				t.Fatal(err)
			}
			out := ""
			for _, args := range calls {
				o := testutil.Exec(t, app.Registry(), dir, args...)
				out += o.Stdout + o.Stderr
			}
			for _, want := range []string{"ro.txt is read-only", "a.txt is one of 2 hard links"} {
				if strings.Count(out, want) != 1 {
					t.Errorf("want %q once:\n%s", want, out)
				}
			}
			for f, want := range map[string]string{"ro.txt": "two\n", "a.txt": "two\n", "b.txt": "one\n"} {
				if b, err := os.ReadFile(filepath.Join(dir, f)); err != nil || string(b) != want {
					t.Errorf("%s: %q (%v)", f, b, err)
				}
			}
		})
	}
}

func TestFileNotesInJSON(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs permissions that hold")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "ro.txt")
	if err := os.WriteFile(p, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o555|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"edit", "ro.txt", "--old", "one", "--new", "two", "--json", "--dry-run"},
		{"edit", "ro.txt", "--old", "one", "--new", "two", "--json"},
	} {
		o := testutil.Exec(t, app.Registry(), dir, args...)
		if !strings.Contains(o.Stdout, `"notes":["ro.txt is read-only`) || !strings.Contains(o.Stdout, "setuid") {
			t.Errorf("%v:\n%s%s", args, o.Stdout, o.Stderr)
		}
	}
}
