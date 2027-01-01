// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package gate_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// Nothing gets away, whatever the program is doing when it is stopped: starting others, or waiting.
func TestNothingGetsAway(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool")
	// Each of the others would leave a file, in two seconds.
	script := "#!/bin/sh\nfor i in 1 2 3 4 5 6 7 8; do\n(sleep 2; echo x > \"$1.$i\") >/dev/null 2>&1 &\necho started\ndone\nwait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	const rounds = 60
	late := make([]bool, rounds) // rounds in which the program was stopped too late to say anything
	var all sync.WaitGroup
	free := make(chan struct{}, 4)
	for i := range rounds {
		free <- struct{}{}
		all.Go(func() {
			defer func() { <-free }()
			cmd, err := gate.Free(false).Command(t.Context(), dir, path, filepath.Join(dir, fmt.Sprint("left", i)))
			if err != nil {
				t.Error(err)
				return
			}
			started := firstWrite(make(chan struct{}, 1))
			cmd.Stdout = started
			began := time.Now()
			if err := cmd.Start(); err != nil {
				t.Error(err)
				return
			}
			<-started
			time.Sleep(time.Duration(i%20) * 500 * time.Microsecond)
			if err := cmd.Cancel(); err != nil {
				t.Error(err)
			}
			late[i] = time.Since(began) > 1500*time.Millisecond
			_ = cmd.Wait() // it was killed
		})
	}
	all.Wait()
	time.Sleep(2500 * time.Millisecond)
	counted := 0
	for i := range rounds {
		if late[i] {
			continue
		}
		counted++
		if left, err := filepath.Glob(filepath.Join(dir, fmt.Sprint("left", i, ".*"))); err != nil || len(left) > 0 {
			t.Errorf("round %d: %d programs went on, %v", i, len(left), err)
		}
	}
	if counted < rounds/2 {
		t.Errorf("only %d of %d rounds were fast enough to count", counted, rounds)
	}
}

// firstWrite says that there is output.
type firstWrite chan struct{}

func (w firstWrite) Write(b []byte) (int, error) {
	select {
	case w <- struct{}{}:
	default:
	}
	return len(b), nil
}
