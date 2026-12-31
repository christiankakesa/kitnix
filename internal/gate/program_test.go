// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// tool makes a program that can be started, and returns its name without an extension.
func tool(t *testing.T, dir, name string) string {
	t.Helper()
	file, text := filepath.Join(dir, name), "#!/bin/sh\necho \"$0\"\n"
	if runtime.GOOS == "windows" {
		file, text = file+".bat", "@echo %0\r\n"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	return name
}

func TestCommand(t *testing.T) {
	root := place(t)
	ws, ctx := filepath.Join(root, "ws"), t.Context()
	tool(t, ws, "tool")
	tool(t, filepath.Join(ws, "sub"), "tool")
	tool(t, filepath.Join(root, "out"), "tool")
	hold := func(k gate.Kind, dir, name string, args ...string) *gate.Gate {
		path, err := gate.FindProgram(dir, name)
		if err != nil {
			t.Fatal(name, err)
		}
		return gate.Hold(ctx, ws, []gate.Access{{Kind: k, Given: name, Path: path, Args: args}, {Kind: gate.Read, Path: filepath.Join(ws, "sub")}})
	}
	one := hold(gate.Run, ws, "./tool", "a", "b")
	for _, tt := range []struct {
		name string
		g    *gate.Gate
		dir  string
		tool string
		args []string
		ok   bool
	}{
		{"Command_as_declared_starts", one, ws, "./tool", []string{"a", "b"}, true},
		{"Command_same_file_by_another_way_starts", one, ws, "sub/../tool", []string{"a", "b"}, true},
		{"Command_from_a_declared_folder_starts", one, filepath.Join(ws, "sub"), "../tool", []string{"a", "b"}, true},
		{"Command_other_argument_is_refused", one, ws, "./tool", []string{"a", "c"}, false},
		{"Command_no_arguments_is_refused", one, ws, "./tool", nil, false},
		{"Command_same_name_in_another_folder_is_refused", one, filepath.Join(ws, "sub"), "./tool", []string{"a", "b"}, false},
		{"Command_in_an_undeclared_folder_is_refused", one, filepath.Join(root, "out"), filepath.Join(ws, "tool"), []string{"a", "b"}, false},
		{"Command_that_may_be_written_is_refused", hold(gate.Write, ws, "./tool"), ws, "./tool", nil, false},
		{"Command_that_may_be_read_is_refused", hold(gate.Read, ws, "./tool"), ws, "./tool", nil, false},
		{"Command_without_a_gate_is_refused", nil, ws, "./tool", nil, false},
		{"Command_with_a_free_gate_starts", gate.Free(false), ws, "./tool", nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd, err := tt.g.Command(ctx, tt.dir, filepath.FromSlash(tt.tool), tt.args...)
			if !tt.ok {
				if !errors.Is(err, gate.ErrRefused) || cmd != nil {
					t.Fatalf("%v, error %v, want ErrRefused", cmd, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if out, err := cmd.Output(); err != nil || len(out) == 0 {
				t.Errorf("%q, %v", out, err)
			}
		})
	}
	// To run a file is not to change it, nor to read it.
	for _, op := range []func(string) error{
		func(p string) error { _, err := one.ReadFile(p, 99); return err },
		func(p string) error { _, err := one.Overwrite(p); return err },
		one.Remove,
	} {
		path, err := gate.FindProgram(ws, "./tool")
		if err != nil {
			t.Fatal(err)
		}
		if err := op(path); !errors.Is(err, gate.ErrRefused) {
			t.Errorf("error %v, want ErrRefused", err)
		}
	}
}

// The log of a run is kx's own: a call need not name it, and only the call that made it can
// remove it.
func TestTempLog(t *testing.T) {
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, t.TempDir())
	}
	var none *gate.Gate
	if _, err := none.TempLog("run"); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("without a gate: error %v, want ErrRefused", err)
	}
	ws := filepath.Join(place(t), "ws")
	g, other := gate.Hold(t.Context(), ws, nil), gate.Hold(t.Context(), ws, nil)
	f, err := g.TempLog("run")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := other.Remove(f.Name()); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("another call removes it: error %v, want ErrRefused", err)
	}
	if err := g.Remove(f.Name()); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(f.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it is still there: %v", err)
	}
}

