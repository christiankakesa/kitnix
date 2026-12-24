// SPDX-License-Identifier: Apache-2.0

package run

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
)

func TestBrokenList(t *testing.T) {
	for s, want := range map[string]bool{
		`[sh, -c, "grep x y"]`: true,
		`['go', 'test']`:       true,
		`[ -f a,b ]`:           false,
		`[[ -f a,b ]]`:         false,
		`go test a,b`:          false,
		`[abc]`:                false,
		`[`:                    false,
	} {
		if got := brokenList([]string{s}); got != want {
			t.Errorf("%s: %t, want %t", s, got, want)
		}
	}
}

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

func TestShSyntax(t *testing.T) {
	for s, want := range map[string]bool{
		"git --version; git --version": true, "for w in a b; do x; done": true, "echo $(date)": true, "grep 'a b' f": true,
		"git --version & git --version": false, `set PATH=C:\a;C:\b`: false, "echo don't": false, `findstr "a b" f`: false,
	} {
		if got := shSyntax.MatchString(s); got != want {
			t.Errorf("%q: %v, want %v", s, got, want)
		}
	}
}

// cmd.exe hands a ; list to the program, whose error does not name the shell.
func TestCmdSyntaxHint(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs cmd.exe")
	}
	in, err := core.ParseParams(Command(), map[string]any{"cmd": "git --version; git --version", "shell": true})
	if err != nil {
		t.Fatal(err)
	}
	out := core.RunInput(context.Background(), in, core.Env{Dir: t.TempDir(), Mode: core.ModeMCP})
	if out.Code != core.ExitFailed || !strings.Contains(out.Stdout, "(cmd.exe)") || !strings.Contains(out.Stdout, cmdSyntaxHint) {
		t.Errorf("exit %d, want the shell and a hint in:\n%s%s", out.Code, out.Stdout, out.Stderr)
	}
}
