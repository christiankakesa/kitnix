// SPDX-License-Identifier: Apache-2.0

package diff

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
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

// folder is one of the two.
type folder struct {
	name, root string
	gate       *gate.Gate
}

func (f folder) path(rel string) string { return filepath.Join(f.root, filepath.FromSlash(rel)) }

// skipped is what a comparison of two folders did not look at.
type skipped struct {
	leftOut int      // paths
	vcs     []string // names of version control folders
}

func folders(ctx context.Context, in *core.Input, names [2]string) (*core.Result, error) {
	dirs := [2]folder{{names[0], in.Path(names[0]), in.Gate}, {names[1], in.Path(names[1]), in.Gate}}
	for i, d := range dirs {
		_, err := in.Gate.ReadDir(d.root)
		if err == nil {
			dirs[i].root, err = in.Gate.PlainRoot(d.root)
		}
		if err != nil {
			return nil, core.PathErr(d.name, err)
		}
	}
	var out skipped
	entries := []Entry{}
	same := 0
	whole := "" // the last entry, if it is a folder that only one side has
	err := in.Gate.WalkPair(ctx, [2]string{dirs[0].root, dirs[1].root}, fsx.PairOptions{
		Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"),
		OnLeftOut: func() { out.leftOut++ },
		OnVCS: func(name string) {
			if !slices.Contains(out.vcs, name) {
				out.vcs = append(out.vcs, name)
			}
		},
	}, func(p fsx.Pair) error {
		isDir := func(d fs.DirEntry) bool { return d != nil && d.IsDir() }
		file := !isDir(p.D[0]) && !isDir(p.D[1])
		if whole != "" && strings.HasPrefix(p.Rel, whole) {
			last := &entries[len(entries)-1]
			if file {
				last.Files++
			}
			if err := cmp.Or(p.Err[0], p.Err[1]); err != nil {
				last.Detail = "not all of it can be read"
			}
			return nil
		}
		whole = ""
		e, err := pair(ctx, dirs, p)
		switch {
		case err != nil:
			return err
		case e != nil:
			entries = append(entries, *e)
			if e.Dir {
				whole = p.Rel + "/"
			}
		case file:
			same++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return folderResult(ctx, in, dirs, entries, same, out)
}

// pair compares what the two folders have at a path; nil means the same.
func pair(ctx context.Context, dirs [2]folder, p fsx.Pair) (*Entry, error) {
	e := &Entry{Path: p.Rel}
	var infos [2]fs.FileInfo
	var failed [2]error
	for i, d := range p.D {
		if d != nil {
			infos[i], failed[i] = d.Info()
		}
	}
	size := func(st fs.FileInfo) int64 {
		if st == nil || !st.Mode().IsRegular() {
			return 0
		}
		return st.Size()
	}
	e.SizeA, e.SizeB = size(infos[0]), size(infos[1])
	a, b := p.D[0], p.D[1]
	if a == nil || b == nil {
		e.Status = "only-a"
		here := a
		if a == nil {
			e.Status, here = "only-b", b
		}
		e.Dir = here.IsDir()
		if e.Dir && cmp.Or(p.Err[0], p.Err[1]) != nil {
			e.Detail = "not all of it can be read"
		} else if cmp.Or(failed[0], failed[1]) != nil {
			e.Detail = "it cannot be read"
		}
		return e, nil
	}
	if a.Type() != b.Type() {
		e.Status, e.Detail = "type", fmt.Sprintf("%s in %s, %s in %s", kind(a), dirs[0].name, kind(b), dirs[1].name)
		return e, nil
	}
	for i, d := range dirs {
		if err := cmp.Or(p.Err[i], failed[i]); err != nil {
			return e.unreadable(d, err), nil
		}
	}
	if a.IsDir() {
		return nil, nil //nolint:nilnil // its content is compared on its own
	}
	if a.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 { // a junction of Windows is irregular
		var to [2]string
		var bad error
		for i, d := range dirs {
			var err error
			if to[i], err = d.gate.Readlink(d.path(p.Rel)); err != nil && a.Type()&fs.ModeSymlink != 0 {
				return e.unreadable(d, err), nil
			}
			bad = cmp.Or(bad, err)
		}
		switch {
		case bad != nil: // it is a file of another kind
		case to[0] == to[1]:
			return nil, nil //nolint:nilnil // nothing differs
		default:
			e.Status, e.Detail = "differs", fmt.Sprintf("links to %s and %s", to[0], to[1])
			return e, nil
		}
	}
	same, bad, err := sameContent(ctx, dirs, p.Rel)
	switch {
	case bad != nil:
		return e.unreadable(*bad, err), nil
	case err != nil:
		return nil, err
	case same:
		return nil, nil //nolint:nilnil // nothing differs
	}
	e.Status = "differs"
	return e, nil
}

func (e *Entry) unreadable(d folder, err error) *Entry {
	reason := core.AsError(core.PathErr(fsx.Display(d.name, e.Path), err)).Msg
	return &Entry{Path: e.Path, Status: "unreadable", Detail: reason}
}

func kind(d fs.DirEntry) string {
	switch {
	case d.IsDir():
		return "folder"
	case d.Type()&fs.ModeSymlink != 0:
		return "link"
	case d.Type().IsRegular():
		return "file"
	default:
		return "special file"
	}
}

// open opens the files at a path. bad is the folder whose file could not be
// opened, for the reason err.
func open(dirs [2]folder, rel string) (files [2]*os.File, bad *folder, err error) {
	for i := range dirs {
		if files[i], err = dirs[i].gate.Open(dirs[i].path(rel)); err != nil {
			if i > 0 {
				_ = files[0].Close() //nolint:errcheck // only read
			}
			return files, &dirs[i], err
		}
	}
	return files, nil, nil
}

// sameContent reports whether the files at a path have the same bytes, and reads
// no more than it takes to know. bad is as in open.
func sameContent(ctx context.Context, dirs [2]folder, rel string) (same bool, bad *folder, err error) {
	files, bad, err := open(dirs, rel)
	if err != nil {
		return false, bad, err
	}
	defer files[0].Close()
	defer files[1].Close()
	a, errA := files[0].Stat()
	b, errB := files[1].Stat()
	switch {
	case errA != nil || errB != nil: // reading will tell
	case os.SameFile(a, b):
		return true, nil, nil
	case a.Size() != b.Size() && hasSize(files[0], a.Size()) && hasSize(files[1], b.Size()):
		return false, nil, nil
	}
	bufs := [2][]byte{make([]byte, 64<<10), make([]byte, 64<<10)}
	for {
		if err := ctx.Err(); err != nil {
			return false, nil, err
		}
		var n [2]int
		for i, f := range files {
			n[i], err = io.ReadFull(f, bufs[i])
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return false, &dirs[i], err
			}
		}
		if !bytes.Equal(bufs[0][:n[0]], bufs[1][:n[1]]) {
			return false, nil, nil
		}
		if n[0] < len(bufs[0]) {
			return true, nil, nil
		}
	}
}

// hasSize reports whether a file ends where the system says it does. In /proc and
// /sys it does not.
func hasSize(f *os.File, size int64) bool {
	var one [1]byte
	if size > 0 {
		if n, _ := f.ReadAt(one[:], size-1); n != 1 { //nolint:errcheck // n says it
			return false
		}
	}
	n, err := f.ReadAt(one[:], size)
	return n == 0 && errors.Is(err, io.EOF)
}

// detail says how much two files differ. That takes longer than to find out that
// they do, so it is for the entries that are shown.
func (e *Entry) detail(ctx context.Context, dirs [2]folder) error {
	if e.Status != "differs" || e.Detail != "" {
		return nil
	}
	files, bad, err := open(dirs, e.Path)
	if err != nil {
		e.Detail = e.unreadable(*bad, err).Detail
		return nil //nolint:nilerr // that they differ is known, and the entry says the rest
	}
	defer files[0].Close()
	defer files[1].Close()
	var sides [2]*side
	for i, f := range files {
		if sides[i], err = load(dirs[i].name, f); err != nil {
			e.Detail = e.unreadable(dirs[i], err).Detail
			return nil //nolint:nilerr // the same
		}
	}
	c, err := compare(ctx, sides[0], sides[1])
	switch {
	case err != nil:
		return err
	case c.same:
		e.Detail = "they changed during the comparison, and are the same now"
	case c.a.text == nil || c.b.text == nil:
		e.Detail = fsx.HumanSize(c.a.size) + " and " + fsx.HumanSize(c.b.size)
	case len(c.hunks) == 0:
		e.Detail = strings.Join(c.notes, "; ")
	default:
		e.Removed, e.Added = c.removed, c.added
	}
	return nil
}

func (e *Entry) line(dirs [2]folder) string {
	only := func(d folder, size int64) string {
		if e.Dir {
			files := plural(e.Files, "file")
			if e.Detail != "" {
				files += ", " + e.Detail
			}
			return fmt.Sprintf("only in %s: %s/ (%s)", d.name, e.Path, files)
		}
		return fmt.Sprintf("only in %s: %s (%s)", d.name, e.Path, cmp.Or(e.Detail, fsx.HumanSize(size)))
	}
	switch e.Status {
	case "only-a":
		return only(dirs[0], e.SizeA)
	case "only-b":
		return only(dirs[1], e.SizeB)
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

func folderResult(ctx context.Context, in *core.Input, dirs [2]folder, entries []Entry, same int, out skipped) (*core.Result, error) {
	count := map[string]int{}
	for _, e := range entries {
		count[e.Status]++
	}
	a, b := dirs[0].name, dirs[1].name
	data := map[string]any{"same": len(entries) == 0, "a": a, "b": b, "same_files": same, "left_out": out.leftOut,
		"differs": count["differs"] + count["type"], "only_a": count["only-a"], "only_b": count["only-b"], "unreadable": count["unreadable"]}
	res := &core.Result{Data: data}
	if out.leftOut > 0 {
		res.Notes = append(res.Notes, "left out: "+plural(out.leftOut, "path")+", ignored or dot files (--no-ignore, --hidden)")
	}
	if len(out.vcs) > 0 {
		slices.Sort(out.vcs)
		res.Notes = append(res.Notes, "never compared: "+strings.Join(out.vcs, ", ")+" folders")
	}
	if len(entries)+same == 0 && len(res.Notes) > 0 {
		next := "add --no-ignore and --hidden"
		if out.leftOut == 0 {
			next = "compare the files that are in version control with its own tool, such as git diff"
		}
		return nil, core.Errf(core.ExitPrecondition, next, "nothing to compare in %s and %s; %s", a, b, strings.Join(res.Notes, "; "))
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
		if err := shown[i].detail(ctx, dirs); err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, shown[i].line(dirs))
	}
	data["entries"] = shown
	res.Page = core.OffsetPage("entries", start, end, len(entries), 1)
	res.Page.Items = "entries"
	return res, nil
}
