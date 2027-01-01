// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/kap"
	"github.com/christiankakesa/kitnix/kap/files"
	"github.com/christiankakesa/kitnix/kap/symbols"
)

func all(context.Context, kap.Call) error { return nil }

// box has all tools. A test that wants to see the check gives its own.
func box(t testing.TB, dir string, check func(context.Context, kap.Call) error) *kap.Box {
	t.Helper()
	b, err := kap.New(kap.Options{Dir: dir, Check: check}, files.All(), symbols.All())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// workspace is a folder ws with files, beside a folder out that a call must not get to without
// a question. Its path has no links.
func workspace(t testing.TB) (root, ws string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"ws/a.go": "package a\n\n// TODO: more\nfunc A() {}\n", "ws/sub/b.txt": "TODO b\n",
		"out/secret.txt": "TODO secret\n"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, "ws")
}

func TestNewErrors(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	for name, tt := range map[string]struct {
		o       kap.Options
		aspects []kap.Aspect
		want    string
	}{
		"no folder":      {kap.Options{}, []kap.Aspect{files.All()}, "Dir is empty"},
		"missing folder": {kap.Options{Dir: ws + "/nope"}, []kap.Aspect{files.All()}, "nope"},
		"a file":         {kap.Options{Dir: ws + "/a.go"}, []kap.Aspect{files.All()}, "is not a folder"},
		"limit":          {kap.Options{Dir: ws, Limit: -1}, []kap.Aspect{files.All()}, "Limit is negative"},
		"memory":         {kap.Options{Dir: ws, MaxMemory: -1}, []kap.Aspect{files.All()}, "MaxMemory is negative"},
		"no aspect":      {kap.Options{Dir: ws}, nil, "no tools"},
		"empty aspect":   {kap.Options{Dir: ws}, []kap.Aspect{{}}, "no tools"},
		"zero byte":      {kap.Options{Dir: ws, Env: []string{"A=1", "B=2\x003"}}, []kap.Aspect{files.All()}, "Env: number 1 has a zero byte"},
		"no equals sign": {kap.Options{Dir: ws, Env: []string{"A=1", "B"}}, []kap.Aspect{files.All()}, "Env: number 1 has no ="},
		"no log folder":  {kap.Options{Dir: ws, LogDir: ws + "/nope"}, []kap.Aspect{files.All()}, "LogDir"},
		"logs in a file": {kap.Options{Dir: ws, LogDir: ws + "/a.go"}, []kap.Aspect{files.All()}, "LogDir: " + filepath.Join(ws, "a.go") + " is not a folder"},
		"twice":          {kap.Options{Dir: ws}, []kap.Aspect{files.All(), files.All()}, "two aspects have the tool read"},
	} {
		if b, err := kap.New(tt.o, tt.aspects...); err == nil || b != nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", name, err, tt.want)
		}
	}
}

