// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"os"
	"path/filepath"
	"strconv"
)

// TempLog creates a log file for the user to read later, in a folder for such
// files. That folder is private, and the temporary folder is shared by all
// users on Unix: whoever comes second gets a folder with the user's number.
func TempLog(pattern string) (*os.File, error) {
	var first error
	names := []string{"kx-runs"}
	if id := os.Getuid(); id >= 0 { // -1 on Windows, where the folder is the user's own
		names = append(names, "kx-runs-"+strconv.Itoa(id))
	}
	for _, name := range names {
		dir := filepath.Join(os.TempDir(), name)
		_ = os.MkdirAll(dir, 0o700)
		f, err := os.CreateTemp(dir, pattern)
		if err == nil {
			return f, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}
