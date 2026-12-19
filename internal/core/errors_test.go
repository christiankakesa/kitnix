// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/christiankakesa/kx/internal/core"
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
