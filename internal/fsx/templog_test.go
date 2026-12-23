// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The folder of another user cannot be written to.
func TestTempLog(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder without write access")
	}
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	if err := os.Mkdir(filepath.Join(dir, "kx-runs"), 0o500); err != nil {
		t.Fatal(err)
	}
	f, err := TempLog("run-*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !strings.HasPrefix(f.Name(), filepath.Join(dir, "kx-runs-")) {
		t.Errorf("the log is %s", f.Name())
	}
}
