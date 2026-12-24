// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package script

import (
	"os"
	"runtime"
)

// thisProgram is the file this process runs from. On Linux that is this very
// program, also after an update replaced its file. macOS has nothing like it.
func thisProgram() (string, error) {
	if runtime.GOOS == "linux" {
		const self = "/proc/self/exe"
		if _, err := os.Stat(self); err == nil {
			return self, nil
		}
	}
	return os.Executable()
}
