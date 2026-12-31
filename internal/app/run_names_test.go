// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A name that is no program gives the error of kx, also to a call that is held to what it
// said: it said the same name.
func TestRunOfNoProgram(t *testing.T) {
	dir := t.TempDir()
	yes := func(context.Context, *gate.Gate) error { return nil }
	for _, name := range []string{"", ".", "..", "/", `\`, `a\b`, "./", "a/", "C:a", "C:", "no such", "./no such", "nul\x00"} {
		args := []string{"run", "--", name}
		free := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: dir})
		held := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: dir, Check: yes})
		if free != held {
			t.Errorf("%q: exit %d, %s\nwith a check: exit %d, %s", name, free.Code, free.Stderr, held.Code, held.Stderr)
		}
		if free.Code != core.ExitNotFound {
			t.Errorf("%q: exit %d, want %d: %s", name, free.Code, core.ExitNotFound, free.Stderr)
		}
	}
}

// The output can go through a link to a file that is not there yet.
func TestRunSaveThroughALink(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "ws")
	for _, d := range []string{dir, filepath.Join(root, "out")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("..", "out", "run.log"), filepath.Join(dir, "link.log")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	yes := func(context.Context, *gate.Gate) error { return nil }
	o := core.Exec(t.Context(), app.Registry(), []string{"run", "--save", "link.log", "--", "go", "version"}, core.Env{Dir: dir, Check: yes})
	if b, err := os.ReadFile(filepath.Join(root, "out", "run.log")); err != nil || len(b) == 0 || o.Code != core.ExitOK {
		t.Errorf("exit %d, %q, %v: %s", o.Code, b, err, o.Stderr)
	}
}
