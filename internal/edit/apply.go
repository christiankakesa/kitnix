// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// target is one file that a patch changes or creates.
type target struct {
	name    string // as written in the patch
	path    string // resolved: what is written
	create  bool
	before  []byte
	after   string
	changes []Change
	info    fs.FileInfo
	tmp     string   // the staged new content
	notes   []string // about the file, from before the edit
}

func (t *target) changed() bool { return t.create || t.after != string(t.before) }

func runPatch(ctx context.Context, in *core.Input, raw string) (*core.Result, error) {
	for _, f := range []string{"old", "new", "old-file", "new-file", "all", "create"} {
		if in.IsSet(f) {
			return nil, core.UsageErr("write it in the text: @@@ old, @@@ old all, @@@ old part, @@@ new or @@@ create", "--%s and @@@ text cannot be combined", f)
		}
	}
	sections, err := parsePatch(raw, in.Arg(0))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range sections {
		if !s.create {
			names = append(names, s.path)
		}
	}
	unlock, err := lock(ctx, in, names...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	targets, err := check(in, sections)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.changed() && !t.create {
			t.notes = fileNotes(in.Gate, t.name, t.path)
		}
	}
	dry := in.Bool("dry-run")
	if !dry {
		if err := commit(in.Gate, targets); err != nil {
			return nil, err
		}
	}
	return patchReport(in, targets, dry), nil
}

// check applies the whole patch in memory. Its error names every part that
// failed, so one more call can fix them all.
func check(in *core.Input, sections []section) ([]*target, error) {
	var targets []*target
	var failed []string
	var first *core.Error
	work := newEffort()
	parts, code := 0, core.ExitNotFound
	fail := func(line int, err error) {
		e := core.AsError(err)
		if first == nil {
			first = e
		}
		if e.Code != core.ExitNotFound {
			code = core.ExitPrecondition
		}
		s := fmt.Sprintf("  line %d: %s", line, strings.ReplaceAll(e.Msg, "\n", "\n  "))
		if e.Next != "" {
			s += "\n    next: " + e.Next
		}
		failed = append(failed, s)
	}
	for _, s := range sections {
		parts += max(1, len(s.blocks))
		t, err := open(in, s, targets)
		if err != nil {
			fail(s.line, err)
			continue
		}
		if !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
		for _, b := range s.blocks {
			out, ch, err := applyBlock(s.path, t.after, b, work)
			if err != nil {
				if original := string(t.before); original != t.after {
					_, ch, unedited := applyBlock(s.path, original, b, work)
					err = afterOthers(err, unedited, ch, "old text", s.path)
				}
				fail(b.line, err)
				continue
			}
			t.after = out
			t.changes = append(t.changes, ch)
		}
	}
	switch {
	case len(failed) == 0:
		return targets, nil
	case parts == 1:
		return nil, first
	}
	const most = 20
	n := len(failed)
	if n > most {
		failed = append(failed[:most], fmt.Sprintf("  … and %d more", n-most))
	}
	return nil, core.Errf(code, "fix these parts and send all the edits again",
		"%d of %d edits failed, nothing was written (lines are those of the edits)\n%s", n, parts, strings.Join(failed, "\n"))
}

// osPath is the path that the file of a section is opened with. That of a new file
// is cleaned, as it is compared with the others. It is an error, with the path as it is,
// if the folder of a new file takes too long to find: the cleaned text can be another one.
func (s section) osPath(in *core.Input) (string, error) {
	p := in.Path(s.path)
	if !s.create {
		return p, nil
	}
	switch plain, err := fsx.PlainPath(p); {
	case err == nil:
		return plain, nil
	case errors.Is(err, fsx.ErrTooFar):
		return p, err
	}
	return filepath.Clean(p), nil
}

// open reads the file of a section, or returns its target when an earlier
// section already has the file.
func open(in *core.Input, s section, seen []*target) (*target, error) {
	p, err := s.osPath(in)
	if err != nil {
		return nil, core.PathErr(s.path, err)
	}
	if s.create {
		exists := core.Errf(core.ExitPrecondition, "choose another name, or change the file with @@@ file", "%s already exists", s.path)
		if _, err := in.Gate.Lstat(p); err == nil {
			return nil, exists
		}
		for _, t := range seen {
			if t.create && t.path == p {
				return nil, core.Errf(core.ExitPrecondition, "put its whole text under one @@@ create", "%s is created twice", s.path)
			}
		}
		return &target{name: s.path, path: p, create: true, after: s.text}, nil
	}
	// Write through symlinks, as fsx.WriteFileAtomic does.
	real, err := in.Gate.EvalSymlinks(p)
	if err != nil {
		return nil, core.PathErr(s.path, err)
	}
	info, err := in.Gate.Stat(real)
	if err != nil {
		return nil, core.PathErr(s.path, err)
	}
	for _, t := range seen {
		// EqualFold: one file under two spellings. Hard links have two names
		// that are written apart.
		if !t.create && strings.EqualFold(t.path, real) && os.SameFile(t.info, info) {
			return t, nil
		}
	}
	data, err := in.Gate.ReadFile(real, maxFile)
	if err != nil {
		return nil, core.PathErr(s.path, err)
	}
	if fsx.IsBinary(data) {
		return nil, core.Errf(core.ExitPrecondition, "kx edit changes text files only", "%s is binary", s.path)
	}
	return &target{name: s.path, path: real, before: data, after: string(data), info: info}, nil
}

