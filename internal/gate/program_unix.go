// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package gate

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the program in its own process group so that killTree
// ends everything it started, too.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// setBatchLine is for Windows: no other system has batch files.
func setBatchLine(*exec.Cmd, string) {}

func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