// What is in a file stays until it is overwritten: a program that does not start leaves
// the output of the last one.
func TestOverwrite(t *testing.T) {
	root := place(t)
	f, err := hold(root, gate.Write, "a.txt", false).Overwrite(in(root, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, err := os.ReadFile(in(root, "a.txt")); err != nil || string(b) != "ws/a.txt" {
		t.Errorf("%q, %v", b, err)
	}
}

// A person can take long to answer. What was put in the place of the program meanwhile, by
// way of a folder, is not started.
func TestCommandLooksAgain(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	tool(t, filepath.Join(ws, "sub"), "tool")
	tool(t, filepath.Join(root, "out"), "tool")
	link := filepath.Join(ws, "bin")
	point := func(to string) {
		if err := errors.Join(os.RemoveAll(link), os.Symlink(to, link)); err != nil {
			t.Fatal(err)
		}
	}
	name := filepath.FromSlash("bin/tool")
	point("sub")
	path, err := gate.FindProgram(ws, name)
	if err != nil {
		t.Fatal(err)
	}
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}, {Kind: gate.Read, Path: link}})
	if a := g.Accesses()[0]; !a.Inside || filepath.Dir(a.Target) != filepath.Join(ws, "sub") {
		t.Errorf("target %s, inside %v", a.Target, a.Inside)
	}
	if _, err := g.Command(t.Context(), ws, name); err != nil {
		t.Error(err)
	}
	last := filepath.Join(ws, "linked"+filepath.Ext(path)) // the program itself can be a link, too
	if err := os.Symlink(filepath.Join("sub", filepath.Base(path)), last); err != nil {
		t.Fatal(err)
	}
	byLink := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: last}})
	if _, err := byLink.Command(t.Context(), ws, last); err != nil {
		t.Error(err)
	}
	if err := errors.Join(os.Remove(last), os.Symlink(filepath.Join("..", "out", filepath.Base(path)), last)); err != nil {
		t.Fatal(err)
	}
	if _, err := byLink.Command(t.Context(), ws, last); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("the link leads to another one: error %v, want ErrRefused", err)
	}
	point(filepath.Join("..", "out"))
	if _, err := g.Command(t.Context(), ws, name); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("the program is another one: error %v, want ErrRefused", err)
	}
	inside := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: filepath.Join(ws, "sub", filepath.Base(path))}, {Kind: gate.Read, Path: filepath.Join(ws, "sub")}})
	if _, err := inside.Command(t.Context(), link, filepath.Join(ws, "sub", filepath.Base(path))); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("the folder is another one: error %v, want ErrRefused", err)
	}
}

// The working folder needs no declaration, but only for a call that starts its program
// there: a folder of its own that now leads to the working folder is another one.
func TestCommandInAFolderThatMoved(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	tool(t, ws, "tool")
	path, err := gate.FindProgram(ws, "./tool")
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(ws, "here")
	if err := os.Symlink("sub", link); err != nil {
		t.Fatal(err)
	}
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}, {Kind: gate.Read, Path: link}})
	if _, err := g.Command(t.Context(), link, path); err != nil {
		t.Error(err)
	}
	if err := errors.Join(os.Remove(link), os.Symlink(".", link)); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Command(t.Context(), link, path); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("error %v, want ErrRefused", err)
	}
}

