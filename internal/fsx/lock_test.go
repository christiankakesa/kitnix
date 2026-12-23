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
	defer func(d time.Duration) { lockWait = d }(lockWait)
	lockWait = 50 * time.Millisecond

	// One file under several names, and a missing one, are no deadlock.
	unlock, err := Lock(context.Background(), b, a, link, a, gone, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(context.Background(), a); !errors.Is(err, ErrBusy) {
		t.Errorf("a locked file: error %v, want ErrBusy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Lock(ctx, b); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: error %v", err)
	}
	unlock()
	unlock, err = Lock(context.Background(), a, b)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	unlock()
}

// The holder replaces the file, as an edit does: whoever waited must see it.
func TestLockFollowsRename(t *testing.T) {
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
