// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// On Windows, copies of this test are the programs.
func TestMain(m *testing.M) {
	switch name := testutil.Name(); {
	case name == "tool":
		dir, err := os.Getwd()
		fmt.Println("version", strings.ReplaceAll(dir, " ", "_"), err)
	case strings.HasPrefix(name, "ff"):
		fmt.Println("version", os.Getenv("KX_TEST_MARK"))
	default:
		os.Exit(m.Run())
	}
}

// A tool can take parts of its own from the folder that it starts in. That is not the one of kx.
func TestInOwnFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin, project := filepath.Join(root, "bin"), filepath.Join(root, "some", "project")
	path := filepath.Join(bin, "tool")
	if err := errors.Join(os.Mkdir(bin, 0o755), os.MkdirAll(project, 0o755)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		path = testutil.SelfAs(t, path)
	} else if err := os.WriteFile(path, []byte("#!/bin/sh\necho version $(pwd -P)\n"), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	t.Chdir(project)
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFREPORT", "")
	os.Unsetenv("FFREPORT")
	for _, tt := range []struct{ name, path string }{
		{"InOwnFolder_whole_path", path},
		{"InOwnFolder_path_from_here", filepath.Join("..", "..", "bin", filepath.Base(path))},
		{"InOwnFolder_name_in_the_PATH", "tool"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd, err := gate.Free(false).Tool(t.Context(), tt.path)
			if err != nil {
				t.Fatal(err)
			}
			InOwnFolder(nil, FFmpeg, cmd)
			out, err := cmd.Output()
			if got := ParseVersion(string(out)); err != nil || got != bin {
				t.Errorf("it starts in %q, %v, want %s", got, err, bin)
			}
			if got := Version(t.Context(), gate.Free(false), FFmpeg, tt.path); got != bin {
				t.Errorf("asked for its version, it starts in %q, want %s", got, bin)
			}
		})
	}
	cmd, err := gate.Free(false).Tool(t.Context(), "no-such-tool")
	if err != nil {
		t.Fatal(err)
	}
	InOwnFolder(nil, FFmpeg, cmd)
	if err := cmd.Run(); err == nil {
		t.Error("a program that is not there has started")
	}
	// The log that somebody has asked for stays where it was. whisper.cpp knows no such variable.
	log := "FFREPORT"
	if runtime.GOOS == "windows" {
		log = "ffreport" // the same variable
	}
	t.Setenv(log, "file=a.log")
	for want, tool := range map[string]Tool{project: FFmpeg, bin: Whisper} {
		if got := Version(t.Context(), gate.Free(false), tool, path); got != want {
			t.Errorf("with FFREPORT, %s starts in %q, want %s", tool.Name, got, want)
		}
		t.Setenv(tool.Env, path)
		e := gate.Environ(os.Environ())
		if got := Version(t.Context(), gate.Settings{Environ: e}.Hold(t.Context(), project, Access(e, tool)), tool, path); got != bin {
			t.Errorf("with FFREPORT and a gate that holds, %s starts in %q, want %s", tool.Name, got, bin)
		}
	}
}

