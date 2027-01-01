// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package kap_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/kap"
)

// A named pipe waits for somebody who reads it, and no time limit ends that.
func TestSaveOnAPipe(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	if err := syscall.Mkfifo(filepath.Join(ws, "pipe"), 0o600); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("pipe", filepath.Join(ws, "link")); err != nil {
		t.Fatal(err)
	}
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	for name, exit := range map[string]int{"pipe": 4, "link": 4, os.DevNull: 0} {
		done := make(chan kap.Result, 1)
		go func() { done <- b.Do(t.Context(), "run", cmd(t, map[string]any{"save": name}, "echo", "x")) }()
		select {
		case res := <-done:
			if res.Exit != exit {
				t.Errorf("%s: exit %d, want %d: %s", name, res.Exit, exit, res.Text)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the call waits", name)
		}
	}
}

// The time of a call is that of the host, and the model cannot give it more.
func TestHostEndsTheTime(t *testing.T) {
	t.Parallel()
	_, ws := workspace(t)
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	res := untilStarted(func(limit time.Duration) kap.Result {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		return b.Do(ctx, "run", cmd(t, map[string]any{"timeout": "1h"}, "sleep", "300"))
	})
	if res.Exit != 6 || !strings.Contains(res.Text, "the time for this call was over") || strings.Contains(res.Text, "--timeout") {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
	res = untilStarted(func(limit time.Duration) kap.Result {
		return b.Do(t.Context(), "run", cmd(t, map[string]any{"timeout": limit.String()}, "sleep", "300"))
	})
	if res.Exit != 6 || !regexp.MustCompile(`timeout after \S+ \(killed\)`).MatchString(res.Text) || !strings.Contains(res.Text, "raise --timeout") {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
}

// untilStarted makes a call with more and more time, until a program could start in it: that can take
// long on a busy computer.
func untilStarted(call func(limit time.Duration) kap.Result) kap.Result {
	for limit := 300 * time.Millisecond; ; limit *= 4 {
		if res := call(limit); limit > time.Minute || !strings.Contains(res.Text, " before ") {
			return res
		}
	}
}

// The limit of the program ended it, also if the time of the host is over before all output is there.
func TestProgramLimitComesFirst(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip(err)
	}
	_, ws := workspace(t)
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	var res kap.Result
	for range 5 { // on a busy computer, the time of the host can be over before the 300 ms have begun
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second) // kx waits 2 seconds for what holds the output
		res = b.Do(ctx, "run", []byte(`{"cmd": "setsid sleep 4 & sleep 30", "shell": true, "timeout": "300ms"}`))
		held := ctx.Err() != nil
		cancel()
		if !held && !strings.Contains(res.Text, " before ") {
			t.Skip("nothing held the output")
		}
		if held && res.Exit == 6 && strings.Contains(res.Text, "timeout after 300ms (killed)") {
			return
		}
	}
	t.Errorf("exit %d: %s", res.Exit, res.Text)
}

// A link that leads round in a circle is no program. The next folder of the PATH can have one.
func TestCircleInThePath(t *testing.T) {
	t.Parallel()
	root, ws := workspace(t)
	for _, dir := range []string{"a", "c"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	good := filepath.Join(root, "c", "tool")
	if err := errors.Join(os.Symlink("tool", filepath.Join(root, "a", "tool")), os.WriteFile(good, []byte("#!/bin/sh\necho good\n"), 0o755)); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	b := runBox(t, kap.Options{Dir: ws, Check: all, Env: []string{"PATH=" + filepath.Join(root, "a") + ":" + filepath.Join(root, "c")}})
	if res := b.Do(t.Context(), "run", cmd(t, nil, "tool")); res.Exit != 0 || !strings.Contains(res.Text, "good") {
		t.Errorf("exit %d: %s", res.Exit, res.Text)
	}
}