// A folder that cannot be told for certain is not one to start a program in: the system
// may find another one there.
func TestCommandInAFolderTooFar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text of a path")
	}
	root := place(t)
	ws := filepath.Join(root, "ws")
	tool(t, ws, "tool")
	if err := errors.Join(os.Mkdir(filepath.Join(ws, "a"), 0o755), os.Symlink(strings.Repeat("a/../", 190)+".", filepath.Join(ws, "far"))); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(ws, strings.Repeat("far/", 11), "to-out")
	path := filepath.Join(ws, "tool")
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}, {Kind: gate.Read, Path: dir}})
	cmd, err := g.Command(t.Context(), dir, path)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); !errors.Is(err, fsx.ErrTooFar) {
		t.Errorf("%q, error %v, want ErrTooFar", out, err)
	}
}

// A path is used as it was given only if it says the same as the one that was checked, also
// to the interpreter of a script.
func TestCommandPath(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	path, err := gate.FindProgram(ws, filepath.FromSlash("sub/"+tool(t, filepath.Join(ws, "sub"), "tool")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", filepath.Join(ws, "to-sub")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Base(path)
	odd := []string{"-c", "+x", "@list", "a=b", "https:"}
	for _, dir := range odd {
		if runtime.GOOS != "windows" || dir != "https:" {
			tool(t, filepath.Join(ws, dir), "tool")
		}
	}
	for name, asGiven := range map[string]bool{
		"sub/" + file: true, "./sub//./" + file: true, "./-c/" + file: true, "./https://" + file: true,
		"to-sub/" + file: false, "to-sub/../sub/" + file: false, "sub/../sub/" + file: false,
		"-c/" + file: false, "+x/" + file: false, "@list/" + file: false, "a=b/" + file: false, "https://" + file: false,
	} {
		if runtime.GOOS == "windows" && strings.Contains(name, ":") {
			continue // no name for a folder there
		}
		name := filepath.FromSlash(name)
		at, err := gate.FindProgram(ws, name)
		if err != nil {
			t.Fatal(name, err)
		}
		g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: at}})
		cmd, err := g.Command(t.Context(), ws, name)
		if err != nil {
			t.Fatal(name, err)
		}
		want := g.Accesses()[0].Target
		if asGiven && runtime.GOOS != "windows" { // there no script is told
			want = name
		}
		if cmd.Path != want {
			t.Errorf("%s: it starts %s, want %s", name, cmd.Path, want)
		}
	}
}

// A link that can lead each process to another file is told as the file behind it. What has
// no name but the one in /proc is not started: nobody could be told what it is.
func TestProgramOfAProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("there is no /proc")
	}
	root := place(t)
	ws := filepath.Join(root, "ws")
	tool(t, ws, "tool")
	tool(t, filepath.Join(ws, "1234"), "tool")
	t.Chdir(ws)
	for link, to := range map[string]string{
		"by-self": "/proc/self/cwd/tool", "by-number": fmt.Sprintf("/proc/%d/cwd/tool", os.Getpid()),
		"self": "1234", "by-other-proc": "self/tool", // as /host/proc/self in a container
	} {
		if err := os.Symlink(to, filepath.Join(ws, link)); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{"by-self": "tool", "by-number": "tool", "by-other-proc": "1234/tool"} {
		a := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: filepath.Join(ws, name)}}).Accesses()[0]
		if a.Target != filepath.Join(ws, want) || !a.Inside {
			t.Errorf("%s: %s, inside %v; want %s", name, a.Target, a.Inside, want)
		}
	}
	gone, err := os.Open(filepath.Join(ws, "1234", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	defer gone.Close()
	if err := os.Remove(gone.Name()); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("/proc/self/fd/%d", gone.Fd())
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: name}})
	if a := g.Accesses()[0]; a.Inside {
		t.Errorf("%s is inside", a.Target)
	}
	cmd, err := g.Command(t.Context(), ws, name)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err == nil {
		t.Errorf("it started: %s", out)
	}
}

