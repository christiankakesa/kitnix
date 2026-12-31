// SPDX-License-Identifier: Apache-2.0

//go:build windows

package gate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// kx changes the command line only where cmd misreads the name of a batch file. A script can
// show its name, and that is to stay what it was.
func TestCommandLineOfABatchFile(t *testing.T) {
	root := t.TempDir()
	if strings.ContainsAny(root, " &^(),;=%") {
		t.Skip("the temporary folder has such a sign itself:", root)
	}
	for _, dir := range []string{"sub", "my dir", "a&b"} {
		tool(t, filepath.Join(root, dir), "tool")
	}
	tool(t, root, "tool(1)")
	tool(t, root, "50%off")
	if err := os.WriteFile(filepath.Join(root, "sub", "prog.exe"), nil, 0o755); err != nil { //nolint:gosec // it has to look like a program
		t.Fatal(err)
	}
	slash := filepath.ToSlash(root)
	for _, tt := range []struct{ name, want string }{
		{`.\sub\tool`, ""}, {`sub\tool.bat`, ""}, {slash + "/sub/tool.bat", ""}, {root + `\sub\tool`, ""}, {slash[2:] + "/sub/tool", ""},
		{"./sub/prog", ""}, {"./sub/prog.exe", ""}, {"./sub/nosuch", ""}, {"cmd", ""}, {"nosuch", ""}, {`.\50%off`, ""},
		{"./sub/tool", `""./sub/tool" a "b c""`},
		{`.\sub/tool.bat`, `"".\sub/tool.bat" a "b c""`},
		{`my dir\tool`, `""my dir\tool" a "b c""`},
		{slash + "/my dir/tool", `""` + slash + `/my dir/tool" a "b c""`},
		{`a&b\tool`, `""a&b\tool" a "b c""`},
		{`.\tool(1)`, `"".\tool(1)" a "b c""`}, // else tool is started, with (1) as an argument
	} {
		cmd, err := gate.Free(false).Command(t.Context(), root, tt.name, "a", "b c")
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if cmd.SysProcAttr != nil {
			got = cmd.SysProcAttr.CmdLine
		}
		if got != tt.want {
			t.Errorf("%s: command line %q, want %q", tt.name, got, tt.want)
		}
	}
}
