// SPDX-License-Identifier: Apache-2.0

package audio_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// One file that takes too long does not hide what is known of the others.
func TestInfoTimeoutKeepsTheRest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as ffmpeg and ffprobe")
	}
	dir := fixtures(t)
	tools := t.TempDir()
	for name, script := range map[string]string{
		"ffmpeg":  "#!/bin/sh\nhead -c 65536 /dev/zero\nexec sleep 20\n",
		"ffprobe": "#!/bin/sh\necho '{\"streams\":[{\"codec_type\":\"audio\",\"codec_name\":\"aac\",\"sample_rate\":\"8000\",\"channels\":1}],\"format\":{\"format_name\":\"aac\"}}'\n",
	} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFMPEG", filepath.Join(tools, "ffmpeg"))
	t.Setenv("KX_FFPROBE", filepath.Join(tools, "ffprobe"))
	for _, name := range []string{"slow.aac", "slow2.aac"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not a format kx decodes itself"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"audio", "info", "tone.wav", "slow.aac", "tone.mp3", "slow2.aac", "-t", "1s"}
	for _, tt := range []struct {
		name string
		args []string
		want []string
	}{
		{"text", args, []string{"tone.wav: WAV", "slow.aac: stopped after 1s\n", "tone.mp3: MP3", "slow2.aac: stopped after 1s\n",
			"2 of 4 files could not be read", "the time was up for 2 of 4 files. next: raise --timeout"}},
		{"json", append(args, "--json"), []string{`{"ok":true,"truncated":true,`, `"path":"tone.wav"`, `"error":"slow.aac: stopped after 1s"`, `"path":"tone.mp3"`,
			`"exit":6`, "the time was up for 2 of 4 files"}},
	} {
		o := testutil.Exec(t, app.Registry(), dir, tt.args...)
		if o.Code != core.ExitTimeout {
			t.Errorf("%s: exit %d, want %d", tt.name, o.Code, core.ExitTimeout)
		}
		for _, want := range tt.want {
			if !strings.Contains(o.Stdout, want) {
				t.Errorf("%s: want %q in:\n%s%s", tt.name, want, o.Stdout, o.Stderr)
			}
		}
	}
	if o := testutil.Exec(t, app.Registry(), dir, "audio", "info", "slow.aac", "-t", "1s"); o.Code != core.ExitTimeout || o.Stdout != "" ||
		!strings.Contains(o.Stderr, "error: stopped after 1s") {
		t.Errorf("one file: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	// The time is over before ffprobe starts or ends, which has a limit of its own: 30 s.
	for action, next := range map[string]string{"info": "raise --timeout\n", "silence": "raise --timeout, or analyse a part with --from/--to\n"} {
		o := testutil.Exec(t, app.Registry(), dir, "audio", action, "slow.aac", "-t", "1ns")
		if want := "error: stopped after 1ns\nnext: " + next; o.Code != core.ExitTimeout || o.Stdout != "" || o.Stderr != want {
			t.Errorf("%s, no time: exit %d\n%s%s\nwant exit %d\n%s", action, o.Code, o.Stdout, o.Stderr, core.ExitTimeout, want)
		}
	}
	o := testutil.Exec(t, app.Registry(), dir, "audio", "info", "tone.wav", "slow.aac", "-t", "1ns")
	if o.Code != core.ExitTimeout || !strings.Contains(o.Stdout, "tone.wav: WAV") || !strings.Contains(o.Stdout, "slow.aac: stopped after 1ns\n") {
		t.Errorf("two files, no time: exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
	// More time does not help here, so it is not named as the reason.
	t.Setenv("KX_FFPROBE", filepath.Join(tools, "missing"))
	o = testutil.Exec(t, app.Registry(), dir, "audio", "info", "slow.aac", "-t", "1ns")
	if o.Code != core.ExitToolMissing || !strings.Contains(o.Stderr, "KX_FFPROBE") {
		t.Errorf("no ffprobe and no time: exit %d, want %d\n%s%s", o.Code, core.ExitToolMissing, o.Stdout, o.Stderr)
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

// A call can end after ffprobe and before ffmpeg starts. That is no program that does not work.
func TestCallEndsAsFFmpegStarts(t *testing.T) {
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
	over := &lateCtx{Context: t.Context(), done: make(chan struct{})}
	cancelled, cancel := context.WithCancel(t.Context())
	for _, tt := range []struct {
		name string
		ctx  context.Context
		end  func()
		code int
		says string
	}{
		{"the time is over", over, func() { close(over.done) }, core.ExitTimeout, "the time for this call was over"},
		{"cancelled", cancelled, cancel, core.ExitFailed, "error: stopped before the end\n"},
	} {
		probed := false
		// -t 0: with a limit of its own, the call would hear of the end a moment later.
		o := core.Exec(tt.ctx, app.Registry(), []string{"audio", "silence", "in.m4a", "-t", "0"}, core.Env{Dir: dir, Check: func(_ context.Context, g *gate.Gate) error {
			g.Seen = func(k gate.Kind, target string, _ bool) {
				switch name := filepath.Base(target); {
				case k != gate.Run || tt.ctx.Err() != nil:
				case name == "ffprobe":
					probed = true
				case name == "ffmpeg" && probed:
					tt.end()
				}
			}
			return nil
		}})
		if tt.ctx.Err() == nil {
			t.Errorf("%s: ffmpeg was not asked for", tt.name)
		}
		if o.Code != tt.code || !strings.Contains(o.Stderr, tt.says) {
			t.Errorf("%s: exit %d, want %d and %q\n%s%s", tt.name, o.Code, tt.code, tt.says, o.Stdout, o.Stderr)
		}
	}
	cancel()
}
