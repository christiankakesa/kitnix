// SPDX-License-Identifier: Apache-2.0

// Package fsx holds the file-system helpers shared by kx commands: atomic
// writes, binary sniffing, human sizes and an ignore-aware directory walker.
package fsx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Display is the path shown for the entry rel (with slashes) found under the
// folder root, as the caller gave it. It keeps the two leading slashes of a
// Windows network path, //server/share, which path.Join makes one, and a root
// such as link/../dir, which without link/.. can be another folder.
func Display(root, rel string) string {
	root = filepath.ToSlash(root)
	if ups(path.Clean(root)) < ups(root) {
		return strings.TrimRight(root, "/") + "/" + rel
	}
	p := path.Join(root, rel)
	if strings.HasPrefix(root, "//") && !strings.HasPrefix(root, "///") {
		p = "/" + p
	}
	return p
}

// ups counts the parts of a path with slashes that are "..".
func ups(p string) (n int) {
	for part := range strings.SplitSeq(p, "/") {
		if part == ".." {
			n++
		}
	}
	return n
}

// WriteFileAtomic replaces path with data so that readers see either the old
// or the new content, never a mix: write a temp file in the same directory,
// fsync it, then rename it over path. An existing file keeps its permissions;
// a new one gets perm, less the umask. Missing folders are made.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	real, old, err := target(path)
	if err != nil {
		return err
	}
	if old != nil {
		perm = old.Mode().Perm()
	}
	made, err := MakeFolders(filepath.Dir(real))
	if err != nil {
		RemoveFolders(made)
		return err
	}
	name, err := Stage(real, data, perm)
	if err != nil {
		RemoveFolders(made)
		return err
	}
	if old != nil { // without the umask
		err = os.Chmod(name, perm)
	}
	if err == nil {
		err = Rename(name, real)
	}
	if err != nil {
		_ = Remove(name)
		RemoveFolders(made)
	}
	return err
}

// Whole is path from the root, for a program that starts in another folder. It is not cleaned, as by
// filepath.Abs: what .. after a link leads to is for the system to say, and the working folder can be
// a link, too. Windows goes by the text.
func Whole(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if runtime.GOOS == "windows" {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	return strings.TrimSuffix(wd, "/") + "/" + path
}

// Split is a path as its folder and its last part, which is empty for a root and for
// ".". The folder is not cleaned, as by filepath.Dir: that of link/../a is link/.., the
// folder that holds the target of the link, and not the one that holds the link.
func Split(path string) (dir, base string) {
	if path == "." {
		return path, ""
	}
	first := len(filepath.VolumeName(path)) + 1
	trim := func(p string) string {
		for len(p) > first && os.IsPathSeparator(p[len(p)-1]) {
			p = p[:len(p)-1]
		}
		return p
	}
	dir, base = filepath.Split(trim(path))
	if dir == "" && base != "" {
		dir = "."
	}
	return trim(dir), base
}

// MkdirAll is os.MkdirAll, but where a does not exist, a/.. is no folder either:
// os.MkdirAll makes a on the way.
func MkdirAll(dir string, perm fs.FileMode) error {
	dir, err := PlainPath(dir)
	if err != nil {
		return err
	}
	return os.MkdirAll(dir, perm)
}

// TooLong is the error of the system for a path that it does not take: more than 4095
// bytes on Linux, 1023 on macOS, and 32767 characters on Windows. To look at such a path
// part by part could take minutes, and to make its folders would stop half way.
func TooLong(path string) error {
	limit := 4095
	switch runtime.GOOS {
	case "darwin":
		limit = 1023
	case "windows":
		limit = 3 * 32767
	}
	if len(path) > limit {
		return syscall.ENAMETOOLONG
	}
	return nil
}

// PlainPath is a path that stays right when it is cleaned, as PlainRoot for a folder,
// but of something that need not exist. It is an error to go up from what does not.
func PlainPath(path string) (string, error) {
	if err := TooLong(path); err != nil {
		return "", err
	}
	clean := filepath.Clean(path)
	if runtime.GOOS == "windows" || ups(filepath.ToSlash(clean)) == ups(filepath.ToSlash(path)) {
		return clean, nil
	}
	parts := strings.SplitAfter(path, "/")
	rest := len(parts) // what comes after the last .. can be cleaned
	for strings.TrimSuffix(parts[rest-1], "/") != ".." {
		rest--
	}
	up := strings.Join(parts[:rest], "")
	st, err := os.Stat(up)
	if err != nil {
		return "", err
	}
	real, err := PlainRoot(up, st)
	return filepath.Join(real, strings.Join(parts[rest:], "")), err
}

// MakeFolders is os.MkdirAll that returns the folders it made, outermost
// first, for RemoveFolders. It returns them with an error, too.
func MakeFolders(dir string) (made []string, err error) {
	missing, err := MissingFolders(dir)
	if err != nil {
		return nil, err
	}
	for _, d := range missing {
		switch err := os.Mkdir(d, 0o755); {
		case err == nil:
			made = append(made, d)
		case !errors.Is(err, fs.ErrExist): // another program may have made it
			return made, err
		}
	}
	return made, os.MkdirAll(dir, 0o755) // an error if a file is there
}

// NothingError is the error for a folder that is a link to nothing.
type NothingError struct{ Folder string }

func (e *NothingError) Error() string {
	return fmt.Sprintf("the folder %s is a link to nothing", filepath.ToSlash(e.Folder))
}

// MissingFolders are those that MakeFolders would make. It is a NothingError if one of them
// is a link to nothing: the link is not replaced, and where it leads is not for kx to make.
func MissingFolders(dir string) (missing []string, err error) {
	if err := TooLong(dir); err != nil {
		return nil, err
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || !errors.Is(err, fs.ErrNotExist) || d == filepath.Dir(d) {
			return missing, nil //nolint:nilerr // the first one that is there, or an error that making the next one gives
		}
		if st, err := os.Lstat(d); err == nil && st.Mode()&fs.ModeSymlink != 0 {
			return nil, &fs.PathError{Op: "mkdir", Path: d, Err: &NothingError{d}}
		}
		missing = append([]string{d}, missing...)
	}
}

// RemoveFolders removes what MakeFolders made. A folder that something else is
// in by now stays.
func RemoveFolders(made []string) {
	for i := len(made) - 1; i >= 0; i-- {
		_ = os.Remove(made[i])
	}
}

// Output is an empty file for another program to write. finish(true) then
// gives it the place and the permissions of path, as WriteFileAtomic does;
// finish(false), or an error, removes it. Missing folders are made, and
// removed with it. Its name ends like path, for programs that go by the name.
func Output(path string, perm fs.FileMode) (tmp string, finish func(ok bool) error, err error) {
	real, old, err := target(path)
	if err != nil {
		return "", nil, err
	}
	if old != nil {
		perm = 0o600 // until it is written, also if path is read-only
	}
	made, err := MakeFolders(filepath.Dir(real))
	if err != nil {
		RemoveFolders(made)
		return "", nil, err
	}
	tmp = filepath.Join(filepath.Dir(real), fmt.Sprintf(".kx-%016x%s", rand.Uint64(), filepath.Ext(path)))
	discard := func() {
		_ = Remove(tmp)
		RemoveFolders(made)
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		discard()
		return "", nil, err
	}
	return tmp, func(ok bool) error {
		if !ok {
			discard()
			return nil
		}
		var err error
		if old != nil {
			err = os.Chmod(tmp, old.Mode().Perm())
		}
		if err == nil {
			err = Rename(tmp, real)
		}
		if err != nil {
			discard()
		}
		return err
	}, nil
}

// target is the file that writing to path is about: what a symlink points to,
// since renaming over the link would make it a regular file. old is nil if
// there is none yet. It is an error if it takes too long to find out what a link
// points to: the file is there, and its link must not be replaced.
func target(path string) (real string, old fs.FileInfo, err error) {
	switch to, err := EvalSymlinks(path); {
	case err == nil:
		path = to
	case errors.Is(err, ErrTooFar):
		return "", nil, err
	}
	if st, err := os.Stat(path); err == nil {
		return path, st, nil
	}
	return path, nil, nil
}

// ReadOnly reports whether the user may not write to a file. A rename does not
// care: it asks for the right to write to the folder only.
func ReadOnly(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		_ = f.Close()
	}
	return errors.Is(err, fs.ErrPermission)
}

