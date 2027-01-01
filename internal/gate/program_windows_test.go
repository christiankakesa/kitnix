// SPDX-License-Identifier: Apache-2.0

//go:build windows

package gate_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// What a program has started ends with it when the call ends, and not when it ends by itself:
// then it is meant to stay. It is the same for what the program asks Windows to start outside of
// its job, which has to be possible.
func TestProgramIsStoppedWithWhatItStarted(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, role string
		tool       bool // for the work of kx, in a call that is held
		stop, ends bool
	}{
		{"Command_that_is_stopped_ends_all", "waits", false, true, true},
		{"Tool_that_is_stopped_ends_all", "waits", true, true, true},
		{"Command_that_ends_leaves_the_other", "ends", false, false, false},
		{"Command_that_is_stopped_ends_what_wants_to_be_outside", "waits outside", false, true, true},
		{"Command_that_ends_leaves_what_wants_to_be_outside", "ends outside", false, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "pid")
			t.Setenv("KX_TEST_ROLE", tt.role)
			t.Setenv("KX_TEST_PID", file)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			const arg = "-test.run=^TestAsAProgram$"
			cmd, err := gate.Free(false).Command(ctx, t.TempDir(), self, arg)
			if tt.tool {
				cmd, err = gate.Hold(ctx, t.TempDir(), []gate.Access{{Kind: gate.Run, Path: self, Tool: true}}).Tool(ctx, self, arg)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var pid []byte
			for range 200 {
				if pid, err = os.ReadFile(file); err == nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			id, err := strconv.Atoi(string(pid))
			if err != nil {
				cancel()
				_ = cmd.Wait() // it was killed
				t.Fatalf("the program could not start the other: %s", pid)
			}
			other, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(id)) //nolint:gosec // it is one
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = windows.TerminateProcess(other, 1) // if it is still there
				_ = windows.CloseHandle(other)
			}()
			if tt.stop {
				cancel()
			}
			if err := cmd.Wait(); (err != nil) != tt.stop {
				t.Errorf("error %v", err)
			}
			wait := uint32(300)
			if tt.ends {
				wait = 10_000
			}
			if got, err := windows.WaitForSingleObject(other, wait); err != nil || (got == windows.WAIT_OBJECT_0) != tt.ends {
				t.Errorf("the other program has ended: %v, want %v, error %v", got == windows.WAIT_OBJECT_0, tt.ends, err)
			}
		})
	}
}

// TestAsAProgram is the program of the test above, and the one that it starts.
func TestAsAProgram(t *testing.T) {
	role, file := os.Getenv("KX_TEST_ROLE"), os.Getenv("KX_TEST_PID")
	if role == "" {
		t.Skip("a part of another test")
	}
	if role == "other" {
		time.Sleep(time.Minute)
		return
	}
	role, out := strings.CutSuffix(role, " outside")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAsAProgram$")
	if out {
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	}
	cmd.Env = append(os.Environ(), "KX_TEST_ROLE=other")
	pid := ""
	if err := cmd.Start(); err != nil {
		pid = err.Error()
	} else {
		pid = strconv.Itoa(cmd.Process.Pid)
	}
	if err := os.WriteFile(file+"x", []byte(pid), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+"x", file); err != nil { // all of it at once
		t.Fatal(err)
	}
	if role == "ends" {
		os.Exit(0) // without the end of the context, which would stop the other
	}
	time.Sleep(time.Minute)
}

// Every start takes the time of this.
func BenchmarkStart(b *testing.B) {
	for b.Loop() {
		cmd, err := gate.Free(false).Command(b.Context(), "", "cmd", "/c", "exit")
		if err != nil {
			b.Fatal(err)
		}
		if err := cmd.Run(); err != nil {
			b.Fatal(err)
		}
	}
}

// kx changes the command line only where cmd misreads the name of a batch file. A script can
// show its name, and that is to stay what it was.
func TestCommandLineOfABatchFile(t *testing.T) {
	root := t.TempDir()
	if strings.ContainsAny(root, " &^(),;=%") {
		t.Skip("the temporary folder has such a sign itself:", root)
	}
	for _, dir := range []string{"sub", "my dir", "a&b"} {
		tool(t, filepath.Join(root, dir), "tool")
	}
	tool(t, root, "tool(1)")
	tool(t, root, "50%off")
	if err := os.WriteFile(filepath.Join(root, "sub", "prog.exe"), nil, 0o755); err != nil { //nolint:gosec // it has to look like a program
		t.Fatal(err)
	}
	slash := filepath.ToSlash(root)
	for _, tt := range []struct{ name, want string }{
		{`.\sub\tool`, ""}, {`sub\tool.bat`, ""}, {slash + "/sub/tool.bat", ""}, {root + `\sub\tool`, ""}, {slash[2:] + "/sub/tool", ""},
		{"./sub/prog", ""}, {"./sub/prog.exe", ""}, {"./sub/nosuch", ""}, {"cmd", ""}, {"nosuch", ""}, {`.\50%off`, ""},
		{"./sub/tool", `""./sub/tool" a "b c""`},
		{`.\sub/tool.bat`, `"".\sub/tool.bat" a "b c""`},
		{`my dir\tool`, `""my dir\tool" a "b c""`},
		{slash + "/my dir/tool", `""` + slash + `/my dir/tool" a "b c""`},
		{`a&b\tool`, `""a&b\tool" a "b c""`},
		{`.\tool(1)`, `"".\tool(1)" a "b c""`}, // else tool is started, with (1) as an argument
	} {
		cmd, err := gate.Free(false).Command(t.Context(), root, tt.name, "a", "b c")
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if cmd.SysProcAttr != nil {
			got = cmd.SysProcAttr.CmdLine
		}
		if got != tt.want {
			t.Errorf("%s: command line %q, want %q", tt.name, got, tt.want)
		}
	}
}
