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

// WalkOptions selects what Walk visits.
type WalkOptions struct {
	Hidden   bool // visit dot files and dot directories (VCS directories are always skipped)
	NoIgnore bool // do not read .gitignore, .ignore or .git/info/exclude
	MaxDepth int  // 0 = unlimited; children of the root have depth 1
	// OnVCS, if set, is called with the name of each VCS directory left out.
	OnVCS func(name string)
	// OnHidden, if set, is called for each dot file and dot directory that only Hidden would
	// show: not for one that an ignore file names, nor for what is in such a directory.
	OnHidden func(rel string, dir bool)
	// OnUnreadable, if set, is called for each directory below the root that
	// cannot be read. Without it they are left out silently.
	OnUnreadable func(rel string, err error)
}

// Entry is one visited path.
type Entry struct {
	Path  string // OS path (root joined with Rel)
	Rel   string // slash-separated path relative to the root
	Depth int
	Dir   bool
	D     fs.DirEntry
}

// SkipDir, returned by the callback for a directory, skips its content.
var SkipDir = fs.SkipDir

// vcsDirs are never walked.
var vcsDirs = map[string]bool{".git": true, ".hg": true, ".svn": true, ".jj": true}

// Walk visits every entry under root in lexical order, a directory before
// its content, honouring ignore files and hidden-file rules. The root itself
// is not passed to fn. Symlinks are reported but never followed.
// A root that cannot be read is an error; for the directories below it see
// WalkOptions.OnUnreadable. When ctx ends, its error ends the walk.
func Walk(ctx context.Context, root string, opt WalkOptions, fn func(Entry) error) error {
	st, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New(root + ": not a directory")
	}
	if root, err = PlainRoot(root, st); err != nil {
		return err
	}
	w := &walker{opt: opt, fn: fn}
	m := &gitignore.Matcher{}
	if !opt.NoIgnore {
		m, w.prefix = ancestorIgnores(root)
	}
	err = w.dir(ctx, root, "", 0, m)
	if errors.Is(err, fs.SkipAll) {
		return nil
	}
	return err
}

// PlainRoot is a path of the folder root, which st describes, that stays right
// when it is cleaned, as filepath.Join does for all paths below it. For link/..
// the text without link/.. can be that of another folder.
func PlainRoot(root string, st fs.FileInfo) (string, error) {
	same := func(p string) bool {
		there, err := os.Stat(p)
		return err == nil && os.SameFile(st, there)
	}
	if clean := filepath.Clean(root); clean == root || same(clean) {
		return root, nil
	}
	real, err := EvalSymlinks(root)
	if err == nil && !same(real) { // as beyond some links in /proc
		err = &fs.PathError{Op: "open", Path: root, Err: errors.New("goes up from a link to a folder that has no path of its own")}
	}
	return real, err
}

type walker struct {
	opt    WalkOptions
	fn     func(Entry) error
	prefix string // root's path relative to the repository root, with trailing "/" (or "")
}

func (w *walker) dir(ctx context.Context, osPath, rel string, depth int, m *gitignore.Matcher) error {
	if !w.opt.NoIgnore {
		base := strings.TrimSuffix(w.prefix+rel, "/")
		m = m.With(append(ignoreFile(base, osPath, ".gitignore"), ignoreFile(base, osPath, ".ignore")...))
	}
	entries, err := os.ReadDir(osPath)
	if err != nil {
		if depth == 0 {
			return err
		}
		if w.opt.OnUnreadable != nil {
			w.opt.OnUnreadable(rel, err)
		}
		return nil
	}
	for _, d := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		isDir := d.IsDir()
		if isDir && vcsDirs[name] {
			if w.opt.OnVCS != nil {
				w.opt.OnVCS(name)
			}
			continue
		}
		hidden := !w.opt.Hidden && strings.HasPrefix(name, ".")
		if hidden && w.opt.OnHidden == nil {
			continue
		}
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if !w.opt.NoIgnore && m.Ignored(w.prefix+childRel, isDir) {
			continue
		}
		if hidden {
			w.opt.OnHidden(childRel, isDir)
			continue
		}
		e := Entry{Path: filepath.Join(osPath, name), Rel: childRel, Depth: depth + 1, Dir: isDir, D: d}
		err := w.fn(e)
		if isDir && errors.Is(err, fs.SkipDir) {
			continue
		}
		if err != nil {
			return err
		}
		if isDir && (w.opt.MaxDepth == 0 || depth+1 < w.opt.MaxDepth) {
			if err := w.dir(ctx, e.Path, childRel, depth+1, m); err != nil {
				return err
			}
		}
	}
	return nil
}

// ignoreFile is gitignore.ParseFile for a file in dir, which can be in folders there. If one of
// these names is a link to another computer, there is no file: nobody has named that one.
func ignoreFile(base, dir string, names ...string) []gitignore.Pattern {
	for _, name := range names {
		dir = filepath.Join(dir, name)
		if _, yes := toOther(dir); yes {
			return nil
		}
	}
	return gitignore.ParseFile(dir, base)
}

// ancestorIgnores finds the enclosing repository (a parent holding .git) and
// loads .git/info/exclude plus the ignore files of every directory from the
// repository root down to, but excluding, root. It returns the matcher and
// root's path relative to the repository root ("" or "a/b/").
func ancestorIgnores(root string) (*gitignore.Matcher, string) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return &gitignore.Matcher{}, ""
	}
	repo := ""
	for d := abs; ; {
		git := filepath.Join(d, ".git")
		_, here := toOther(git) // it is a repository, and its exclude file is not read
		if !here {
			_, err := os.Stat(git)
			here = err == nil
		}
		if here {
			repo = d
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	m := &gitignore.Matcher{}
	if repo == "" {
		return m, ""
	}
	m.Add(ignoreFile("", repo, ".git", "info", "exclude")...)
	relRoot, err := filepath.Rel(repo, abs)
	if err != nil || relRoot == "." {
		return m, ""
	}
	relRoot = filepath.ToSlash(relRoot)
	dir, base := repo, ""
	for _, part := range strings.Split(relRoot, "/") {
		m.Add(ignoreFile(base, dir, ".gitignore")...)
		m.Add(ignoreFile(base, dir, ".ignore")...)
		dir = filepath.Join(dir, part)
		if base == "" {
			base = part
		} else {
			base += "/" + part
		}
	}
	return m, relRoot + "/"
}
