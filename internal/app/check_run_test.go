// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Whoever is asked before a run sees the program that will be started, with all that it is
// given. When the answer is no, nothing is started and nothing is left behind; when it is
// yes, that and nothing else happens.
func TestCheckOfRun(t *testing.T) {
	ext, script, shell, option := "", "#!/bin/sh\necho ran >> marker\n", "sh", "-c"
	if runtime.GOOS == "windows" {
		ext, script, shell, option = ".bat", "@echo ran>>marker\r\n", "cmd", "/C"
	}
	system := func(name string) string { // as the check names it: the folder has no links
		p, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, filepath.Base(p))
	}
	for _, tt := range []struct {
		name string
		args []string
		want []string // x: run, with its arguments; r: read, w: write; + inside; paths from root
		code int
		made []string // what is there after a yes
	}{
		{"run_program_in_the_folder", []string{"--", "./tool", "-a", "b c"}, []string{"x+ ws/tool" + ext + " [-a b c]"}, core.ExitOK, []string{"ws/marker"}},
		{"run_program_in_cwd", []string{"--cwd", "sub", "--", "./tool"}, []string{"x+ ws/sub/tool" + ext + " []", "r+ ws/sub"}, core.ExitOK, []string{"ws/sub/marker"}},
		{"run_program_outside", []string{"--", "../out/tool"}, []string{"x out/tool" + ext + " []"}, core.ExitOK, []string{"ws/marker"}},
		{"run_in_a_folder_outside", []string{"--cwd", "../out", "--", "../ws/tool"}, []string{"x+ ws/tool" + ext + " []", "r out"}, core.ExitOK, []string{"out/marker"}},
		{"run_save", []string{"--save", "new/dir/out.log", "--", "./tool"}, []string{"x+ ws/tool" + ext + " []", "w+ ws/new/dir/out.log"}, core.ExitOK,
			[]string{"ws/marker", "ws/new", "ws/new/dir", "ws/new/dir/out.log"}},
		{"run_save_outside", []string{"--save", "../out/out.log", "--", "./tool"}, []string{"x+ ws/tool" + ext + " []", "w out/out.log"}, core.ExitOK, []string{"out/out.log", "ws/marker"}},
		{"run_times_asks_once", []string{"--times", "3", "--", "./tool"}, []string{"x+ ws/tool" + ext + " []"}, core.ExitOK, []string{"ws/marker"}},
		{"run_shell_shows_the_script", []string{"--shell", "--", "echo ran > marker"}, []string{"x " + system(shell) + " [" + option + " echo ran > marker]"}, core.ExitOK, []string{"ws/marker"}},
		{"run_program_of_the_path", []string{"go", "version"}, []string{"x " + system("go") + " [version]"}, core.ExitOK, nil},
		{"run_no_such_program", []string{"kx-no-such-program", "x"}, []string{"x  [x]"}, core.ExitNotFound, nil},
		{"run_no_such_file", []string{"--save", "new/out.log", "--", "./nosuch"}, []string{"x+ ws/nosuch []", "w+ ws/new/out.log"}, core.ExitNotFound, nil},
		{"run_no_such_cwd", []string{"--cwd", "nosuch", "--", "go", "version"}, []string{"x " + system("go") + " [version]", "r+ ws/nosuch"}, core.ExitNotFound, nil},
		{"run_that_is_not_understood", []string{"--times", "0", "--", "./tool"}, nil, core.ExitUsage, nil},
	} {
		for _, yes := range []bool{false, true} {
			t.Run(tt.name+map[bool]string{false: "_refused", true: "_allowed"}[yes], func(t *testing.T) {
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				for _, dir := range []string{"ws/sub", "out", "tmp"} {
					if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for _, dir := range []string{"ws", "ws/sub", "out"} {
					if err := os.WriteFile(filepath.Join(root, dir, "tool"+ext), []byte(script), 0o755); err != nil { //nolint:gosec // it has to be started
						t.Fatal(err)
					}
				}
				for _, name := range []string{"TMPDIR", "TMP", "TEMP"} { // where the logs go
					t.Setenv(name, filepath.Join(root, "tmp"))
				}
				before := below(t, root)
				var got []string
				check := func(_ context.Context, g *gate.Gate) error {
					for _, a := range g.Accesses() {
						path := a.Target
						if rel, err := filepath.Rel(root, path); path != "" && err == nil && filepath.IsLocal(rel) {
							path = filepath.ToSlash(rel)
						}
						s := map[gate.Kind]string{gate.Read: "r", gate.Write: "w", gate.Run: "x"}[a.Kind] + map[bool]string{true: "+"}[a.Inside] + " " + path
						if a.Kind == gate.Run {
							s += " [" + strings.Join(a.Args, " ") + "]"
						}
						got = append(got, s)
					}
					if !yes {
						return errors.New("the user said no")
					}
					return nil
				}
				o := core.Exec(t.Context(), app.Registry(), append([]string{"run"}, tt.args...), core.Env{Dir: filepath.Join(root, "ws"), Check: check})
				if !slices.Equal(got, tt.want) {
					t.Errorf("asked for %q, want %q", got, tt.want)
				}
				code, want := core.ExitPrecondition, []string(nil)
				if yes {
					code, want = tt.code, tt.made
				}
				if o.Code != code {
					t.Errorf("exit %d, want %d: %s%s", o.Code, code, o.Stdout, o.Stderr)
				}
				var made []string
				for _, p := range below(t, root) {
					if !slices.Contains(before, p) {
						made = append(made, filepath.ToSlash(p))
					}
				}
				made = slices.DeleteFunc(made, func(p string) bool { return yes && p == "tmp/kx-runs" }) // stays, and is empty
				if !slices.Equal(made, want) {
					t.Errorf("made %q, want %q", made, want)
				}
				if b, _ := os.ReadFile(filepath.Join(root, "ws", "marker")); yes && tt.name == "run_times_asks_once" && strings.Count(string(b), "ran") != 3 { //nolint:errcheck // then it is empty
					t.Errorf("it ran %d times, want 3", strings.Count(string(b), "ran"))
				}
			})
		}
	}
}
