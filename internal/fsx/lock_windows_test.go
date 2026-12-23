// SPDX-License-Identifier: Apache-2.0

//go:build windows

package fsx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Without write access to the lock folder files are not
// locked, and that is soon clear, for many files too.
func TestLockDenied(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMP", dir)
	locks := filepath.Join(dir, "kx-locks")
	if err := os.Mkdir(locks, 0o700); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	// Everyone may not create files (WD) in the folder.
	if out, err := exec.Command("icacls", locks, "/deny", "*S-1-1-0:(WD)").CombinedOutput(); err != nil {
		t.Skipf("icacls: %v: %s", err, out)
	}
	defer func() { _ = exec.Command("icacls", locks, "/remove:d", "*S-1-1-0").Run() }()
	if f, err := os.Create(filepath.Join(locks, "x")); err == nil {
		f.Close()
		t.Skip("the folder is still writable")
	}
	start := time.Now()
	unlock, err := Lock(context.Background(), paths...)
	if err != nil {
		t.Fatalf("after %s: %v", time.Since(start), err)
	}
	unlock()
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
}
