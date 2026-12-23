// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package fsx

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// tryLock locks the file itself, so nothing is left behind, and the system
// drops the lock if kx is killed. busy means: try again.
func tryLock(path string, _ *time.Time) (unlock func(), busy bool) {
	none := func() {}
	f, err := flock(path, os.O_RDONLY)
	if errors.Is(err, syscall.EBADF) {
		f, err = flock(path, os.O_RDWR) // NFS wants a file open for writing
	}
	if err != nil {
		// Not busy: a file system without locks, or a file that cannot be
		// opened; reading it will give the error.
		return none, errors.Is(err, syscall.EWOULDBLOCK)
	}
	unlock = func() { _ = f.Close() }
	// An edit renames a new file over the old one. If that happened since the
	// open, this lock is on the old file, which nobody else will look at.
	mine, err := f.Stat()
	now, nowErr := os.Stat(path)
	if err != nil || nowErr != nil || !os.SameFile(mine, now) {
		unlock()
		return none, nowErr == nil
	}
	// On an SMB share the lock keeps everybody else from reading, this very
	// process included when it opens the file again.
	if _, err := ReadHead(path, 1); errors.Is(err, fs.ErrPermission) {
		unlock()
		return none, false
	}
	return unlock, false
}

func flock(path string, mode int) (*os.File, error) {
	f, err := os.OpenFile(path, mode|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
