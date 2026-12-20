// SPDX-License-Identifier: Apache-2.0

// Command stubkx stands in for a kx.exe that an antivirus holds back: its
// first KX_STUB_FAILS launches fail as kx did then. ci/install-test.ps1 uses
// it to test that install.ps1 keeps trying.
package main

import (
	"fmt"
	"os"
	"strconv"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	fails, _ := strconv.Atoi(os.Getenv("KX_STUB_FAILS"))
	b, _ := os.ReadFile(exe + ".launches")
	if err := os.WriteFile(exe+".launches", append(b, '.'), 0o644); err != nil {
		panic(err)
	}
	if len(b) < fails {
		fmt.Fprintf(os.Stderr, "error: unknown command %q\n", exe)
		os.Exit(2)
	}
	fmt.Println("kx v0.0.0-stub: stands in for kx")
}
