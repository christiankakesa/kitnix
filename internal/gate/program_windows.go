// SPDX-License-Identifier: Apache-2.0

//go:build windows

package gate

import (
	"os/exec"
	"strings"
	"syscall"
)

// setProcessGroup is a no-op on Windows. Known limitation: killTree ends the
// program only; processes it started may keep running.
func setProcessGroup(*exec.Cmd) {}

// setBatchLine has cmd run the batch file at path, which can be relative to cmd.Dir. Windows
// starts cmd for it, which takes the file from the command line and not from cmd.Path. In
// quotes, no sign in the path has a meaning but %, for which %cd:~,% stands: a variable that
// is always there, cut to nothing. The outer quotes are removed by cmd. The arguments are
// what they are without this.
func setBatchLine(cmd *exec.Cmd, path string) {
	line := `""` + strings.ReplaceAll(path, "%", "%%cd:~,%") + `"`
	for _, a := range cmd.Args[1:] {
		line += " " + syscall.EscapeArg(a)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = new(syscall.SysProcAttr)
	}
	cmd.SysProcAttr.CmdLine = line + `"`
}

func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
