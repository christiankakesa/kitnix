// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/gitignore"
)

// Pair is what two folders have at the same path.
type Pair struct {
	Rel string         // slash-separated path relative to the folders
	D   [2]fs.DirEntry // nil for the folder that does not have it
	Err [2]error       // of a folder that cannot be read
}

// PairOptions selects what WalkPair visits.
type PairOptions struct {
	Hidden    bool              // visit dot files and dot folders
	NoIgnore  bool              // do not read ignore files
	OnLeftOut func()            // called for each path that Hidden or NoIgnore would show
	OnVCS     func(name string) // called for each version control folder, never visited
}

// WalkPair visits the paths of two folders together, in the order of Walk. The
// names must be the same to the letter, whatever the file system thinks. A path is
// ignored when the ignore files of both folders say so: what only one of them
// ignores is a difference as soon as the other does not have it. The content of a
// folder is visited unless fn returns SkipDir, one of the two cannot be read, or
// the other one has something else at its path. When ctx ends, its error ends the walk.
func WalkPair(ctx context.Context, roots [2]string, opt PairOptions, fn func(Pair) error) error {
	w := &pairWalker{roots: roots, opt: opt, fn: fn}
	var top [2]pairSide
	for i, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		st, err := os.Stat(root)
		if err != nil {
			return err
		}
		if root, err = PlainRoot(root, st); err != nil {
			return err
		}
		w.roots[i] = root
		top[i] = pairSide{here: true, entries: entries, m: &gitignore.Matcher{}}
		if !opt.NoIgnore {
			top[i].m, w.prefix[i] = ancestorIgnores(root)
		}
	}
	return w.dir(ctx, "", top)
}

type pairWalker struct {
	roots  [2]string
	prefix [2]string // as in walker
	opt    PairOptions
	fn     func(Pair) error
}

// pairSide is a folder on one side.
type pairSide struct {
	here    bool // it exists
	entries []fs.DirEntry
	m       *gitignore.Matcher // from the folders above, also where it does not exist
	ignored bool               // it is in an ignored folder
}

func (w *pairWalker) dir(ctx context.Context, rel string, sides [2]pairSide) error {
	for i := range sides {
		if s := &sides[i]; s.here && !w.opt.NoIgnore {
			base := strings.TrimSuffix(w.prefix[i]+rel, "/")
			dir := filepath.Join(w.roots[i], filepath.FromSlash(rel))
			ps := gitignore.ParseFile(filepath.Join(dir, ".gitignore"), base)
			s.m = s.m.With(append(ps, gitignore.ParseFile(filepath.Join(dir, ".ignore"), base)...))
		}
	}
	for at := [2]int{}; ; {
		var p Pair
		name, found := "", false
		for i, s := range sides {
			if at[i] < len(s.entries) && (!found || s.entries[at[i]].Name() < name) {
				name, found = s.entries[at[i]].Name(), true
			}
		}
		if !found {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		for i, s := range sides {
			if at[i] < len(s.entries) && s.entries[at[i]].Name() == name {
				p.D[i] = s.entries[at[i]]
				at[i]++
			}
		}
		p.Rel = name
		if rel != "" {
			p.Rel = rel + "/" + name
		}
		if err := w.path(ctx, p, name, sides); err != nil {
			return err
		}
	}
}

// path visits one path, and what is below it.
func (w *pairWalker) path(ctx context.Context, p Pair, name string, sides [2]pairSide) error {
	isDir := [2]bool{p.D[0] != nil && p.D[0].IsDir(), p.D[1] != nil && p.D[1].IsDir()}
	for i := range sides {
		if p.D[i] == nil { // its rules are asked as if it had what the other has
			isDir[i] = isDir[1-i]
		}
	}
	if vcsDirs[name] && isDir[0] && isDir[1] {
		if w.opt.OnVCS != nil {
			w.opt.OnVCS(name)
		}
		return nil
	}
	var below [2]pairSide
	for i, s := range sides {
		below[i] = pairSide{here: p.D[i] != nil, m: s.m, ignored: s.ignored ||
			!w.opt.NoIgnore && s.m.Ignored(w.prefix[i]+p.Rel, isDir[i])}
	}
	if !w.opt.Hidden && strings.HasPrefix(name, ".") || below[0].ignored && below[1].ignored {
		if w.opt.OnLeftOut != nil {
			w.opt.OnLeftOut()
		}
		return nil
	}
	descend := isDir[0] && isDir[1]
	for i := range below {
		if descend && below[i].here {
			below[i].entries, p.Err[i] = os.ReadDir(filepath.Join(w.roots[i], filepath.FromSlash(p.Rel)))
		}
	}
	err := w.fn(p)
	if descend && errors.Is(err, fs.SkipDir) {
		return nil
	}
	if err != nil || !descend || p.Err[0] != nil || p.Err[1] != nil {
		return err
	}
	return w.dir(ctx, p.Rel, below)
}
