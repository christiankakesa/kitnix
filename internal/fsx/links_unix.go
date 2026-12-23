// SPDX-License-Identifier: Apache-2.0

//go:build unix

package fsx

import (
	"os"
	"syscall"
)

// Links is the number of names (hard links) that a file has. A write through
// a rename gives the new content to one of them only.
func Links(path string) int {
	st, err := os.Stat(path)
	if err != nil {
		return 1
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Nlink)
	}
	return 1
}
