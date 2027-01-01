// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Environ is an environment in the form of os.Environ: what the programs of a call get, and
// where kx looks up what it needs itself. nil is the environment of the process, and an empty
// one that is not nil has nothing in it; on Windows, a program gets SYSTEMROOT all the same.
//
// A path in one that is not nil has to be absolute: the working folder of the process, where
// it would start, has nothing to do with the call.
type Environ []string

// Get is os.Getenv: the value of a variable, or "".
func (e Environ) Get(name string) string {
	v, _ := e.Lookup(name)
	return v
}

// Lookup is os.LookupEnv. The value is the one that a program gets if the list has the name twice.
func (e Environ) Lookup(name string) (value string, ok bool) {
	if e == nil {
		return os.LookupEnv(name)
	}
	for _, kv := range slices.Backward(e) {
		if strings.IndexByte(kv, 0) >= 0 {
			continue // no program gets it
		}
		k, v, ok := strings.Cut(kv, "=")
		if ok && k != "" && (k == name || runtime.GOOS == "windows" && strings.EqualFold(k, name)) {
			return v, true
		}
	}
	return "", false
}

// Path is Get for a file or a folder. ok is false for a path that is relative and must not be.
func (e Environ) Path(name string) (path string, ok bool) {
	path = e.Get(name)
	return path, e == nil || path == "" || filepath.IsAbs(path)
}

// folder is Path, or "".
func (e Environ) folder(name string) string {
	if path, ok := e.Path(name); ok {
		return path
	}
	return ""
}

// Home is the home folder, or "".
func (e Environ) Home() string {
	switch {
	case e == nil:
		home, _ := os.UserHomeDir() //nolint:errcheck // it is empty then
		return home
	case runtime.GOOS == "windows":
		return e.folder("USERPROFILE")
	}
	return e.folder("HOME")
}

// TempDir is the folder for temporary files. An environment that names none has that of the
// process: on some systems it is the user's own, and the one for everybody is a worse guess.
func (e Environ) TempDir() string {
	switch {
	case e == nil:
		return os.TempDir()
	case runtime.GOOS == "windows":
		return cmp.Or(e.folder("TMP"), e.folder("TEMP"), os.TempDir())
	}
	return cmp.Or(e.folder("TMPDIR"), os.TempDir())
}

// FindProgram returns the path of the file that is started for a name in dir: one from
// the PATH, or, for a name with a folder, that file. The error is for a program that is not
// there or cannot be started; the path is then empty for a name without a folder.
func (e Environ) FindProgram(dir, name string) (string, error) {
	if name == "" || isBare(name) {
		path, err := e.LookPath(name)
		if err != nil { // also with a path: a program in the working folder needs ./ before it
			return "", err
		}
		return path, nil
	}
	path := inFolder(cmp.Or(dir, "."), name)
	found, err := e.LookPath(path)
	var no *exec.Error
	if runtime.GOOS == "windows" && errors.As(err, &no) {
		no.Name = filepath.Clean(no.Name) // as Start says it
	}
	if err != nil {
		return path, err
	}
	return found, nil // on Windows with the extension
}

// LookPath is exec.LookPath, without the relative folders in the PATH of an environment that is
// not that of the process.
func (e Environ) LookPath(name string) (string, error) {
	switch {
	case e == nil || name == "" || name == "." || name == "..":
		return exec.LookPath(name)
	case strings.Contains(name, "/") || runtime.GOOS == "windows" && strings.ContainsAny(name, `:\`):
		return e.executable(name)
	}
	for _, dir := range filepath.SplitList(e.Get("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, err := e.executable(filepath.Join(dir, name)); err == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// executable is LookPath for a path. On Windows a program is found without its extension, if
// the environment has that in PATHEXT.
func (e Environ) executable(path string) (string, error) {
	if runtime.GOOS != "windows" {
		return exec.LookPath(path) // it reads no variable for this
	}
	var exts []string
	for _, ext := range strings.Split(strings.ToLower(cmp.Or(e.Get("PATHEXT"), ".com;.exe;.bat;.cmd")), ";") {
		if ext != "" {
			exts = append(exts, "."+strings.TrimPrefix(ext, "."))
		}
	}
	if len(exts) == 0 { // only a ; in PATHEXT: the file is what its name says
		st, err := os.Stat(path)
		if err == nil && st.IsDir() {
			err = fs.ErrPermission
		}
		if err != nil {
			return "", &exec.Error{Name: path, Err: err}
		}
		return path, nil
	}
	has := strings.LastIndex(path, ".") > strings.LastIndexAny(path, `:\/`)
	if has {
		exts = slices.Insert(exts, 0, "")
	}
	for _, ext := range exts {
		if st, err := os.Stat(path + ext); err == nil && !st.IsDir() {
			return path + ext, nil
		}
	}
	if has {
		return "", &exec.Error{Name: path, Err: fs.ErrNotExist}
	}
	return "", &exec.Error{Name: path, Err: exec.ErrNotFound}
}

// forProgram is what a program gets that is started in dir: PWD says so, as os/exec does it
// for the environment of the process.
func (e Environ) forProgram(dir string) []string {
	env := slices.Clone(e)
	if e == nil || dir == "" || runtime.GOOS == "windows" {
		return env
	}
	if abs, err := filepath.Abs(dir); err == nil {
		env = append(env, "PWD="+abs)
	}
	return env
}
