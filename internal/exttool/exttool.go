// SPDX-License-Identifier: Apache-2.0

// Package exttool locates and identifies the external programs kx drives as
// subprocesses (never linked): ffmpeg, ffprobe and whisper.cpp.
//
// Lookup order: $KX_<NAME> (a full path), then ~/.kx/bin, then PATH, all three from the
// environment that a function is given.
package exttool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Tool describes one external program.
type Tool struct {
	Name        string   // display name
	Bins        []string // executable names tried, in order
	Env         string   // environment variable holding an explicit path
	VersionArgs []string
	UsedBy      string // what needs it, for messages
	Install     string // how to get it
	LogEnv      string // with this variable, it writes a log into the folder that it starts in
}

// Known tools.
var (
	FFmpeg = Tool{Name: "ffmpeg", Bins: []string{"ffmpeg"}, Env: "KX_FFMPEG", VersionArgs: []string{"-version"},
		UsedBy: "video, audio formats without a Go decoder", Install: "install ffmpeg with your package manager", LogEnv: "FFREPORT"}
	FFprobe = Tool{Name: "ffprobe", Bins: []string{"ffprobe"}, Env: "KX_FFPROBE", VersionArgs: []string{"-version"},
		UsedBy: "video probe", Install: "ffprobe ships with ffmpeg", LogEnv: "FFREPORT"}
	Whisper = Tool{Name: "whisper.cpp", Bins: []string{"whisper-cli", "whisper-cpp", "whisper"}, Env: "KX_WHISPER",
		VersionArgs: []string{"--version"}, UsedBy: "audio transcribe",
		Install: "build whisper.cpp (github.com/ggml-org/whisper.cpp) and put whisper-cli on PATH, or set KX_WHISPER"}
)

// All lists the known tools in display order.
var All = []Tool{FFmpeg, FFprobe, Whisper}

// ErrNotFound is returned by Find when the tool is not installed.
var ErrNotFound = errors.New("not found")

// ErrBatch is for a tool that is a batch file. kx gives the names of files to its tools, and cmd can take a
// part of one for something else.
var ErrBatch = errors.New("is a batch file, to which kx cannot give every file name")

// Next says what to do about an error of Find that is not ErrNotFound.
func Next(t Tool, err error) string {
	if errors.Is(err, ErrBatch) {
		return "set " + t.Env + " to the program itself, which is an .exe"
	}
	return "fix " + t.Env + " or unset it"
}

// BinDir is kx's private tool directory (~/.kx/bin).
func BinDir(e gate.Environ) string {
	if home := e.Home(); home != "" {
		return filepath.Join(home, ".kx", "bin")
	}
	return ""
}

// Find returns the path of the tool's executable.
func Find(e gate.Environ, t Tool) (string, error) {
	if p, ok := e.Path(t.Env); !ok {
		return "", errors.New(t.Env + "=" + p + " is not an absolute path")
	} else if p != "" {
		if isExec(p) {
			if file, err := e.FindProgram("", p); err == nil && gate.IsBatch(file) { // Windows can add .bat
				return "", fmt.Errorf("%s=%s %w", t.Env, p, ErrBatch)
			}
			return p, nil
		}
		return "", errors.New(t.Env + "=" + p + " is not an executable file")
	}
	if dir := BinDir(e); dir != "" {
		for _, b := range t.Bins {
			p := filepath.Join(dir, b)
			if runtime.GOOS == "windows" {
				p += ".exe"
			}
			if isExec(p) {
				return p, nil
			}
		}
	}
	for _, b := range t.Bins {
		if p, err := e.LookPath(b); err == nil {
			if gate.IsBatch(p) {
				return "", fmt.Errorf("%s %w", p, ErrBatch)
			}
			return p, nil
		}
	}
	return "", ErrNotFound
}

// Access lists the tools for core.Command.Access, without those that are not installed:
// the call then ends without them.
func Access(e gate.Environ, tools ...Tool) (list []gate.Access) {
	for _, t := range tools {
		p, err := Find(e, t)
		if err != nil {
			continue
		}
		path, _ := e.FindProgram("", p) //nolint:errcheck // the path says where it would be
		list = append(list, gate.Access{Kind: gate.Run, Given: t.Name, Path: path, Tool: true})
	}
	return list
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode()&0o111 != 0
}

// InOwnFolder has a tool start in its own folder, and not in the one of kx, which can be that of somebody
// else's project: some tools look there for parts of their own. So its arguments must have whole
// paths. Somebody who has asked the tool for a log in e still gets it in the folder of kx.
func InOwnFolder(e gate.Environ, t Tool, cmd *exec.Cmd) {
	_, logs := e.Lookup(t.LogEnv)
	if whole := fsx.Whole(cmd.Path); cmd.Err == nil && !logs && filepath.IsAbs(whole) {
		cmd.Path = whole
		cmd.Dir, _ = fsx.Split(whole)
	}
}

// Version runs the tool's version command and extracts a short version string.
// It returns "unknown" when the version cannot be read.
func Version(ctx context.Context, e gate.Environ, t Tool, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, t.VersionArgs...)
	InOwnFolder(e, t, cmd)
	cmd.Env = e                 // nil for that of the process
	cmd.WaitDelay = time.Second // for a wrapper script that leaves its child behind
	out, _ := cmd.CombinedOutput()
	return ParseVersion(string(out))
}

// ParseVersion finds the word after "version" (with or without a colon) in
// the first lines of a version banner.
func ParseVersion(out string) string {
	lines := strings.Split(out, "\n")
	for _, l := range lines[:min(len(lines), 5)] {
		f := strings.Fields(l)
		for i, w := range f {
			if strings.TrimSuffix(strings.ToLower(w), ":") == "version" && i+1 < len(f) {
				return f[i+1]
			}
		}
	}
	return "unknown"
}