// What .. after a link leads to is not what the text says, and kx can be in a folder that is a link itself.
func TestUpFromALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"disk/project", "disk/bin", "home/bin"} { // that in home is the wrong one
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(dir) == "bin" {
			if err := os.WriteFile(filepath.Join(root, dir, "tool"), []byte("#!/bin/sh\necho version $(pwd -P)\n"), 0o755); err != nil { //nolint:gosec // it has to be started
				t.Fatal(err)
			}
		}
	}
	link := filepath.Join(root, "home", "project")
	if err := os.Symlink(filepath.Join(root, "disk", "project"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	t.Chdir(link)
	for _, path := range []string{"../bin/tool", "./../bin/tool", link + "/../bin/tool"} {
		if got, want := Version(t.Context(), gate.Free(false), Whisper, path), filepath.Join(root, "disk", "bin"); got != want {
			t.Errorf("%s starts in %q, want %s", path, got, want)
		}
	}
}

// On Windows, a batch file is none of the tools, and the error says what to do.
func TestFindBatch(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"ffmpeg.bat", "ffprobe", "ffprobe.cmd"} { // with .bat. Windows means .bat
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o755); err != nil { //nolint:gosec // it stands for a program
			t.Fatal(err)
		}
	}
	t.Setenv("USERPROFILE", root) // no .kx/bin
	t.Setenv("HOME", root)
	for _, tt := range []struct {
		name, env, path string
		tool            Tool
	}{
		{"Find_variable_batch_fails", filepath.Join(root, "ffmpeg.bat"), "", FFmpeg},
		{"Find_variable_batch_with_a_dot_fails", filepath.Join(root, "ffmpeg.bat."), "", FFmpeg},
		{"Find_variable_to_which_Windows_adds_cmd_fails", filepath.Join(root, "ffprobe"), "", FFprobe},
		{"Find_batch_in_the_PATH_fails", "", root, FFmpeg},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.tool.Env, tt.env)
			t.Setenv("PATH", tt.path)
			p, err := Find(gate.Free(false), tt.tool)
			if runtime.GOOS != "windows" {
				if errors.Is(err, ErrBatch) {
					t.Errorf("%q: %v", p, err)
				}
				return
			}
			if p != "" || !errors.Is(err, ErrBatch) || !strings.Contains(Next(tt.tool, err), tt.tool.Env+" to the program itself") {
				t.Errorf("%q, error %v", p, err)
			}
		})
	}
	t.Setenv("KX_FFMPEG", root)
	if _, err := Find(gate.Free(false), FFmpeg); err == nil || errors.Is(err, ErrBatch) || Next(FFmpeg, err) != "fix KX_FFMPEG or unset it" {
		t.Errorf("a folder: %v", err)
	}
}

// program makes one that says a variable that it gets, as its version.
func program(t *testing.T, path string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return testutil.SelfAs(t, path)
	}
	text := "#!/bin/sh\necho version \"$KX_TEST_MARK\"\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	return path
}

// The tools are those of the environment that is given, and not of the process.
func TestFind(t *testing.T) {
	root := t.TempDir()
	named, onPath := program(t, filepath.Join(root, "named", "ff")), program(t, filepath.Join(root, "bin", "ffmpeg"))
	process := program(t, filepath.Join(root, "process", "ffmpeg"))
	own := filepath.Join(root, "home", ".kx", "bin", "ffmpeg")
	if runtime.GOOS == "windows" {
		own += ".exe"
	}
	program(t, filepath.Join(root, "home", ".kx", "bin", "x")) // for the folder
	if err := os.WriteFile(own, nil, 0o755); err != nil {      //nolint:gosec // it stands for a program
		t.Fatal(err)
	}
	t.Setenv("KX_FFMPEG", process)
	t.Setenv("PATH", filepath.Dir(process))
	home, path := filepath.Join(root, "home"), "PATH="+filepath.Dir(onPath)
	for _, tt := range []struct {
		name string
		e    gate.Environ
		want string
		none bool // the error is ErrNotFound
	}{
		{"Find_process", nil, process, false},
		{"Find_variable_first", gate.Environ{"KX_FFMPEG=" + named, "HOME=" + home, "USERPROFILE=" + home, path}, named, false},
		{"Find_home_before_path", gate.Environ{"HOME=" + home, "USERPROFILE=" + home, path}, own, false},
		{"Find_path", gate.Environ{path}, onPath, false},
		{"Find_nothing_is_not_found", gate.Environ{}, "", true},
		{"Find_variable_that_is_no_program_fails", gate.Environ{"KX_FFMPEG=" + root, path}, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := gate.Settings{Environ: tt.e}.Hold(t.Context(), root, Access(tt.e, FFmpeg))
			list := g.Accesses()
			if tt.want == "" && len(list) != 0 || tt.want != "" && (len(list) != 1 || list[0].Path != tt.want || !list[0].Tool) {
				t.Errorf("declares %+v, want %q", list, tt.want)
			}
			gates := []*gate.Gate{g}
			if tt.e == nil { // kx has no other one
				gates = append(gates, gate.Free(false))
			}
			for _, g := range gates {
				got, err := Find(g, FFmpeg)
				if got != tt.want || (err == nil) != (tt.want != "") || errors.Is(err, ErrNotFound) != tt.none {
					t.Errorf("%q, error %v, want %q", got, err, tt.want)
				}
			}
		})
	}
	if _, err := Find(nil, FFmpeg); err == nil {
		t.Error("found without a gate")
	}
}

