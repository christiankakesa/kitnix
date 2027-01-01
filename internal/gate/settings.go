// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Settings are those of a program that imports the commands, for all of its calls. The zero
// value is for none.
type Settings struct {
	// Environ is the environment of the calls. Nobody may change it after that.
	Environ Environ
	// Logs has the logs of the calls. nil is for logs that no call reads back.
	Logs *Logs
}

// Hold returns a gate that lets through what is in the list, and nothing else. dir
// is the working folder of the call, and empty for that of the process. If ctx ends before
// all targets are known, the gate lets nothing through.
func Hold(ctx context.Context, dir string, list []Access) *Gate {
	return Settings{}.Hold(ctx, dir, list)
}

// Logs are the files that TempLog has made for the calls of one program.
type Logs struct {
	// Dir is the folder for them. If it is empty, they go to that of kx, among the temporary
	// files of the environment. It is set before the first use.
	Dir string

	mu   sync.Mutex
	made map[string]fs.FileInfo // by their targets
	full int                    // how many of them are too many to keep those that are gone
}

// create makes a log, and remembers it.
func (l *Logs) create(e Environ, kind string) (*os.File, error) {
	if l == nil {
		return fsx.TempLog(e.TempDir(), kind)
	}
	var f *os.File
	var err error
	if l.Dir != "" {
		f, err = fsx.LogIn(l.Dir, kind)
	} else {
		f, err = fsx.TempLog(e.TempDir(), kind)
	}
	if err != nil {
		return nil, err
	}
	at, err := volumes(nil).target(f.Name())
	if st, err2 := f.Stat(); err == nil && err2 == nil { // else a call that reads it has to ask
		l.add(at, st)
	}
	return f, nil
}

func (l *Logs) add(target string, st fs.FileInfo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.made) >= max(l.full, 1000) {
		for at := range l.made {
			if _, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
				delete(l.made, at)
			}
		}
		l.full = 2 * len(l.made)
	}
	if l.made == nil {
		l.made = map[string]fs.FileInfo{}
	}
	l.made[target] = st
}

// has reports whether target is one of the logs, and not something else that has taken its
// place. That can have the same number in the file system.
func (l *Logs) has(target string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	log := l.made[target]
	l.mu.Unlock()
	if log == nil {
		return false
	}
	now, err := os.Lstat(target)
	return err == nil && now.Mode().IsRegular() && os.SameFile(log, now)
}

// FindProgram is Environ.FindProgram. A gate that holds asks no other computer: the error is
// then fsx.ErrOtherComputer, and the path is the one that leads there.
func (g *Gate) FindProgram(dir, name string) (string, error) {
	switch {
	case g == nil:
		return "", refused("find", name)
	case g.free || runtime.GOOS != "windows": // elsewhere no path leads to another computer by itself
		return g.environ.FindProgram(dir, name)
	}
	return g.environ.find(dir, name, g.near)
}

// IsProgram returns nil if the file at path can be started. It has this very name, also on Windows.
// As with FindProgram, a gate that holds asks no other computer.
func (g *Gate) IsProgram(path string) error {
	if g == nil {
		return refused("find", path)
	}
	if !g.free && runtime.GOOS == "windows" {
		if err := g.near(path); err != nil {
			return err
		}
	}
	st, err := os.Stat(path)
	if err == nil && (st.IsDir() || runtime.GOOS != "windows" && st.Mode()&0o111 == 0) {
		err = &fs.PathError{Op: "start", Path: path, Err: fs.ErrPermission}
	}
	return err
}

// near returns fsx.ErrOtherComputer if path leads to another computer than those that a program
// can be on, and other errors if it leads nowhere.
func (g *Gate) near(path string) error {
	if !g.starts.have(filepath.VolumeName(path)) {
		return fsx.ErrOtherComputer
	}
	at, link, err := g.place(path)
	if link || err != nil {
		at, err = g.volumes.target(path)
	}
	if err == nil && !g.starts.have(filepath.VolumeName(at)) {
		err = fsx.ErrOtherComputer
	}
	return err
}

// pathVolumes are the folders of other computers in the PATH. The program that set it has
// chosen them, as a person does for a shell, so they can be looked at.
func (e Environ) pathVolumes() volumes { return others(filepath.SplitList(e.Get("PATH"))) }

// others are the folders of other computers that the paths are in.
func others(paths []string) (list volumes) {
	for _, path := range paths {
		if v := filepath.VolumeName(path); fsx.OtherComputer(v) {
			list = append(list, v)
		}
	}
	return list
}
