// SPDX-License-Identifier: Apache-2.0

// Package cli is the command-line mode: argv in, text out, exit code.
package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
)

// grace is how long a command has to end after a signal: enough to stop the
// programs it runs and to remove its temporary files.
const grace = 3 * time.Second // more than any WaitDelay in kx

// Main runs kx with args (without the program name) and returns the exit code.
func Main(reg *core.Registry, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// A kill or a closed terminal ends kx as Ctrl-C does: what it runs is
	// stopped first. SIGHUP stays ignored if it is, as under nohup.
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	got := make(chan os.Signal, 2)
	signal.Notify(got, signals...)
	defer signal.Stop(got)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan core.Outcome, 1)
	go func() { done <- core.Exec(ctx, reg, args, core.Env{Stdin: stdin, Mode: core.ModeCLI}) }()
	var out core.Outcome
	select {
	case out = <-done:
	case s := <-got:
		cancel()
		select {
		case out = <-done:
		case <-got: // a second signal does not wait
			return signalCode(s)
		case <-time.After(grace):
			// It waits for input or is busy computing. The caller exits, which
			// ends it.
			return signalCode(s)
		}
	}
	// From here on a signal ends kx at once: nobody may be reading the output.
	signal.Stop(got)
	select {
	case s := <-got:
		return signalCode(s)
	default:
	}
	io.WriteString(stdout, out.Stdout)
	io.WriteString(stderr, out.Stderr)
	return out.Code
}

// signalCode is the exit code of a program that a signal ended, as shells
// report it.
func signalCode(s os.Signal) int {
	if n, ok := s.(syscall.Signal); ok {
		return 128 + int(n)
	}
	return core.ExitFailed
}
