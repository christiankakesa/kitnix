// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package gate_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A named pipe can take the place of a file after the look at it. That does not make a call wait
// for somebody who reads.
func TestPipeTakesThePlace(t *testing.T) {
	dir := t.TempDir()
	file, pipe, path := filepath.Join(dir, "file"), filepath.Join(dir, "pipe"), filepath.Join(dir, "path")
	if err := errors.Join(os.WriteFile(file, nil, 0o600), syscall.Mkfifo(pipe, 0o600), os.Link(file, path)); err != nil {
		t.Skip(err)
	}
	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				stopped <- nil
				return
			default:
			}
			next := filepath.Join(dir, "next")
			if err := errors.Join(os.Link([]string{pipe, file}[i%2], next), os.Rename(next, path)); err != nil {
				stopped <- err
				return
			}
		}
	}()
	g := gate.Settings{}.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Write, Path: path}})
	opened := make(chan [2]int, 1)
	go func() {
		var n [2]int
		for start := time.Now(); time.Since(start) < 500*time.Millisecond; {
			f, err := g.Overwrite(path)
			if err == nil {
				n[0]++
				err = f.Close()
			} else if errors.Is(err, fsx.ErrSpecial) || errors.Is(err, syscall.ENXIO) || errors.Is(err, fs.ErrNotExist) {
				n[1]++
				err = nil
			}
			if err != nil {
				t.Error(err)
			}
		}
		opened <- n
	}()
	select {
	case n := <-opened:
		if n[0] == 0 || n[1] == 0 {
			t.Errorf("the two did not meet: %d opened, %d not", n[0], n[1])
		}
	case <-time.After(20 * time.Second):
		t.Fatal("a call waits")
	}
	close(stop)
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}
