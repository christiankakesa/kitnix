// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package gate_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// Nothing gets away, whatever the program is doing when it is stopped: starting others, or waiting.
func TestNothingGetsAway(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool")
	// Each of the others would leave a file, in two seconds. They do not if only sleep has been stopped: a Mac
	// stops a group one by one, and the shell of a sleep can go on for a moment until it is its turn.
	script := "#!/bin/sh\nfor i in 1 2 3 4 5 6 7 8; do\n(sleep 2 && echo x > \"$1.$i\") >/dev/null 2>&1 &\necho started\ndone\nwait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	const rounds = 60
	late := make([]bool, rounds) // rounds in which the program was stopped too late to say anything
	begins := make([]time.Time, rounds)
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
			begins[i] = time.Now()
			if err := cmd.Start(); err != nil {
				t.Error(err)
				return
			}
			<-started
			time.Sleep(time.Duration(i%20) * 500 * time.Microsecond)
			if err := cmd.Cancel(); err != nil {
				t.Error(err)
			}
			late[i] = time.Since(begins[i]) > 1500*time.Millisecond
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
		left, err := filepath.Glob(filepath.Join(dir, fmt.Sprint("left", i, ".*")))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range left {
			if st, err := os.Stat(file); err != nil {
				t.Error(err)
			} else {
				t.Errorf("round %d: a program went on, and wrote a file %v after the start", i, st.ModTime().Sub(begins[i]))
			}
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

// A call that a host stops leaves nothing behind: ffmpeg can be a script that starts another
// program. The output is open for as long as one of them runs.
func TestToolIsStoppedWithWhatItStarted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 20 &\necho started\nwait\n"), 0o755); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, err := gate.Hold(ctx, dir, []gate.Access{{Kind: gate.Run, Path: path, Tool: true}}).Tool(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	out := onWrite{cancel, make(chan time.Time, 1)}
	cmd.Stdout = out
	if err := cmd.Run(); err == nil {
		t.Error("no error")
	}
	select {
	case at := <-out.at:
		if d := time.Since(at); d > 10*time.Second {
			t.Errorf("took %s: it waited for what the tool had started", d)
		}
	default:
		t.Error("it did not start")
	}
}

// onWrite calls stop at the first output, and keeps when that was.
type onWrite struct {
	stop func()
	at   chan time.Time
}

func (w onWrite) Write(b []byte) (int, error) {
	select {
	case w.at <- time.Now():
		w.stop()
	default:
	}
	return len(b), nil
}

// In kx itself, a tool ends with kx when someone kills both, as a shell does that is closed. In
// a host, it has a group of its own, so that it can be stopped with what it has started.
func TestGroupOfATool(t *testing.T) {
	dir := t.TempDir()
	path, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	for name, tt := range map[string]struct {
		gate *gate.Gate
		own  bool
	}{
		"Tool_with_a_free_gate_is_in_the_group_of_kx":        {gate.Free(false), false},
		"Tool_with_a_gate_that_holds_has_a_group_of_its_own": {gate.Hold(t.Context(), dir, []gate.Access{{Kind: gate.Run, Path: path, Tool: true}}), true},
	} {
		t.Run(name, func(t *testing.T) {
			cmd, err := tt.gate.Tool(t.Context(), path, "20")
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			group, err := syscall.Getpgid(cmd.Process.Pid)
			if err := cmd.Cancel(); err != nil {
				t.Error(err)
			}
			_ = cmd.Wait() // it was killed
			if own := group == cmd.Process.Pid; err != nil || own != tt.own || !own && group != syscall.Getpgrp() {
				t.Errorf("group %d of process %d (%v)", group, cmd.Process.Pid, err)
			}
		})
	}
}