// What the check of a host is told, and that a call which it refuses touches nothing.
func TestCheck(t *testing.T) {
	t.Parallel()
	const edit = `{"file": %q, "old": "TODO", "new": "DONE"}`
	for name, tt := range map[string]struct {
		tool, args string // %s is the root
		want       string // the accesses: kind, target from the root, tree and inside
		given      string
	}{
		"file":           {"read", `{"file": "a.go"}`, "read ws/a.go inside", "a.go"},
		"up":             {"read", `{"file": "../out/secret.txt"}`, "read out/secret.txt", "../out/secret.txt"},
		"absolute":       {"read", `{"file": "%s/out/secret.txt"}`, "read out/secret.txt", ""},
		"absolute_in":    {"read", `{"file": "%s/ws/a.go"}`, "read ws/a.go inside", ""},
		"link":           {"read", `{"file": "link.txt"}`, "read out/secret.txt", "link.txt"},
		"missing":        {"read", `{"file": "../out/none.txt"}`, "read out/none.txt", "../out/none.txt"},
		"folder":         {"search", `{"pattern": "TODO"}`, "read ws tree inside", "."},
		"folder_out":     {"search", `{"pattern": "TODO", "path": ["sub", "../out"]}`, "read ws/sub tree inside, read out tree", "sub"},
		"tree":           {"tree", `{"path": ".."}`, "read . tree", ".."},
		"symbols":        {"symbols", `{"path": "a.go"}`, "read ws/a.go inside", "a.go"},
		"diff":           {"diff", `{"a": "a.go", "b": "link.txt"}`, "read ws/a.go inside, read out/secret.txt", "a.go"},
		"edit":           {"edit", fmt.Sprintf(edit, "a.go"), "write ws/a.go inside", "a.go"},
		"edit_link":      {"edit", fmt.Sprintf(edit, "link.txt"), "write out/secret.txt", "link.txt"},
		"edit_new":       {"edit", `{"file": "new/n.txt", "create": true, "new": "x"}`, "write ws/new/n.txt inside", "new/n.txt"},
		"edit_dry_run":   {"edit", `{"file": "a.go", "old": "TODO", "new": "DONE", "dry_run": true}`, "read ws/a.go inside", "a.go"},
		"edit_from_file": {"edit", `{"file": "a.go", "old": "TODO", "new_file": "../out/secret.txt"}`, "write ws/a.go inside, read out/secret.txt", "a.go"},
		"edit_patch": {"edit", `{"edits": "@@@ file a.go\n@@@ old\n// TODO: more\n@@@ new\n@@@ file ../out/secret.txt\n@@@ old\nTODO secret\n@@@ new\n"}`,
			"write ws/a.go inside, write out/secret.txt", "a.go"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, ws := workspace(t)
			if strings.Contains(tt.args, "link.txt") {
				if err := os.Symlink(filepath.Join(root, "out", "secret.txt"), filepath.Join(ws, "link.txt")); err != nil {
					t.Skip("no symbolic links here:", err)
				}
			}
			args := strings.ReplaceAll(tt.args, "%s", filepath.ToSlash(root))
			before := contents(t, root)
			var calls []kap.Call
			res := box(t, ws, func(_ context.Context, c kap.Call) error {
				calls = append(calls, c)
				return errors.New("ask the person first")
			}).Do(t.Context(), tt.tool, []byte(args))
			if want := "error: ask the person first\n"; res.Exit != 4 || res.Text != want {
				t.Errorf("exit %d: %q, want 4: %q", res.Exit, res.Text, want)
			}
			if after := contents(t, root); after != before {
				t.Errorf("a refused call changed files:\n%s\nbefore:\n%s", after, before)
			}
			if len(calls) != 1 || calls[0].Name != tt.tool || string(calls[0].Args) != args {
				t.Fatalf("the check got %+v", calls)
			}
			var got []string
			for _, a := range calls[0].Access {
				rel, err := filepath.Rel(root, a.Target)
				if err != nil || !filepath.IsAbs(a.Target) {
					t.Errorf("target %q: %v", a.Target, err)
				}
				s := string(a.Kind) + " " + filepath.ToSlash(rel)
				if a.Tree {
					s += " tree"
				}
				if a.Inside {
					s += " inside"
				}
				got = append(got, s)
			}
			if s := strings.Join(got, ", "); s != tt.want {
				t.Errorf("accesses: %s, want %s", s, tt.want)
			}
			if g := calls[0].Access[0].Given; tt.given != "" && g != tt.given {
				t.Errorf("given: %q, want %q", g, tt.given)
			}
		})
	}
}

