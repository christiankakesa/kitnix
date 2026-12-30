// SPDX-License-Identifier: Apache-2.0

// Command kx provides local tools for AI coding agents, as a CLI, an MCP
// server and a Go interpreter.
package main

import (
	"io"
	"log"
	"os"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/cli"
	"github.com/christiankakesa/kitnix/internal/script"
)

func main() {
	// yaegi reports some internal failures with log.Panic, which would print a
	// stray timestamped line on stderr; the panic itself is still reported.
	log.SetOutput(io.Discard)
	reg := app.Registry()
	if script.Child(reg) {
		return // it ran a script for another kx
	}
	script.Isolate()
	os.Exit(cli.Main(reg, cli.Args(), os.Stdin, os.Stdout, os.Stderr))
}
