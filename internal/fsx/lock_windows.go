// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	fileFlagDeleteOnClose = 0x04000000
	errSharingViolation   = syscall.Errno(32)
)

// tryLock opens a file in the user's temporary folder that stands for path and
// that nobody else can open meanwhile. The file to edit cannot be used: an open
// file cannot be replaced. Windows deletes the lock file when the handle is
// closed, also if kx is killed. busy means: try again.
func tryLock(path string, waited time.Duration) (unlock func(), busy bool) {
	none := func() {}
	sum := sha256.Sum256([]byte(strings.ToLower(path)))
	dir := filepath.Join(os.TempDir(), "kx-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return none, false
	}
	name, err := syscall.UTF16PtrFromString(filepath.Join(dir, hex.EncodeToString(sum[:16])))
	if err != nil {
		return none, false
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL|fileFlagDeleteOnClose, 0)
	switch {
	case err == nil:
		return func() { _ = syscall.CloseHandle(h) }, false
	case errors.Is(err, errSharingViolation):
		return none, true
	case errors.Is(err, syscall.ERROR_ACCESS_DENIED):
		// The file is being deleted, which takes a moment; or the folder is
		// not writable, and then there are no locks.
		return none, waited < time.Second
	}
	return none, false
}
