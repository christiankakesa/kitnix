// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Later calls of the same program can read a log, and nothing else of the folder that it is in.
func TestLogsOfAProgram(t *testing.T) {
	root := place(t)
	ws, dir := filepath.Join(root, "ws"), t.TempDir()
	for name, s := range map[string]gate.Settings{
		"in a folder of their own":  {Logs: &gate.Logs{Dir: dir}, Environ: gate.Environ{}},
		"among the temporary files": {Logs: &gate.Logs{}, Environ: gate.Environ{"TMPDIR=" + dir, "TMP=" + dir}},
	} {
		f, err := s.Hold(t.Context(), ws, nil).TempLog("run")
		if err != nil {
			t.Fatal(name, err)
		}
		log := f.Name()
		if _, err := f.WriteString("text"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if top := filepath.Dir(log); top != dir && filepath.Dir(top) != dir {
			t.Errorf("%s: the log is %s", name, log)
		}
		beside := filepath.Join(filepath.Dir(log), "run-20270101-000000-1.log")
		if err := os.WriteFile(beside, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for what, tt := range map[string]struct {
			s      gate.Settings
			a      gate.Access
			inside bool
		}{
			"read":               {s, gate.Access{Kind: gate.Read, Path: log}, true},
			"by another way":     {s, gate.Access{Kind: gate.Read, Path: filepath.Join(ws, "..", "ws") + sep + ".." + sep + rel(t, root, log)}, true},
			"as a tree":          {s, gate.Access{Kind: gate.Read, Path: log, Tree: true}, true}, // it is a file
			"write":              {s, gate.Access{Kind: gate.Write, Path: log}, false},
			"run":                {s, gate.Access{Kind: gate.Run, Path: log}, false},
			"its folder":         {s, gate.Access{Kind: gate.Read, Path: filepath.Dir(log), Tree: true}, false},
			"a file beside it":   {s, gate.Access{Kind: gate.Read, Path: beside}, false},
			"of another program": {gate.Settings{Logs: new(gate.Logs)}, gate.Access{Kind: gate.Read, Path: log}, false},
			"of kx itself":       {gate.Settings{}, gate.Access{Kind: gate.Read, Path: log}, false},
		} {
			g := tt.s.Hold(t.Context(), ws, []gate.Access{tt.a})
			if got := g.Accesses()[0]; got.Inside != tt.inside {
				t.Errorf("%s, %s: inside is %v: %+v", name, what, got.Inside, got)
			}
		}
		if text, err := s.Hold(t.Context(), ws, []gate.Access{{Kind: gate.Read, Path: log}}).ReadFile(log, 99); err != nil || string(text) != "text" {
			t.Errorf("%s: %q, %v", name, text, err)
		}
	}
}

const sep = string(filepath.Separator)

// rel is path from root, or a test that is skipped: on Windows, they can be on two disks.
func rel(t *testing.T, root, path string) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := filepath.Rel(root, path)
	if err != nil {
		t.Skip(err)
	}
	return r
}

// Logs that are gone are forgotten, so a program that runs for long does not grow by them.
func TestManyLogs(t *testing.T) {
	root := place(t)
	s := gate.Settings{Logs: &gate.Logs{Dir: t.TempDir()}}
	g := s.Hold(t.Context(), root, nil)
	var kept []string
	for i := range 2500 {
		f, err := g.TempLog("run")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if i%500 == 0 {
			kept = append(kept, f.Name())
		} else if err := g.Remove(f.Name()); err != nil {
			t.Fatal(err)
		}
	}
	if n := s.Logs.Len(); n > 1100 {
		t.Errorf("%d logs are remembered, and %d are there", n, len(kept))
	}
	for _, log := range kept {
		if a := s.Hold(t.Context(), root, []gate.Access{{Kind: gate.Read, Path: log}}).Accesses()[0]; !a.Inside {
			t.Error("forgotten:", log)
		}
	}
}

// What has taken the place of a log is not the log.
func TestLogIsReplaced(t *testing.T) {
	root := place(t)
	other := filepath.Join(root, "ws", "a.txt")
	for name, replace := range map[string]func(log string) error{
		"nothing":       func(string) error { return nil },
		"another file":  func(log string) error { return os.WriteFile(log, nil, 0o600) },
		"a hard link":   func(log string) error { return os.Link(other, log) },
		"a folder":      func(log string) error { return os.Mkdir(log, 0o700) },
		"nothing there": nil,
	} {
		s := gate.Settings{Logs: &gate.Logs{Dir: t.TempDir()}}
		f, err := s.Hold(t.Context(), filepath.Join(root, "ws"), nil).TempLog("run")
		if err != nil {
			t.Fatal(err)
		}
		log := f.Name()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		switch name {
		case "nothing":
		case "a folder": // which gets the number of the old one on some file systems
			err = os.Remove(log)
		default: // the old one stays, so that no other file gets its number
			err = os.Rename(log, log+".old")
		}
		if err != nil {
			t.Fatal(err)
		}
		if replace != nil {
			if err := replace(log); err != nil {
				t.Fatal(err)
			}
		}
		if a := s.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{{Kind: gate.Read, Path: log}}).Accesses()[0]; a.Inside != (name == "nothing") {
			t.Errorf("%s: inside %v", name, a.Inside)
		}
	}
}

