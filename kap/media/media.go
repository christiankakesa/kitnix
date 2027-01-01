// SPDX-License-Identifier: Apache-2.0

// Package media has the tools for pictures, sound and film: img, psd, svg, video and audio.
//
// video needs ffmpeg and ffprobe, and audio needs them for the formats that it cannot read itself.
// To write down what is said, audio needs whisper.cpp with a model. These are programs
// of their own, which kap looks for and starts. [Programs] says which of them are there.
//
// Two things of the process are not left alone. To import this package teaches the package image of Go
// to read GIF, JPEG, PNG and WebP, as the import of any decoder does. And for FLAC files with a sample rate of
// 24 or 176.4 kHz, the library that reads them writes lines to the standard logger of the package log.
package media

import (
	"context"

	"github.com/christiankakesa/kitnix/internal/aspect"
	"github.com/christiankakesa/kitnix/internal/audio"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd"
	"github.com/christiankakesa/kitnix/internal/svg"
	"github.com/christiankakesa/kitnix/internal/video"
	"github.com/christiankakesa/kitnix/kap"
)

// All returns img, psd, svg, video and audio. A call of video or audio can start ffmpeg, ffprobe or
// whisper.cpp: the Check of the host is told so, as a kap.Run with Tool set. It is told of all that are
// there and may be needed, since only the file shows which ones are. So without a Check, audio reads
// a file only where neither ffmpeg nor ffprobe is installed, and video reads none.
func All() kap.Aspect {
	return aspect.New(img.Command(), psd.Command(), svg.Command(), video.Command(), audio.Command()).(kap.Aspect)
}

// Program is one that the tools of this package can need.
type Program struct {
	Name    string // ffmpeg, ffprobe or whisper.cpp
	Path    string // empty if it was not found
	Version string // as it says itself, or "unknown"
	// Err says why there is none. It is fs.ErrNotExist, as errors.Is sees it, if the program is not
	// installed, and that of ctx if this has ended. Otherwise kap cannot use what the environment names:
	// the path is wrong, or it is a batch file, for which a part of a file name can be a command.
	Err error
}

// Programs looks for ffmpeg, ffprobe and whisper.cpp, for a page of settings or a message at the
// start. env is as in kap.Options, and nil is for kap.DefaultEnv(). It starts each one that is there
// to ask for its version, which takes some seconds at most, and no Check is asked before. If one is a
// script, what it leaves running when it ends goes on.
//
// A path in KX_FFMPEG, KX_FFPROBE or KX_WHISPER comes first, then the folder .kx/bin in the home
// folder, and then the PATH.
//
//nolint:contextcheck // a nil one has nothing to inherit from
func Programs(ctx context.Context, env []string) []Program {
	if ctx == nil {
		ctx = context.Background()
	}
	if env == nil {
		env = kap.DefaultEnv()
	}
	var list []Program
	for _, f := range exttool.Here(ctx, env) {
		list = append(list, Program{Name: f.Name, Path: f.Path, Version: f.Version, Err: f.Err})
	}
	return list
}