// rename is replaced by tests.
var rename = (*gate.Gate).Rename

// commit writes all targets or none. Everything that usually fails (a full
// disk, a read-only folder) fails while the new contents are staged next to
// the files. If a swap fails after that, the files already swapped are
// restored.
func commit(g *gate.Gate, targets []*target) error {
	var dirs []string // made for new files, outermost first
	var done []*target
	undo := func(name string, cause error) error {
		var broken []string
		for i := len(done) - 1; i >= 0; i-- {
			if err := restore(g, done[i]); err != nil {
				broken = append(broken, fmt.Sprintf("  %s: %v", done[i].name, err))
			}
		}
		for _, t := range targets {
			if t.tmp != "" {
				_ = g.Remove(t.tmp)
			}
		}
		g.RemoveFolders(dirs)
		if len(broken) > 0 {
			return core.Errf(core.ExitFailed, "look at these files; all the others are as they were",
				"cannot write %s (%v), and cannot restore:\n%s", name, cause, strings.Join(broken, "\n"))
		}
		e := core.PathErr(name, cause)
		next := "fix that, or close the program that uses the file, then send all the edits again"
		var ce *core.Error
		if errors.As(cause, &ce) {
			e, next = ce, ce.Next
		}
		return core.Errf(e.Code, next, "%s; no file was changed", e.Msg)
	}
	for _, t := range targets {
		if !t.changed() {
			continue
		}
		if t.create {
			made, err := g.MakeFolders(filepath.Dir(t.path))
			dirs = append(dirs, made...)
			if err != nil {
				return undo(t.name, err)
			}
		}
		perm := fs.FileMode(0o644)
		if !t.create {
			perm = t.info.Mode().Perm()
		}
		tmp, err := g.Stage(t.path, []byte(t.after), perm)
		if err != nil {
			return undo(t.name, err)
		}
		t.tmp = tmp
		if !t.create {
			if err := g.Chmod(tmp, perm); err != nil {
				return undo(t.name, err)
			}
		}
	}
	for _, t := range targets {
		if t.create {
			continue
		}
		same, err := has(g, t.path, t.before)
		if err != nil {
			return undo(t.name, err)
		}
		if !same {
			return undo(t.name, changedMeanwhile(t.name, "all the edits"))
		}
	}
	for _, t := range targets {
		if !t.changed() {
			continue
		}
		if err := swap(g, t); err != nil {
			return undo(t.name, err)
		}
		t.tmp = ""
		done = append(done, t)
	}
	return nil
}

// swap puts the staged content in place. A new file never replaces one that
// appeared meanwhile: a link fails if the name is taken. Where the file system
// has no links, an empty file takes the name first.
func swap(g *gate.Gate, t *target) error {
	if !t.create {
		return rename(g, t.tmp, t.path)
	}
	taken := core.Errf(core.ExitPrecondition, "choose another name, or change the file with @@@ file", "%s already exists", t.name)
	err := g.Link(t.tmp, t.path)
	if err == nil {
		_ = g.Remove(t.tmp)
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return taken
	}
	f, err := g.Create(t.path)
	if errors.Is(err, fs.ErrExist) {
		return taken
	}
	if err != nil {
		return err
	}
	if err = errors.Join(f.Close(), rename(g, t.tmp, t.path)); err != nil {
		_ = g.Remove(t.path)
	}
	return err
}

// restore undoes swap, unless another program wrote to the file since.
func restore(g *gate.Gate, t *target) error {
	same, err := has(g, t.path, []byte(t.after))
	if err != nil {
		return err
	}
	if !same {
		return errors.New("has the new text, and changes by another program")
	}
	if t.create {
		if err := g.Remove(t.path); err != nil {
			return fmt.Errorf("is created (%w)", err)
		}
		return nil
	}
	tmp, err := g.Stage(t.path, t.before, t.info.Mode().Perm())
	if err == nil {
		if err = g.Chmod(tmp, t.info.Mode().Perm()); err == nil {
			err = rename(g, tmp, t.path)
		}
		if err != nil {
			_ = g.Remove(tmp)
		}
	}
	if err != nil {
		return fmt.Errorf("has the new text (%w)", err)
	}
	return nil
}

func patchReport(in *core.Input, targets []*target, dry bool) *core.Result {
	edits, created := 0, 0
	var body, notes []string
	files := make([]any, 0, len(targets))
	for _, t := range targets {
		var r *core.Result
		if t.create {
			created++
			r = createReport(in, t.name, t.after, dry)
		} else {
			edits += len(t.changes)
			r = report(in, t.name, t.after, t.changes, t.changed())
		}
		body = append(body, r.Lines...)
		notes = append(notes, t.notes...)
		files = append(files, r.Data)
	}
	if len(targets) > 1 {
		var parts []string
		if edits > 0 {
			parts = append(parts, plural(edits, "edit"))
		}
		if created > 0 {
			parts = append(parts, plural(created, "new file"))
		}
		s := plural(len(targets), "file") + ": " + strings.Join(parts, ", ")
		if dry {
			s += " (dry run, nothing written)"
		}
		body = append([]string{s}, body...)
	}
	return &core.Result{Lines: body, Notes: notes, Data: map[string]any{"files": files}}
}
