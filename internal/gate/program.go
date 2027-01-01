// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// isBare is how os/exec decides that a program is looked up in the PATH. It does so for /,
// too, and finds nothing.
func isBare(name string) bool { return filepath.Base(name) == name && !os.IsPathSeparator(name[0]) }

// inFolder is the path of name for a program that is started in dir. It is not cleaned:
// what .. after a link leads to is for the system to say.
func inFolder(dir, name string) string {
	switch volume := filepath.VolumeName(name); {
	case filepath.IsAbs(name):
		return name
	case volume != "" && strings.EqualFold(volume, filepath.VolumeName(dir)): // C:name on Windows
		return join(dir, name[len(volume):])
	case volume != "":
		abs, err := filepath.Abs(name)
		if err != nil {
			return name
		}
		return abs
	case os.IsPathSeparator(name[0]) && len(name) > 1: // \name on Windows; os/exec takes \ for the folder
		return filepath.VolumeName(dir) + name
	}
	return join(dir, name)
}

// Command is exec.CommandContext for a program that is started in dir. When ctx ends, so
// does what the program has started, except for what has left its process group on purpose, as with
// setsid: see tree.
//
// A gate that holds looks everything up again, since a person can take long to answer. What
// it starts is the target, in the target of dir. The new process follows what is left to
// follow, and must get to the file that was checked. PWD is still the folder as given.
func (g *Gate) Command(ctx context.Context, dir, name string, args ...string) (*Cmd, error) {
	return g.command(ctx, dir, name, args, false)
}

// Tool is Command for a program that kx needs for its own work, such as ffmpeg. path is what
// exttool found. The arguments are not compared, since they are kx's own and depend on what
// is in the files: see Access.Tool. Every file among them must come from PathFor, Output or
// TempFolder.
//
// If the gate holds, the program starts in its own folder, and not in that of the call: some load code
// from there, as whisper.cpp does, and the call can have written it. It is started by the file behind the
// links, since on Windows and macOS a program takes the folder of the link for its own.
func (g *Gate) Tool(ctx context.Context, path string, args ...string) (*Cmd, error) {
	dir := ""
	if g != nil && !g.free {
		dir = g.given
		if !isBare(path) { // it is not relative to dir
			if wd, err := os.Getwd(); err == nil {
				path = inFolder(wd, path)
			}
		}
	}
	return g.command(ctx, dir, path, args, true)
}

func (g *Gate) command(ctx context.Context, dir, name string, args []string, tool bool) (*Cmd, error) {
	if g == nil {
		return nil, refused("start", name)
	}
	var at, in string
	var uncertain error
	if !g.free {
		var err error
		if at, in, uncertain, err = g.started(dir, name, args, tool); err != nil {
			return nil, err
		}
		if tool {
			dir = in
		}
	}
	cmd := &Cmd{Cmd: exec.CommandContext(ctx, name, args...)} // it looks for the program itself
	cmd.Dir = dir
	// A tool of kx itself ends with kx, also when someone kills the whole group. Then only the
	// tool ends with ctx, and not what it has started, if it is a script.
	if !g.free || !tool {
		cmd.tree = newTree(cmd.Cmd)
		cmd.Cancel = func() error { return cmd.tree.kill(cmd.Cmd) }
	}
	if g.free {
		if runtime.GOOS == "windows" && misread(name) {
			if file, err := g.environ.FindProgram(dir, name); err == nil && IsBatch(file) {
				setBatchLine(cmd.Cmd, name)
			}
		}
		return cmd, nil
	}
	cmd.Env = cmd.Environ() // with PWD, from the folder as it was given
	if g.environ != nil {   // what os/exec says about the program is from the PATH of the process
		cmd.Err, cmd.Env = nil, g.environ.forProgram(dir)
	}
	cmd.Err = cmp.Or(cmd.Err, uncertain) // Start returns it, as for a program that is not there
	cmd.Path, cmd.Dir = at, in
	if runtime.GOOS != "windows" {
		if says(in, name, at) {
			cmd.Path = name // which a script shows
		}
		return cmd, nil
	}
	if cmd.Err == nil {
		if found, err := exec.LookPath(at); err == nil && found != at { // Start does that, too
			cmd.Err = &fs.PathError{Op: "fork/exec", Path: name, Err: errors.New("the system starts " + filepath.Base(found))}
		}
	}
	if IsBatch(at) {
		setBatchLine(cmd.Cmd, at)
	}
	return cmd, nil
}

