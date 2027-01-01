// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// kx has to find in an environment what a program that gets it finds there.
func TestEnvironGetAsAProgram(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	names := []string{"PATH", "Path", "A", "AB", "=C:", ""}
	for i := range 5000 {
		e := gate.Environ{}
		for n := range rng.Intn(6) {
			kv := names[rng.Intn(len(names))]
			if rng.Intn(6) > 0 {
				kv += "="
			}
			if rng.Intn(4) > 0 {
				kv += fmt.Sprint("v=", n)
			}
			if rng.Intn(8) == 0 {
				kv += "\x00"
			}
			e = append(e, kv)
		}
		got := map[string]string{}
		for _, kv := range (&exec.Cmd{Env: e}).Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok {
				got[fold(k)] = v
			}
		}
		for _, name := range names[:4] {
			want, there := got[fold(name)]
			if v, ok := e.Lookup(name); v != want || ok != there || v != e.Get(name) {
				t.Fatalf("%d: %q: %s is %q, %v, and a program gets %q, %v", i, e, name, v, ok, want, there)
			}
		}
	}
}

func fold(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(name)
	}
	return name
}

// The environment of the process gives the same by either way.
func TestEnvironOfTheProcess(t *testing.T) {
	tmp, home := t.TempDir(), t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	process, same := gate.Environ(nil), gate.Environ(os.Environ())
	if a, b := process.TempDir(), same.TempDir(); a != b || filepath.Clean(a) != tmp {
		t.Errorf("temporary folder %q and %q, want %q", a, b, tmp)
	}
	if a, b := process.Home(), same.Home(); a != b || a != home {
		t.Errorf("home folder %q and %q, want %q", a, b, home)
	}
	// A relative path would start from the working folder of the process.
	e := gate.Environ{"HOME=h", "USERPROFILE=h", "TMPDIR=t", "TMP=t", "TEMP=t"}
	if e.Home() != "" || e.TempDir() != process.TempDir() {
		t.Errorf("by relative paths, the home folder is %q and the temporary folder %q", e.Home(), e.TempDir())
	}
	if path, ok := e.Path("HOME"); ok || path != "h" {
		t.Errorf("Path: %q, %v", path, ok)
	}
	t.Setenv("HOME", "h") // in kx itself, that is where the user is
	if path, ok := process.Path("HOME"); !ok || path != "h" {
		t.Errorf("Path in the process: %q, %v", path, ok)
	}
	none := gate.Environ{}
	if none.Home() != "" || none.Get("HOME") != "" || none.TempDir() != process.TempDir() {
		t.Errorf("an empty one has the home %q and the temporary folder %q", none.Home(), none.TempDir())
	}
	t.Setenv("TMPDIR", "t")
	t.Setenv("TMP", "t")
	if dir := none.TempDir(); !filepath.IsAbs(dir) {
		t.Errorf("the temporary folder is %q, from the working folder of the process", dir)
	}
}

// LookPath finds in a PATH what os/exec finds, and fails with the same error.
func TestEnvironLookPath(t *testing.T) {
	root := t.TempDir()
	rng := rand.New(rand.NewSource(1))
	names := []string{"tool", "tool.exe", "tool.b.exe", "tool.txt", "other", "tool.cmd"}
	var folders []string
	for i := range 6 {
		dir := filepath.Join(root, fmt.Sprint("d", i), "x y")
		folders = append(folders, dir)
		if i == 0 {
			continue // it is missing
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			switch path := filepath.Join(dir, name); rng.Intn(4) {
			case 0:
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			case 1, 2:
				if err := os.WriteFile(path, nil, []os.FileMode{0o755, 0o644}[rng.Intn(2)]); err != nil { //nolint:gosec // some can be started
					t.Fatal(err)
				}
			}
		}
	}
	// These are as they were after the test. Without the last one, Windows begins in the working folder.
	for _, name := range []string{"PATH", "PATHEXT", "NoDefaultCurrentDirectoryInExePath"} {
		t.Setenv(name, "1")
	}
	set := func(name, value string) string {
		if err := os.Setenv(name, value); err != nil { //nolint:usetesting // t.Setenv has done it once
			t.Fatal(err)
		}
		return name + "=" + value
	}
	found := 0
	for i := range 3000 {
		var list []string
		for range rng.Intn(4) {
			list = append(list, folders[rng.Intn(len(folders))])
		}
		exts := []string{"", ".COM;.EXE;.BAT;.CMD", ".cmd;;exe", ";", ".txt"}[rng.Intn(5)]
		e := gate.Environ{set("PATH", strings.Join(list, string(filepath.ListSeparator))), set("PATHEXT", exts)}
		name := append(names, "", ".", "..", "gone")[rng.Intn(len(names)+4)]
		if rng.Intn(3) == 0 {
			name = filepath.Join(folders[rng.Intn(len(folders))], name)
		}
		want, wantErr := exec.LookPath(name)
		got, err := e.LookPath(name)
		if got != want || fmt.Sprint(err) != fmt.Sprint(wantErr) || errors.Is(err, exec.ErrNotFound) != errors.Is(wantErr, exec.ErrNotFound) {
			t.Fatalf("%d: %q in %q: %q, %v, and os/exec has %q, %v", i, name, e, got, err, want, wantErr)
		}
		if err == nil {
			found++
		}
	}
	if found < 300 {
		t.Errorf("only %d programs were there", found)
	}
}