// contents has the names and texts of all files.
func contents(t testing.TB, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		fmt.Fprintln(&b, p)
		if err == nil && d.Type().IsRegular() {
			text, err := os.ReadFile(p)
			fmt.Fprintf(&b, "%q %v\n", text, err)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A host that gives no check has tools that can only read, and only in the folder.
func TestWithoutACheck(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	links := os.Symlink("../out/secret.txt", filepath.Join(ws, "link.txt")) == nil
	b, before := box(t, ws, nil), contents(t, root)
	for args, want := range map[[2]string]string{
		{"read", `{"file": "a.go"}`}:                                       "",
		{"search", `{"pattern": "TODO"}`}:                                  "",
		{"tree", ""}:                                                       "",
		{"diff", `{"a": "a.go", "b": "sub/b.txt"}`}:                        "",
		{"read", `{"file": "../out/secret.txt"}`}:                          "../out/secret.txt is not in it",
		{"read", `{"file": ["a.go", "link.txt"]}`}:                         "link.txt is not in it",
		{"search", `{"pattern": "TODO", "path": ".."}`}:                    ".. is not in it",
		{"edit", `{"file": "a.go", "old": "TODO", "new": "DONE"}`}:         "does not allow edit to change files: a.go",
		{"edit", `{"file": "new.go", "create": true, "new": "package n"}`}: "does not allow edit to change files: new.go",
	} {
		if strings.Contains(args[1], "link.txt") && !links {
			continue
		}
		res := b.Do(t.Context(), args[0], []byte(args[1]))
		if want == "" && res.Exit > 1 || want != "" && (res.Exit != 4 || !strings.Contains(res.Text, want)) {
			t.Errorf("%s: exit %d, %q, want %q", args, res.Exit, res.Text, want)
		}
		if strings.Contains(res.Text, "TODO secret") {
			t.Errorf("%s shows a file from outside: %s", args, res.Text)
		}
	}
	if after := contents(t, root); after != before {
		t.Errorf("files have changed:\n%s", after)
	}
}

// The check of a host can fail, wait, or change what it is given.
func TestOddChecks(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	args := []byte(`{"file": "a.go"}`)

	res := box(t, ws, func(context.Context, kap.Call) error { panic("oops") }).Do(t.Context(), "read", args)
	if want := "error: this program could not check the call: oops\n"; res.Exit != 4 || res.Text != want {
		t.Errorf("a panic: exit %d, %q", res.Exit, res.Text)
	}

	change := []byte(`{"file": "a.go", "old": "TODO", "new": "DONE"}`)
	ctx, cancel := context.WithCancel(t.Context())
	res = box(t, ws, func(context.Context, kap.Call) error { cancel(); return nil }).Do(ctx, "edit", change)
	if text, err := os.ReadFile(filepath.Join(ws, "a.go")); err != nil || res.Exit != 7 || !strings.Contains(string(text), "TODO") {
		t.Errorf("a call that ended while the check waited: exit %d, %q; the file has %q, %v", res.Exit, res.Text, text, err)
	}

	// The same for a check that says so, and for one that says something else.
	for _, says := range []error{nil, context.DeadlineExceeded, errors.New("nobody has answered")} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		_, err := box(t, ws, func(ctx context.Context, _ kap.Call) error { <-ctx.Done(); return says }).Data(ctx, "edit", change)
		cancel()
		var e *kap.Error
		if !errors.As(err, &e) || e.Exit != 6 || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the time ended while the check waited, which said %v: %+v", says, err)
		}
	}

	res = box(t, ws, func(_ context.Context, c kap.Call) error {
		copy(c.Args, "{}              ")
		c.Access[0] = kap.Access{}
		return nil
	}).Do(t.Context(), "read", args)
	if res.Exit != 0 || !strings.Contains(res.Text, "package a") || string(args) != `{"file": "a.go"}` {
		t.Errorf("a check that writes into the call: exit %d, %q, %s", res.Exit, res.Text, args)
	}
}

// Some programs have the setting with which recover does not tell a panic with nil from none.
func TestCheckPanicsWithNil(t *testing.T) {
	t.Setenv("GODEBUG", "panicnil=1")
	_, ws := workspace(t)
	res := box(t, ws, func(context.Context, kap.Call) error { panic(nil) }).Do(t.Context(), "read", []byte(`{"file": "a.go"}`)) //nolint:govet // that is the test
	if res.Exit != 4 || strings.Contains(res.Text, "package a") {
		t.Errorf("exit %d: %q", res.Exit, res.Text)
	}
}

// A mistake of the host does not end it.
func TestNilContext(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := box(t, ws, nil)
	var none context.Context
	if res := b.Do(none, "read", []byte(`{"file": "a.go"}`)); res.Exit != 0 || !strings.Contains(res.Text, "package a") {
		t.Errorf("exit %d: %q", res.Exit, res.Text)
	}
	if _, err := b.Data(none, "read", []byte(`{"fil": "a.go"}`)); err == nil {
		t.Error("wrong arguments are no error")
	}
}

