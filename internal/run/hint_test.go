// SPDX-License-Identifier: Apache-2.0

package run

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kx/internal/core"
)

func TestNotFoundHint(t *testing.T) {
	for _, c := range []struct {
		goos, name string
		windows    bool
	}{{"windows", "sh", true}, {"windows", "which", true}, {"windows", "cppcheck", false}, {"linux", "sh", false}} {
		if got := notFoundHint(c.goos, c.name) == windowsHint; got != c.windows {
			t.Errorf("%s %s: Windows hint %v, want %v", c.goos, c.name, got, c.windows)
		}
	}
}

// cmd.exe itself says that it does not know the program; only Windows has it.
func TestUnknownToCmd(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs cmd.exe")
	}
	in, err := core.ParseParams(Command(), map[string]any{"cmd": "kx-no-such-program", "shell": true})
	if err != nil {
		t.Fatal(err)
	}
	out := core.RunInput(context.Background(), in, core.Env{Dir: t.TempDir(), Mode: core.ModeMCP})
	if out.Code != core.ExitFailed || !strings.Contains(out.Stdout, windowsHint) {
		t.Errorf("exit %d, no Windows hint in:\n%s%s", out.Code, out.Stdout, out.Stderr)
	}
}
