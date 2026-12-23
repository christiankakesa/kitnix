// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// ErrBusy is returned by Lock when another kx kept a file locked too long.
var ErrBusy = errors.New("another kx is changing it")

// lockWait is how long Lock waits for one file. An edit takes milliseconds.
var lockWait = 10 * time.Second

// Lock makes the calling kx the only one to change these files, in this
// process or another, until unlock is called. Hold it from before a file is
// read until its new content is in place, or an edit made meanwhile is lost.
//
// The locks are advisory: other programs do not see them. A file that does not
// exist, or that is on a file system without locks, is not locked. The error is
// ErrBusy or that of ctx.
func Lock(ctx context.Context, paths ...string) (unlock func(), err error) {
	var held []func()
	unlock = func() {
		for _, u := range slices.Backward(held) {
			u()
		}
		held = nil
	}
	for _, p := range lockOrder(paths) {
		u, err := lockOne(ctx, p)
		if err != nil {
			unlock()
			return nil, err
		}
		held = append(held, u)
	}
	return unlock, nil
}

// lockOrder resolves links and gives every file once, in an order that is the
// same for all callers: two of them never wait for each other.
func lockOrder(paths []string) []string {
	var real []string
	for _, p := range paths {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			if abs, err := filepath.Abs(r); err == nil {
				real = append(real, abs)
			}
		}
	}
	slices.Sort(real)
	var out []string
	var infos []os.FileInfo
	for _, p := range real {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		// Two names of one file (a hard link, or another case) are one lock.
		if slices.ContainsFunc(infos, func(o os.FileInfo) bool { return os.SameFile(o, info) }) {
			continue
		}
		out, infos = append(out, p), append(infos, info)
	}
	return out
}

func lockOne(ctx context.Context, path string) (func(), error) {
	start, pause := time.Now(), time.Millisecond
	for {
		unlock, busy := tryLock(path, time.Since(start))
		if !busy {
			return unlock, nil
		}
		if time.Since(start) > lockWait {
			return nil, &os.PathError{Op: "lock", Path: path, Err: ErrBusy}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		pause = min(2*pause, 20*time.Millisecond)
	}
}
