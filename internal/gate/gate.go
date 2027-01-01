// SPDX-License-Identifier: Apache-2.0

// Package gate is the way of a command to files and programs. A command says what a call
// will touch, as a list of Access, and does the rest through a Gate, which can
// hold it to that list. The gate of kx itself lets everything through.
//
// It is a check, not a sandbox: another program that puts a link in the place of
// a folder just before a file is opened gets past it.
package gate

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Kind is what a call does with a file or a program.
type Kind int

const (
	// Read is for a file, or the names in a folder.
	Read Kind = iota + 1
	// Write is for a file that is changed or made, and read before that. The
	// folders missing on the way to it, and temporary files beside it, belong to it.
	Write
	// Run is for a program that is started. What it does then, nobody holds it to.
	Run
	// Network is for a server that a request is sent to.
	Network
)

// Access is one thing that a call will touch.
type Access struct {
	Kind  Kind
	Given string   // as the call names it
	Path  string   // as the command opens it, or the URL that it requests
	Dir   string   // of a program without a Path: the folder that it is started in; Hold looks for Given
	Tree  bool     // if it is a folder, all that is in it, too
	Args  []string // what a program is given
	Tool  bool     // of a program that kx itself needs, such as ffmpeg: kx writes the arguments, and Args is empty

	// Find looks for a Tool without a Path. If it returns "", nothing is told of it. Near are the
	// places of the environment, other than the PATH, where that is.
	Find func(*Gate) string
	Near []string

	// These two are set by Hold.

	// Target is Path from the root of the file system, without links. What does not
	// exist yet has the target of the nearest folder that does, and the rest as given;
	// a link to nothing has the place where it leads. A path that leads nowhere, or that
	// the system does not let us follow, has the place where that ends.
	//
	// For a program it is what is started, by its own name, since many go by that: only the
	// folder is without links, and the program can be one. It is empty if the PATH has none.
	// One that is on another computer is not looked up, and never started, unless the
	// working folder, a folder of the PATH or one of Near is on that one, too.
	//
	// For a server it is the URL, with a password if the call has one in it.
	Target string
	Inside bool // in the working folder of the call, or to read one of Settings.Logs, and that is certain; links are followed

	file  string // of a program: Target without any link
	other bool   // Target is on another computer, and has not been looked up: see Agreed
}

// ErrRefused is the reason why a held gate does not open something.
var ErrRefused = errors.New("not among what this call was allowed to touch")

// Gate opens files for one call. All of its methods do what those of the same name
// in os, filepath and fsx do, after a check. They can be called at the same time. A
// nil Gate refuses everything: a command that was given none must not go unchecked.
//
// A gate that holds opens the target that it checked, not the path that it was given:
// the two cannot differ then. So a FileInfo or a File has the name of the target.
type Gate struct {
	// Seen, if set, is told of each check: what was asked for, as the path without
	// links, and whether it was let through. It is set before the first use.
	Seen func(k Kind, target string, ok bool)

	// Later, if set, asks the host about servers that another one sends the call to, while the
	// call is under way: see GoOn. Without it, the call does not go there. It is set before the
	// first use.
	Later func(ctx context.Context, list []Access) error

	free    bool
	pipes   bool
	given   string // the working folder
	dir     string // the same, as Access.Target
	volumes volumes
	starts  volumes // of these, those that a program can be on: not that of a file which the call names
	environ Environ
	logs    *Logs
	allowed []Access
	infos   []fs.FileInfo // of allowed; nil for what does not exist
	agreed  struct {
		sync.Mutex
		list []Access // by Later
	}

	folders sync.Map // targets of the folders met so far, by path
	staged  sync.Map // the names of the temporary files that this gate made
	made    sync.Map // and those of the folders
}

// Free returns a gate that lets everything through. pipes says whether files that
// this process was started with can be read, such as those of kx read <(command).
func Free(pipes bool) *Gate { return &Gate{free: true, pipes: pipes} }

