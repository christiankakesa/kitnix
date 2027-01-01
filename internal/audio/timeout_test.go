// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// A sound that is closed before its end stops ffmpeg with what that has started: it can be a
// script.
func TestCloseStopsWhatFFmpegStarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as ffmpeg and ffprobe")
	}
	dir := t.TempDir()
	left := filepath.Join(dir, "left")
	for name, text := range map[string]string{
		"ffmpeg":  "#!/bin/sh\n(sleep 1; echo x > '" + left + "') >/dev/null 2>&1 &\ncat /dev/zero\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"mov\",\"duration\":\"60\"}}'\n",
		"in.m4a":  "not a format kx decodes itself",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	in := filepath.Join(dir, "in.m4a")
	g := gate.Hold(t.Context(), dir, append(exttool.Access(nil, exttool.FFmpeg, exttool.FFprobe), gate.Access{Kind: gate.Read, Path: in}))
	s, err := Open(t.Context(), g, in, "in.m4a")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.Read(make([]float32, 1024)); n == 0 {
		t.Errorf("no sound: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(left); err == nil {
		t.Error("a program of ffmpeg went on")
	}
}

// lateCtx is a context whose time is over when the test says so.
type lateCtx struct {
	context.Context
	done chan struct{}
}

func (c *lateCtx) Done() <-chan struct{} { return c.done }

func (c *lateCtx) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// The time can be over after ffprobe and before ffmpeg starts. That is a timeout, and not a program
// that does not work.
func TestTimeOverAsFFmpegStarts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as ffmpeg and ffprobe")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"ffmpeg":  "#!/bin/sh\ncat /dev/zero\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"mov\",\"duration\":\"60\"}}'\n",
		"in.m4a":  "not a format kx decodes itself",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	in := filepath.Join(dir, "in.m4a")
	ctx := &lateCtx{Context: t.Context(), done: make(chan struct{})}
	g := gate.Hold(t.Context(), dir, append(exttool.Access(nil, exttool.FFmpeg, exttool.FFprobe), gate.Access{Kind: gate.Read, Path: in}))
	probed := false
	g.Seen = func(k gate.Kind, target string, _ bool) {
		switch name := filepath.Base(target); {
		case k != gate.Run || ctx.Err() != nil:
		case name == "ffprobe":
			probed = true
		case name == "ffmpeg" && probed:
			close(ctx.done)
		}
	}
	_, err := Open(ctx, g, in, "in.m4a")
	if ctx.Err() == nil {
		t.Fatal("ffmpeg was not asked for")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v, want that of the context", err)
	}
}

// ffmpeg killed by a timeout or a cancelled call is an error, never the end of the audio.
func TestFFmpegKilledIsNoEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as ffmpeg and ffprobe")
	}
	dir := t.TempDir()
	for name, script := range map[string]string{
		// 2 s at 8 kHz: whole blocks, so nothing is left over when it stalls.
		"ffmpeg":  "#!/bin/sh\nhead -c 65536 /dev/zero\nexec sleep 20\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"mov\",\"duration\":\"60\"}}'\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	in := filepath.Join(dir, "in.m4a")
	if err := os.WriteFile(in, []byte("not a format kx decodes itself"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		// Stopped once ffmpeg runs, however long starting it takes here.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s, err := Open(ctx, gate.Free(false), in, "in.m4a")
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(100*time.Millisecond, cancel)
		_, err = Analyze(ctx, s, Options{SilenceMin: 0.5, SilenceDB: -50})
		_ = s.Close()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("round %d: error %v, want that of the context", i, err)
		}
	}
}
