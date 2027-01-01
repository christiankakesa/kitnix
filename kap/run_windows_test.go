// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/kap"
)

// A program on another computer is not started, also if the call has a file or a folder there and
// the host agrees to all. This computer stands for the other one, by its address in the network.
func TestNoProgramFromAShare(t *testing.T) {
	root, ws := workspace(t)
	share := `\\localhost\` + strings.Replace(root, ":", "$", 1) + `\out`
	if _, err := os.Stat(share); err != nil {
		t.Skip("this computer does not share its disk:", err)
	}
	tool, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "hostname.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(filepath.Join(root, "out", "tool.exe"), tool, 0o755), os.WriteFile(filepath.Join(ws, "tool.exe"), tool, 0o755)); err != nil { //nolint:gosec // it has to be started
		t.Fatal(err)
	}
	b := runBox(t, kap.Options{Dir: ws, Check: all})
	for _, tt := range []struct {
		name string
		more map[string]any
		exit int
	}{
		{`.\tool.exe`, nil, 0},
		{share + `\tool.exe`, nil, 3},
		{share + `\tool.exe`, map[string]any{"cwd": share}, 3},
		{`.\tool.exe`, map[string]any{"cwd": share}, 3},
		{`.\tool`, map[string]any{"cwd": share}, 3},
		{share + `\tool.exe`, map[string]any{"save": share + `\log.txt`}, 3},
		{strings.ToUpper(share) + `\TOOL`, map[string]any{"save": share + `\log.txt`}, 3},
		{filepath.ToSlash(share) + `/tool.exe`, map[string]any{"save": share + `\log.txt`}, 3},
		{`.\tool.exe`, map[string]any{"save": share + `\log.txt`}, 0},
	} {
		res := b.Do(t.Context(), "run", cmd(t, tt.more, tt.name))
		if res.Exit != tt.exit || tt.exit == 3 && !strings.Contains(res.Text, "is on another computer") {
			t.Errorf("%s, %v: exit %d, want %d; %s", tt.name, tt.more, res.Exit, tt.exit, res.Text)
		}
	}
	// The host itself has chosen the folder of a PATH, and that of the calls.
	for name, o := range map[string]kap.Options{
		"PATH": {Dir: ws, Env: append(kap.DefaultEnv(), "PATH="+share)}, "Dir": {Dir: share},
	} {
		o.Check = all
		word := "tool"
		if name == "Dir" {
			word = `.\tool.exe`
		}
		if res := runBox(t, o).Do(t.Context(), "run", cmd(t, nil, word)); res.Exit != 0 {
			t.Errorf("%s on the share: exit %d, %s", name, res.Exit, res.Text)
		}
	}
}
