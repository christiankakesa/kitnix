// SPDX-License-Identifier: Apache-2.0

// Command kx is a compact shell for AI coding agents.
package main

import (
	"os"

	"github.com/christiankakesa/kx/internal/app"
	"github.com/christiankakesa/kx/internal/cli"
)

func main() {
	os.Exit(cli.Main(app.Registry(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
