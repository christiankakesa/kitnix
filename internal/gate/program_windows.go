// SPDX-License-Identifier: Apache-2.0

//go:build windows

package gate

import "os/exec"

// setProcessGroup is a no-op on Windows. Known limitation: killTree ends the
// program only; processes it started may keep running.
func setProcessGroup(*exec.Cmd) {}

func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
