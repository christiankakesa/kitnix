// SPDX-License-Identifier: Apache-2.0

package diff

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
)

// Entry is one path that is not the same in two folders.
type Entry struct {
	Path string `json:"path"`
	// Status is "only-a", "only-b", "differs", "type" (a file in one and a
	// folder or a link in the other) or "unreadable".
	Status  string `json:"status"`
	Dir     bool   `json:"dir,omitempty"`     // a folder that only one side has
	Files   int    `json:"files,omitempty"`   // in that folder
	SizeA   int64  `json:"size_a,omitempty"`  // of a file
	SizeB   int64  `json:"size_b,omitempty"`  //
	Removed int    `json:"removed,omitempty"` // lines, of two text files
	Added   int    `json:"added,omitempty"`   //
	Detail  string `json:"detail,omitempty"`  // what else there is to say
}

// tree is what a walk found in a folder.
type tree struct {
	name, root string
	entries    map[string]fs.DirEntry // by path below root, with "/"
	unreadable map[string]error
}

func scan(ctx context.Context, name, root string, opt fsx.WalkOptions) (*tree, error) {
	t := &tree{name: name, root: root, entries: map[string]fs.DirEntry{}, unreadable: map[string]error{}}
	opt.OnUnreadable = func(rel string, err error) { t.unreadable[strings.TrimSuffix(rel, "/")] = err }
	err := fsx.Walk(root, opt, func(e fsx.Entry) error {
		t.entries[e.Rel] = e.D
		return ctx.Err()
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, core.PathErr(name, err)
	}
	return t, nil
}

func (t *tree) path(rel string) string { return filepath.Join(t.root, filepath.FromSlash(rel)) }

// info is what the folder has at a path. A file that this folder ignores and the
// other does not is there all the same.
func (t *tree) info(rel string) (fs.FileInfo, error) {
	if err := t.unreadable[rel]; err != nil {
		return nil, err
	}
	st, err := os.Lstat(t.path(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // it is not there: that is an answer
	}
	return st, err
}

func folders(ctx context.Context, in *core.Input, names [2]string) (*core.Result, error) {
	leftOut := 0
	opt := fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"), OnLeftOut: func() { leftOut++ }}
	var trees [2]*tree
	var paths []string
	for i, name := range names {
		t, err := scan(ctx, name, in.Path(name), opt)
		if err != nil {
			return nil, err
		}
		trees[i] = t
		for rel := range t.entries {
			paths = append(paths, rel)
		}
	}
	// A folder comes right before what it contains.
	slices.SortFunc(paths, func(x, y string) int {
		return strings.Compare(strings.ReplaceAll(x, "/", "\x00"), strings.ReplaceAll(y, "/", "\x00"))
	})
	paths = slices.Compact(paths)

	entries := []Entry{}
	same := 0
	skip := "" // the folder whose content needs no lines of its own
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if skip != "" && strings.HasPrefix(rel, skip) {
			if last := &entries[len(entries)-1]; last.Dir && !isDir(trees[0].entries[rel]) && !isDir(trees[1].entries[rel]) {
				last.Files++
			}
			continue
		}
		skip = ""
		e, err := pair(ctx, trees, rel)
		if err != nil {
			return nil, err
		}
		if e == nil {
			if !isDir(trees[0].entries[rel]) && !isDir(trees[1].entries[rel]) {
				same++
			}
			continue
		}
		entries = append(entries, *e)
		if e.Status != "differs" {
			skip = rel + "/"
		}
	}
	return folderResult(ctx, in, trees, entries, same, leftOut)
}

func isDir(d fs.DirEntry) bool { return d != nil && d.IsDir() }

// pair compares what the two folders have at a path; nil means the same.
func pair(ctx context.Context, trees [2]*tree, rel string) (*Entry, error) {
	e := &Entry{Path: rel}
	var infos [2]fs.FileInfo
	for i, t := range trees {
		var err error
		if infos[i], err = t.info(rel); err != nil {
			return e.unreadable(t, err), nil
		}
	}
	a, b := infos[0], infos[1]
	size := func(st fs.FileInfo) int64 {
		if st == nil || !st.Mode().IsRegular() {
			return 0
		}
		return st.Size()
	}
	e.SizeA, e.SizeB = size(a), size(b)
	switch {
	case a == nil && b == nil: // gone since
		return nil, nil //nolint:nilnil // nothing differs
	case b == nil:
		e.Status, e.Dir = "only-a", a.IsDir()
		return e, nil
	case a == nil:
		e.Status, e.Dir = "only-b", b.IsDir()
		return e, nil
	case a.Mode().Type() != b.Mode().Type():
		e.Status, e.Detail = "type", fmt.Sprintf("%s in %s, %s in %s", kind(a), trees[0].name, kind(b), trees[1].name)
		return e, nil
	case a.IsDir():
		return nil, nil //nolint:nilnil // its content is compared on its own
	case a.Mode()&fs.ModeSymlink != 0:
		var to [2]string
		for i, t := range trees {
			var err error
			if to[i], err = os.Readlink(t.path(rel)); err != nil {
				return e.unreadable(t, err), nil
			}
		}
		if to[0] == to[1] {
			return nil, nil //nolint:nilnil // nothing differs
		}
		e.Status, e.Detail = "differs", fmt.Sprintf("links to %s and %s", to[0], to[1])
		return e, nil
	}
	e.Status = "differs"
	if a.Size() != b.Size() {
		return e, nil
	}
	if os.SameFile(a, b) {
		return nil, nil //nolint:nilnil // nothing differs
	}
	c, bad, err := compareIn(ctx, trees, rel, false)
	switch {
	case bad != nil:
		return e.unreadable(bad, err), nil
	case err != nil:
		return nil, err
	case c.same:
		return nil, nil //nolint:nilnil // nothing differs
	}
	return e, nil
}

func (e *Entry) unreadable(t *tree, err error) *Entry {
	reason := core.AsError(core.PathErr(t.name, err)).Msg
	return &Entry{Path: e.Path, Status: "unreadable", Detail: reason}
}

func kind(st fs.FileInfo) string {
	switch {
	case st.IsDir():
		return "folder"
	case st.Mode()&fs.ModeSymlink != 0:
		return "link"
	case st.Mode().IsRegular():
		return "file"
	default:
		return "special file"
	}
}

// compareIn compares the files at a path, by line too if asked. bad is the folder
// whose file could not be read, for the reason err.
func compareIn(ctx context.Context, trees [2]*tree, rel string, byLine bool) (c *comparison, bad *tree, err error) {
	var sides [2]*side
	for i, t := range trees {
		f, err := fsx.Open(t.path(rel))
		if err != nil {
			return nil, t, err
		}
		defer f.Close()
		if sides[i], err = load(t.name, f); err != nil {
			return nil, t, err
		}
	}
	if byLine {
		c, err = compare(ctx, sides[0], sides[1])
		return c, nil, err
	}
	c = &comparison{a: sides[0], b: sides[1]}
	return c, nil, c.bytes(ctx)
}

// detail says how much two files differ. That takes longer than to find out that
// they do, so it is for the entries that are shown.
func (e *Entry) detail(ctx context.Context, trees [2]*tree) error {
	if e.Status != "differs" || e.Detail != "" {
		return nil
	}
	c, bad, err := compareIn(ctx, trees, e.Path, true)
	switch {
	case bad != nil:
		e.Detail = core.AsError(core.PathErr(bad.name, err)).Msg
	case err != nil:
		return err
	case c.a.text == nil || c.b.text == nil:
		e.Detail = fsx.HumanSize(e.SizeA) + " and " + fsx.HumanSize(e.SizeB)
	case len(c.hunks) == 0:
		e.Detail = strings.Join(c.notes, "; ")
	default:
		e.Removed, e.Added = c.removed, c.added
	}
	return nil
}

func (e *Entry) line(trees [2]*tree) string {
	only := func(t *tree, size int64) string {
		if e.Dir {
			return fmt.Sprintf("only in %s: %s/ (%s)", t.name, e.Path, plural(e.Files, "file"))
		}
		return fmt.Sprintf("only in %s: %s (%s)", t.name, e.Path, fsx.HumanSize(size))
	}
	switch e.Status {
	case "only-a":
		return only(trees[0], e.SizeA)
	case "only-b":
		return only(trees[1], e.SizeB)
	case "type":
		return fmt.Sprintf("other type: %s (%s)", e.Path, e.Detail)
	case "unreadable":
		return fmt.Sprintf("not compared: %s (%s)", e.Path, e.Detail)
	}
	if e.Detail != "" {
		return fmt.Sprintf("differs: %s (%s)", e.Path, e.Detail)
	}
	return fmt.Sprintf("differs: %s (-%d +%d lines)", e.Path, e.Removed, e.Added)
}

func folderResult(ctx context.Context, in *core.Input, trees [2]*tree, entries []Entry, same, leftOut int) (*core.Result, error) {
	count := map[string]int{}
	for _, e := range entries {
		count[e.Status]++
	}
	a, b := trees[0].name, trees[1].name
	data := map[string]any{"same": len(entries) == 0, "a": a, "b": b, "same_files": same, "left_out": leftOut,
		"differs": count["differs"] + count["type"], "only_a": count["only-a"], "only_b": count["only-b"], "unreadable": count["unreadable"]}
	res := &core.Result{Data: data}
	if leftOut > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("left out: %d ignored or dot files and folders (--no-ignore, --hidden)", leftOut))
	}
	var parts []string
	for _, p := range []struct {
		n    int
		what string
	}{{count["differs"] + count["type"], "in both but not the same"}, {count["only-a"], "only in " + a}, {count["only-b"], "only in " + b}, {count["unreadable"], "not compared"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.what))
		}
	}
	switch {
	case len(entries) == 0:
		res.Lines = []string{fmt.Sprintf("identical: %s and %s (%s)", a, b, plural(same, "file"))}
	case count["unreadable"] == len(entries):
		res.Exit = core.ExitNotFound
		res.Lines = []string{fmt.Sprintf("no difference found, but %s; %d the same", parts[0], same)}
	default:
		res.Exit = core.ExitNoMatch
		res.Lines = []string{fmt.Sprintf("differ: %s; %d the same", strings.Join(parts, ", "), same)}
	}
	if in.Bool("brief") {
		return res, nil
	}
	start, end := in.Window(len(entries))
	shown := entries[start:end]
	for i := range shown {
		if err := shown[i].detail(ctx, trees); err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, shown[i].line(trees))
	}
	data["entries"] = shown
	res.Page = core.OffsetPage("entries", start, end, len(entries), 1)
	res.Page.Items = "entries"
	return res, nil
}