// What is found is asked for its version, and one that is not there does not stop the others.
func TestLook(t *testing.T) {
	root := t.TempDir()
	e := gate.Environ{"KX_FFMPEG=" + program(t, filepath.Join(root, "ff")), "KX_FFPROBE=" + root, "KX_TEST_MARK=7.1"}
	got := Look(t.Context(), gate.Settings{Environ: e}.Hold(t.Context(), root, Access(e, All...)), All...)
	if len(got) != 3 || got[0].Name != "ffmpeg" || got[0].Err != nil || got[0].Version != "7.1" || got[0].Path != e.Get("KX_FFMPEG") {
		t.Errorf("ffmpeg is %+v", got)
	}
	if len(got) != 3 || got[1].Err == nil || errors.Is(got[1].Err, ErrNotFound) || got[1].Path != "" || !errors.Is(got[2].Err, ErrNotFound) {
		t.Errorf("the others are %+v", got)
	}
}

// A host can tell a program that is not there from one that it has to look at.
func TestErrors(t *testing.T) {
	root := t.TempDir()
	batch := filepath.Join(root, "ffmpeg.bat")
	if err := os.WriteFile(batch, nil, 0o755); err != nil { //nolint:gosec // it stands for a program
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	t.Setenv("KX_FFMPEG", program(t, filepath.Join(root, "ff")))
	for name, tt := range map[string]struct {
		ctx  context.Context
		e    gate.Environ
		want error
		text string
	}{
		"not there":      {t.Context(), gate.Environ{}, fs.ErrNotExist, "not found"},
		"ended":          {ended, gate.Environ{}, context.Canceled, "canceled"},
		"ended, as here": {ended, nil, context.Canceled, "canceled"},
		"a wrong path":   {t.Context(), gate.Environ{"KX_FFMPEG=" + root}, nil, "is not an executable file"},
		"a batch file":   {t.Context(), gate.Environ{"KX_FFMPEG=" + batch}, ErrBatch, "KX_FFMPEG=" + batch + " is a batch file"},
		"in the PATH":    {t.Context(), gate.Environ{"PATH=" + root, "PATHEXT=.BAT"}, ErrBatch, "is a batch file"},
	} {
		if runtime.GOOS != "windows" && tt.want == ErrBatch { //nolint:errorlint // this very one
			continue
		}
		f := Here(tt.ctx, tt.e)[0]
		if f.Err == nil || f.Path != "" || f.Name != "ffmpeg" || tt.want != nil && !errors.Is(f.Err, tt.want) || tt.want == nil && errors.Is(f.Err, fs.ErrNotExist) || !strings.Contains(f.Err.Error(), tt.text) {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestVersion(t *testing.T) {
	path := program(t, filepath.Join(t.TempDir(), "ffmpeg"))
	t.Setenv("KX_TEST_MARK", "process")
	e := gate.Environ{"KX_TEST_MARK=given"}
	version := func(e gate.Environ) string {
		e = append(e, "KX_FFMPEG="+path)
		return Version(t.Context(), gate.Settings{Environ: e}.Hold(t.Context(), "", Access(e, FFmpeg)), FFmpeg, path)
	}
	if got := version(e); got != "given" {
		t.Errorf("version %q with an environment", got)
	}
	if got := Version(t.Context(), gate.Free(false), FFmpeg, path); got != "process" {
		t.Errorf("version %q with that of the process", got)
	}
	if got := version(gate.Environ{}); strings.Contains(got, "process") {
		t.Errorf("version %q with an empty environment", got)
	}
}
