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
	"time"
)

// Display is the path shown for the entry rel (with slashes) found under the
// folder root, as the caller gave it. It keeps the two leading slashes of a
// Windows network path, //server/share, which path.Join makes one.
func Display(root, rel string) string {
	root = filepath.ToSlash(root)
	p := path.Join(root, rel)
	if strings.HasPrefix(root, "//") && !strings.HasPrefix(root, "///") {
		p = "/" + p
	}
	return p
}

// WriteFileAtomic replaces path with data so that readers see either the old
// or the new content, never a mix: write a temp file in the same directory,
// fsync it, then rename it over path. An existing file keeps its mode bits.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) (err error) {
	// Write through symlinks: renaming over a link would replace the link
	// itself with a regular file.
	if real, evalErr := filepath.EvalSymlinks(path); evalErr == nil {
		path = real
	}
	if st, statErr := os.Stat(path); statErr == nil {
		perm = st.Mode().Perm()
	}
	name, err := Stage(path, data, perm)
	if err != nil {
		return err
	}
	if err = os.Chmod(name, perm); err == nil {
		err = Rename(name, path)
	}
	if err != nil {
		_ = Remove(name)
	}
	return err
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
	t := http.DetectContentType(data[:min(len(data), 512)])
	if i := bytes.IndexByte([]byte(t), ';'); i >= 0 {
		t = t[:i]
	}
	return t
}

// ReadHead reads up to n bytes from the start of a file.
func ReadHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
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
