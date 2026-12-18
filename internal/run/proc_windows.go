// SPDX-License-Identifier: Apache-2.0

//go:build windows

package run

import "os/exec"

// setProcessGroup is a no-op on Windows. Known limitation: a timeout kills the
// direct child only; processes it started may keep running.
func setProcessGroup(*exec.Cmd) {}

func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
