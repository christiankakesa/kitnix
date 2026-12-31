// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// On Windows, copies of this test are the programs.
func TestMain(m *testing.M) {
	if testutil.Name() == "tool" {
		dir, err := os.Getwd()
		fmt.Println("version", strings.ReplaceAll(dir, " ", "_"), err)
		return
	}
	os.Exit(m.Run())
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
			cmd := exec.CommandContext(t.Context(), tt.path)
			InOwnFolder(FFmpeg, cmd)
			out, err := cmd.Output()
			if got := ParseVersion(string(out)); err != nil || got != bin {
				t.Errorf("it starts in %q, %v, want %s", got, err, bin)
			}
			if got := Version(t.Context(), FFmpeg, tt.path); got != bin {
				t.Errorf("asked for its version, it starts in %q, want %s", got, bin)
			}
		})
	}
	cmd := exec.CommandContext(t.Context(), "no-such-tool")
	InOwnFolder(FFmpeg, cmd)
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
		if got := Version(t.Context(), tool, path); got != want {
			t.Errorf("with FFREPORT, %s starts in %q, want %s", tool.Name, got, want)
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
		if got, want := Version(t.Context(), Whisper, path), filepath.Join(root, "disk", "bin"); got != want {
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
			p, err := Find(tt.tool)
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
	if _, err := Find(FFmpeg); err == nil || errors.Is(err, ErrBatch) || Next(FFmpeg, err) != "fix KX_FFMPEG or unset it" {
		t.Errorf("a folder: %v", err)
	}
}
