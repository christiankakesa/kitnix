// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"slices"
	"testing"
)

func TestDropOwnPath(t *testing.T) {
	const exe = `C:\Users\me\Programs\kx\kx.exe`
	for _, c := range []struct {
		goos       string
		args, want []string
	}{
		{"windows", []string{exe, "mcp", "--tools", "core"}, []string{"mcp", "--tools", "core"}},
		{"windows", []string{`c:\users\ME\programs\kx\KX.EXE`, "help"}, []string{"help"}},
		{"windows", []string{exe}, []string{}},
		{"windows", []string{"read", exe}, []string{"read", exe}},
		{"windows", []string{`D:\tools\kx.exe`, "help"}, []string{`D:\tools\kx.exe`, "help"}},
		{"windows", nil, nil},
		{"linux", []string{exe, "help"}, []string{exe, "help"}},
	} {
		if got := dropOwnPath(c.goos, exe, c.args); !slices.Equal(got, c.want) {
			t.Errorf("%s %q: got %q, want %q", c.goos, c.args, got, c.want)
		}
	}
	if got := dropOwnPath("windows", "", []string{"help"}); !slices.Equal(got, []string{"help"}) {
		t.Errorf("unknown path: got %q", got)
	}
}