// Hold is the function of the same name, for a program with these settings.
func (s Settings) Hold(ctx context.Context, dir string, list []Access) *Gate {
	g := &Gate{given: dir, volumes: volumes{}, environ: s.Environ, logs: s.Logs}
	// Nothing is inside of a folder that leads nowhere, or by a link to another computer.
	if at, err := (volumes{filepath.VolumeName(dir)}).target(cmp.Or(dir, ".")); err == nil {
		g.dir, g.volumes = at, volumes{filepath.VolumeName(at)}
	}
	if slices.ContainsFunc(list, func(a Access) bool { return a.Kind == Run }) {
		g.volumes = append(g.volumes, s.Environ.pathVolumes()...)
	}
	for _, a := range list {
		g.volumes = append(g.volumes, others(a.Near)...)
	}
	g.starts = slices.Clone(g.volumes) // Agreed adds to the other
	for _, a := range list {
		if ctx.Err() != nil { // it lets nothing through, and knows no other computer
			return &Gate{given: dir, volumes: volumes{}, starts: volumes{}, environ: s.Environ}
		}
		if a.Kind == Network { // no name is looked up before the host is asked
			a.Target = a.Path
			g.allowed, g.infos = append(g.allowed, a), append(g.infos, nil)
			continue
		}
		if a.Kind == Run {
			var err error
			if a.Path == "" && a.Find != nil {
				if a.Path = a.Find(g); a.Path == "" {
					continue
				}
			}
			if a.Path == "" {
				a.Path, _ = g.FindProgram(a.Dir, a.Given) //nolint:errcheck // the path says where it would be
			}
			a.Target, a.file, err = g.volumes.program(a.Path)
			a.Inside = err == nil && a.file != "" && within(g.dir, a.file)
			a.Args = slices.Clone(a.Args) // the command has them, too
			g.allowed, g.infos = append(g.allowed, a), append(g.infos, nil)
			continue
		}
		g.hold(a)
	}
	return g
}

// Environ is the environment of the call.
func (g *Gate) Environ() Environ {
	if g == nil {
		return nil
	}
	return g.environ
}

// Folder is the real path of a folder, as Gate.Dir gives it. It may ask another computer.
func Folder(dir string) (string, error) { return volumes(nil).target(dir) }

// Dir is the working folder of the call without links, as Inside compares it. It is empty for
// one that leads nowhere, and for a gate that lets everything through.
func (g *Gate) Dir() string { return g.dir }

// Agreed is called when the call may begin. Now it looks up what is on other computers, and
// Hold did not. What then leads to another place than the one that was told is not let through.
func (g *Gate) Agreed() {
	list := g.allowed
	if !slices.ContainsFunc(list, func(a Access) bool { return a.other }) {
		return
	}
	for _, a := range list {
		if a.other {
			g.volumes = append(g.volumes, filepath.VolumeName(a.Target))
		}
	}
	infos := g.infos
	g.allowed, g.infos = nil, nil
	for i, a := range list {
		if !a.other {
			g.allowed, g.infos = append(g.allowed, a), append(g.infos, infos[i])
			continue
		}
		if at, _ := g.volumes.target(a.Path); strings.EqualFold(at, a.Target) { //nolint:errcheck // hold finds it again
			a.other = false
			g.hold(a)
		}
	}
}

// hold adds an access to a file to what the gate lets through.
func (g *Gate) hold(a Access) {
	at, nowhere := g.volumes.target(a.Path)
	a.Target, a.other = at, errors.Is(nowhere, fsx.ErrOtherComputer)
	var is fs.FileInfo  // of the target: that of the path could be of another file
	if nowhere == nil { // else opening it gives the same error
		if st, err := os.Stat(at); err == nil {
			is, a.Tree = st, a.Tree && st.IsDir()
		}
	}
	if slices.ContainsFunc(g.allowed, func(b Access) bool { return b.Kind == a.Kind && b.Target == a.Target && b.Tree == a.Tree }) {
		return
	}
	a.Inside = nowhere == nil && (within(g.dir, a.Target) || a.Kind == Read && !a.Tree && g.logs.has(a.Target))
	g.allowed, g.infos = append(g.allowed, a), append(g.infos, is)
}

// Accesses is what the gate was given to let through, with the targets. It is empty for
// a gate that lets everything through, and for one whose call ended too early, see Hold.
func (g *Gate) Accesses() []Access {
	list := slices.Clone(g.allowed)
	for i := range list {
		list[i].Args = slices.Clone(list[i].Args)
	}
	return list
}

// within reports whether path is dir or below it. Both are targets.
func within(dir, path string) bool {
	if below(dir, path) {
		return true
	}
	st, err := os.Stat(dir)
	return err == nil && reaches(st, path, true)
}

// below is within by the text of the paths.
func below(dir, path string) bool {
	rest, ok := strings.CutPrefix(path, dir)
	if !ok || dir == "" { // the target of a path that leads nowhere can be empty
		return false
	}
	return rest == "" || os.IsPathSeparator(rest[0]) || os.IsPathSeparator(dir[len(dir)-1])
}

// reaches reports whether path is st or, with tree, below it. It asks the system,
// which knows a folder with a second name, or by another case.
func reaches(st fs.FileInfo, path string, tree bool) bool {
	for {
		if here, err := os.Lstat(path); err == nil && os.SameFile(here, st) {
			return true
		}
		above := filepath.Dir(path)
		if !tree || above == path {
			return false
		}
		path = above
	}
}

