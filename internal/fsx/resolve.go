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

var errTooManyLinks = errors.New("EvalSymlinks: too many links")

// EvalSymlinks is filepath.EvalSymlinks, but that one has no MaxSteps: a repository from
// someone else can have links made to keep it busy.
func EvalSymlinks(path string) (string, error) { return evalSymlinks(path, nil) }

// evalSymlinks is EvalSymlinks. follow, if it is set, says whether links to a volume are
// followed; for one that is not, the error has the path there. Then it also goes through the
// junctions of Windows. The path that it gives can still have some: see resolver.
func evalSymlinks(path string, follow func(volume string) bool) (string, error) {
	r := resolver{path: path, follow: follow}
	at, _, err := r.resolve(path)
	if err != nil {
		return "", err
	}
	if at = filepath.Clean(at); runtime.GOOS == "windows" && follow == nil { // it has short names, and names in another case
		return filepath.EvalSymlinks(at)
	}
	return at, nil
}

// resolver goes through the links of one path as the system does. Windows does two things in its
// own way, which TestLinksLikeWindows compares:
//   - It takes .. out of a path, and out of the text of a link, before it looks at any file.
//   - It goes on from where a junction is, not from where that leads: a .. in a link behind it is
//     the folder above the junction. Only if the junction leads through a link, it is forgotten.
type resolver struct {
	path   string // as it was asked for
	follow func(volume string) bool
	steps  int
	links  int
}

// resolve gives a path without links. linked says that one was on the way, and not only junctions.
func (r *resolver) resolve(path string) (at string, linked bool, err error) {
	root := 0 // how much of at, the path so far, is its root
	start := func(p string) (rest string) {
		n := len(filepath.VolumeName(p))
		volume := p[:n]
		if n < len(p) && os.IsPathSeparator(p[n]) {
			if n++; volume == "" { // \dir on Windows is on the same volume
				volume = filepath.VolumeName(at)
			}
			volume += p[n-1 : n]
		}
		if n > 0 {
			at, root = volume, len(volume)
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
	rest := strings.TrimLeftFunc(start(byText(path)), slash)
	for ; rest != ""; rest = strings.TrimLeftFunc(rest, slash) {
		part := rest
		if end := strings.IndexFunc(rest, slash); end >= 0 {
			part = rest[:end]
		}
		rest = rest[len(part):] // with its slash, which a file cannot have
		if part == "." {
			continue
		}
		if r.steps++; r.steps > MaxSteps {
			return "", false, &fs.PathError{Op: "lstat", Path: r.path, Err: ErrTooFar}
		}
		if part != ".." && (linked || r.follow != nil) && OddName(part) {
			return "", false, &fs.PathError{Op: "lstat", Path: at + string(filepath.Separator) + part, Err: ErrOddName}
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
		if err != nil {
			return "", false, err
		}
		junction := r.follow != nil && st.Mode()&fs.ModeIrregular != 0
		if st.Mode()&fs.ModeSymlink == 0 && !junction {
			if rest != "" && !st.IsDir() {
				return "", false, syscall.ENOTDIR
			}
			continue
		}
		to, err := Readlink(at)
		if junction && (err != nil || !filepath.IsAbs(to) || OtherComputer(filepath.VolumeName(at))) {
			continue // it is a file of another kind, or the other computer goes through it with its own names
		}
		if r.links++; r.links > r.maxLinks() {
			return "", false, errTooManyLinks
		}
		if err != nil {
			return "", false, err
		}
		if v := filepath.VolumeName(to); v != "" && r.follow != nil && !r.follow(v) {
			return "", false, &fs.PathError{Op: "readlink", Path: to + rest, Err: ErrOtherComputer}
		}
		if !junction {
			at, linked = folder, true
			rest = start(to) + rest
			continue
		}
		in, through, err := r.resolve(to)
		var pe *fs.PathError
		switch {
		case errors.Is(err, ErrOtherComputer) && errors.As(err, &pe):
			return "", false, &fs.PathError{Op: pe.Op, Path: pe.Path + rest, Err: ErrOtherComputer}
		case err != nil:
			return "", false, err
		case through:
			linked = true
			add(start(in))
		}
	}
	return at, linked, nil
}

// maxLinks is as in filepath.EvalSymlinks. Windows itself follows 63, with its junctions.
func (r *resolver) maxLinks() int {
	if r.follow != nil {
		return 70
	}
	return 255
}

// ErrOddName is the error for a path through an OddName.
var ErrOddName = errors.New("goes through a name that Windows takes for another one")

// OddName reports whether a name can be that of two files on Windows. If a program asks for "a."
// or "a ", it gets a, and NUL or a:b are no files. But by the text of a link the system goes to
// the one that really has this name, so one cannot look at where such a link leads.
func OddName(name string) bool {
	return runtime.GOOS == "windows" && (!filepath.IsLocal(name) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "))
}

// Readlink is os.Readlink, but on Windows without the .. that the system takes out of the text.
func Readlink(link string) (string, error) {
	to, err := os.Readlink(link)
	return inKernel(byText(to)), err
}

// inKernel makes a path from a name that only the kernel of Windows knows, such as
// \Device\Mup\server\share. By its text it would be a folder on the same disk. No usual program
// makes such a link, but a disk from someone else can have one.
func inKernel(to string) string {
	for _, root := range []string{`\device\`, `\dosdevices\`, `\global??\`, `\??\`} {
		if runtime.GOOS == "windows" && len(to) >= len(root) && strings.EqualFold(to[:len(root)], root) {
			return `\\?\GLOBALROOT` + to
		}
	}
	return to
}

// byText takes the dots out of a path, or the text of a link, where the system does so: on Windows.
func byText(path string) string {
	if runtime.GOOS != "windows" || path == "" {
		return path
	}
	return filepath.Clean(path)
}

// WithoutJunctions gives the real path of one without links, which can have junctions. Those on
// another computer lead to a place there that has no such path here, and stay.
func WithoutJunctions(path string) string {
	for range 70 {
		if OtherComputer(filepath.VolumeName(path)) {
			break
		}
		rest, again := "", false
		for at := path; filepath.Dir(at) != at; at = filepath.Dir(at) {
			if st, err := os.Lstat(at); err == nil && st.Mode()&fs.ModeIrregular != 0 {
				if to, err := Readlink(at); err == nil && filepath.IsAbs(to) {
					path, again = filepath.Join(to, rest), true
					break
				}
			}
			rest = filepath.Join(filepath.Base(at), rest)
		}
		if !again {
			break
		}
	}
	return path
}
