// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
)

// ErrSpecial is returned by Open for a device, a named pipe or a socket.
var ErrSpecial = errors.New("a device, pipe or socket, not a file")

// SizeError is returned by ReadFile for a file over the limit.
type SizeError struct{ Max int64 }

func (e *SizeError) Error() string { return fmt.Sprintf("larger than %s", HumanSize(e.Max)) }

// NoPipes makes Open refuse the pipes this process was started with, too. The
// MCP server sets it: its standard input is the protocol. For the commands that
// open their files with a gate, core.Env.Pipes says it instead.
var NoPipes atomic.Bool

// Open opens a file or a directory for reading. Anything else is refused with
// ErrSpecial: opening a named pipe waits for a writer, maybe forever, and
// /dev/zero has no end. What the shell hands over is still read: its pipes, as
// in `kx json <(command)`, and the null device.
func Open(path string) (*os.File, error) { return OpenWith(path, !NoPipes.Load()) }

// OpenWith is Open; pipes says whether the pipes this process was started with
// can be read.
func OpenWith(path string, pipes bool) (*os.File, error) {
	if IsPipeName(path) {
		return nil, &fs.PathError{Op: "open", Path: path, Err: ErrSpecial}
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if IsSpecial(st) && !isNull(path, st) && (st.Mode()&fs.ModeNamedPipe == 0 || !pipes || !inherited(path)) {
		return nil, &fs.PathError{Op: "open", Path: path, Err: ErrSpecial}
	}
	return os.Open(path)
}

func isNull(path string, st fs.FileInfo) bool {
	if path == os.DevNull || runtime.GOOS == "windows" { // where SameFile takes all devices for one
		return path == os.DevNull || strings.EqualFold(path, `\\.\NUL`) // its whole name
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(st, null)
}

// IsPipeName reports whether path names a pipe on Windows, \\.\pipe\name or
// \\server\pipe\name. To the system it looks like a regular file.
func IsPipeName(path string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	server, rest, ok := strings.Cut(strings.TrimPrefix(filepath.ToSlash(path), "//"), "/")
	return ok && server != "" && strings.HasPrefix(filepath.ToSlash(path), "//") && strings.HasPrefix(strings.ToLower(rest), "pipe/")
}

// IsSpecial reports whether a file is a device, a named pipe or a socket.
func IsSpecial(st fs.FileInfo) bool {
	return st.Mode()&(fs.ModeDevice|fs.ModeCharDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0
}

// inherited reports whether path is a file this process already has open.
func inherited(path string) bool {
	return path == "/dev/stdin" || strings.HasPrefix(path, "/dev/fd/") || strings.HasPrefix(path, "/proc/self/fd/")
}

// ReadFile reads a whole file of at most limit bytes, opened as Open does.
func ReadFile(path string, limit int64) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadAll(f, limit)
}

// ReadAll reads an open file of at most limit bytes. The size the system gives is
// only a hint: files in /proc say 0.
func ReadAll(f *os.File, limit int64) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	tooLarge := &fs.PathError{Op: "read", Path: f.Name(), Err: &SizeError{limit}}
	var b bytes.Buffer
	if !st.IsDir() {
		if st.Size() > limit {
			return nil, tooLarge
		}
		b.Grow(int(st.Size()) + bytes.MinRead)
	}
	if _, err := b.ReadFrom(io.LimitReader(f, limit+1)); err != nil {
		return nil, err
	}
	if int64(b.Len()) > limit {
		return nil, tooLarge
	}
	return b.Bytes(), nil
}
