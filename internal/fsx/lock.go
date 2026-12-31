// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// ErrBusy is returned by Lock when another kx kept a file locked too long.
var ErrBusy = errors.New("another kx is changing it")

// lockWait is how long Lock waits in all. An edit takes milliseconds.
var lockWait = 10 * time.Second

// holdWait is how long Lock waits for a file while it holds others.
const holdWait = 250 * time.Millisecond

// Lock makes the calling kx the only one to change these files, in this
// process or another, until unlock is called. Hold it from before a file is
// read until its new content is in place, or an edit made meanwhile is lost.
//
// The locks are advisory: other programs do not see them. A file that does not
// exist, or that is on a file system without locks, as some network shares are,
// is not locked. The error is ErrBusy or that of ctx.
func Lock(ctx context.Context, paths ...string) (unlock func(), err error) {
	end := time.Now().Add(lockWait)
	denied := map[string]*refusal{} // over all the tries, see tryLock on Windows
	for {
		unlock, err = lockAll(ctx, paths, end, denied)
		if !errors.Is(err, ErrBusy) || time.Now().After(end) {
			return unlock, err
		}
		// Two calls may each hold what the other waits for. Both let go, and
		// try again at different times.
		if err := sleep(ctx, time.Duration(rand.Int64N(int64(20*time.Millisecond)))); err != nil {
			return nil, err
		}
	}
}

// lockAll locks all files or none.
func lockAll(ctx context.Context, paths []string, end time.Time, denied map[string]*refusal) (unlock func(), err error) {
	var held []func()
	unlock = func() {
		for _, u := range slices.Backward(held) {
			u()
		}
		held = nil
	}
	for _, p := range lockOrder(paths) {
		until := end
		if t := time.Now().Add(holdWait); len(held) > 0 && t.Before(end) {
			until = t
		}
		if denied[p] == nil {
			denied[p] = &refusal{}
		}
		u, err := lockOne(ctx, p, until, denied[p])
		if err != nil {
			unlock()
			return nil, err
		}
		held = append(held, u)
	}
	return unlock, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// lockOrder resolves links and gives every file once, by path: callers that
// lock the same files take them in the same order and hardly ever block each
// other. A file with two names (a hard link, or another case) can still come
// in another order; Lock deals with that. A path that cannot be resolved is left out:
// to write to it is an error, too.
func lockOrder(paths []string) []string {
	var real []string
	for _, p := range paths {
		if r, err := EvalSymlinks(p); err == nil {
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

// try is tryLock, but in tests.
var try = tryLock

func lockOne(ctx context.Context, path string, until time.Time, denied *refusal) (func(), error) {
	pause := time.Millisecond
	for {
		unlock, busy := try(path, denied)
		if !busy || denied.final {
			return unlock, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if time.Now().After(until) {
			return nil, &os.PathError{Op: "lock", Path: path, Err: ErrBusy}
		}
		if err := sleep(ctx, pause); err != nil {
			return nil, err
		}
		pause = min(2*pause, 20*time.Millisecond)
	}
}

// refusal is a row of tries that the system refused, without saying that
// another program holds the lock.
type refusal struct {
	first, last time.Time
	final       bool // it went on for so long that there is no lock to be had
}

// add notes one more refusal and gives the time since the first in the row,
// which is final after a second: a file being deleted takes a moment only. A
// row ends when nobody has tried for a while: Lock may have waited for another
// file meanwhile, and what is refused now has another reason.
func (r *refusal) add(now time.Time) time.Duration {
	if now.Sub(r.last) > holdWait {
		r.first = now
	}
	r.last = now
	since := now.Sub(r.first)
	if since >= time.Second {
		r.final = true
	}
	return since
}
