// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// File is one of the files that WriteTogether writes.
type File struct {
	Path string
	Data []byte
}

// ErrNotUndone is in an error of WriteTogether that left something changed. Its
// text says what, and where the old content is.
var ErrNotUndone = errors.New("it could not all be undone")

// WriteTogether writes files as WriteFileAtomic does, but all of them or none:
// if one fails, those before it get their old content back; ErrNotUndone tells
// if that failed, too. The path in the error is as the caller gave it.
func WriteTogether(files []File, perm fs.FileMode) (err error) {
	type step struct {
		tmp, real, aside string
		old              fs.FileInfo // nil for a new file
		placed           bool
	}
	steps := make([]step, 0, len(files))
	var made []string
	path := ""
	defer func() {
		var lost []string
		for i := len(steps) - 1; i >= 0; i-- {
			s := steps[i]
			switch {
			case err == nil:
				if s.aside != "" {
					_ = Remove(s.aside) // the files are written: not worth an error
				}
				continue
			case s.placed && s.old == nil:
				if Remove(s.real) != nil {
					lost = append(lost, filepath.ToSlash(s.real)+" is a new file")
				}
			case !s.placed:
				_ = Remove(s.tmp)
			}
			if s.aside != "" && Rename(s.aside, s.real) != nil {
				lost = append(lost, "the old content of "+filepath.ToSlash(s.real)+" is in "+filepath.ToSlash(s.aside))
			}
		}
		if err != nil {
			RemoveFolders(made)
			err = cause(err)
			if len(lost) > 0 {
				err = fmt.Errorf("%w; %w: %s", err, ErrNotUndone, strings.Join(lost, ", "))
			}
			err = &fs.PathError{Op: "write", Path: path, Err: err}
		}
	}()

	// Everything that can fail early does: a file that cannot be made, and a
	// folder in the way.
	for _, f := range files {
		path = f.Path
		real, old, err := target(f.Path)
		if err != nil {
			return err
		}
		mode := perm
		if old != nil {
			if old.IsDir() {
				return syscall.EISDIR
			}
			mode = old.Mode().Perm()
			// Windows looks up which file this is at the first comparison,
			// by its path: now, while that still leads to the old one.
			_ = os.SameFile(old, old)
		}
		folders, err := MakeFolders(filepath.Dir(real))
		made = append(made, folders...)
		if err != nil {
			return err
		}
		tmp, err := Stage(real, f.Data, mode)
		if err != nil {
			return err
		}
		steps = append(steps, step{tmp: tmp, real: real, old: old})
		if old != nil {
			if err := os.Chmod(tmp, mode); err != nil {
				return err
			}
		}
	}
	for i := range steps {
		s := &steps[i]
		path = files[i].Path
		// Two names can be one file here, as capitals or accents do not count
		// everywhere; or another program made it.
		now, statErr := os.Stat(s.real)
		if statErr == nil && (s.old == nil || !os.SameFile(s.old, now)) {
			return fs.ErrExist
		}
		if s.old != nil {
			aside := filepath.Join(filepath.Dir(s.real), fmt.Sprintf(".%s.kx-%016x.old", filepath.Base(s.real), rand.Uint64()))
			if err := Rename(s.real, aside); err != nil {
				return err
			}
			s.aside = aside
		}
		if err := Rename(s.tmp, s.real); err != nil {
			return err
		}
		s.placed = true
	}
	return nil
}

// cause is the reason of a path error, whose path may be a temporary one.
func cause(err error) error {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err
	case errors.As(err, &le):
		return le.Err
	}
	return err
}
