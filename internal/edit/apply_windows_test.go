// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Another program holds c open without sharing deletion, as editors and
// antivirus programs do: Windows then refuses to replace it.
func TestCommitLockedFile(t *testing.T) {
	dir, g, ts := three(t)
	p, err := syscall.UTF16PtrFromString(filepath.Join(dir, "c"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = commit(g, ts)
	if cerr := syscall.CloseHandle(h); cerr != nil {
		t.Fatal(cerr)
	}
	if err == nil || !strings.Contains(err.Error(), "no file was changed") {
		t.Errorf("error: %v", err)
	}
	if got := state(t, dir); got != "a=old b=old c=old" {
		t.Error(got)
	}
}