func TestWrongCalls(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := box(t, ws, func(_ context.Context, c kap.Call) error {
		t.Errorf("the check was asked about %+v", c)
		return nil
	})
	for args, want := range map[[2]string]string{
		{"nope", "{}"}:                        "error: there is no tool named \"nope\"\nnext: use one of these: read, search, tree, edit, diff, symbols\n",
		{"run", `{"cmd": ["ls"]}`}:            "there is no tool named \"run\"",
		{"read", "[1]"}:                       "pass the arguments as a JSON object",
		{"read", "{"}:                         "pass the arguments as a JSON object",
		{"read", `{"file": "a.go"} {}`}:       "there is more after the object",
		{"read", `{"file": "a.go"} }`}:        "bad arguments",
		{"read", `{"fil": "a.go"}`}:           "unknown parameter \"fil\"",
		{"read", ""}:                          "error: ",
		{"read", "null"}:                      "error: ",
		{"search", `{"pattern": ["a", "b"]}`}: "parameter \"pattern\" takes one value",
	} {
		if res := b.Do(t.Context(), args[0], []byte(args[1])); res.Exit != 2 || !strings.Contains(res.Text, want) || res.Next != nil {
			t.Errorf("%s: exit %d, %q, want %q", args, res.Exit, res.Text, want)
		}
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		for _, ctx := range []context.Context{t.Context(), ended} {
			var e *kap.Error
			if data, err := b.Data(ctx, args[0], []byte(args[1])); !errors.As(err, &e) || e.Exit != 2 || e.Message == "" || data != nil || errors.Is(err, context.Canceled) {
				t.Errorf("%s: data %s, %v", args, data, err)
			}
		}
	}
	if (&kap.Box{}).Do(t.Context(), "read", nil).Exit != 2 {
		t.Error("a Box that New did not make")
	}
}

// A bug in a tool does not end the program.
func TestToolThatPanics(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	for name, c := range map[string]*core.Command{
		"run":    {Run: func(context.Context, *core.Input) (*core.Result, error) { panic("in the tool") }},
		"access": {},
		"data":   {Run: func(context.Context, *core.Input) (*core.Result, error) { return &core.Result{Data: broken{}}, nil }},
	} {
		c.Name, c.Summary = "bad", "a tool with a bug"
		if name != "access" {
			c.Access = func(*core.Input) []gate.Access { return nil }
		}
		b, err := kap.New(kap.Options{Dir: ws, Check: all}, aspect.New(c).(kap.Aspect))
		if err != nil {
			t.Fatal(err)
		}
		var e *kap.Error
		if data, err := b.Data(t.Context(), "bad", nil); !errors.As(err, &e) || e.Exit != 10 || data != nil {
			t.Errorf("%s: data %s, %v", name, data, err)
		}
		if res := b.Do(t.Context(), "bad", []byte(`{"json": true}`)); res.Exit != 10 {
			t.Errorf("%s: exit %d, %q", name, res.Exit, res.Text)
		}
	}
}

type broken struct{}

func (broken) MarshalJSON() ([]byte, error) { panic("in the data") }

func TestPages(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := box(t, ws, nil)
	res, lines := b.Do(t.Context(), "read", []byte(`{"file": "a.go", "limit": 1}`)), 0
	for ; ; lines++ {
		if res.Exit != 0 || res.Cut != (res.Next != nil) || lines > 9 {
			t.Fatalf("%+v", res)
		}
		if res.Next == nil {
			break
		}
		if !strings.Contains(res.Text, "next: "+res.Next.Name+" "+string(res.Next.Args)) {
			t.Errorf("%q does not have the call %s", res.Text, res.Next.Args)
		}
		res = b.Do(t.Context(), res.Next.Name, res.Next.Args)
	}
	if lines != 3 || !strings.Contains(res.Text, "func A() {}") {
		t.Errorf("%d pages, the last one %q", lines+1, res.Text)
	}
}

