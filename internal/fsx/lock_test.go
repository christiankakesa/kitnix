// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// waitUpTo sets how long Lock waits, for this test.
func waitUpTo(t *testing.T, d time.Duration) {
	t.Helper()
	old := lockWait
	lockWait = d
	t.Cleanup(func() { lockWait = old })
}

// crowdWait is for tests with many callers at once: they are about who waits
// for whom, not about the speed of the machine. Callers that block each other
// for good still fail, only later.
const crowdWait = time.Minute

func TestLock(t *testing.T) {
	dir := t.TempDir()
	a, b, link, gone := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "hard"), filepath.Join(dir, "gone")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(a, link); err != nil {
		link = a
	}
	waitUpTo(t, crowdWait) // not about the speed of the machine, but for the file that stays locked

	// One file under several names, and a missing one, are no deadlock.
	unlock, err := Lock(context.Background(), b, a, link, a, gone, dir)
	if err != nil {
		t.Fatal(err)
	}
	waitUpTo(t, 50*time.Millisecond)
	if _, err := Lock(context.Background(), a); !errors.Is(err, ErrBusy) {
		t.Errorf("a locked file: error %v, want ErrBusy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, wait := range []time.Duration{lockWait, -time.Second} { // or no time is left, as on a slow machine
		waitUpTo(t, wait)
		if _, err := Lock(ctx, b); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled, with %v to wait: error %v", wait, err)
		}
	}
	waitUpTo(t, crowdWait)
	unlock()
	unlock, err = Lock(context.Background(), a, b)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	unlock()
}

func TestRefusal(t *testing.T) {
	var r refusal
	now := time.Now()
	for i, c := range []struct{ wait, want time.Duration }{
		{0, 0}, {holdWait / 2, holdWait / 2}, {holdWait, holdWait * 3 / 2}, // one row
		{holdWait * 2, 0}, {holdWait / 2, holdWait / 2}, // after a pause, a new one
	} {
		now = now.Add(c.wait)
		if got := r.add(now); got != c.want {
			t.Errorf("refusal %d: %s since the first, want %s", i, got, c.want)
		}
	}
}

// What Lock does when the system refuses locks, as Windows can.
func TestLockRefused(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { try = tryLock }()
	none := func() {}

	// Always: both files are soon taken for files without locks.
	try = func(_ string, denied *refusal) (func(), bool) {
		denied.add(time.Now())
		return none, true
	}
	start := time.Now()
	if _, err := Lock(context.Background(), a, b); err != nil {
		t.Errorf("always refused: after %s: %v", time.Since(start), err)
	}

	// b is refused for a moment; another kx holds a for over a second; b is
	// refused for a moment again. Both must be locked in the end.
	var released time.Time
	again := 0
	locked := map[string]bool{}
	try = func(path string, denied *refusal) (func(), bool) {
		switch {
		case filepath.Base(path) == "a" && !released.IsZero() && time.Since(released) < 1200*time.Millisecond:
			*denied = refusal{}
			return none, true
		case filepath.Base(path) == "b" && again < 3:
			if !released.IsZero() && time.Since(released) >= 1200*time.Millisecond {
				again++
			}
			denied.add(time.Now())
			return none, true
		}
		*denied = refusal{}
		locked[filepath.Base(path)] = true
		return func() {
			delete(locked, filepath.Base(path))
			if released.IsZero() {
				released = time.Now()
			}
		}, false
	}
	unlock, err := Lock(context.Background(), a, b)
	if err != nil {
		t.Fatal(err)
	}
	if !locked["a"] || !locked["b"] {
		t.Errorf("it went on with only these locked: %v", locked)
	}
	unlock()
}

// The holder replaces the file, as an edit does: whoever waited must see it.
func TestLockFollowsRename(t *testing.T) {
	waitUpTo(t, crowdWait)
	p := filepath.Join(t.TempDir(), "n")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const n = 40
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			unlock, err := Lock(context.Background(), p)
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			old, err := os.ReadFile(p)
			if err == nil {
				err = WriteFileAtomic(p, append(old, '.'), 0o600)
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if b, err := os.ReadFile(p); err != nil || len(b) != n {
		t.Errorf("%d of %d changes are in the file, %v", len(b), n, err)
	}
}

// Calls that take the same two files in opposite orders do not stall each
// other: the path order differs when the files have other names.
func TestLockOppositeOrder(t *testing.T) {
	waitUpTo(t, crowdWait)
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	for _, n := range []string{"1", "2"} {
		if err := os.WriteFile(at(n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for old, name := range map[string]string{"1": "4", "2": "3"} { // 1 < 2, but 4 > 3
		if err := os.Link(at(old), at(name)); err != nil {
			t.Skip("no hard links here: ", err)
		}
	}
	var wg sync.WaitGroup
	for i := range 40 {
		names := []string{at("1"), at("2")}
		if i%2 == 1 {
			names = []string{at("3"), at("4")}
		}
		wg.Go(func() {
			unlock, err := Lock(context.Background(), names...)
			if err != nil {
				t.Error(err)
				return
			}
			time.Sleep(time.Millisecond)
			unlock()
		})
	}
	wg.Wait()
}