// find is the target of a path about to be opened. It takes less than target, which
// starts at the root each time: the files of a tree have their folders in common.
func (g *Gate) find(path string) (string, error) {
	at, link, err := g.place(path)
	if link {
		return g.volumes.target(path)
	}
	return at, err
}

// place is the target of a path whose last part is not followed if it is a link.
func (g *Gate) place(path string) (at string, link bool, err error) {
	dir, base := fsx.Split(asRead(path))
	if base == "" || base == ".." || asFolder(path) || fsx.TooLong(path) != nil {
		at, err = g.volumes.target(path)
		return at, false, err
	}
	if at, err = g.folder(dir); err != nil {
		at, err = g.volumes.target(path) // the same as Hold said
		return at, false, err
	}
	at = join(at, base)
	st, err := os.Lstat(at)
	if err != nil && !notThere(err) {
		at, err = g.volumes.target(path)
		return at, false, err
	}
	return at, err == nil && isLink(st), nil
}

// folder is the target of a folder. It remembers those that exist: another one can
// lead elsewhere once it does.
func (g *Gate) folder(dir string) (string, error) {
	if at, ok := g.known(dir); ok {
		return at, nil
	}
	at, err := g.volumes.target(dir)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(at); err == nil {
		g.folders.Store(dir, at)
	}
	return at, nil
}

// known is the target of a folder that is known, or that has only plain folders between
// it and one that is. All else, such as a link, takes a full look at the path: one, and
// not one for each part.
func (g *Gate) known(dir string) (at string, ok bool) {
	if at, ok := g.folders.Load(dir); ok {
		return at.(string), true //nolint:errcheck // only strings are stored
	}
	above, base := fsx.Split(dir)
	if base == "" || base == "." || base == ".." || runtime.GOOS == "windows" { // where one folder has several names
		return "", false
	}
	if at, ok = g.known(above); !ok {
		return "", false
	}
	at = join(at, base)
	if st, err := os.Lstat(at); err != nil || isLink(st) {
		return "", false
	}
	g.folders.Store(dir, at)
	return at, true
}

func join(folder, name string) string {
	if os.IsPathSeparator(folder[len(folder)-1]) {
		return folder + name
	}
	return folder + string(filepath.Separator) + name
}

// lets reports whether a target is in the list. all is for a folder with what is in it.
// To read, another name of the same file will do. To write, it is the name that counts:
// a file is replaced, and its other names keep the old one.
func (g *Gate) lets(k Kind, target string, all bool) bool {
	if !g.volumes.have(filepath.VolumeName(target)) { // to compare it would ask that computer
		return false
	}
	fits := func(a Access) bool { return (a.Kind == k || a.Kind == Write) && (a.Tree || !all) }
	for _, a := range g.allowed {
		if fits(a) && (a.Target == target || a.Tree && below(a.Target, target)) {
			return true
		}
	}
	for i, a := range g.allowed {
		if fits(a) && (k == Read || a.Tree) && g.infos[i] != nil && reaches(g.infos[i], target, a.Tree) {
			return true
		}
	}
	if runtime.GOOS == "windows" { // A.TXT is a.txt there, and declared as that
		if st, err := os.Lstat(target); err == nil && !isLink(st) {
			if real, err := fsx.RealPath(target); err == nil && real != target {
				return g.lets(k, real, all)
			}
		}
	}
	return false
}

// may returns the path to do this with, if the call can: the target, or the path itself
// for a gate that lets everything through.
func (g *Gate) may(op string, k Kind, path string) (string, error) {
	if g == nil || g.free {
		return path, g.unheld(op, path)
	}
	at, err := g.find(path)
	return g.answer(op, path, at, err, g.report(k, at, false))
}

// mayList is may for a folder and all that is in it.
func (g *Gate) mayList(path string) (string, error) {
	if g == nil || g.free {
		return path, g.unheld("open", path)
	}
	at, err := g.find(path)
	return g.answer("open", path, at, err, g.report(Read, at, true))
}

// mayLook is may for what a path is, and not what it leads to if it is a link.
func (g *Gate) mayLook(op, path string) (string, error) {
	if g == nil || g.free {
		return path, g.unheld(op, path)
	}
	at, link, err := g.place(path)
	if link && !g.lets(Read, at, false) { // what it leads to can be what was named, also if that is nowhere
		if _, err := g.may(op, Read, path); errors.Is(err, ErrRefused) {
			return "", err
		}
		return at, nil
	}
	return g.answer(op, path, at, err, g.report(Read, at, false))
}