// The folder is that of the options, whatever becomes of the process.
func TestFolderStays(t *testing.T) {
	root, ws := workspace(t)
	t.Chdir(root)
	relative := box(t, "ws", nil)
	through := relative
	if err := os.Symlink("ws", filepath.Join(root, "link")); err == nil {
		through = box(t, filepath.Join(root, "link"), nil)
		if err := errors.Join(os.Remove(filepath.Join(root, "link")), os.Symlink("out", filepath.Join(root, "link"))); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "out"))
	for _, b := range []*kap.Box{relative, through} {
		if res := b.Do(t.Context(), "search", []byte(`{"pattern": "TODO"}`)); res.Exit != 0 || !strings.Contains(res.Text, "sub/b.txt") || strings.Contains(res.Text, "secret") {
			t.Errorf("exit %d: %s", res.Exit, res.Text)
		}
	}
	_ = ws
}

// A call would follow the link, and say of what it finds there that it is inside.
func TestLinkForTheFolder(t *testing.T) {
	t.Parallel()
	inside := func(_ context.Context, c kap.Call) error {
		for _, a := range c.Access {
			if !a.Inside {
				return errors.New("not inside")
			}
		}
		return nil
	}
	for name, replace := range map[string]func(root, ws string) error{
		"a link to another": func(root, ws string) error {
			return errors.Join(os.Rename(ws, filepath.Join(root, "moved")), os.Symlink(filepath.Join(root, "out"), ws))
		},
		"a link to the folder": func(root, ws string) error {
			return errors.Join(os.Rename(ws, filepath.Join(root, "moved")), os.Symlink(filepath.Join(root, "moved"), ws))
		},
		"a link for the one above": func(root, _ string) error {
			other := root + "-other"
			return errors.Join(os.Rename(root, other), os.Rename(filepath.Join(other, "ws"), filepath.Join(other, "moved")),
				os.Rename(filepath.Join(other, "out"), filepath.Join(other, "ws")), os.Symlink(other, root))
		},
	} {
		root, ws := workspace(t)
		unchecked, checked, open := box(t, ws, nil), box(t, ws, inside), box(t, ws, all)
		if err := replace(root, ws); err != nil {
			t.Logf("%s: %v", name, err)
			continue
		}
		before := contents(t, root)
		for who, b := range map[string]*kap.Box{"no check": unchecked, "inside only": checked, "all": open} {
			for _, call := range [][2]string{{"read", `{"file": "secret.txt"}`}, {"search", `{"pattern": "TODO"}`},
				{"edit", `{"file": "secret.txt", "old": "TODO", "new": "DONE"}`}, {"edit", `{"file": "new.txt", "create": true, "new": "x"}`}} {
				res := b.Do(t.Context(), call[0], []byte(call[1]))
				if res.Exit != 4 || !strings.Contains(res.Text, "a link has taken the place") || strings.Contains(res.Text, "TODO secret") {
					t.Errorf("%s, %s, %s: exit %d: %s", name, who, call, res.Exit, res.Text)
				}
			}
		}
		if after := contents(t, root); after != before {
			t.Errorf("%s: files have changed:\n%s", name, after)
		}
	}
}

// If nobody can tell whether the folder is still the same, no call runs.
func TestLockedFolder(t *testing.T) {
	root, ws := workspace(t)
	b := box(t, ws, all)
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(root, 0o755) }) //nolint:errcheck // only to clean up
	if _, err := os.Stat(ws); err == nil {
		t.Skip("no folder is locked for this user")
	}
	if res := b.Do(t.Context(), "read", []byte(`{"file": "a.go"}`)); res.Exit != 4 || !strings.Contains(res.Text, "cannot be looked at") {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
}

