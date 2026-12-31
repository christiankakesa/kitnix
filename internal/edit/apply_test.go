// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// three returns a folder with the files a, b and c, the targets of a patch that
// changes all three and creates d/new, and a gate that lets through no more.
func three(t *testing.T) (string, *gate.Gate, []*target) {
	t.Helper()
	dir := t.TempDir()
	text := "@@@ create d/new\nx\n"
	for _, n := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("old\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		text += "@@@ file " + n + "\n@@@ old\nold\n@@@ new\nnew\n"
	}
	sections, err := parsePatch(text, "")
	if err != nil {
		t.Fatal(err)
	}
	in := &core.Input{Dir: dir}
	in.Gate = gate.Hold(t.Context(), dir, in.Access(gate.Write, false, "a", "b", "c", "d/new"))
	in.Gate.Seen = func(k gate.Kind, target string, ok bool) {
		if !ok {
			t.Errorf("the gate refused %s (%d)", target, k)
		}
	}
	ts, err := check(in, sections)
	if err != nil {
		t.Fatal(err)
	}
	return dir, in.Gate, ts
}

// state lists the files as "a=old b=new …", temporary files and folders included.
func state(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		if d.IsDir() {
			out = append(out, d.Name()+"/")
			return nil
		}
		b, err := os.ReadFile(p)
		out = append(out, d.Name()+"="+strings.TrimSpace(string(b)))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, " ")
}

func TestCommit(t *testing.T) {
	dir, g, ts := three(t)
	if err := commit(g, ts); err != nil {
		t.Fatal(err)
	}
	if got := state(t, dir); got != "a=new b=new c=new d/ new=x" {
		t.Error(got)
	}
	if st, err := os.Stat(filepath.Join(dir, "a")); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o640) {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
}

func TestCommitSwapFails(t *testing.T) {
	dir, g, ts := three(t)
	defer func() { rename = (*gate.Gate).Rename }()
	rename = func(g *gate.Gate, from, to string) error {
		if filepath.Base(to) == "c" {
			return errors.New("locked")
		}
		return g.Rename(from, to)
	}
	err := commit(g, ts)
	if err == nil || !strings.Contains(err.Error(), "no file was changed") {
		t.Errorf("error: %v", err)
	}
	if got := state(t, dir); got != "a=old b=old c=old" {
		t.Error(got)
	}
}

func TestCommitRestoreFails(t *testing.T) {
	dir, g, ts := three(t)
	defer func() { rename = (*gate.Gate).Rename }()
	failing := false
	rename = func(g *gate.Gate, from, to string) error {
		failing = failing || filepath.Base(to) == "c"
		if failing && filepath.Base(to) != "b" {
			return errors.New("locked")
		}
		return g.Rename(from, to)
	}
	e := core.AsError(commit(g, ts))
	if e.Code != core.ExitFailed || !strings.Contains(e.Msg, "cannot restore:\n  a: has the new text (locked)") || strings.Contains(e.Msg, "  b:") {
		t.Errorf("exit %d: %s", e.Code, e.Msg)
	}
	if got := state(t, dir); got != "a=new b=old c=old" {
		t.Error(got)
	}
}

func TestCommitFileChangedMeanwhile(t *testing.T) {
	dir, g, ts := three(t)
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := core.AsError(commit(g, ts))
	if e.Code != core.ExitPrecondition || !strings.Contains(e.Msg, "b was changed by another program meanwhile; no file was changed") {
		t.Errorf("exit %d: %s", e.Code, e.Msg)
	}
	if got := state(t, dir); got != "a=old b=other c=old" {
		t.Error(got)
	}
}

// A change by another program after the swap is not thrown away.
func TestCommitRestoreKeepsOthersChanges(t *testing.T) {
	dir, g, ts := three(t)
	defer func() { rename = (*gate.Gate).Rename }()
	rename = func(g *gate.Gate, from, to string) error {
		if filepath.Base(to) == "c" {
			if err := os.WriteFile(filepath.Join(dir, "a"), []byte("other\n"), 0o644); err != nil {
				t.Error(err)
			}
			return errors.New("locked")
		}
		return g.Rename(from, to)
	}
	if e := core.AsError(commit(g, ts)); e.Code != core.ExitFailed || !strings.Contains(e.Msg, "  a: has the new text, and changes") {
		t.Errorf("exit %d: %s", e.Code, e.Msg)
	}
	if got := state(t, dir); got != "a=other b=old c=old" {
		t.Error(got)
	}
}

// A file that appears after the check is never overwritten.
func TestCommitCreateTaken(t *testing.T) {
	dir, g, ts := three(t)
	if err := os.MkdirAll(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "d", "new"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := core.AsError(commit(g, ts)); e.Code != core.ExitPrecondition || !strings.Contains(e.Msg, "already exists; no file was changed") {
		t.Errorf("exit %d: %s", e.Code, e.Msg)
	}
	if got := state(t, dir); got != "a=old b=old c=old d/ new=mine" {
		t.Error(got)
	}
}
