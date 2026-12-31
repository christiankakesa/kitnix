// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// toolPlace has programs that say where they are, and links to them. The calls are made in
// ws; out is beside it, and host is another folder that the process can be in.
func toolPlace(t *testing.T) (root, ext string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := "#!/bin/sh\necho "
	if runtime.GOOS == "windows" {
		ext, start = ".bat", "@echo "
	}
	for _, name := range []string{"ws/tool", "ws/sub/tool", "ws/bin/mine", "ws/a/x", "ws/-x/tool", "out/tool", "out/deep/tool", "host/tool", "host/bin/mine"} {
		file := filepath.Join(root, name+ext)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(start+"I am "+name+"\n"), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	name := start + "$0\n"
	if runtime.GOOS == "windows" {
		name = start + "one name\r\n" // cmd is given the full path
	}
	if err := os.WriteFile(filepath.Join(root, "ws", "sub", "name"+ext), []byte(name), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	for link, to := range map[string]string{
		"to-ws": "ws", "ws/to-out": "../out", "ws/to-deep": "../out/deep", "ws/near" + ext: "sub/tool" + ext, "ws/away" + ext: "../out/tool" + ext,
		"ws/other-name" + ext: "sub/name" + ext, "ws/far": strings.Repeat("a/../", 190) + ".",
		"ws/magic" + ext: "/proc/self/cwd/tool" + ext, "ws/hop" + ext: "magic" + ext, "ws/hop-hop" + ext: "hop" + ext, "ws/thread" + ext: "/proc/thread-self/cwd/tool" + ext,
		"ws/by-fd" + ext: "/dev/fd/../cwd/tool" + ext, "ws/climb" + ext: strings.Repeat("../", 40) + "proc/self/cwd/tool" + ext,
	} {
		if err := os.Symlink(filepath.FromSlash(to), filepath.Join(root, link)); err != nil && runtime.GOOS == "windows" {
			t.Skip("no symbolic links here:", err)
		} else if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} { // where the logs go
		t.Setenv(name, t.TempDir())
	}
	return root, ext
}

// What is started is what the check was told, or nothing. The system goes through a path
// once more, in the new process and in the folder of the program, and there a path can lead
// to something else.
func TestRunStartsWhatItSaid(t *testing.T) {
	const unix, linux = "unix", "linux"
	long := strings.Repeat("./", 2037) // the system takes the name, but not with the folder before it
	for _, tt := range []struct {
		name string
		on   string // the systems it is for; Windows goes by the text of a path
		from string // the folder of the process, ws if empty
		args []string
		told string // the program
		file string // behind it; empty: nothing is started
		code int
	}{
		{"run_file", "", "", []string{"./tool"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_full_path", "", "host", []string{"ROOT/ws/tool"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_name_like_an_option", "", "", []string{"--", "-x/tool"}, "ws/-x/tool", "ws/-x/tool", core.ExitOK},
		{"run_through_a_folder_link", "", "", []string{"to-out/tool"}, "out/tool", "out/tool", core.ExitOK},
		{"run_link_to_a_file_inside", "", "", []string{"./near"}, "ws/near", "ws/sub/tool", core.ExitOK},
		{"run_link_to_a_file_outside", "", "", []string{"./away"}, "ws/away", "out/tool", core.ExitOK},
		{"run_in_cwd", "", "", []string{"--cwd", "../out", "--", "./tool"}, "out/tool", "out/tool", core.ExitOK},
		{"run_in_cwd_that_is_a_link", "", "", []string{"--cwd", "to-out", "--", "deep/tool"}, "out/deep/tool", "out/deep/tool", core.ExitOK},
		{"run_up_from_a_link", unix, "", []string{"to-deep/../tool"}, "out/tool", "out/tool", core.ExitOK},
		{"run_up_from_cwd_that_is_a_link", unix, "", []string{"--cwd", "to-deep", "--", "../../ws/near"}, "ws/near", "ws/sub/tool", core.ExitOK},
		{"run_long_way", unix, "", []string{"far/to-out/tool"}, "out/tool", "out/tool", core.ExitOK},
		{"run_too_long_a_way", unix, "", []string{strings.Repeat("far/", 11) + "to-out/tool"}, "", "", core.ExitPrecondition},
		{"run_too_long_a_name", unix, "", []string{long + "to-deep/../tool"}, "", "", core.ExitNotFound},
		{"run_folder_of_the_process", linux, "", []string{"--cwd", "../out", "--", "/proc/self/cwd/tool"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_folder_of_the_thread", linux, "", []string{"--cwd", "../out", "--", "/proc/thread-self/cwd/tool"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_link_to_the_folder_of_the_process", linux, "", []string{"--cwd", "../out", "--", "../ws/magic"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_link_to_the_folder_of_the_thread", linux, "", []string{"--cwd", "../out", "--", "../ws/thread"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_link_to_such_a_link", linux, "", []string{"--cwd", "../out", "--", "../ws/hop-hop"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_link_by_the_open_files", linux, "", []string{"--cwd", "../out", "--", "../ws/by-fd"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_link_up_to_the_root", linux, "", []string{"--cwd", "../out", "--", "../ws/climb"}, "ws/tool", "ws/tool", core.ExitOK},
		{"run_folder_of_the_host", linux, "host", []string{"/proc/self/cwd/tool"}, "host/tool", "host/tool", core.ExitOK},
		{"run_open_file_that_is_not_there", linux, "", []string{"/proc/self/fd/99"}, "", "", core.ExitNotFound},
		{"run_from_a_relative_PATH", "", "host", []string{"--cwd", "sub", "--", "mine"}, "host/bin/mine", "host/bin/mine", core.ExitOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.on == linux && runtime.GOOS != "linux" || tt.on == unix && runtime.GOOS == "windows" {
				t.Skip("not on this system")
			}
			root, ext := toolPlace(t)
			if tt.from == "" {
				tt.from = "ws"
			}
			t.Chdir(filepath.Join(root, tt.from))
			t.Setenv("GODEBUG", "execerrdot=0") // a host can allow a relative PATH
			t.Setenv("PATH", "bin"+string(os.PathListSeparator)+os.Getenv("PATH"))
			args := []string{"run"}
			for _, a := range tt.args {
				args = append(args, strings.Replace(a, "ROOT", filepath.ToSlash(root), 1))
			}
			var told gate.Access
			check := func(_ context.Context, g *gate.Gate) error { told = g.Accesses()[0]; return nil }
			o := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: filepath.Join(root, "ws"), Check: check})
			if o.Code != tt.code {
				t.Errorf("exit %d, want %d: %s", o.Code, tt.code, o.Stderr)
			}
			if tt.file == "" {
				if strings.Contains(o.Stdout, "I am") {
					t.Errorf("told %s; it started: %s", told.Target, o.Stdout)
				}
				return
			}
			if want := filepath.Join(root, tt.told+ext); told.Target != want || told.Inside != strings.HasPrefix(tt.file, "ws/") {
				t.Errorf("told %s, inside %v; want %s", told.Target, told.Inside, want)
			}
			if !strings.Contains(o.Stdout, "I am "+tt.file+"\n") {
				t.Errorf("told %s; it said: %s%s", told.Target, o.Stdout, o.Stderr)
			}
		})
	}
}

// A call that is held to what it said gives the text that kx gives, also in a folder that
// is itself reached by a link.
func TestRunHeldAsFree(t *testing.T) {
	yes := func(context.Context, *gate.Gate) error { return nil }
	calls := [][]string{
		{"--", "[go,test]"}, {"--cwd", "sub", "--", "[go,test]"}, {"--cwd", "nosuch", "--", "[go,test]"}, {"--cwd", "../out", "--", "[go,test]"},
		{"--", "../out/tool x"}, {"--", "../out/nosuch x"}, {"--", "../out/nosuch"}, {"--", "../out"}, {"--", "./sub"}, {"--", "nosuch/../tool"},
		{"--", "./other-name"}, {"--", "sub/name"}, {"--", "./sub//./name"}, {"--cwd", "sub", "--", "./name"},
		{"--", "sub/tool"}, {"--", "to-out/tool"}, {"--", "far/tool"},
		{"--cwd", "su", "--", "./tool"}, {"--cwd", "tool", "--", "./tool"}, {"--cwd", "", "--", "./tool"}, {"--cwd", "to-out", "--", "deep/tool"},
		{"--save", "", "--", "./tool"}, {"--save", "sub", "--", "./tool"}, {"--save", "x/y.log", "--", "nosuchprog"},
		{"--shell", "--", "echo hello"}, {"--shell", "--", "nosuchprog"}, {"--shell", "--", "echo $PWD"},
	}
	if runtime.GOOS != "windows" { // where the first two have other errors, and a program sees its real folder
		calls = append(calls, []string{"--", "./tool/"}, []string{"--", "./tool/."}, []string{"--shell", "--cwd", "to-out", "--", "pwd"})
	}
	for _, args := range calls {
		root, _ := toolPlace(t)
		var got [2]core.Outcome
		for i, env := range []core.Env{{}, {Check: yes}} {
			env.Dir = filepath.Join(root, "to-ws")
			got[i] = core.Exec(t.Context(), app.Registry(), append([]string{"run"}, args...), env)
			got[i].Stdout = testutil.Mask(got[i].Stdout, `in [0-9.]+m?s`, "in 0ms")
		}
		if got[0] != got[1] {
			t.Errorf("run %q: exit %d\n%s%s--- with a check: exit %d\n%s%s", args, got[0].Code, got[0].Stdout, got[0].Stderr, got[1].Code, got[1].Stdout, got[1].Stderr)
		}
	}
}

// A folder can have signs in its name that mean something to a shell. On Windows one takes
// part in the start of each batch file. The program that was told is started all the same,
// with the arguments that it gets from kx.
func TestRunInAFolderWithSigns(t *testing.T) {
	file, text := "tool", "#!/bin/sh\necho \"started $*\"\n"
	if runtime.GOOS == "windows" {
		file, text = "tool.bat", "@echo started %*\r\n"
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"plain", "my dir", "a&echo other&b", "a b&echo other", "50%OS%", "%cd%", "(x)", "a^b", "a,b;c=d", "it's"} {
		t.Run(folder, func(t *testing.T) {
			dir := filepath.Join(root, folder)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
				t.Fatal(err)
			}
			var told gate.Access
			check := func(_ context.Context, g *gate.Gate) error { told = g.Accesses()[0]; return nil }
			start := func(env core.Env, name string, args []string) core.Outcome {
				o := core.Exec(t.Context(), app.Registry(), append([]string{"run", "--", name}, args...), env)
				o.Stdout = testutil.Mask(o.Stdout, `in [0-9.]+m?s`, "in 0ms")
				return o
			}
			full := filepath.Join(dir, file)
			for _, args := range [][]string{nil, {"a", "b c"}, {`say "hi"`, "", "%OS%"}, {"a^b", "x & y", "100%"}} {
				want := start(core.Env{Dir: dir}, filepath.FromSlash("./tool"), args) // the name that nothing can be wrong with
				if want.Code != core.ExitOK || !strings.Contains(want.Stdout, "started") {
					t.Fatalf("%q: exit %d\n%s%s", args, want.Code, want.Stdout, want.Stderr)
				}
				for _, tt := range []struct{ from, name string }{
					{dir, "./tool"}, {dir, full}, {dir, filepath.ToSlash(full)}, {root, folder + "/tool"}, {root, filepath.Join(folder, "tool")},
				} {
					if got := start(core.Env{Dir: tt.from}, tt.name, args); got != want {
						t.Errorf("%s %q: exit %d, want %d\n%s%s--- want\n%s%s", tt.name, args, got.Code, want.Code, got.Stdout, got.Stderr, want.Stdout, want.Stderr)
					}
					if got := start(core.Env{Dir: tt.from, Check: check}, tt.name, args); got != want || told.Target != full {
						t.Errorf("%s %q with a check, told %s: exit %d, want %d\n%s%s--- want\n%s%s", tt.name, args, told.Target, got.Code, want.Code, got.Stdout, got.Stderr, want.Stdout, want.Stderr)
					}
				}
			}
		})
	}
}

// Whoever is asked can cut or hide what it is shown, for its log. The program still gets
// what the call said.
func TestCheckCannotChangeTheArguments(t *testing.T) {
	check := func(_ context.Context, g *gate.Gate) error {
		for _, a := range g.Accesses() {
			for i := range a.Args {
				a.Args[i] = "hidden"
			}
		}
		return nil
	}
	o := core.Exec(t.Context(), app.Registry(), []string{"run", "--shell", "--", "echo secret"}, core.Env{Dir: t.TempDir(), Check: check})
	if o.Code != core.ExitOK || !strings.Contains(o.Stdout, "secret") {
		t.Errorf("exit %d: %s%s", o.Code, o.Stdout, o.Stderr)
	}
}