// Data has all there is, as kx.Data in a script, and is not bounded like a text.
func TestData(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	const lines = 9000
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), []byte(strings.Repeat("a line with TODO in it, and a bit more\n", lines)+strings.Repeat("w", 5000)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := box(t, ws, all)
	for _, tt := range []struct {
		tool, args string
		cli        []string
		size       int
	}{
		{"read", `{"file": "big.txt"}`, []string{"big.txt"}, 9000 * 30},
		{"search", `{"pattern": "TODO|www"}`, []string{"TODO|www"}, 9000 * 30},
		{"search", `{"pattern": "TODO", "json": false, "limit": 2}`, []string{"TODO", "--limit", "2"}, 0},
		{"search", `{"pattern": "nowhere"}`, []string{"nowhere"}, 0},
		{"tree", "", nil, 0},
		{"diff", `{"a": "a.go", "b": "big.txt"}`, []string{"a.go", "big.txt"}, 9000 * 30},
		{"symbols", "null", nil, 0},
		{"edit", `{"file": "a.go", "old": "TODO", "new": "DONE", "dry_run": true}`, []string{"a.go", "--old", "TODO", "--new", "DONE", "--dry-run"}, 0},
	} {
		data, err := b.Data(t.Context(), tt.tool, []byte(tt.args))
		if err != nil || len(data) < tt.size {
			t.Errorf("%s %s: %d bytes, want %d; %v", tt.tool, tt.args, len(data), tt.size, err)
		}
		o := core.Exec(t.Context(), app.Registry(), append([]string{tt.tool, "--json"}, tt.cli...), core.Env{Dir: ws, Mode: core.ModeScript, Whole: true})
		var script struct{ Data json.RawMessage }
		if err := json.Unmarshal([]byte(o.Stdout), &script); err != nil || string(script.Data) != string(data) {
			t.Errorf("%s: not the data of a script, %v:\n%.300s\n%.300s", tt.tool, err, data, script.Data)
		}
	}
	found, err := kap.DataAs[struct{ Total int }](t.Context(), b, "search", []byte(`{"pattern": "TODO"}`))
	if err != nil || found.Total != lines+2 {
		t.Errorf("%+v, %v", found, err)
	}
	if _, err := kap.DataAs[struct{ Total string }](t.Context(), b, "search", []byte(`{"pattern": "TODO"}`)); err == nil {
		t.Error("a number became a string")
	}
}

// What the documentation says of paths that are missing beside others.
func TestDataOfAPart(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := box(t, ws, nil)
	read, err := kap.DataAs[struct {
		Failed []string
		Files  []struct{ Path string }
	}](t.Context(), b, "read", []byte(`{"file": ["a.go", "none"]}`))
	var e *kap.Error
	if !errors.As(err, &e) || e.Exit != 3 || e.Message != "read ended with exit code 3" || len(read.Files) != 1 || !slices.Equal(read.Failed, []string{"none"}) {
		t.Errorf("read: %+v, %v", read, err)
	}
	found, err := kap.DataAs[struct {
		Total   int
		Skipped struct{ Missing []string }
	}](t.Context(), b, "search", []byte(`{"pattern": "TODO", "path": ["a.go", "none"]}`))
	if err != nil || found.Total != 1 || len(found.Skipped.Missing) != 1 {
		t.Errorf("search: %+v, %v", found, err)
	}
	names, err := kap.DataAs[struct{ Skipped []string }](t.Context(), b, "symbols", []byte(`{"path": ["a.go", "none"]}`))
	if err != nil || len(names.Skipped) != 1 {
		t.Errorf("symbols: %+v, %v", names, err)
	}
}

func TestDataErrors(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	no := errors.New("no")
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tt := range map[string]struct {
		ctx   context.Context //nolint:containedctx // of one case
		check func(context.Context, kap.Call) error
		args  string
		exit  int
		text  string
		is    error
	}{
		"missing": {t.Context(), all, `{"file": "b.go"}`, 3, "b.go: no such file or directory", nil},
		"refused": {t.Context(), func(context.Context, kap.Call) error { return no }, `{"file": "a.go"}`, 4, "no", no},
		"ended":   {ended, all, `{"file": "a.go"}`, 7, "stopped before the end", context.Canceled},
		"help":    {t.Context(), all, `{"help": true}`, 2, "read has no data for these arguments", nil},
	} {
		data, err := box(t, ws, tt.check).Data(tt.ctx, "read", []byte(tt.args))
		var e *kap.Error
		if !errors.As(err, &e) || e.Exit != tt.exit || err.Error() != tt.text || data != nil || tt.is != nil && !errors.Is(err, tt.is) {
			t.Errorf("%s: %s, %+v", name, data, err)
		}
		if name == "missing" && !strings.HasPrefix(e.Next, "did you mean a.go") && e.Next == "" {
			t.Errorf("%s: next is %q", name, e.Next)
		}
	}
}

