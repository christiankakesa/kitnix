// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package gate

import (
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// tree is a program with what it starts: a process group.
type tree struct{}

func newTree(cmd *exec.Cmd) *tree {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return new(tree)
}

func (*tree) start(cmd *exec.Cmd) error { return cmd.Start() }

func (*tree) kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	group := -cmd.Process.Pid
	if err := syscall.Kill(group, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	if runtime.GOOS != "darwin" {
		return nil
	}
	// On a Mac, a signal to a group misses what one of its programs is starting at that moment, and
	// that goes on. So the group gets it again, until nobody is left in it. Linux does not
	// let a program start another one when it has such a signal.
	left := true
	for wait := time.Millisecond; left && wait < 200*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		left = syscall.Kill(group, syscall.SIGKILL) == nil
	}
	return nil
}

func (*tree) close() {}

// setBatchLine is for Windows: no other system has batch files.
func setBatchLine(*exec.Cmd, string) {}
