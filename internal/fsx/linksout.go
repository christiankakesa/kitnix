// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LinksOut finds the links that Walk meets and that lead to a file outside of what
// a call names. Nobody asked for such a file: a cloned repository can bring a
// link to any place. A link to such a file that the call names is not its
// concern, as Walk does not meet it.
type LinksOut struct {
	Found []string // the links that lead out, as "path -> target"

	dir    string          // the working folder; relative targets are shown from here
	opened []string        // what the call names
	named  []fs.FileInfo   // the same, read when the first link is met
	inside map[string]bool // what holds found out, by path; nil before the first link
}

// NewLinksOut takes the working folder of a call and all paths that it names, as
// the command opens them: another spelling can be another file.
func NewLinksOut(dir string, opened []string) *LinksOut {
	return &LinksOut{dir: dir, opened: opened}
}

// LeadOut reports whether e, shown as display, is a link to a file outside of
// what the call names, and then keeps it in Found. It is false for a link to a
// folder, which nobody follows, and for one that cannot be opened: what reads it
// says why.
func (l *LinksOut) LeadOut(e Entry, display string) bool {
	if !likeALink(e) {
		return false
	}
	if to, yes := toOther(e.Path); yes {
		if to != "" {
			display += " -> " + filepath.ToSlash(to)
		}
		l.Found = append(l.Found, display)
		return true
	}
	if e.D.Type()&fs.ModeSymlink == 0 {
		return false
	}
	st, err := os.Stat(e.Path)
	if err != nil || st.IsDir() {
		return false
	}
	l.start()
	target, err := RealPath(e.Path)
	if err == nil {
		if there, err := os.Stat(target); err != nil || !os.SameFile(st, there) {
			target = "" // the path of another file, as with links in /proc
		}
	}
	switch {
	case err != nil || target == "": // it opens, but where it is cannot be told
		l.Found = append(l.Found, display)
	case l.holds(target):
		return false
	default:
		l.Found = append(l.Found, display+" -> "+l.show(target))
	}
	return true
}

// ToNoFile reports whether e is a link to a folder or to nothing: there is no file to
// open, wherever it leads.
func (l *LinksOut) ToNoFile(e Entry) bool {
	if !likeALink(e) {
		return false
	}
	if _, yes := toOther(e.Path); yes {
		return false // that is not known
	}
	if e.D.Type()&fs.ModeSymlink == 0 {
		return false
	}
	st, err := os.Stat(e.Path)
	return errors.Is(err, fs.ErrNotExist) || err == nil && st.IsDir()
}

// likeALink reports whether e can lead somewhere: as a link, or as a junction of Windows.
func likeALink(e Entry) bool { return e.D.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// start reads what is needed to judge links: most folders have none.
func (l *LinksOut) start() {
	if l.inside != nil {
		return
	}
	l.inside = map[string]bool{}
	for _, p := range l.opened {
		if st, err := os.Stat(p); err == nil {
			l.named = append(l.named, st)
		}
	}
	if dir, err := RealPath(l.dir); err == nil {
		l.dir = dir
	}
}

// maxListed bounds List, as a list of links must not push out the data.
const maxListed = 100

// List is Found for the data of a command. Unless all of it is wanted, a last
// item counts those after the first 100.
func (l *LinksOut) List(all bool) []string {
	if n := len(l.Found) - maxListed; n > 0 && !all {
		return append(slices.Clone(l.Found[:maxListed]), fmt.Sprintf("… more links that lead out: %d", n))
	}
	return l.Found
}

// Note says which links lead out, or is empty when none does.
func (l *LinksOut) Note() string {
	n := len(l.Found)
	if n == 0 {
		return ""
	}
	names := strings.Join(l.Found[:min(n, 3)], ", ")
	if n > 3 {
		names += ", …"
	}
	if n == 1 {
		return "1 link leads out, followed only if named: " + names
	}
	return fmt.Sprintf("%d links lead out, followed only if named: %s", n, names)
}

// holds reports whether the call names path or a folder above it. It asks the
// system whether two paths are the same: their text says little where case does
// not count, or where a folder has a second name.
func (l *LinksOut) holds(path string) bool {
	if in, ok := l.inside[path]; ok {
		return in
	}
	st, err := os.Stat(path)
	in := err == nil && slices.ContainsFunc(l.named, func(n fs.FileInfo) bool { return os.SameFile(n, st) })
	if above := filepath.Dir(path); !in && above != path {
		in = l.holds(above)
	}
	l.inside[path] = in
	return in
}

// show is the target as the call could name it: short when it is below the
// working folder, else absolute.
func (l *LinksOut) show(target string) string {
	if rel, err := filepath.Rel(l.dir, target); err == nil && filepath.IsLocal(rel) {
		target = rel
	}
	return filepath.ToSlash(target)
}

// RealPath is path from the root of the file system, without links. A relative
// path is resolved before it is joined to the working folder: that one can be
// given as a link, and then a .. does not go up from its text.
func RealPath(path string) (string, error) {
	real, err := EvalSymlinks(cmp.Or(path, "."))
	if err != nil {
		return "", err
	}
	if filepath.VolumeName(real) != "" || os.IsPathSeparator(real[0]) { // absolute, or \dir and C:dir on Windows
		return filepath.Abs(real)
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if to, err := EvalSymlinks(dir); err == nil {
		dir = to
	}
	return filepath.Join(dir, real), nil
}
