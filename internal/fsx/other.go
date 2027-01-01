// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// OtherComputer reports whether a volume, as filepath.VolumeName gives it, can be a folder of
// another computer, such as \\server\share. To look at a file there, Windows logs in to
// that server with a name and a hash of the password: so nobody should be sent there by a link
// that was found, or before a person has agreed. A letter for such a folder is not one: the
// person at this computer gave it. Other systems have no such volumes.
func OtherComputer(volume string) bool {
	v := strings.ToUpper(strings.ReplaceAll(volume, "/", `\`))
	name, device := strings.CutPrefix(v, `\\?\`)
	if !device {
		name, device = strings.CutPrefix(v, `\\.\`)
	}
	if !device {
		name, device = strings.CutPrefix(v, `\??\`)
	}
	if !device {
		return strings.HasPrefix(v, `\\`)
	}
	// Of the names for devices, some lead anywhere, such as UNC and GLOBALROOT.
	name, _, _ = strings.Cut(name, `\`)
	return len(name) != 2 && !strings.HasPrefix(name, "VOLUME{") && !slices.Contains(devices, name) || len(name) == 2 && name[1] != ':'
}

// devices are the names in \\.\ that are of this computer.
var devices = []string{"NUL", "CON", "CONIN$", "CONOUT$", "AUX", "PRN", "PIPE"}

// SameVolume compares two volumes as Windows does.
func SameVolume(a, b string) bool {
	return strings.EqualFold(strings.ReplaceAll(a, "/", `\`), strings.ReplaceAll(b, "/", `\`))
}

// ErrOtherComputer is the reason why a path was not looked up.
var ErrOtherComputer = errors.New("leads to another computer")

// LeadsAway reports whether a path is a link that leads to another computer than the one that it is
// on, as far as one can tell without asking that one.
func LeadsAway(path string) bool {
	_, yes := toOther(path)
	return yes
}

// toOther reports whether a link that was found leads to another computer than the one that
// it is on, and to which path. It does not ask that computer. The folder that holds the link must
// have been looked at before. If nobody can tell where the link leads, as by a path that is too
// long to follow or through an OddName, to is empty: to look there could be to ask.
func toOther(link string) (to string, yes bool) {
	if runtime.GOOS != "windows" {
		return "", false
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
		return "", false
	}
	abs, err := filepath.Abs(link)
	if err != nil {
		return "", true
	}
	// The folder can be on another computer by a link, if the user named it.
	folder, err := evalSymlinks(filepath.Dir(abs), func(string) bool { return true })
	if err != nil {
		return "", true
	}
	_, err = evalSymlinks(filepath.Join(folder, filepath.Base(abs)), func(volume string) bool {
		return !OtherComputer(volume) || SameVolume(volume, filepath.VolumeName(folder))
	})
	var pe *fs.PathError
	switch {
	case errors.Is(err, ErrOtherComputer) && errors.As(err, &pe):
		return pe.Path, true
	case err == nil, errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), // it ends on this computer
		errors.Is(err, errTooManyLinks): // and Windows follows only 63 of them
		return "", false
	}
	return "", true
}
