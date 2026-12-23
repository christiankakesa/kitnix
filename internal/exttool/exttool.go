// SPDX-License-Identifier: Apache-2.0

// Package exttool locates and identifies the external programs kx drives as
// subprocesses (never linked): ffmpeg, ffprobe and whisper.cpp.
//
// Lookup order: $KX_<NAME> (a full path), then ~/.kx/bin, then PATH.
package exttool

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Tool describes one external program.
type Tool struct {
	Name        string   // display name
	Bins        []string // executable names tried, in order
	Env         string   // environment variable holding an explicit path
	VersionArgs []string
	UsedBy      string // what needs it, for messages
	Install     string // how to get it
}

// Known tools.
var (
	FFmpeg = Tool{Name: "ffmpeg", Bins: []string{"ffmpeg"}, Env: "KX_FFMPEG", VersionArgs: []string{"-version"},
		UsedBy: "video, audio formats without a Go decoder", Install: "install ffmpeg with your package manager"}
	FFprobe = Tool{Name: "ffprobe", Bins: []string{"ffprobe"}, Env: "KX_FFPROBE", VersionArgs: []string{"-version"},
		UsedBy: "video probe", Install: "ffprobe ships with ffmpeg"}
	Whisper = Tool{Name: "whisper.cpp", Bins: []string{"whisper-cli", "whisper-cpp", "whisper"}, Env: "KX_WHISPER",
		VersionArgs: []string{"--version"}, UsedBy: "audio transcribe",
		Install: "build whisper.cpp (github.com/ggml-org/whisper.cpp) and put whisper-cli on PATH, or set KX_WHISPER"}
)

// All lists the known tools in display order.
var All = []Tool{FFmpeg, FFprobe, Whisper}

// ErrNotFound is returned by Find when the tool is not installed.
var ErrNotFound = errors.New("not found")

// BinDir is kx's private tool directory (~/.kx/bin).
func BinDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".kx", "bin")
}

// Find returns the path of the tool's executable.
func Find(t Tool) (string, error) {
	if p := os.Getenv(t.Env); p != "" {
		if isExec(p) {
			return p, nil
		}
		return "", errors.New(t.Env + "=" + p + " is not an executable file")
	}
	if dir := BinDir(); dir != "" {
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
		if p, err := exec.LookPath(b); err == nil {
			return p, nil
		}
	}
	return "", ErrNotFound
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode()&0o111 != 0
}

// Version runs the tool's version command and extracts a short version string.
// It returns "unknown" when the version cannot be read.
func Version(ctx context.Context, t Tool, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, t.VersionArgs...)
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
