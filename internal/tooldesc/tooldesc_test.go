// SPDX-License-Identifier: Apache-2.0

package tooldesc_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Another program describes the commands to its model without the MCP SDK.
func TestDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "github.com/christiankakesa/kitnix/internal/core") {
		t.Fatalf("no core in %q", deps)
	}
	for _, d := range deps {
		if strings.Contains(d, "modelcontextprotocol") || strings.Contains(d, "yaegi") {
			t.Errorf("it needs %s", d)
		}
	}
}
