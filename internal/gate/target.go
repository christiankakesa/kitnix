// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// maxLinks is how many links are followed for one path, as on Linux.
const maxLinks = 40

// target is Access.Target for a path. The error is for one that leads nowhere, also
// when the file is made: up from what is no folder, or round in a circle.
func target(path string) (string, error) {
	at, _, err := resolve(path, true)
	return at, err
}

// resolve is target, where nothing says whether a link to nothing is followed or stays
// as it is. own is walk.own.
func resolve(path string, nothing bool) (at string, own bool, err error) {
	if err := fsx.TooLong(path); err != nil {
		at, _ = filepath.Abs(path) //nolint:errcheck // then it is empty, and holds nothing
		return at, false, err
	}
	var w walk
	for range 3 { // another program can be replacing the file
		var certain bool
		if w, certain = follow(path, nothing); certain {
			return w.at, w.own, w.err
		}
	}
	return w.at, w.own, cmp.Or(w.err, errors.New("does not lead where its links say"))
}

// follow goes through a path part by part, as the system does. It does so once, with
// one count of links: a folder from someone else can have links made to take forever.
// Then it compares with what the system finds, and is certain only if that is the same.
// The walk it returns has the whole target in at.
func follow(path string, nothing bool) (w walk, certain bool) {
	w.nothing = nothing
	if w.enter(asRead(path)); w.at == "" {
		return w, true
	}
	for len(w.parts) > 0 {
		if w.steps >= fsx.MaxSteps {
			w.fail(fsx.ErrTooFar)
			break
		}
		last := len(w.parts) - 1
		part := w.parts[last]
		w.parts = w.parts[:last]
		switch part {
		case ".":
		case "..":
			w.up()
		default:
			w.down(part)
		}
	}
	if runtime.GOOS == "windows" { // it has short names, and names in another case
		if real, err := fsx.RealPath(w.at); err == nil {
			w.at = real
		}
	}
	w.at = filepath.Join(append([]string{w.at}, w.missing...)...)
	if w.fail(fsx.TooLong(w.at)); w.err != nil {
		return w, true
	}
	st, err := os.Stat(path)
	switch {
	case len(w.missing) > 0 && err == nil:
		return w, false // it has just been made
	case len(w.missing) > 0 && notThere(err):
		return w, true
	case err != nil: // such as a.txt/, or too many links
		w.fail(err)
		return w, !errors.Is(err, fs.ErrNotExist)
	case w.links > maxLinks:
		w.fail(errors.New("goes through too many links"))
		return w, true
	}
	found, err := os.Stat(w.at)
	return w, err == nil && os.SameFile(st, found)
}

// walk is a path that is being resolved.
type walk struct {
	nothing bool
	parts   []string // still to go, the next one last
	links   int      // followed
	own     bool     // one of them can lead another process to something else
	steps   int      // taken
	at      string   // where it is: exists, and has no links
	missing []string // the parts after that, which do not exist
	why     error    // of the first of them
	err     error    // the first reason why the path leads nowhere
}

func (w *walk) fail(err error) { // or nil
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err // its path is only a part of the one asked for
	}
	if w.err == nil {
		w.err = err
	}
}

// enter puts a path, or the text of a link, before what is still to go.
func (w *walk) enter(path string) {
	switch volume := filepath.VolumeName(path); {
	case filepath.IsAbs(path):
		root := min(len(volume)+1, len(path)) // a volume can be all there is: \\.\NUL
		w.at, path = path[:root], path[root:]
	case w.at == "":
		if dir, err := fsx.RealPath("."); err == nil {
			w.at = dir
		} else {
			w.fail(err)
		}
	case volume == "" && path != "" && os.IsPathSeparator(path[0]): // \dir on Windows
		w.at = filepath.VolumeName(w.at) + path[:1]
	}
	parts := strings.FieldsFunc(path, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
	slices.Reverse(parts)
	w.parts = append(w.parts, parts...)
}

func (w *walk) up() {
	if n := len(w.missing); n > 0 {
		w.fail(w.why)
		w.missing = w.missing[:n-1]
		return
	}
	w.steps++
	st, err := os.Lstat(w.at)
	switch {
	case err != nil:
		w.fail(err)
	case isLink(st): // in /proc, see down
		w.fail(errors.New("goes up from a link to a folder that has no path of its own"))
	case !st.IsDir():
		w.fail(syscall.ENOTDIR)
	}
	w.at = filepath.Dir(w.at)
}

func (w *walk) down(part string) {
	if len(w.missing) > 0 {
		w.missing = append(w.missing, part)
		return
	}
	w.steps++
	next := join(w.at, part)
	st, err := os.Lstat(next)
	if err != nil {
		if !notThere(err) { // it can be a link to anywhere
			w.fail(err)
		}
		w.missing, w.why = []string{part}, err
		return
	}
	if !isLink(st) {
		w.at = next
		return
	}
	to, err := os.Readlink(next)
	w.own = w.own || ofProcess(next, to)
	if err != nil || to == "" { // macOS has links without a text, which lead nowhere
		w.fail(cmp.Or[error](err, syscall.ENOENT))
		w.at = next
		return
	}
	if !w.nothing {
		if _, err := os.Stat(next); err != nil {
			w.missing, w.why = []string{part}, err
			return
		}
	}
	if strings.HasPrefix(next, "/proc/") && !leads(next, to) {
		w.at = next // what it leads to need not have a name, and the text can be of another file
		return
	}
	if w.links++; w.links > maxLinks {
		w.at, w.parts = next, nil
		return
	}
	w.enter(to)
}

// ofProcess reports whether a link can lead each process to something else: those in /proc
// do, such as /proc/self. That file system can be in another place, too, in a container.
func ofProcess(link, to string) bool {
	name := filepath.Base(link)
	return ofProcessFile(link) || (name == "self" || name == "thread-self") && to != "" && to[0] >= '0' && to[0] <= '9'
}

// ofProcessFile is ofProcess for a file. macOS has the open files of a process in /dev/fd.
func ofProcessFile(path string) bool {
	return strings.HasPrefix(path, "/proc/") || strings.HasPrefix(path, "/dev/fd/")
}

// leads reports whether the text of a link in /proc leads to where the link does. Any
// other link does by its nature, and to ask would be a mistake: with the folder before
// it, the text can be longer than the system takes.
func leads(link, to string) bool {
	if !filepath.IsAbs(to) {
		to = join(filepath.Dir(link), to)
	}
	a, errA := os.Stat(link)
	b, errB := os.Stat(to)
	return errA != nil || errB == nil && os.SameFile(a, b)
}

// notThere reports whether an error says that there is no such file. Any other one, as
// for a path that is too long or a folder that is locked, says nothing about the file:
// by a shorter path the system can still find it.
func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// isLink reports whether a file is a link. On Windows it can be another thing with
// that effect, such as the junction of a folder.
func isLink(st fs.FileInfo) bool { return st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// asRead is a path as the system reads it. Windows takes the dots out by the text,
// before it looks at any link: there, link/.. is the folder that holds the link.
func asRead(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return filepath.Clean(path)
}

// asFolder reports whether a path says that it is one, with a slash or a dot at its
// end. The system then follows a link, and refuses a file.
func asFolder(path string) bool {
	_, last := filepath.Split(path)
	return last == "" || last == "." && runtime.GOOS != "windows"
}