// started looks for a program that a gate which holds is to start. at is its target, and in that
// of its folder. uncertain says why it cannot be started, if the system may find something there
// all the same that nobody was told. err is for one that was not declared, and for one on
// another computer, where nobody looks. For a tool, at is the file behind the links, and in its folder.
func (g *Gate) started(dir, name string, args []string, tool bool) (at, in string, uncertain, err error) {
	path, missing := g.FindProgram(dir, name)
	at, file, nowhere := g.volumes.program(path)
	ok := slices.ContainsFunc(g.allowed, func(a Access) bool {
		return a.Kind == Run && a.Target == at && a.file == file && a.Tool == tool && (tool || slices.Equal(a.Args, args))
	})
	if tool && (IsBatch(at) || IsBatch(file)) {
		ok = false
	}
	if g.see(Run, at, ok); !ok {
		return "", "", nil, refused("start", name)
	}
	if tool {
		at, dir = file, filepath.Dir(file)
	}
	in, astray := g.volumes.target(cmp.Or(dir, "."))
	if !tool && (dir != g.given || in != g.dir) { // else it is where every call starts its programs
		if ok := g.lets(Read, in, false); !ok {
			g.see(Read, in, false)
			return "", "", nil, refused("chdir", dir)
		}
	}
	for _, err := range []error{missing, nowhere} {
		if runtime.GOOS == "windows" && unknown(err) {
			return "", "", nil, &fs.PathError{Op: "fork/exec", Path: name, Err: reason(err)}
		}
	}
	if nowhere == nil { // what is not there now can be there for the new process
		_, nowhere = os.Stat(file)
	}
	switch {
	case missing != nil && (at == "" || runtime.GOOS == "windows"):
		uncertain = missing
	case nowhere != nil:
		uncertain = &fs.PathError{Op: "fork/exec", Path: name, Err: reason(nowhere)}
	case astray != nil:
		uncertain = &fs.PathError{Op: "chdir", Path: dir, Err: reason(astray)}
	}
	return at, in, uncertain, nil
}

// misread reports whether cmd can take the name of a batch file for something else, as Go
// gives it: with quotes only if there is a space in it, which do not count if an argument has
// some, too. For cmd an option begins at a /, but not in a path from the root, and a variable
// is between two %.
func misread(name string) bool {
	relative := name != "" && filepath.VolumeName(name) == "" && !os.IsPathSeparator(name[0])
	return strings.ContainsAny(name, " \t&^(),;=") || strings.Count(name, "%") > 1 || relative && strings.Contains(name, "/")
}

// IsBatch reports whether Windows has cmd run the file. That takes an argument for a part of a command
// line, and not always for one argument. So no gate that holds starts one as a Tool, of which the host
// does not see the arguments. Elsewhere there are none.
func IsBatch(file string) bool {
	ext := filepath.Ext(strings.TrimRight(file, ". ")) // Windows leaves these out
	return runtime.GOOS == "windows" && (strings.EqualFold(ext, ".bat") || strings.EqualFold(ext, ".cmd"))
}

// says reports whether name, in the folder in, says the same as at. Both are targets. With
// .. in it, a name can go through a link and back. And without ./ before it, the interpreter
// of a script can take a name for an option, a list of them, an address or a variable, by
// its first sign or by one in it.
func says(in, name, at string) bool {
	if filepath.IsAbs(name) || isBare(name) || slices.Contains(strings.Split(name, "/"), "..") {
		return false
	}
	first, _ := utf8.DecodeRuneInString(name)
	plain := (unicode.IsLetter(first) || unicode.IsDigit(first) || first == '_' || first == '.') && !strings.ContainsAny(name, ":=")
	return (plain || strings.HasPrefix(name, "./")) && filepath.Join(in, name) == at
}

// reason is an error without the path that it is about.
func reason(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// program is Access.Target for what FindProgram returned, and the file behind it. The
// target is that file, too, if a link on the way can lead the new process to something else.
func (v volumes) program(path string) (at, file string, err error) {
	if path == "" {
		return "", "", nil
	}
	file, own, err := v.resolve(path, true)
	if err == nil && ofProcessFile(file) {
		err = errors.New("can be another file for each process")
	}
	if err != nil {
		return file, file, err
	}
	dir, base := fsx.Split(asRead(path))
	if own || base == "" || base == ".." || asFolder(path) {
		return file, file, nil
	}
	folder, err := v.target(dir)
	if err != nil {
		return file, file, err
	}
	at = join(folder, base)
	if st, err := os.Lstat(at); err == nil && isLink(st) {
		return at, file, nil
	}
	return file, file, nil
}

// TempFolder makes a folder for files that go to and from a program, among the temporary
// files of the environment. It is kx's own, as the log of TempLog is. remove deletes it.
func (g *Gate) TempFolder(kind string) (folder *os.Root, remove func(), err error) {
	if g == nil {
		return nil, nil, refused("mkdir", kind)
	}
	dir, err := os.MkdirTemp(g.environ.TempDir(), kind)
	if err != nil {
		return nil, nil, err
	}
	dir = fsx.Whole(dir) // the program can start in another folder
	if folder, err = os.OpenRoot(dir); err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	return folder, func() {
		_ = folder.Close()
		_ = os.RemoveAll(dir)
	}, nil
}

// TempLog is fsx.TempLog, or a file in Logs.Dir. It is kx's own: the gate lets this call remove
// it, and later calls with the same Logs read it.
func (g *Gate) TempLog(kind string) (*os.File, error) {
	if g == nil {
		return nil, refused("open", kind)
	}
	f, err := g.logs.create(g.environ, kind)
	if err == nil {
		g.staged.Store(f.Name(), true)
	}
	return f, err
}
