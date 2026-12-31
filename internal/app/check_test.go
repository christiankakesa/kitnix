// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// Whoever is asked before a call sees all that it will touch, and when the answer is
// no, nothing happens.
func TestCheckSeesAndRefuses(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "ws")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ws/a.txt": "one\n", "ws/sub/b.txt": "one\n", "ws/old.txt": "one\n", "out.txt": "one\n"}
	for f, text := range files {
		if err := os.WriteFile(filepath.Join(root, f), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	links := os.Symlink(filepath.Join("..", "out.txt"), filepath.Join(dir, "leads.txt"))
	const patch = "@@@ file a.txt\n@@@ old\none\n@@@ new\ntwo\n@@@ create new/n.txt\ntext\n@@@ file ../out.txt\n@@@ old\none\n@@@ new\ntwo\n"
	for _, tt := range []struct {
		name  string
		args  []string
		stdin string
		want  []string // r: read, w: write, a slash at the end: with its content; from root
	}{
		{"read", []string{"read", "a.txt", "../out.txt"}, "", []string{"r ws/a.txt", "r out.txt"}},
		{"read_absolute", []string{"read", filepath.Join(root, "out.txt")}, "", []string{"r out.txt"}},
		{"read_link_that_leads_out", []string{"read", "leads.txt"}, "", []string{"r out.txt"}},
		{"read_folder", []string{"read", "sub"}, "", []string{"r ws/sub"}},
		{"search_the_folder", []string{"search", "one"}, "", []string{"r ws/"}},
		{"search_a_folder_a_file_and_stdin", []string{"search", "one", "sub", "-", "a.txt"}, "one", []string{"r ws/sub/", "r ws/a.txt"}},
		{"search_up", []string{"search", "one", ".."}, "", []string{"r ./"}},
		{"tree_the_folder", []string{"tree"}, "", []string{"r ws/"}},
		{"tree_several", []string{"tree", "sub", ""}, "", []string{"r ws/sub/", "r ws/"}},
		{"symbols_the_folder", []string{"symbols"}, "", []string{"r ws/"}},
		{"symbols_several", []string{"symbols", "sub", "a.txt", ""}, "", []string{"r ws/sub/", "r ws/a.txt", "r ws/"}},
		{"symbols_up", []string{"symbols", "../out.txt", "-k", "function"}, "", []string{"r out.txt"}},
		{"json", []string{"json", "a.txt"}, "", []string{"r ws/a.txt"}},
		{"json_with_files", []string{"json", "a.txt", "--with", "p=../out.txt", "--with", "$q=sub/b.txt", ".", "--arg", "x=old.txt"}, "", []string{"r ws/a.txt", "r out.txt", "r ws/sub/b.txt"}},
		{"json_stdin_with_a_file", []string{"json", "-", ".", "--with", "p=a.txt"}, "1", []string{"r ws/a.txt"}},
		{"json_with_no_file", []string{"json", "a.txt", ".", "--with", "p", "--with", "q=", "--with", "r=-"}, "", []string{"r ws/a.txt"}},
		{"yaml", []string{"yaml", "../out.txt", ".", "--with", "p=a.txt"}, "", []string{"r out.txt", "r ws/a.txt"}},
		{"csv", []string{"csv", "sub/b.txt", ".", "--with", "p=a=b.txt"}, "", []string{"r ws/sub/b.txt", "r ws/a=b.txt"}},
		{"csv_stdin", []string{"csv", "-"}, "a,b\n", nil},
		{"pdf_text", []string{"pdf", "text", "../out.txt"}, "", []string{"r out.txt"}},
		{"pdf_info", []string{"pdf", "info", "sub/b.txt"}, "", []string{"r ws/sub/b.txt"}},
		{"img_info_folders", []string{"img", "info", "sub", "../out.txt", "."}, "", []string{"r ws/sub/", "r out.txt", "r ws/"}},
		{"img_resize", []string{"img", "resize", "a.txt", "--max", "9", "-o", "../new.png"}, "", []string{"r ws/a.txt", "w new.png"}},
		{"img_stack", []string{"img", "stack", "a.txt", "../out.txt", "-o", "sub/b.txt"}, "", []string{"r ws/a.txt", "r out.txt", "w ws/sub/b.txt"}},
		{"img_compare", []string{"img", "compare", "a.txt", "old.txt"}, "", []string{"r ws/a.txt", "r ws/old.txt"}},
		{"img_sample", []string{"img", "sample", "../out.txt", "--at", "1,1"}, "", []string{"r out.txt"}},
		{"svg", []string{"svg", "render", "a.txt", "../out.txt"}, "", []string{"r ws/a.txt", "w ws/a.png", "r out.txt", "w out.png"}},
		{"svg_out", []string{"svg", "render", "a.txt", "-o", "../x.png"}, "", []string{"r ws/a.txt", "w x.png"}},
		{"psd_info", []string{"psd", "info", "../out.txt"}, "", []string{"r out.txt"}},
		{"psd_export", []string{"psd", "export", "a.txt", "-o", "../x.png"}, "", []string{"r ws/a.txt", "w x.png"}},
		{"psd_cut", []string{"psd", "cut", "a.txt", "--guide", "../out.txt", "--part", " head = old.txt ", "--part", "tail=#FF0000", "--part", "x=", "--preview", "look.png", "-o", "../parts"}, "",
			[]string{"r ws/a.txt", "r out.txt", "r ws/old.txt", "w parts/", "w ws/look.png"}},
		{"psd_write", []string{"psd", "write", "new.psd", "a.txt", "../out.txt"}, "", []string{"w ws/new.psd", "r ws/a.txt", "r out.txt"}},
		{"diff_files", []string{"diff", "a.txt", "sub/b.txt"}, "", []string{"r ws/a.txt", "r ws/sub/b.txt"}},
		{"diff_stdin", []string{"diff", "-", "a.txt"}, "one", []string{"r ws/a.txt"}},
		{"diff_folders", []string{"diff", "sub", ".."}, "", []string{"r ws/sub/", "r ./"}},
		{"edit", []string{"edit", "a.txt", "--old", "one", "--new", "two"}, "", []string{"w ws/a.txt"}},
		{"edit_dry_run", []string{"edit", "a.txt", "--old", "one", "--new", "two", "--dry-run"}, "", []string{"r ws/a.txt"}},
		{"edit_from_files", []string{"edit", "a.txt", "--old-file", "old.txt", "--new-file", "sub/b.txt"}, "", []string{"w ws/a.txt", "r ws/old.txt", "r ws/sub/b.txt"}},
		{"edit_create", []string{"edit", "new/n.txt", "--create", "--new", "text"}, "", []string{"w ws/new/n.txt"}},
		{"edit_list", []string{"edit", "a.txt", "--edits", `[{"old":"one","new":"two"}]`}, "", []string{"w ws/a.txt"}},
		{"edit_many", []string{"edit", "--edits", patch}, "", []string{"w ws/a.txt", "w ws/new/n.txt", "w out.txt"}},
		{"edit_many_from_stdin", []string{"edit", "--stdin"}, patch, []string{"w ws/a.txt", "w ws/new/n.txt", "w out.txt"}},
		{"edit_that_is_not_understood", []string{"edit", "--edits", "@@@ file a.txt\nno marker\n"}, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if links != nil && tt.name == "read_link_that_leads_out" {
				t.Skip("no symbolic links here:", links)
			}
			var got []string
			asked := 0
			check := func(_ context.Context, g *gate.Gate) error {
				asked++
				for _, a := range g.Accesses() {
					rel, err := filepath.Rel(root, a.Target)
					if err != nil {
						t.Error(err)
					}
					s := map[gate.Kind]string{gate.Read: "r ", gate.Write: "w "}[a.Kind] + filepath.ToSlash(rel)
					if a.Tree {
						s += "/"
					}
					if inside := rel == "ws" || strings.HasPrefix(rel, "ws"+string(filepath.Separator)); a.Inside != inside {
						t.Errorf("%s: inside %v", s, a.Inside)
					}
					got = append(got, s)
				}
				return errors.New("the user said no")
			}
			o := core.Exec(t.Context(), app.Registry(), tt.args, core.Env{Dir: dir, Stdin: strings.NewReader(tt.stdin), Check: check})
			if asked != 1 || !slices.Equal(got, tt.want) {
				t.Errorf("asked %d times, for %q; want once, for %q", asked, got, tt.want)
			}
			if o.Code != core.ExitPrecondition || o.Stderr != "error: the user said no\n" || o.Stdout != "" {
				t.Errorf("exit %d, %q, %q", o.Code, o.Stdout, o.Stderr)
			}
		})
	}
	for f, want := range files {
		if b, err := os.ReadFile(filepath.Join(root, f)); err != nil || string(b) != want {
			t.Errorf("%s was changed: %q, %v", f, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "new")); err == nil {
		t.Error("a folder was made")
	}
}

// What is said before the call is what it does: nothing else is made, read or named,
// however the paths are written.
func TestCheckHoldsTheCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	type call struct {
		name     string
		args     func(root string) []string
		told     []string // the targets, from root; + for one that is inside
		code     int
		has, not string // in the output
		made     []string
	}
	const m = "out/not-there/"
	for _, tt := range []call{
		{"edit_makes_no_folder_before_dots", func(root string) []string {
			return []string{"edit", root + "/out/planted/deep/../../../ws/n.txt", "--create", "--new", "x"}
		}, []string{"ws/n.txt"}, core.ExitNotFound, "no such file", "", nil},
		{"edit_up_from_nothing_says_what_is_missing", func(root string) []string {
			return []string{"edit", root + "/ws/nope/../a.txt", "--old", "text", "--new", "x"}
		}, []string{"ws/a.txt"}, core.ExitNotFound, "no such file", "", nil},
		{"edit_link_to_nothing_that_comes_alive", func(string) []string {
			return []string{"edit", "--edits", "@@@ create ../out/not-there/n.txt\nn\n@@@ create to-nothing/m.txt\nm\n"}
		}, []string{m + "n.txt", m + "m.txt"}, core.ExitOK, "", "", []string{"out/not-there", m + "m.txt", m + "n.txt"}},
		{"diff_up_from_a_link", func(root string) []string {
			return []string{"diff", root + "/ws/to-inner/..", root + "/other", "--json"}
		},
			[]string{"out", "other"}, core.ExitNoMatch, "x.txt", "b.txt", nil},
		// The names of the parts are put to the folder by the text, so that is the one to tell.
		{"psd_cut_folder_by_its_text", func(root string) []string {
			return []string{"psd", "cut", "a.txt", "--guide", "a.txt", "-o", root + "/ws/to-inner/../parts"}
		}, []string{"+ws/a.txt", "+ws/parts"}, core.ExitPrecondition, "not a PSD", "", nil},
		{"psd_cut_of_nothing", func(string) []string { return []string{"psd", "cut", "", "--guide", "a.txt", "-o", "parts"} },
			[]string{"+ws", "+ws/a.txt", "+ws/parts"}, core.ExitNotFound, "is a directory", "", nil},
		{"read_names_nothing_outside", func(string) []string { return []string{"read", "../out/secre.txt"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"read_names_what_is_inside", func(string) []string { return []string{"read", "a.tx"} },
			[]string{"+ws/a.tx"}, core.ExitNotFound, "did you mean a.txt?", "", nil},
		{"search_names_nothing_outside", func(string) []string { return []string{"search", "x", "../out/secre.txt"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"tree_names_nothing_outside", func(string) []string { return []string{"tree", "../out/inne"} },
			[]string{"out/inne"}, core.ExitNotFound, "no such file", "inner", nil},
		{"symbols_names_nothing_outside", func(string) []string { return []string{"symbols", "../out/secre.txt"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"json_names_nothing_outside", func(string) []string { return []string{"json", "../out/secre.txt"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"yaml_with_names_nothing_outside", func(string) []string { return []string{"yaml", "a.txt", ".", "--with", "p=../out/secre.txt"} },
			[]string{"+ws/a.txt", "out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"yaml_file_outside", func(string) []string { return []string{"yaml", "to-inner/key.txt", "."} },
			[]string{"out/inner/key.txt"}, core.ExitOK, "text of out/inner/key.txt", "", nil},
		{"pdf_names_nothing_outside", func(string) []string { return []string{"pdf", "text", "../out/secre.txt"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
		{"edit_names_nothing_outside", func(string) []string { return []string{"edit", "../out/secre.txt", "--old", "a", "--new", "b"} },
			[]string{"out/secre.txt"}, core.ExitNotFound, "no such file", "secret", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"ws/a.txt", "ws/sub/b.txt", "out/secret.txt", "out/inner/key.txt", "out/sub/x.txt", "other/sub/y.txt"} {
				p := filepath.Join(root, f)
				if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte("text of "+f+"\n"), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			if err := errors.Join(os.Symlink("../out/inner", root+"/ws/to-inner"), os.Symlink("../out/not-there", root+"/ws/to-nothing")); err != nil {
				t.Skip("no symbolic links here:", err)
			}
			before := below(t, root)
			var told []string
			o := core.Exec(t.Context(), app.Registry(), tt.args(root), core.Env{Dir: root + "/ws", Check: func(_ context.Context, g *gate.Gate) error {
				for _, a := range g.Accesses() {
					inside := map[bool]string{true: "+"}[a.Inside]
					told = append(told, inside+strings.TrimPrefix(a.Target, root+"/"))
				}
				return nil
			}})
			if !slices.Equal(told, tt.told) {
				t.Errorf("told %q, want %q", told, tt.told)
			}
			out := o.Stdout + o.Stderr
			if o.Code != tt.code || !strings.Contains(out, tt.has) || tt.not != "" && strings.Contains(strings.ReplaceAll(out, "secre.txt", ""), tt.not) {
				t.Errorf("exit %d, want %d with %q and without %q:\n%s", o.Code, tt.code, tt.has, tt.not, out)
			}
			made := slices.DeleteFunc(below(t, root), func(p string) bool { return slices.Contains(before, p) })
			if !slices.Equal(made, tt.made) {
				t.Errorf("made %q, want %q", made, tt.made)
			}
		})
	}
}

// A model can write a path of any length. No command may take long over it, and least of
// all before the host is asked: nothing could stop it then.
func TestPathOfAnyLength(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{strings.Repeat("n/", 1e6) + "x", strings.Repeat("n/", 1e6) + "../../x", dir + strings.Repeat("/.", 1e6) + "/a.txt"} {
		for _, args := range [][]string{
			{"read", p}, {"search", "text", p}, {"tree", p}, {"symbols", p}, {"run", p}, {"run", "--cwd", p, "x"}, {"run", "--save", p, "nosuch"}, {"diff", p, "a.txt"}, {"edit", p, "--old", "text", "--new", "x"},
			{"edit", p, "--create", "--new", "x"}, {"edit", "--edits", "@@@ create " + p + "/new\nx"}, {"edit", "a.txt", "--old-file", p, "--new", "x"},
		} {
			var codes [2]int
			for i, env := range []core.Env{{Dir: dir}, {Dir: dir, Check: func(context.Context, *gate.Gate) error { return nil }}} {
				start := time.Now()
				codes[i] = core.Exec(t.Context(), app.Registry(), args, env).Code
				if d := time.Since(start); d > 5*time.Second {
					t.Errorf("%s with %.20s… and %d bytes, held %v: %v", args[0], p, len(p), i == 1, d)
				}
			}
			if codes[0] != codes[1] {
				t.Errorf("%s with %.20s…: exit %d, and held to it %d", args[0], p, codes[0], codes[1])
			}
		}
	}
}

// A call that is over before it begins is not asked about, and does nothing.
func TestOverBeforeTheCheck(t *testing.T) {
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	late, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for ctx, code := range map[context.Context]int{cancelled: core.ExitFailed, late: core.ExitTimeout} {
		dir := t.TempDir()
		env := core.Env{Dir: dir, Check: func(context.Context, *gate.Gate) error { t.Error("asked"); return nil }}
		if o := core.Exec(ctx, app.Registry(), []string{"edit", "n.txt", "--create", "--new", "x"}, env); o.Code != code || !strings.Contains(o.Stderr, "stopped before the") {
			t.Errorf("exit %d, %s", o.Code, o.Stderr)
		}
		if made := below(t, dir); len(made) > 1 {
			t.Errorf("left behind: %q", made)
		}
	}
}

// below lists all paths in a folder.
func below(t *testing.T, root string) (list []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		list = append(list, strings.TrimPrefix(p, root+string(filepath.Separator)))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// A command that does not say what it touches is not run for someone who asks.
func TestCheckNeedsADeclaration(t *testing.T) {
	ran := false
	c := &core.Command{Name: "t", Run: func(context.Context, *core.Input) (*core.Result, error) { ran = true; return nil, nil }} //nolint:nilnil // an empty result
	check := func(context.Context, *gate.Gate) error { return nil }
	if o := core.Exec(t.Context(), core.NewRegistry(c), []string{"t"}, core.Env{Check: check}); o.Code != core.ExitInternal || ran || !strings.Contains(o.Stderr, "does not say what it touches") {
		t.Errorf("exit %d, ran %v: %s", o.Code, ran, o.Stderr)
	}
	if o := core.Exec(t.Context(), core.NewRegistry(c), []string{"t"}, core.Env{}); o.Code != core.ExitOK || !ran {
		t.Errorf("without a check: exit %d, ran %v: %s", o.Code, ran, o.Stderr)
	}
}

// breaks gives a text, then an error, and after that nothing: whoever goes on reading
// takes the text for all there is.
type breaks struct {
	text io.Reader
	said bool
}

func (b *breaks) Read(p []byte) (int, error) {
	n, err := b.text.Read(p)
	if errors.Is(err, io.EOF) && !b.said {
		b.said = true
		err = errors.New("the pipe broke")
	}
	return n, err
}

// The edits on stdin are read before the check and again by the command: it gets the
// same, and where reading fails, the same error instead of the part before it.
func TestCheckLeavesStdin(t *testing.T) {
	dir := testutil.Sample(t)
	allow := func(context.Context, *gate.Gate) error { return nil }
	run := func(stdin io.Reader, check func(context.Context, *gate.Gate) error) core.Outcome {
		return core.Exec(t.Context(), app.Registry(), []string{"edit", "--stdin", "--dry-run"}, core.Env{Dir: dir, Stdin: stdin, Check: check})
	}
	first := "@@@ file main.go\n@@@ old\npackage main\n@@@ new\npackage app\n"
	cut := func() io.Reader { return &breaks{text: strings.NewReader(first)} }
	large := func() io.Reader { return strings.NewReader(first + strings.Repeat("x", 17<<20)) }
	for name, stdin := range map[string]func() io.Reader{"all of it": func() io.Reader { return strings.NewReader(first) }, "a part": cut, "too much": large} {
		free, held := run(stdin(), nil), run(stdin(), allow)
		if free.Stdout != held.Stdout || free.Stderr != held.Stderr || free.Code != held.Code {
			t.Errorf("%s: exit %d, %s%s\nwith a check: exit %d, %s%s", name, free.Code, free.Stdout, free.Stderr, held.Code, held.Stdout, held.Stderr)
		}
		if (free.Code == core.ExitOK) != (name == "all of it") {
			t.Errorf("%s: exit %d", name, free.Code)
		}
	}
}