// mayChange is may for the name that a path is, to give it to another file or to
// remove it. The temporary files of this gate are its own.
func (g *Gate) mayChange(op, path string) (string, error) {
	if g == nil || g.free {
		return path, g.unheld(op, path)
	}
	if g.isStaged(path) {
		return path, nil
	}
	at, _, err := g.place(path)
	return g.answer(op, path, at, err, g.report(Write, at, false))
}

func (g *Gate) isStaged(path string) bool {
	_, ok := g.staged.Load(path)
	return ok
}

// mayMake is may for a folder on the way to a file that is written.
func (g *Gate) mayMake(dir string) (string, error) {
	if g == nil || g.free {
		return dir, g.unheld("mkdir", dir)
	}
	at, err := g.find(dir)
	onTheWay := func(a Access) bool { return a.Kind == Write && below(at, a.Target) }
	ok := slices.ContainsFunc(g.allowed, onTheWay) || g.lets(Write, at, false)
	if !ok {
		g.see(Write, at, false)
	}
	if ok && err == nil {
		at, _, err = g.volumes.resolve(dir, false) // a link to nothing stays one: there is no folder to make
	}
	return g.answer("mkdir", dir, at, err, ok)
}

// mayWrite is may for a file whose missing folders are made, too. One that is a link to
// nothing is an error, as in kx: the target of the file does not show it.
func (g *Gate) mayWrite(path string) (string, error) {
	at, err := g.may("open", Write, path)
	if err != nil || g.free {
		return at, err
	}
	if _, err := os.Stat(filepath.Dir(at)); err == nil {
		return at, nil
	}
	dir, _ := fsx.Split(path)
	if dir, _, err = g.volumes.resolve(cmp.Or(dir, "."), false); err == nil {
		_, err = fsx.MissingFolders(dir)
	}
	if err != nil {
		return "", &fs.PathError{Op: "mkdir", Path: path, Err: reason(asGiven(filepath.Dir(path), err))}
	}
	return at, nil
}

// asGiven names the folder that is a link to nothing by the path dir that the call gave, and
// not by its target, which can be a place that nobody has named.
func asGiven(dir string, err error) error {
	var at, given *fsx.NothingError
	if !errors.As(err, &at) {
		return err
	}
	if _, err := fsx.MissingFolders(dir); !errors.As(err, &given) { // it goes up from a link
		given = &fsx.NothingError{Folder: dir}
	}
	return &fs.PathError{Op: "mkdir", Path: given.Folder, Err: given}
}

// unheld is the answer of a gate that holds nothing: no error if it lets everything
// through, and an error if there is no gate.
func (g *Gate) unheld(op, path string) error {
	if g == nil {
		return refused(op, path)
	}
	return nil
}

// answer is the target at of a path, or the reason why the call cannot have it. err is
// that of target.
func (g *Gate) answer(op, path, at string, err error, ok bool) (string, error) {
	switch {
	case !ok:
		return "", refused(op, path)
	case err != nil:
		return "", g.missing(&fs.PathError{Op: op, Path: path, Err: err})
	case asFolder(path) && !os.IsPathSeparator(at[len(at)-1]):
		at += string(filepath.Separator)
	}
	return at, nil
}

func (g *Gate) report(k Kind, target string, all bool) bool {
	ok := g.lets(k, target, all)
	g.see(k, target, ok)
	return ok
}

func (g *Gate) see(k Kind, target string, ok bool) {
	if g.Seen != nil {
		g.Seen(k, target, ok)
	}
}

func refused(op, path string) error { return &fs.PathError{Op: op, Path: path, Err: ErrRefused} }

// Missing is the error for a path that does not exist. It knows the names in the
// folder, if the call may: one of them can be what was meant.
type Missing struct {
	err  error
	path string
	gate *Gate
}

func (m *Missing) Error() string { return m.err.Error() }

// Unwrap returns the error of the system.
func (m *Missing) Unwrap() error { return m.err }

// Names lists the folder of the path. It is empty if the folder is neither in the
// working folder of the call nor among what the call may list.
func (m *Missing) Names() []string {
	dir := filepath.Dir(m.path)
	if g := m.gate; !g.free {
		at, err := g.find(dir)
		if err != nil || !within(g.dir, at) && !g.lets(Read, at, true) {
			return nil
		}
		dir = at
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// missing makes a Missing of the error for a path that does not exist.
func (g *Gate) missing(err error) error {
	var pe *fs.PathError
	if errors.Is(err, fs.ErrNotExist) && errors.As(err, &pe) {
		return &Missing{err: err, path: pe.Path, gate: g}
	}
	return err
}