// Stage writes data, synced, to a new temporary file next to path and returns
// its name. perm, less the umask, holds from the start: the new content of a
// private file is never readable by others.
func Stage(path string, data []byte, perm fs.FileMode) (string, error) {
	name := filepath.Join(filepath.Dir(path), fmt.Sprintf(".%s.kx-%016x.tmp", filepath.Base(path), rand.Uint64()))
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = Remove(name)
		return "", err
	}
	return name, nil
}

// Rename renames from over to. On Windows an antivirus or an indexer can hold
// a file for a moment after it was written, so a failure is retried for half
// a second.
func Rename(from, to string) error {
	return retry(func() error { return os.Rename(from, to) })
}

// Remove deletes a file, with the same retries as Rename.
func Remove(name string) error {
	return retry(func() error { return os.Remove(name) })
}

func retry(op func() error) error {
	err := op()
	for i := 0; i < 10 && err != nil && runtime.GOOS == "windows" && !errors.Is(err, fs.ErrNotExist); i++ {
		time.Sleep(50 * time.Millisecond)
		err = op()
	}
	return err
}

// SniffLen is how many leading bytes binary detection looks at (same as git).
const SniffLen = 8000

// IsBinary reports whether data looks binary: a NUL byte in the first SniffLen bytes.
func IsBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), SniffLen)], 0) >= 0
}

// ContentType names the format of binary data ("image/png", "application/pdf", …).
func ContentType(data []byte) string {
	if bytes.HasPrefix(data, []byte("8BPS")) {
		return "image/vnd.adobe.photoshop"
	}
	t := http.DetectContentType(data[:min(len(data), 512)])
	if i := bytes.IndexByte([]byte(t), ';'); i >= 0 {
		t = t[:i]
	}
	return t
}

// ReadHead reads up to n bytes from the start of a file.
func ReadHead(path string, n int) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, err := io.ReadFull(f, buf)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		err = nil
	}
	return buf[:k], err
}

// HumanSize formats a byte count with 1024-based units: "512 B", "1.5 KB", "3.2 MB".
func HumanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n) / 1024
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
