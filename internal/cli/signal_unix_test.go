// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/cli"
)

// The test binary is its own kx.
func TestMain(m *testing.M) {
	if os.Getenv("KX_TEST_MAIN") != "" {
		os.Exit(cli.Main(app.Registry(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// A kill or a closed terminal stops what kx runs, too.
func TestSignalStopsChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			mark := filepath.Join(dir, "alive")
			cmd := exec.Command(exe, "run", "--shell", "--", "while true; do echo x >> alive; sleep 0.05; done")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(mark); err == nil {
					break
				} else if time.Now().After(end) {
					_ = cmd.Process.Kill()
					t.Fatal("the program does not run")
				}
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			force := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
			defer force.Stop()
			_ = cmd.Wait()
			before, err := os.ReadFile(mark)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			if after, err := os.ReadFile(mark); err != nil || len(after) != len(before) {
				t.Errorf("the program still runs (%v)", err)
			}
		})
	}
}

// A command that waits for input ends, too, a moment later.
func TestSignalWhileReading(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	cmd := exec.Command(exe, "csv", "-")
	cmd.Stdin = r
	cmd.Env = append(os.Environ(), "KX_TEST_MAIN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	force := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer force.Stop()
	time.Sleep(500 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if got, want := cmd.ProcessState.ExitCode(), 128+int(syscall.SIGTERM); got != want && got != -1 { // -1: before kx was ready for it
		t.Errorf("exit %d, want %d", got, want)
	}
	if cmd.ProcessState.String() == "signal: killed" {
		t.Error("it did not end by itself")
	}
}
