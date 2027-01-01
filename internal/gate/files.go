// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Open is fsx.Open.
func (g *Gate) Open(path string) (*os.File, error) {
	at, err := g.may("open", Read, path)
	if err != nil {
		return nil, err
	}
	f, err := fsx.Open(at, g.pipes)
	return f, g.missing(err)
}

// ReadFile reads a whole file of at most limit bytes, opened as Open does.
func (g *Gate) ReadFile(path string, limit int64) ([]byte, error) {
	f, err := g.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return fsx.ReadAll(f, limit)
}

// Stat is os.Stat.
func (g *Gate) Stat(path string) (fs.FileInfo, error) {
	at, err := g.may("stat", Read, path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(at)
	return st, g.missing(err)
}

// StatFound is Stat for a path that nobody has named. It does not follow a link to another
// computer: if the gate is held, nobody has agreed to that, and Stat refuses it.
func (g *Gate) StatFound(path string) (fs.FileInfo, error) {
	if g != nil && g.free && fsx.LeadsAway(path) {
		return nil, &fs.PathError{Op: "stat", Path: path, Err: fsx.ErrOtherComputer}
	}
	return g.Stat(path)
}

// Lstat is os.Lstat.
func (g *Gate) Lstat(path string) (fs.FileInfo, error) {
	at, err := g.mayLook("lstat", path)
	if err != nil {
		return nil, err
	}
	st, err := os.Lstat(at)
	return st, g.missing(err)
}

// Readlink is os.Readlink.
func (g *Gate) Readlink(path string) (string, error) {
	at, err := g.mayLook("readlink", path)
	if err != nil {
		return "", err
	}
	to, err := os.Readlink(at)
	return to, g.missing(err)
}

// EvalSymlinks is fsx.EvalSymlinks. It opens nothing, and gives a path relative to
// the one that it was given.
func (g *Gate) EvalSymlinks(path string) (string, error) {
	if _, err := g.may("lstat", Read, path); err != nil {
		return "", err
	}
	real, err := fsx.EvalSymlinks(path)
	return real, g.missing(err)
}

// RealPath is fsx.RealPath.
func (g *Gate) RealPath(path string) (string, error) {
	if _, err := g.may("lstat", Read, path); err != nil {
		return "", err
	}
	real, err := fsx.RealPath(path)
	return real, g.missing(err)
}

// ReadDir is os.ReadDir.
func (g *Gate) ReadDir(path string) ([]fs.DirEntry, error) {
	at, err := g.mayList(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(at)
	return entries, g.missing(err)
}

// PlainRoot is fsx.PlainRoot.
func (g *Gate) PlainRoot(root string) (string, error) {
	st, err := g.Stat(root)
	if err != nil {
		return "", err
	}
	return fsx.PlainRoot(root, st)
}

// Walk is fsx.Walk. The ignore files are read without a check, also those above root
// and those that are links: they decide which names are shown, and nothing of them is.
// It goes by the path that it was given, since that one has the ignore files above.
func (g *Gate) Walk(ctx context.Context, root string, opt fsx.WalkOptions, fn func(fsx.Entry) error) error {
	if _, err := g.mayList(root); err != nil {
		return err
	}
	return g.missing(fsx.Walk(ctx, root, opt, fn))
}

// WalkPair is fsx.WalkPair, with paths and ignore files as in Walk.
func (g *Gate) WalkPair(ctx context.Context, roots [2]string, opt fsx.PairOptions, fn func(fsx.Pair) error) error {
	for _, root := range roots {
		if _, err := g.mayList(root); err != nil {
			return err
		}
	}
	return g.missing(fsx.WalkPair(ctx, roots, opt, fn))
}

// ReadOnly is fsx.ReadOnly. It opens the file for writing to see if it can, and
// changes nothing.
func (g *Gate) ReadOnly(path string) bool {
	at, err := g.may("open", Read, path)
	return err == nil && fsx.ReadOnly(at)
}

// Links is fsx.Links.
func (g *Gate) Links(path string) int {
	at, err := g.may("stat", Read, path)
	if err != nil {
		return 0
	}
	return fsx.Links(at)
}

// Lock is fsx.Lock, for files that will be written. As there, a path that leads nowhere
// is passed over: reading it gives the error.
func (g *Gate) Lock(ctx context.Context, paths ...string) (unlock func(), err error) {
	var files []string
	for _, p := range paths {
		at, err := g.may("lock", Write, p)
		switch {
		case err == nil:
			files = append(files, at)
		case errors.Is(err, ErrRefused):
			return nil, err
		}
	}
	return fsx.Lock(ctx, files...)
}

// WriteFile is fsx.WriteFileAtomic.
func (g *Gate) WriteFile(path string, data []byte, perm fs.FileMode) error {
	at, err := g.mayWrite(path)
	if err != nil {
		return err
	}
	return g.missing(fsx.WriteFileAtomic(at, data, perm))
}

// WriteTogether is fsx.WriteTogether. The path in an error is one that it was given.
func (g *Gate) WriteTogether(files []fsx.File, perm fs.FileMode) error {
	at := make([]fsx.File, len(files))
	for i, f := range files {
		p, err := g.mayWrite(f.Path)
		if err != nil {
			return err
		}
		at[i] = fsx.File{Path: p, Data: f.Data}
	}
	err := fsx.WriteTogether(at, perm)
	var pe *fs.PathError
	if errors.As(err, &pe) {
		for i := range slices.Backward(at) { // if two are the same, the second one is wrong
			if at[i].Path == pe.Path {
				return g.missing(&fs.PathError{Op: pe.Op, Path: files[i].Path, Err: pe.Err})
			}
		}
	}
	return g.missing(err)
}

// Output is fsx.Output, for another program to write.
func (g *Gate) Output(path string, perm fs.FileMode) (tmp string, finish func(ok bool) error, err error) {
	at, err := g.mayWrite(path)
	if err != nil {
		return "", nil, err
	}
	tmp, finish, err = fsx.Output(at, filepath.Ext(path), perm)
	return tmp, finish, g.missing(err)
}

// PathFor returns the path of a file for the arguments of Tool, which reads it.
func (g *Gate) PathFor(path string) (string, error) { return g.may("open", Read, path) }

// Create makes a new, empty file. It is an error if there is one.
func (g *Gate) Create(path string) (*os.File, error) {
	at, err := g.mayChange("open", path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	return f, g.missing(err)
}

// Overwrite opens a file to write, and makes it if there is none. It keeps what is in it
// until that is overwritten or cut off. A gate that holds opens no named pipe: it waits for
// somebody who reads, maybe forever, and nothing ends that.
func (g *Gate) Overwrite(path string) (*os.File, error) {
	at, err := g.may("open", Write, path)
	if err == nil && !g.free {
		err = fsx.NoPipe(at)
	}
	if err != nil {
		return nil, err
	}
	flag := os.O_WRONLY | os.O_CREATE
	if !g.free && runtime.GOOS != "windows" {
		flag |= syscall.O_NONBLOCK // for a pipe that has come since then
	}
	f, err := os.OpenFile(at, flag, 0o666)
	return f, g.missing(err)
}

// MkdirAll is fsx.MkdirAll with the usual permissions.
func (g *Gate) MkdirAll(dir string) error {
	at, err := g.mayMake(dir)
	if err != nil {
		return err
	}
	return g.missing(fsx.MkdirAll(at, 0o755))
}

// MakeFolders is fsx.MakeFolders.
func (g *Gate) MakeFolders(dir string) (made []string, err error) {
	at, err := g.mayMake(dir)
	if err != nil {
		return nil, err
	}
	made, err = fsx.MakeFolders(at)
	for _, d := range made {
		g.made.Store(d, true)
	}
	return made, g.missing(asGiven(dir, err))
}

// RemoveFolders is fsx.RemoveFolders, for those that MakeFolders of this gate made.
func (g *Gate) RemoveFolders(made []string) {
	for _, d := range made {
		if g == nil {
			return
		}
		if _, own := g.made.Load(d); !own {
			g.see(Write, d, false)
			return
		}
	}
	fsx.RemoveFolders(made)
}

// Stage is fsx.Stage. The gate lets this call change the file that it returns.
func (g *Gate) Stage(path string, data []byte, perm fs.FileMode) (string, error) {
	at, err := g.may("open", Write, path)
	if err != nil {
		return "", err
	}
	tmp, err := fsx.Stage(at, data, perm)
	if err == nil {
		g.staged.Store(tmp, true)
	}
	return tmp, g.missing(err)
}

// Rename is fsx.Rename.
func (g *Gate) Rename(from, to string) error { return g.move("rename", from, to, fsx.Rename) }

// Link is os.Link.
func (g *Gate) Link(from, to string) error { return g.move("link", from, to, os.Link) }

func (g *Gate) move(op, from, to string, do func(from, to string) error) error {
	from, err := g.mayChange(op, from)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(from); err == nil && st.Mode()&fs.ModeSymlink != 0 && !g.free {
		return refused(op, from) // some systems take what the link leads to
	}
	if to, err = g.mayChange(op, to); err != nil {
		return err
	}
	return do(from, to)
}

// Chmod is os.Chmod.
func (g *Gate) Chmod(path string, perm fs.FileMode) error {
	may := g.may // it follows a link
	if g != nil && g.isStaged(path) {
		may = func(string, Kind, string) (string, error) { return path, nil }
	}
	at, err := may("chmod", Write, path)
	if err != nil {
		return err
	}
	return g.missing(os.Chmod(at, perm))
}

// Remove is fsx.Remove.
func (g *Gate) Remove(path string) error {
	at, err := g.mayChange("remove", path)
	if err != nil {
		return err
	}
	return g.missing(fsx.Remove(at))
}
