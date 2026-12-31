// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// MaxSteps is how many steps are taken to resolve the links of one path: one for each name
// and each .. in it and in the texts of its links. It is twice what a path can name by
// itself. Forty links with long texts, in a deep folder, could take many seconds.
const MaxSteps = 4096

// ErrTooFar is the error for a path that takes more than MaxSteps. The system may open the
// file, so whoever writes must not take it for one that is not there.
var ErrTooFar = errors.New("goes through too many folders")

// EvalSymlinks is filepath.EvalSymlinks, but that one has no MaxSteps: a repository from
// someone else can have links made to keep it busy.
func EvalSymlinks(path string) (string, error) {
	at, root := "", 0 // the path so far, without links, and how much of it is its root
	start := func(p string) (rest string) {
		n := len(filepath.VolumeName(p))
		if n < len(p) && os.IsPathSeparator(p[n]) {
			n++
		}
		if n > 0 {
			at, root = p[:n], n
		}
		return p[n:]
	}
	add := func(part string) {
		if len(at) > root {
			at += string(filepath.Separator)
		}
		at += part
	}
	slash := func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) }
	rest := strings.TrimLeftFunc(start(path), slash)
	for steps, links := 0, 0; rest != ""; rest = strings.TrimLeftFunc(rest, slash) {
		part := rest
		if end := strings.IndexFunc(rest, slash); end >= 0 {
			part = rest[:end]
		}
		rest = rest[len(part):] // with its slash, which a file cannot have
		if part == "." {
			continue
		}
		if steps++; steps > MaxSteps {
			return "", &fs.PathError{Op: "lstat", Path: path, Err: ErrTooFar}
		}
		if part == ".." {
			above := root + max(0, strings.LastIndexByte(at[root:], filepath.Separator))
			if last := strings.TrimPrefix(at[above:], string(filepath.Separator)); last != "" && last != ".." {
				at = at[:above]
			} else {
				add(part) // /.. is / to the system, too
			}
			continue
		}
		folder := at
		add(part)
		st, err := os.Lstat(at)
		switch {
		case err != nil:
			return "", err
		case st.Mode()&fs.ModeSymlink == 0:
			if rest != "" && !st.IsDir() {
				return "", syscall.ENOTDIR
			}
			continue
		}
		if links++; links > 255 { // as in filepath.EvalSymlinks
			return "", errors.New("EvalSymlinks: too many links")
		}
		to, err := os.Readlink(at)
		if err != nil {
			return "", err
		}
		at = folder
		rest = start(to) + rest
	}
	if at = filepath.Clean(at); runtime.GOOS == "windows" { // it has short names, and names in another case
		return filepath.EvalSymlinks(at)
	}
	return at, nil
}
