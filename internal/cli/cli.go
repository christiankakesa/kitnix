// SPDX-License-Identifier: Apache-2.0

// Package cli is the command-line mode: argv in, text out, exit code.
package cli

import (
	"context"
	"io"
	"os"
	"os/signal"

	"github.com/christiankakesa/kitnix/internal/core"
)

// Main runs kx with args (without the program name) and returns the exit code.
func Main(reg *core.Registry, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	out := core.Exec(ctx, reg, args, core.Env{Stdin: stdin, Mode: core.ModeCLI})
	io.WriteString(stdout, out.Stdout)
	io.WriteString(stderr, out.Stderr)
	return out.Code
}