// A program that was not there at the last look is not started if it comes just after that.
func TestCommandComesTooLate(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	path, err := gate.FindProgram(ws, filepath.FromSlash("./"+tool(t, ws, "tool")))
	if err != nil {
		t.Fatal(err)
	}
	away := path + ".away"
	if err := os.Rename(path, away); err != nil {
		t.Fatal(err)
	}
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}})
	cmd, err := g.Command(t.Context(), ws, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, path); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err == nil {
		t.Errorf("it started: %s", out)
	}
}

// Two names of one file are two programs: to allow systemctl is not to allow poweroff.
func TestCommandByAnotherName(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	path, err := gate.FindProgram(ws, filepath.FromSlash("./"+tool(t, ws, "status")))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(ws, "off"+filepath.Ext(path))
	if err := os.Symlink(filepath.Base(path), other); err != nil {
		t.Fatal(err)
	}
	g := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}})
	if _, err := g.Command(t.Context(), ws, path); err != nil {
		t.Error(err)
	}
	if _, err := g.Command(t.Context(), ws, other); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("error %v, want ErrRefused", err)
	}
}

// Many programs go by the name that they are started with, such as busybox. It is the name
// that was given, and the folder, also when both are reached by a link.
func TestCommandKeepsTheName(t *testing.T) {
	const ask = "KX_TEST_SAY_NAME"
	if os.Getenv(ask) != "" {
		fmt.Printf("name %s, folder %s\n", os.Args[0], os.Getenv("PWD"))
		return
	}
	root := place(t)
	ws := filepath.Join(root, "to-ws") // a link
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		t.Fatal(err)
	}
	name, ext := filepath.FromSlash("./alias"), ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	if err := os.Symlink(self, filepath.Join(ws, "alias"+ext)); err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestCommandKeepsTheName$", "-test.v"}
	path, err := gate.FindProgram(ws, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ask, "1")
	held := gate.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path, Args: args}})
	real := filepath.Join(root, "ws")
	if at, want := held.Accesses()[0].Target, filepath.Join(real, "alias"+ext); at != want {
		t.Errorf("target %s, want %s", at, want)
	}
	var said [2]string
	for i, g := range []*gate.Gate{gate.Free(false), held} {
		cmd, err := g.Command(t.Context(), ws, name, args...)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(string(out), "name ")
		said[i], _, _ = strings.Cut(line, "\n")
	}
	cmd, err := held.Command(t.Context(), ws, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != real {
		t.Errorf("it starts in %s, want %s", cmd.Dir, real)
	}
	if said[0] != said[1] || !strings.HasPrefix(said[0], name) {
		t.Errorf("with a free gate %q, with one that holds %q", said[0], said[1])
	}
}

// A link that is a program is told as the link, and says whether its file is inside.
func TestProgramTarget(t *testing.T) {
	root := place(t)
	ws := filepath.Join(root, "ws")
	tool(t, filepath.Join(root, "out"), "tool")
	path, err := gate.FindProgram(ws, filepath.FromSlash("to-out/tool"))
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(ws, "linked"+filepath.Ext(path))
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]gate.Access{
		path:                               {Target: filepath.Join(root, "out", filepath.Base(path))},
		link:                               {Target: link},
		filepath.Join(ws, "a.txt"):         {Target: filepath.Join(ws, "a.txt"), Inside: true},
		filepath.Join(ws, "not", "there"):  {Target: filepath.Join(ws, "not", "there"), Inside: true},
		filepath.Join(ws, "loop", "there"): {Target: filepath.Join(ws, "loop", "there")},
		"":                                 {},
	} {
		a := gate.Hold(context.Background(), ws, []gate.Access{{Kind: gate.Run, Path: p}}).Accesses()[0]
		if a.Inside != want.Inside || p != filepath.Join(ws, "loop", "there") && a.Target != want.Target {
			t.Errorf("%s: %s, inside %v; want %s, %v", p, a.Target, a.Inside, want.Target, want.Inside)
		}
	}
}
