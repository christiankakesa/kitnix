// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FarLinks makes links in dir, each with a long way round to the one before it. The
// first leads to the file to. Kitnix resolves near, but not far, which most systems
// still follow.
func FarLinks(t *testing.T, dir, to string) (near, far string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 11 {
		near, far = far, fmt.Sprint("l", i)
		// 401 steps for each, in a text that is not too long for macOS.
		if err := os.Symlink(filepath.FromSlash(strings.Repeat("x/../", 200))+to, filepath.Join(dir, far)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		to = far
	}
	return near, far
}
