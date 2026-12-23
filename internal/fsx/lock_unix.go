// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package fsx

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// tryLock locks the file itself, so nothing is left behind, and the system
// drops the lock if kx is killed. busy means: try again.
func tryLock(path string, _ time.Duration) (unlock func(), busy bool) {
	none := func() {}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return none, false // reading it will give the error
	}
	unlock = func() { _ = f.Close() }
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		unlock()
		return none, true
	}
	if err != nil {
		unlock()
		return none, false // no locks on this file system
	}
	// An edit renames a new file over the old one. If that happened since the
	// open, this lock is on the old file, which nobody else will look at.
	mine, err := f.Stat()
	now, nowErr := os.Stat(path)
	if err != nil || nowErr != nil || !os.SameFile(mine, now) {
		unlock()
		return none, nowErr == nil
	}
	return unlock, false
}