// Calls share a Box, and edits of one file wait for each other.
func TestAtOnce(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	const n = 24
	var text strings.Builder
	for i := range n {
		fmt.Fprintf(&text, "line-%d-\n", i)
	}
	if err := os.WriteFile(filepath.Join(ws, "n.txt"), []byte(text.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	b := box(t, ws, all)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if res := b.Do(t.Context(), "edit", fmt.Appendf(nil, `{"file": "n.txt", "old": "line-%d-", "new": "edited-%d-"}`, i, i)); res.Exit != 0 {
				t.Errorf("edit %d: exit %d, %s", i, res.Exit, res.Text)
			}
		})
		wg.Go(func() {
			if res := b.Do(t.Context(), "search", []byte(`{"pattern": "TODO", "path": "sub"}`)); res.Exit != 0 {
				t.Errorf("search: exit %d, %s", res.Exit, res.Text)
			}
			if _, err := b.Data(t.Context(), "symbols", nil); err != nil {
				t.Error(err)
			}
			b.Tools()[0].Examples[0] = "mine"
		})
	}
	wg.Wait()
	got, err := os.ReadFile(filepath.Join(ws, "n.txt"))
	if want := strings.ReplaceAll(text.String(), "line-", "edited-"); err != nil || string(got) != want {
		t.Errorf("%v\n%s", err, got)
	}
	if b.Tools()[0].Examples[0] == "mine" {
		t.Error("a caller changed the tools of the Box")
	}
}

// The end of ctx ends a call that would take long.
func TestStops(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), []byte(strings.Repeat(strings.Repeat("ab", 500)+"\n", 40_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := box(t, ws, all).Do(ctx, "search", []byte(`{"pattern": "([ab]+[cd])+$"}`))
	if took := time.Since(start); res.Exit != 6 || took > 5*time.Second {
		t.Errorf("exit %d after %v: %.200s", res.Exit, took, res.Text)
	}
}

func TestTools(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b, err := kap.New(kap.Options{Dir: ws, Limit: 50}, symbols.All(), files.All())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range b.Tools() {
		names = append(names, tool.Name)
		if tool.Summary == "" || len(tool.Examples) == 0 || !strings.HasPrefix(tool.Description, tool.Summary) {
			t.Errorf("%+v", tool)
		}
		for _, text := range slices.Concat(tool.Notes, tool.Examples) {
			if !strings.Contains(tool.Description, text) {
				t.Errorf("%s: %q is not in the description", tool.Name, text)
			}
		}
		var schema struct {
			Type       string
			Properties map[string]struct{ Description string }
		}
		if err := json.Unmarshal(tool.Schema, &schema); err != nil || schema.Type != "object" || schema.Properties["limit"].Description != "max lines/items (default 50)" {
			t.Errorf("%s: %v, %+v", tool.Name, err, schema)
		}
	}
	if got := strings.Join(names, " "); got != "symbols read search tree edit diff" {
		t.Error(got)
	}
	how := b.Instructions()
	if !strings.Contains(how, "symbols, read, search, tree, edit, diff") || !strings.Contains(how, "50 lines") {
		t.Error(how)
	}
	// What the caller changes is its own.
	before := fmt.Sprintf("%q", b.Tools())
	for _, tool := range b.Tools() {
		for _, list := range [][]string{tool.Notes, tool.Examples} {
			for i := range list {
				list[i] = ""
			}
		}
		clear(tool.Schema)
	}
	if after := fmt.Sprintf("%q", b.Tools()); after != before {
		t.Errorf("the tools are now %s", after)
	}
	// Its example is one that works.
	_, call, _ := strings.Cut(how, "a call of tree with ")
	call, _, _ = strings.Cut(call, ". If ")
	if err := os.Mkdir(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := b.Do(t.Context(), "tree", []byte(call)); res.Exit > 1 {
		t.Errorf("%s: exit %d, %s", call, res.Exit, res.Text)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if res := b.Do(t.Context(), "read", []byte(`{"file": "/etc/hosts"}`)); res.Exit != 4 {
		t.Errorf("exit %d", res.Exit)
	}
}
