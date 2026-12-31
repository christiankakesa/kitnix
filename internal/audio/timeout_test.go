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

	"github.com/christiankakesa/kitnix/internal/gate"
)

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
