// SPDX-License-Identifier: Apache-2.0

// Package cli is the command-line mode: argv in, text out, exit code.
package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Main runs kx with args (without the program name) and returns the exit code.
func Main(reg *core.Registry, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// A kill or a closed terminal ends kx as Ctrl-C does: what it runs is
	// stopped first. SIGHUP stays ignored if it is, as under nohup.
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	defer context.AfterFunc(ctx, stop)() // a second signal ends kx at once
	out := core.Exec(ctx, reg, args, core.Env{Stdin: stdin, Mode: core.ModeCLI})
	io.WriteString(stdout, out.Stdout)
	io.WriteString(stderr, out.Stderr)
	return out.Code
}
