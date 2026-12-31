// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// C:\Users\me\x unquoted in bash arrives as C:Usersmex: the hint must say so,
// and only then.
func TestPathErrLostBackslashes(t *testing.T) {
	cases := map[string]bool{
		"C:UserschrisoptWorkspaceTest": true,
		"d:srcmain.go":                 true,
		`C:\Users\chris\nope`:          false,
		"C:/Users/chris/nope":          false,
		"C:":                           false,
		"nope.txt":                     false,
		"1:2nope":                      false,
		"":                             false,
	}
	for path, want := range cases {
		e := core.PathErr(path, fs.ErrNotExist)
		if e.Code != core.ExitNotFound {
			t.Errorf("%q: exit %d, want %d", path, e.Code, core.ExitNotFound)
		}
		if got := strings.Contains(e.Next, "backslashes"); got != want {
			t.Errorf("%q: backslash hint %v, want %v (%s)", path, got, want, e.Next)
		}
	}
}

// A wrong name next to the right one gets a suggestion in the form the user
// wrote; an unrelated name does not.
func TestPathErrSuggests(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "common"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Makefile.in", "window.cpp", "a.txt", "with space.md"} {
		if err := os.WriteFile(filepath.Join(dir, "common", f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]string{
		"common/Makefile":     "did you mean common/Makefile.in?",
		"common/window.c":     "did you mean common/window.cpp?",
		"common/windwo.cpp":   "", // two edits in a six-letter name: not sure enough
		"common/windw.cpp":    "did you mean common/window.cpp?",
		"common/with space.m": "did you mean 'common/with space.md'?",
		"common/b.txt":        "",
		"common/zzz":          "",
		"nodir/Makefile":      "",
	}
	for p, want := range cases {
		_, err := gate.Free(false).Stat(filepath.Join(dir, filepath.FromSlash(p)))
		next := core.PathErr(p, err).Next
		if want == "" && strings.Contains(next, "did you mean") || !strings.Contains(next, want) {
			t.Errorf("%s: want %q, got %q", p, want, next)
		}
	}
}
