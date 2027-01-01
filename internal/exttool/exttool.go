// SPDX-License-Identifier: Apache-2.0

// Package exttool locates and identifies the external programs kx drives as
// subprocesses (never linked): ffmpeg, ffprobe and whisper.cpp.
//
// Lookup order: $KX_<NAME> (a full path), then ~/.kx/bin, then PATH, all three from the
// environment that a function is given. The gate does the looking, as for the program of run.
package exttool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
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

// ErrNotFound is returned by Find when the tool is not installed. It is fs.ErrNotExist for a program
// that imports the commands.
var ErrNotFound error = notFound{}

type notFound struct{}

func (notFound) Error() string { return "not found" }

func (notFound) Is(target error) bool { return target == fs.ErrNotExist }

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

// Find returns the path of the tool's executable. It looks where g lets programs be.
func Find(g *gate.Gate, t Tool) (string, error) {
	e := g.Environ()
	if p, ok := e.Path(t.Env); !ok {
		return "", errors.New(t.Env + "=" + p + " is not an absolute path")
	} else if p != "" {
		switch err := g.IsProgram(p); {
		case err == nil:
			if file, err := g.FindProgram("", p); err == nil && gate.IsBatch(file) { // Windows can add .bat
				return "", fmt.Errorf("%s=%s %w", t.Env, p, ErrBatch)
			}
			return p, nil
		case errors.Is(err, fsx.ErrOtherComputer):
			return "", fmt.Errorf("%s=%s %w", t.Env, p, err)
		}
		return "", errors.New(t.Env + "=" + p + " is not an executable file")
	}
	if dir := BinDir(e); dir != "" {
		for _, b := range t.Bins {
			p := filepath.Join(dir, b)
			if runtime.GOOS == "windows" {
				p += ".exe"
			}
			if g.IsProgram(p) == nil {
				return p, nil
			}
		}
	}
	for _, b := range t.Bins {
		if p, err := g.FindProgram("", b); err == nil {
			if gate.IsBatch(p) {
				return "", fmt.Errorf("%s %w", p, ErrBatch)
			}
			return p, nil
		}
	}
	return "", ErrNotFound
}

// Access lists the tools for core.Command.Access. Those that are not installed are not told: the call
// then ends without them. e is the environment of the call.
func Access(e gate.Environ, tools ...Tool) (list []gate.Access) {
	for _, t := range tools {
		list = append(list, gate.Access{Kind: gate.Run, Given: t.Name, Tool: true, Near: []string{e.Get(t.Env), BinDir(e)}, Find: func(g *gate.Gate) string {
			p, err := Find(g, t)
			if err != nil {
				return ""
			}
			path, _ := g.FindProgram("", p) //nolint:errcheck // the path says where it would be
			return path
		}})
	}
	return list
}

// Found is a tool on this computer.
type Found struct {
	Tool
	Path    string // empty if there is none
	Version string // "unknown" if it does not say, or not in time
	Err     error  // ErrNotFound, what is wrong with the path in the environment, or that of a context that has ended
}

// Here is Look for all tools, outside of a call. e is the environment to look in, and ctx ends what was started.
func Here(ctx context.Context, e gate.Environ) []Found {
	g := gate.Settings{Environ: e}.Hold(ctx, "", Access(e, All...))
	if err := ctx.Err(); err != nil { // the gate can be one that knows nothing
		var list []Found
		for _, t := range All {
			list = append(list, Found{Tool: t, Err: err})
		}
		return list
	}
	return Look(ctx, g, All...)
}

// Look finds the tools and asks each one for its version, all at the same time. It keeps their order.
func Look(ctx context.Context, g *gate.Gate, tools ...Tool) []Found {
	list := make([]Found, len(tools))
	var wg sync.WaitGroup
	for i, t := range tools {
		wg.Go(func() {
			f := Found{Tool: t}
			if crash := core.Guard("the look for "+t.Name, func() {
				if f.Path, f.Err = Find(g, t); f.Err == nil {
					f.Version = Version(ctx, g, t, f.Path)
				}
			}); crash != nil {
				f.Path, f.Err = "", crash
			}
			list[i] = f
		})
	}
	wg.Wait()
	return list
}

// InOwnFolder has a tool start in its own folder, and not in the one of kx, which can be that of somebody
// else's project: some tools look there for parts of their own. So its arguments must have whole
// paths. Somebody who has asked the tool for a log in e still gets it in the folder of kx. A gate that
// holds has put each tool into its own folder, and this changes nothing.
func InOwnFolder(e gate.Environ, t Tool, cmd *gate.Cmd) {
	_, logs := e.Lookup(t.LogEnv)
	if whole := fsx.Whole(cmd.Path); cmd.Err == nil && !logs && filepath.IsAbs(whole) {
		cmd.Path = whole
		cmd.Dir, _ = fsx.Split(whole)
	}
}

// Version runs the tool's version command and extracts a short version string.
// It returns "unknown" when the version cannot be read.
func Version(ctx context.Context, g *gate.Gate, t Tool, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd, err := g.Tool(ctx, path, t.VersionArgs...)
	if err != nil {
		return "unknown"
	}
	InOwnFolder(g.Environ(), t, cmd)
	cmd.WaitDelay = time.Second    // for a wrapper script that leaves its child behind
	out, _ := cmd.CombinedOutput() //nolint:errcheck // some versions of whisper.cpp end with an error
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