// A file is a program if it can be started. Without a gate nobody looks.
func TestIsProgram(t *testing.T) {
	dir := t.TempDir()
	tool, text := filepath.Join(dir, "tool"), filepath.Join(dir, "text")
	if err := errors.Join(os.WriteFile(tool, nil, 0o755), os.WriteFile(text, nil, 0o600)); err != nil { //nolint:gosec // as a program
		t.Fatal(err)
	}
	for name, g := range map[string]*gate.Gate{"free": gate.Free(false), "held": gate.Settings{Environ: gate.Environ{}}.Hold(t.Context(), dir, nil)} {
		for path, want := range map[string]bool{tool: true, text: runtime.GOOS == "windows", dir: false, tool + "2": false} {
			if err := g.IsProgram(path); (err == nil) != want {
				t.Errorf("%s, %s: %v", name, path, err)
			}
		}
	}
	var none *gate.Gate
	if err := none.IsProgram(tool); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("without a gate: %v", err)
	}
}

// If the call ends before anybody is asked, its gate is as strict, and has the environment of the call.
func TestHoldTooLate(t *testing.T) {
	t.Setenv("KX_TEST_MARK", "process")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g := gate.Settings{Environ: gate.Environ{}}.Hold(ctx, t.TempDir(), []gate.Access{{Kind: gate.Read, Path: t.TempDir()}})
	if got := g.Environ().Get("KX_TEST_MARK"); got != "" || !g.Held() {
		t.Errorf("it has %q of the process", got)
	}
	if err := g.IsProgram(`\\server\share\tool.exe`); runtime.GOOS == "windows" && !errors.Is(err, fsx.ErrOtherComputer) {
		t.Errorf("another computer: %v", err)
	}
}

// Find is asked with the gate of the call. If it finds nothing, nothing is told.
func TestHoldFinds(t *testing.T) {
	root := place(t)
	tool := filepath.Join(root, "ws", "tool")
	list := gate.Settings{Environ: gate.Environ{"A=1"}}.Hold(t.Context(), filepath.Join(root, "ws"), []gate.Access{
		{Kind: gate.Run, Given: "one", Tool: true, Find: func(g *gate.Gate) string { return tool + g.Environ().Get("A") }},
		{Kind: gate.Run, Given: "two", Tool: true, Find: func(*gate.Gate) string { return "" }},
	}).Accesses()
	if len(list) != 1 || list[0].Given != "one" || list[0].Path != tool+"1" {
		t.Errorf("told %+v", list)
	}
}

// A gate looks for a program where its environment says, and nobody without a gate does.
func TestFindProgram(t *testing.T) {
	ws := filepath.Join(place(t), "ws")
	name := tool(t, ws, "tool")
	var none *gate.Gate
	if _, err := none.FindProgram(ws, name); !errors.Is(err, gate.ErrRefused) {
		t.Errorf("without a gate: %v", err)
	}
	e := gate.Environ{"PATH=" + ws}
	for how, g := range map[string]*gate.Gate{"held": gate.Settings{Environ: e}.Hold(t.Context(), ws, nil), "free": gate.Free(false)} {
		for _, name := range []string{name, "." + sep + name, filepath.Join(ws, name), "kx-no-such", "." + sep + "kx-no-such", ""} {
			want, wantErr := e.FindProgram(ws, name)
			if how == "free" {
				want, wantErr = gate.Environ(nil).FindProgram(ws, name)
			}
			got, err := g.FindProgram(ws, name)
			if got != want || fmt.Sprint(err) != fmt.Sprint(wantErr) {
				t.Errorf("%s, %q: %q, %v; want %q, %v", how, name, got, err, want, wantErr)
			}
		}
	}
}
