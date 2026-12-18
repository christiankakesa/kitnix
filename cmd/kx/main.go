// SPDX-License-Identifier: Apache-2.0

// Command kx provides local tools for AI coding agents, as a CLI, an MCP
// server and a Go interpreter.
package main

import (
	"os"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/cli"
)

func main() {
	os.Exit(cli.Main(app.Registry(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