// What is relative in a PATH starts from the working folder of the process, which has nothing
// to do with the call.
func TestEnvironLookPathLeavesOutRelativeFolders(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	name := tool(t, filepath.Join(root, "bin"), "tool")
	tool(t, root, "tool")
	for _, list := range [][]string{{"bin"}, {"."}, {""}, {"", "bin", "./bin"}} {
		e := gate.Environ{"PATH=" + strings.Join(list, string(filepath.ListSeparator))}
		if path, err := e.LookPath(name); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("%q: %q, error %v", e, path, err)
		}
	}
	e := gate.Environ{"PATH=" + strings.Join([]string{"", "bin", filepath.Join(root, "bin")}, string(filepath.ListSeparator))}
	if path, err := e.LookPath(name); err != nil || filepath.Dir(path) != filepath.Join(root, "bin") {
		t.Errorf("%q: %q, error %v", e, path, err)
	}
}

// A call with an environment of its own finds its programs there, and they get nothing else.
func TestCommandInAnEnvironment(t *testing.T) {
	root := place(t)
	ws, mine, process := filepath.Join(root, "ws"), filepath.Join(root, "mine"), filepath.Join(root, "process")
	show := func(dir, name, mark string) {
		t.Helper()
		tool(t, dir, name)
		file, text := filepath.Join(dir, name), "#!/bin/sh\necho "+mark+"\nexport -p\n"
		if runtime.GOOS == "windows" {
			file, text = file+".bat", "@echo "+mark+"\r\n@set\r\n"
		}
		if err := os.WriteFile(file, []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	show(mine, "both", "from-mine")
	show(mine, "own", "from-mine")
	show(process, "both", "from-process")
	show(process, "only", "from-process")
	t.Setenv("PATH", process+string(filepath.ListSeparator)+os.Getenv("PATH"))
	t.Setenv("KX_TEST_SECRET", "hidden")
	e := gate.Environ{"PATH=" + mine, "KX_TEST_A=1", "KX_TEST_A=2", "PWD=wrong"}
	hold := func(e gate.Environ, name string) *gate.Gate {
		path, _ := e.FindProgram(ws, name) //nolint:errcheck // one is missing
		list := []gate.Access{{Kind: gate.Run, Given: name, Path: path}, {Kind: gate.Run, Given: name, Path: path, Tool: true}}
		return gate.Settings{Environ: e}.Hold(t.Context(), ws, list)
	}

	path, err := e.FindProgram("", "both")
	if err != nil {
		t.Fatal(err)
	}
	g := hold(e, "both")
	starts := map[string]func() (*gate.Cmd, error){
		"Command": func() (*gate.Cmd, error) { return g.Command(t.Context(), ws, "both") },
		"Tool":    func() (*gate.Cmd, error) { return g.Tool(t.Context(), path) },
	}
	if gate.IsBatch(path) { // that is no Tool: package exttool has a test with another program
		delete(starts, "Tool")
	}
	for how, start := range starts {
		cmd, err := start()
		if err != nil {
			t.Fatal(how, err)
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(how, err)
		}
		if text := string(out); !strings.HasPrefix(text, "from-mine") || strings.Contains(text, "hidden") || !regexp.MustCompile(`\bKX_TEST_A=["']?2`).MatchString(text) {
			t.Errorf("%s:\n%s", how, text)
		}
	}

	cmd, err := hold(e, "own").Command(t.Context(), ws, "own")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || !strings.HasPrefix(string(out), "from-mine") {
		t.Errorf("a program that the process does not have in its PATH: error %v\n%s", err, out)
	}
	if cmd, err = hold(e, "only").Command(t.Context(), ws, "only"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("a program that only the process has in its PATH: error %v", err)
	}
	if cmd, err = hold(nil, "only").Command(t.Context(), ws, "only"); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), "hidden") {
		t.Errorf("without an environment of its own: %v\n%s", err, out)
	}

	// An empty one is not that of the process.
	if path, err = (gate.Environ{}).FindProgram(ws, filepath.Join(mine, "both")); err != nil {
		t.Fatal(err)
	}
	g = gate.Settings{Environ: gate.Environ{}}.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}})
	if cmd, err = g.Command(t.Context(), ws, filepath.Join(mine, "both")); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || strings.Contains(string(out), "hidden") {
		t.Errorf("with an empty environment: %v\n%s", err, out)
	}
}

// PWD is the folder in which a program starts, as os/exec has it.
func TestPWDInAnEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no program goes by it here")
	}
	ws := filepath.Join(place(t), "ws")
	path, err := exec.LookPath("env") // a shell would correct it
	if err != nil {
		t.Skip(err)
	}
	e := gate.Environ{"PWD=wrong", "A=1"}
	cmd, err := gate.Settings{Environ: e}.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Run, Path: path}}).Command(t.Context(), ws, path)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || string(out) != "A=1\nPWD="+ws+"\n" {
		t.Errorf("%q, error %v", out, err)
	}
	if !slices.Equal(e, []string{"PWD=wrong", "A=1"}) {
		t.Errorf("the environment of the call is now %q", e)
	}
}

// The files of kx itself go to the temporary folder of the environment.
func TestTempFolderOfAnEnvironment(t *testing.T) {
	temp := t.TempDir()
	g := gate.Settings{Environ: gate.Environ{"TMPDIR=" + temp, "TMP=" + temp}}.Hold(t.Context(), t.TempDir(), nil)
	folder, remove, err := g.TempFolder("kx-test-")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(folder.Name()) != temp {
		t.Errorf("folder %s, want one in %s", folder.Name(), temp)
	}
	remove()
	f, err := g.TempLog("run")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(f.Close(), g.Remove(f.Name())); err != nil || !strings.HasPrefix(f.Name(), temp) {
		t.Errorf("log %s, error %v, want one in %s", f.Name(), err, temp)
	}
	if left, err := filepath.Glob(filepath.Join(temp, "*", "*")); err != nil || slices.Contains(left, f.Name()) {
		t.Errorf("left %q, %v", left, err)
	}
}
