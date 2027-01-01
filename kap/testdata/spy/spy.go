// SPDX-License-Identifier: Apache-2.0

// Package spy takes the place of os in a copy of kx: see TestNoOtherComputerIsAsked. It makes
// Linux like Windows: Net/SERVER/SHARE is the folder of another computer, a link whose name
// begins with "junction" is a junction, and links lead where they do on Windows. Each look at a
// path that leads to another computer is noted.
package spy

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// GOOS is for runtime.GOOS.
const GOOS = "windows"

// Net is the folder with the other computers. The tests set it once, before all else.
var Net = "/net"

var (
	mu    sync.Mutex
	asked []string
)

// Asked is what has been asked of another computer since the last time.
func Asked() []string {
	mu.Lock()
	defer mu.Unlock()
	list := asked
	asked = nil
	return list
}

// VolumeName is for filepath.VolumeName.
func VolumeName(path string) string {
	rest, ok := strings.CutPrefix(path, Net+"/")
	if !ok {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	return Net + "/" + strings.Join(parts[:min(2, len(parts))], "/")
}

// where follows a path as Windows does: TestLinksLikeWindows in internal/fsx compares such rules
// with it. last says whether that is done for its last part, too. It gives a path that leads to
// the same file on Linux, or an error after too many links.
func where(op, path string, last bool) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		panic(err)
	}
	abs = "/" + strings.Trim(abs, "/. ") // a program cannot ask for a name that ends in a dot
	links := 0
	at, _, err := walk(abs, last, &links)
	if there(at) {
		mu.Lock()
		asked = append(asked, op+" "+path)
		mu.Unlock()
	}
	if err != nil {
		return "", &fs.PathError{Op: op, Path: path, Err: err}
	}
	if last && at == abs {
		return path, nil // as it was given: a slash at its end says something
	}
	return at, nil
}

// there reports whether a path is on another computer.
func there(at string) bool { return at == Net || strings.HasPrefix(at, Net+"/") }

// walk gives where a path without .. leads. It does not go on from another computer. linked
// says whether a link was on the way, and not only junctions.
func walk(path string, last bool, links *int) (at string, linked bool, err error) {
	at = "/"
	for parts := split(path); len(parts) > 0; {
		part := parts[0]
		parts = parts[1:]
		if part == ".." {
			at = filepath.Dir(at)
			continue
		}
		at = filepath.Join(at, part)
		to, err := os.Readlink(at)
		if at == Net {
			return filepath.Join(append([]string{at}, parts...)...), linked, nil
		}
		if err != nil || len(parts) == 0 && !last {
			continue
		}
		if *links++; *links > 63 {
			return at, linked, syscall.ELOOP
		}
		if junction(at) {
			in, through, err := walk(filepath.Clean(to), true, links)
			if err != nil || there(in) {
				return filepath.Join(append([]string{in}, parts...)...), true, err
			}
			if through {
				at, linked = in, true
			}
			continue
		}
		linked = true
		if at = filepath.Dir(at); filepath.IsAbs(to) {
			at = "/"
		}
		parts = append(split(to), parts...)
	}
	return at, linked, nil
}

func split(path string) []string {
	return strings.FieldsFunc(filepath.Clean(path), func(r rune) bool { return r == '/' })
}

func junction(path string) bool { return strings.HasPrefix(filepath.Base(path), "junction") }

// An irregular file is what Go calls a junction.
type irregular struct{ fs.FileInfo }

func (i irregular) Mode() fs.FileMode { return i.FileInfo.Mode().Perm() | fs.ModeIrregular }

type irregularEntry struct{ fs.DirEntry }

func (irregularEntry) Type() fs.FileMode { return fs.ModeIrregular }

// These do what those of the same name in os and filepath do.

func Lstat(p string) (fs.FileInfo, error) {
	at, err := where("Lstat", p, false)
	if err != nil {
		return nil, err
	}
	st, err := os.Lstat(at)
	if err == nil && junction(at) && st.Mode()&fs.ModeSymlink != 0 {
		st = irregular{st}
	}
	return st, err
}

func ReadDir(p string) ([]fs.DirEntry, error) {
	at, err := where("ReadDir", p, true)
	if err != nil {
		return nil, err
	}
	list, err := os.ReadDir(at)
	for i, e := range list {
		if junction(e.Name()) && e.Type()&fs.ModeSymlink != 0 {
			list[i] = irregularEntry{e}
		}
	}
	return list, err
}

func Stat(p string) (fs.FileInfo, error) {
	at, err := where("Stat", p, true)
	if err != nil {
		return nil, err
	}
	return os.Stat(at)
}

// LookPath is for exec.LookPath, which looks at a path, or in the PATH of the process.
func LookPath(name string) (string, error) {
	if strings.Contains(name, "/") {
		if _, err := where("LookPath", name, true); err != nil {
			return "", err
		}
	}
	return exec.LookPath(name)
}

func Readlink(p string) (string, error) {
	at, err := where("Readlink", p, false)
	if err != nil {
		return "", err
	}
	return os.Readlink(at)
}

func Open(p string) (*os.File, error) { return OpenFile(p, os.O_RDONLY, 0) }

func OpenFile(p string, flag int, m fs.FileMode) (*os.File, error) {
	at, err := where("OpenFile", p, flag&os.O_EXCL == 0)
	if err != nil {
		return nil, err
	}
	return os.OpenFile(at, flag, m)
}

func OpenRoot(p string) (*os.Root, error) {
	at, err := where("OpenRoot", p, true)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(at)
}

func change(op, p string, last bool, do func(at string) error) error {
	at, err := where(op, p, last)
	if err != nil {
		return err
	}
	return do(at)
}

func Mkdir(p string, m fs.FileMode) error {
	return change("Mkdir", p, false, func(at string) error { return os.Mkdir(at, m) })
}

func MkdirAll(p string, m fs.FileMode) error {
	return change("MkdirAll", p, true, func(at string) error { return os.MkdirAll(at, m) })
}

func Chmod(p string, m fs.FileMode) error {
	return change("Chmod", p, true, func(at string) error { return os.Chmod(at, m) })
}

func Remove(p string) error { return change("Remove", p, false, os.Remove) }

func RemoveAll(p string) error { return change("RemoveAll", p, false, os.RemoveAll) }

func Link(from, to string) error { return two("Link", from, to, os.Link) }

func Rename(from, to string) error { return two("Rename", from, to, os.Rename) }

func two(op, from, to string, do func(from, to string) error) error {
	return change(op, from, false, func(from string) error {
		return change(op, to, false, func(to string) error { return do(from, to) })
	})
}

// EvalSymlinks goes through no junction, as that of Go on Windows.
func EvalSymlinks(p string) (string, error) {
	at, err := where("EvalSymlinks", p, true)
	if err != nil {
		return "", err
	}
	for up := filepath.Dir(at); up != "/"; up = filepath.Dir(up) {
		if _, err := os.Readlink(up); err == nil && junction(up) {
			return "", &fs.PathError{Op: "EvalSymlinks", Path: p, Err: syscall.ENOTDIR}
		}
	}
	_, err = os.Lstat(at)
	return at, err
}
