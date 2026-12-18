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
	"net/http"
	"os"
	"path/filepath"
)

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
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".kx-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(name, perm); err != nil {
		return err
	}
	return os.Rename(name, path)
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
