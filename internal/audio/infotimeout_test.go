// SPDX-License-Identifier: Apache-2.0

package audio_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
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
	// The time is over before ffprobe ends, which has a limit of its own: 30 s.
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
}
