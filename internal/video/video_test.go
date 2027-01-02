// SPDX-License-Identifier: Apache-2.0

package video_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// needFFmpeg skips when ffmpeg or ffprobe is missing, except where
// KX_REQUIRE_FFMPEG=1 (the local CI image), so a passing run there always
// means these tests ran.
func needFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err1 := exttool.Find(gate.Free(false), exttool.FFmpeg)
	_, err2 := exttool.Find(gate.Free(false), exttool.FFprobe)
	if err1 != nil || err2 != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg and ffprobe are required here (KX_REQUIRE_FFMPEG=1)")
		}
		t.Skip("ffmpeg or ffprobe not installed")
	}
	return ff
}

// clips makes the test media with encoders every ffmpeg build has (mpeg4,
// aac, pcm), so the outputs do not depend on optional libraries.
func clips(t *testing.T, ff string) string {
	t.Helper()
	dir := t.TempDir()
	gen := func(args ...string) {
		t.Helper()
		// -bitexact: no encoder version tags, so sizes match across builds.
		cmd := exec.Command(ff, append(append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}, args[:len(args)-1]...), "-bitexact", args[len(args)-1])...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	// One keyframe per second (-g 25): cut lands on whole seconds.
	gen("-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=4", "-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "mpeg4", "-q:v", "5", "-g", "25", "-c:a", "aac", "-b:a", "64k", "-shortest", "-metadata:s:a:0", "language=eng", "clip.mp4")
	gen("-f", "lavfi", "-i", "sine=frequency=220:duration=2", "-c:a", "pcm_s16le", "tone.wav")
	// Two audio tracks: AAC (English) first, PCM (French) second.
	gen("-i", "clip.mp4", "-f", "lavfi", "-i", "sine=frequency=330:duration=4", "-map", "0:v", "-map", "0:a", "-map", "1:a",
		"-c:v", "copy", "-c:a:0", "copy", "-c:a:1", "pcm_s16le", "-metadata:s:a:1", "language=fre", "-shortest", "dual.mkv")
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not media\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "-dash.wav"), mustRead(t, filepath.Join(dir, "tone.wav")), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A link in the folder that leads out of it stops a call that is held, and before the first
// frame is written.
func TestFramesBesideALink(t *testing.T) {
	dir := clips(t, needFFmpeg(t))
	out, frames := t.TempDir(), filepath.Join(dir, "parts")
	if err := os.Mkdir(frames, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(out, "f.jpg"), filepath.Join(frames, "f0002-00001.000s.jpg")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	env := core.Env{Dir: dir, Check: func(context.Context, *gate.Gate) error { return nil }}
	o := core.Exec(t.Context(), app.Registry(), []string{"video", "frames", "clip.mp4", "--at", "0,1", "-o", "parts", "--force"}, env)
	if o.Code != core.ExitPrecondition || !strings.Contains(o.Stderr, filepath.Join("parts", "f0002-00001.000s.jpg")+": ") {
		t.Errorf("exit %d: %s", o.Code, o.Stderr)
	}
	for folder, want := range map[string]int{frames: 1, out: 0} {
		if left, err := os.ReadDir(folder); err != nil || len(left) != want {
			t.Errorf("%s: %d files, want %d, %v", folder, len(left), want, err)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// mask hides what changes between ffmpeg versions and machines: byte sizes,
// bit rates and run times.
func mask(s string) string {
	return testutil.Mask(s,
		`\d+(\.\d+)? (B|KB|MB)\b`, "SIZE",
		`\d+ kb/s`, "N kb/s",
		`, \d+\.\d s\)`, ", T s)",
		`"seconds":[0-9.e-]+`, `"seconds":T`,
		`"(bytes|bit_rate)":\d+`, `"$1":N`,
		// Container durations differ in the last digits between ffmpeg versions.
		`"duration_s":[0-9.]+`, `"duration_s":D`,
	)
}

func TestGolden(t *testing.T) {
	ff := needFFmpeg(t)
	dir := clips(t, ff)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "probe", Args: []string{"video", "probe", "clip.mp4"}},
		{Name: "probe_many", Args: []string{"video", "probe", "clip.mp4", "tone.wav", "notes.txt", "gone.mp4"}},
		{Name: "probe_json", Args: []string{"video", "probe", "tone.wav", "--json"}},
		{Name: "probe_not_media", Args: []string{"video", "probe", "notes.txt"}},
		{Name: "frames", Args: []string{"video", "frames", "clip.mp4", "--count", "4", "--max", "160", "-o", "shots"}},
		{Name: "frames_exists", Args: []string{"video", "frames", "clip.mp4", "--count", "4", "--max", "160", "-o", "shots"}},
		{Name: "frames_at", Args: []string{"video", "frames", "clip.mp4", "--at", "0:01,2.5", "-o", "at"}},
		{Name: "frames_past_end", Args: []string{"video", "frames", "clip.mp4", "--at", "9", "-o", "at"}},
		{Name: "frames_after_last", Args: []string{"video", "frames", "clip.mp4", "--at", "3.99", "-o", "at"}},
		{Name: "frames_last", Args: []string{"video", "frames", "clip.mp4", "--at", "0:03.960", "-o", "last"}}, // the time the error above gives
		{Name: "frames_too_many", Args: []string{"video", "frames", "clip.mp4", "--every", "10ms", "-o", "many"}},
		{Name: "frames_two_modes", Args: []string{"video", "frames", "clip.mp4", "--every", "1s", "--count", "3", "-o", "x"}},
		{Name: "frames_audio_only", Args: []string{"video", "frames", "tone.wav", "-o", "x"}},
		{Name: "sheet", Args: []string{"video", "sheet", "clip.mp4", "--count", "6", "--max", "640", "-o", "sheet.png"}},
		{Name: "sheet_window", Args: []string{"video", "sheet", "clip.mp4", "--from", "1", "--to", "2.5", "--every", "250ms", "-o", "window.png"}},
		{Name: "frames_window_count", Args: []string{"video", "frames", "clip.mp4", "--from", "2", "--count", "2", "-o", "late"}},
		{Name: "frames_window_too_many", Args: []string{"video", "frames", "clip.mp4", "--from", "1", "--to", "3.5", "--every", "10ms", "-o", "x"}},
		{Name: "frames_window_at", Args: []string{"video", "frames", "clip.mp4", "--from", "1", "--at", "2", "-o", "x"}},
		{Name: "frames_window_past_end", Args: []string{"video", "frames", "clip.mp4", "--from", "9", "-o", "x"}},
		{Name: "cut_keyframe", Args: []string{"video", "cut", "clip.mp4", "--from", "1.5", "--to", "3", "-o", "part.mp4"}},
		{Name: "cut_exists", Args: []string{"video", "cut", "clip.mp4", "--from", "1", "-o", "part.mp4"}},
		{Name: "cut_resize", Args: []string{"video", "cut", "clip.mp4", "--max", "100", "-o", "small.mp4"}},
		{Name: "convert_exact", Args: []string{"video", "convert", "clip.mp4", "--from", "1.5", "--to", "3", "-o", "exact.wav"}},
		{Name: "convert_gif", Args: []string{"video", "convert", "clip.mp4", "--to", "1", "--max", "160", "-o", "clip.gif"}},
		{Name: "convert_to_still", Args: []string{"video", "convert", "clip.mp4", "-o", "x.png"}},
		{Name: "convert_unknown", Args: []string{"video", "convert", "clip.mp4", "-o", "x.xyz"}},
		{Name: "convert_no_video", Args: []string{"video", "convert", "tone.wav", "-o", "x.mp4"}},
		{Name: "extract", Args: []string{"video", "audio-extract", "clip.mp4"}},
		{Name: "extract_exists", Args: []string{"video", "audio-extract", "clip.mp4"}},
		{Name: "extract_reencode", Args: []string{"video", "audio-extract", "clip.mp4", "--from", "1", "--to", "2.5", "-o", "mid.wav"}},
		{Name: "extract_mka", Args: []string{"video", "audio-extract", "dual.mkv", "-o", "dual.mka"}},
		{Name: "extract_json", Args: []string{"video", "audio-extract", "dual.mkv", "--json"}},
		{Name: "extract_same_file", Args: []string{"video", "audio-extract", "tone.wav"}},
		{Name: "extract_unknown", Args: []string{"video", "audio-extract", "clip.mp4", "-o", "x.mp4"}},
		{Name: "bad_time", Args: []string{"video", "cut", "clip.mp4", "--from", "soon", "-o", "y.mp4"}},
		{Name: "to_before_from", Args: []string{"video", "cut", "clip.mp4", "--from", "3", "--to", "2", "-o", "y.mp4"}},
		{Name: "missing_input", Args: []string{"video", "sheet", "nope.mp4", "-o", "s.jpg"}},
		{Name: "unknown_action", Args: []string{"video", "play", "clip.mp4"}},
	}, mask)
	for _, f := range []string{"shots/f0004-00003.500s.jpg", "at/f0002-00002.500s.jpg", "sheet.png", "part.mp4", "exact.wav", "clip.gif", "clip.m4a", "mid.wav", "dual.mka", "dual.m4a"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("expected output %s: %v", f, err)
		}
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".kx-*"))
	if len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// ffmpeg would take "-dash.wav" for an option and "dash:" for a protocol.
func TestNamesLikeOptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no name has a colon here")
	}
	dir := clips(t, needFFmpeg(t))
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "convert_dash_name", Args: []string{"video", "convert", "-o", "dash:copy.flac", "--", "-dash.wav"}},
	}, mask)
	if _, err := os.Stat(filepath.Join(dir, "dash:copy.flac")); err != nil {
		t.Error(err)
	}
}

func TestToolMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir) // the home folder on Windows
	t.Setenv("PATH", "")
	t.Setenv("KX_FFMPEG", "")
	t.Setenv("KX_FFPROBE", "")
	if err := os.WriteFile(filepath.Join(dir, "a.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "tool_missing", Args: []string{"video", "probe", "a.mp4"}},
	}, nil)
}

// A phone video stores its picture sideways plus a rotation; frames come
// out turned as players show them.
func TestRotation(t *testing.T) {
	ff := needFFmpeg(t)
	dir := clips(t, ff)
	cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-display_rotation", "90", "-i", "clip.mp4", "-c", "copy", "rot.mp4")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("this ffmpeg cannot set a rotation (-display_rotation needs ffmpeg 6.1+): %s", out)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "rotated_probe", Args: []string{"video", "probe", "rot.mp4"}},
		{Name: "rotated_frames", Args: []string{"video", "frames", "rot.mp4", "--count", "1", "-o", "r"}},
		{Name: "rotated_sheet", Args: []string{"video", "sheet", "rot.mp4", "--count", "2", "--max", "400", "-o", "r.png"}},
		{Name: "rotated_rect", Args: []string{"video", "frames", "rot.mp4", "--count", "1", "--rect", "0,300,240,20", "-o", "part"}}, // outside the stored picture, 240 high
	}, mask)
}

// ffmpeg is stopped at --timeout (exit 6) and leaves no temporary file.
func TestTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	dir := t.TempDir()
	probeJSON := `{"streams":[{"index":0,"codec_type":"audio","codec_name":"aac","sample_rate":"44100","channels":1}],"format":{"format_long_name":"fake","duration":"9"}}`
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Setenv("KX_FFPROBE", write("ffprobe", "#!/bin/sh\necho '"+probeJSON+"'\n"))
	t.Setenv("KX_FFMPEG", write("ffmpeg", "#!/bin/sh\ncase \"$*\" in *-encoders*) echo ' A....D pcm_s16le  PCM';; *) exec sleep 10;; esac\n"))
	write("in.m4a", "x")
	start := time.Now()
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "timeout", Args: []string{"video", "convert", "in.m4a", "-o", "out.wav", "-t", "300ms"}},
	}, nil)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s; ffmpeg was not stopped at the timeout", d)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".kx-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}

	// sample reads what ffmpeg writes while it runs. With 1ns the time is over before it starts.
	t.Setenv("KX_FFPROBE", write("ffprobe", `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":16,"height":16,"r_frame_rate":"25/1","avg_frame_rate":"25/1"}],"format":{"format_long_name":"fake","duration":"9"}}'
`))
	write("in.mp4", "x")
	for _, limit := range []string{"1ns", "300ms"} {
		o := testutil.Exec(t, app.Registry(), dir, "video", "sample", "in.mp4", "--rect", "0,0,8,8", "-t", limit)
		want := "error: ffmpeg did not finish in " + limit + "\nnext: raise --timeout, or sample a part with --from and --to\n"
		if o.Code != core.ExitTimeout || o.Stdout != "" || o.Stderr != want {
			t.Errorf("sample -t %s: exit %d\n%s%s\nwant exit %d\n%s", limit, o.Code, o.Stdout, o.Stderr, core.ExitTimeout, want)
		}
	}

	// ffmpeg is gone in the same moment as the time is over: more time would not help.
	ctx, end := testutil.LateContext(t.Context())
	probed := false
	o := core.Exec(ctx, app.Registry(), []string{"video", "sample", "in.mp4", "--rect", "0,0,8,8", "-t", "0"}, core.Env{Dir: dir, Check: func(_ context.Context, g *gate.Gate) error {
		g.Seen = func(k gate.Kind, target string, _ bool) {
			switch name := filepath.Base(target); {
			case k != gate.Run || ctx.Err() != nil:
			case name == "ffprobe":
				probed = true
			case name == "ffmpeg" && probed:
				_ = os.Remove(filepath.Join(dir, "ffmpeg"))
				end()
			}
		}
		return nil
	}})
	if ctx.Err() == nil || o.Code != core.ExitFailed || !strings.HasPrefix(o.Stderr, "error: starting ffmpeg: ") {
		t.Errorf("sample without ffmpeg and time: exit %d, want %d; time over: %v\n%s%s", o.Code, core.ExitFailed, ctx.Err() != nil, o.Stdout, o.Stderr)
	}
}

// A script around ffmpeg can leave a program behind that keeps its output open. sample does not
// wait for that one, after a timeout and when ffmpeg has ended well.
func TestSampleLeavesTheChildBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"ffprobe": `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":16,"height":16,"r_frame_rate":"25/1","avg_frame_rate":"25/1"}],"format":{"format_long_name":"fake","duration":"9"}}'
`,
		"ffmpeg": `#!/bin/sh
case "$*" in
*hangs.mp4*) sleep 10; echo;;
*logs.mp4*) sleep 10 2>/dev/null; echo;;
*quiet.mp4*) sleep 10 >/dev/null & head -c 100000 /dev/zero;;
*) sleep 10 & head -c 100000 /dev/zero;;
esac
`,
		"hangs.mp4": "x", "logs.mp4": "x", "quiet.mp4": "x", "ends.mp4": "x",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	testutil.Together(t, dir, 7*time.Second, []testutil.Wanted{
		{Args: []string{"video", "sample", "hangs.mp4", "--rect", "0,0,8,8", "-t", "300ms"}, Code: core.ExitTimeout, Says: "error: ffmpeg did not finish in 300ms\n"},
		{Args: []string{"video", "sample", "logs.mp4", "--rect", "0,0,8,8", "-t", "300ms"}, Code: core.ExitTimeout, Says: "error: ffmpeg did not finish in 300ms\n"},
		{Args: []string{"video", "sample", "quiet.mp4", "--rect", "0,0,8,8"}, Code: core.ExitOK, Says: "quiet.mp4 16x16: "},
		{Args: []string{"video", "sample", "ends.mp4", "--rect", "0,0,8,8"}, Code: core.ExitOK, Says: "ends.mp4 16x16: "},
	}, app.Registry())
}

// The same for the other actions. But ffmpeg itself can be what such a script leaves behind, or it
// can have failed, and the script does not say so: then its file is not whole, also if it can be read.
func TestScriptThatLeavesAProgramBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts around the tools")
	}
	ffmpeg, dir := needFFmpeg(t), flip(t)
	ffprobe, err := exttool.Find(gate.Free(false), exttool.FFprobe)
	if err != nil {
		t.Fatal(err)
	}
	film, err := os.ReadFile(filepath.Join(dir, "flip.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	// The sound goes on for longer than the picture.
	long := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-i", "flip.mkv", "-f", "lavfi", "-i", "sine=d=6", "-c:v", "copy", "-c:a", "pcm_s16le", "long.mkv")
	long.Dir = dir
	if out, err := long.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	const leave = "\nc=$?\nsleep 30 &\nexit $c\n" // for longer than the limit of the calls below
	for name, text := range map[string]string{
		"probed.mkv": string(film), "busy.mkv": string(film), "full.mkv": string(film), "slow.mkv": string(film), "old.mkv": "old",
		"ffprobe": "#!/bin/sh\ncase \"$*\" in *probed.mkv*) ;; *) exec '" + ffprobe + "' \"$@\";; esac\n'" + ffprobe + "' \"$@\"" + leave,
		"ffmpeg": "#!/bin/sh\nfor out; do :; done\ncase \"$*\" in\n*busy.mkv*) (cat '" + filepath.Join(dir, "flip.mkv") + "' > \"${out#file:}\"; sleep 30) &\nexit 0;;\n" +
			"*slow.mkv*) sleep 30 &\nexit 0;;\n" +
			"*full.mkv*) cat '" + filepath.Join(dir, "flip.mkv") + "' > \"${out#file:}\"; echo progress=end; echo 'Error closing file: No space left' >&2; sleep 30 &\nexit 0;;\nesac\n'" +
			ffmpeg + "' \"$@\"" + leave,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	const still = "error: ffmpeg has ended, but not what it started, and ffmpeg may still be at work\nnext: let the script wait for ffmpeg"
	const orStill = ", or not yet: ffmpeg has ended, but not what it started, and ffmpeg may still be at work\nnext: let the script wait for ffmpeg"
	testutil.Together(t, dir, 25*time.Second, []testutil.Wanted{ // sheet takes 6 s, three times the 2 s that kx waits
		{Args: []string{"video", "convert", "flip.mkv", "-o", "out.mp4"}, Code: core.ExitOK, Says: "ok out.mp4 ("},
		{Args: []string{"video", "cut", "flip.mkv", "--to", "1", "-o", "out.mkv"}, Code: core.ExitOK, Says: "ok out.mkv ("},
		{Args: []string{"video", "frames", "flip.mkv", "--at", "1", "-o", "f"}, Code: core.ExitOK, Says: "f/"},
		{Args: []string{"video", "sheet", "long.mkv", "--count", "2", "-o", "sheet.png"}, Code: core.ExitOK, Says: "sheet.png"},
		{Args: []string{"video", "probe", "probed.mkv"}, Code: core.ExitOK, Says: "ffv1"},
		{Args: []string{"video", "cut", "full.mkv", "--to", "1", "-o", "cut.mkv"}, Code: core.ExitFailed, Says: "error: ffmpeg failed: Error closing file: No space left\n"},
		// No picture comes, and nothing tells why.
		{Args: []string{"video", "frames", "slow.mkv", "--at", "1", "-o", "s"}, Code: core.ExitFailed, Says: "error: no frame at 0:01.000" + orStill},
		{Args: []string{"video", "sheet", "slow.mkv", "--count", "2", "-o", "slow.png"}, Code: core.ExitFailed, Says: orStill},
		{Args: []string{"video", "frames", "long.mkv", "--at", "5", "-o", "e"}, Code: core.ExitFailed, Says: "error: no frame at 0:05.000" + orStill},
		{Args: []string{"video", "cut", "busy.mkv", "--to", "1", "-o", "cut.mkv"}, Code: core.ExitFailed, Says: still},
		{Args: []string{"video", "cut", "busy.mkv", "--to", "1", "-o", "old.mkv", "--force"}, Code: core.ExitFailed, Says: still},
	}, app.Registry())
	if _, err := os.Stat(filepath.Join(dir, "cut.mkv")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is not whole was kept: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "old.mkv")); string(b) != "old" {
		t.Errorf("the file that was there is gone: %v", err)
	}
}

// flip makes flip.mkv: red for 1 s then blue for 1 s on its left half, white on
// its right half. It is made and stored in RGB, losslessly, so every pixel and
// every value is exact.
func flip(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(needFFmpeg(t), "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-filter_complex", "color=c=red:s=32x48:r=25:d=1[r];color=c=blue:s=32x48:r=25:d=1[b];color=c=white:s=32x48:r=25:d=2[w];"+
			"[r][b]concat=n=2:v=1:a=0[l];[l][w]hstack=inputs=2",
		"-c:v", "ffv1", "-pix_fmt", "bgr0", "-bitexact", "flip.mkv")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return dir
}

// --rect of frames and sheet shows a part of the picture, enlarged by a whole
// factor.
func TestCloseUp(t *testing.T) {
	dir := flip(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "rect_sheet", Args: []string{"video", "sheet", "flip.mkv", "--count", "2", "--rect", "31,5,3,1", "--max", "160", "-o", "sheet.png"}},
		{Name: "rect_sheet_json", Args: []string{"video", "sheet", "flip.mkv", "--count", "2", "--rect", "31,5,3,1", "--max", "160", "-o", "json.png", "--json"}},
		{Name: "rect_sheet_tall", Args: []string{"video", "sheet", "flip.mkv", "--count", "12", "--rect", "31,0,1,48", "-o", "tall.png"}},
		{Name: "rect_frames", Args: []string{"video", "frames", "flip.mkv", "--at", "0,1", "--rect", "0,0,32,48", "--max", "100", "-o", "f"}},
		{Name: "rect_frames_reduced", Args: []string{"video", "frames", "flip.mkv", "--at", "0", "--rect", "0,0,32,48", "--max", "24", "-o", "small"}},
		{Name: "rect_frames_thin", Args: []string{"video", "frames", "flip.mkv", "--at", "0", "--rect", "31,0,1,48", "--max", "32", "-o", "thin"}},
		{Name: "rect_frames_capped", Args: []string{"video", "frames", "flip.mkv", "--at", "0", "--rect", "0,0,4,4", "--max", "8192", "-o", "big"}},
		{Name: "rect_cut", Args: []string{"video", "cut", "flip.mkv", "--rect", "0,0,4,4", "-o", "x.mkv"}},
		{Name: "rect_two", Args: []string{"video", "frames", "flip.mkv", "--rect", "0,0,8,8", "--rect", "8,8,8,8", "-o", "x"}},
		{Name: "rect_colour", Args: []string{"video", "sheet", "flip.mkv", "--rect", "0,0,8,8=#FF0000", "-o", "x.png"}},
		{Name: "rect_outside", Args: []string{"video", "sheet", "flip.mkv", "--rect", "60,0,8,8", "-o", "x.png"}},
	}, mask)
	m := readPicture(t, filepath.Join(dir, "sheet.png"))
	// One column of two tiles, each 50 times larger, with its label below.
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{4, 4, color.RGBA{255, 0, 0, 255}}, {53, 53, color.RGBA{255, 0, 0, 255}}, {54, 4, color.RGBA{255, 255, 255, 255}}, {153, 53, color.RGBA{255, 255, 255, 255}},
		{154, 4, color.RGBA{32, 32, 32, 255}}, {150, 54, color.RGBA{32, 32, 32, 255}},
		{4, 75, color.RGBA{0, 0, 255, 255}}, {53, 124, color.RGBA{0, 0, 255, 255}}, {54, 75, color.RGBA{255, 255, 255, 255}},
	} {
		if got := color.RGBAModel.Convert(m.At(c.x, c.y)); got != c.want {
			t.Errorf("pixel %d,%d is %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// readPicture opens a picture, PNG or JPEG, and gives its colours.
func readPicture(t *testing.T, path string) image.Image {
	t.Helper()
	m, _, err := image.Decode(bytes.NewReader(mustRead(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A line one pixel high is still there when a thin region is reduced.
func TestCloseUpKeepsThinLines(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	for row := 540; row < 546; row++ {
		in := fmt.Sprintf("color=black:s=64x1080:r=5:d=1,format=rgb24,drawbox=x=0:y=%d:w=64:h=1:color=white:t=fill", row)
		cmd := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", in, "-c:v", "ffv1", "-pix_fmt", "bgr0", "line.mkv")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		o := testutil.Exec(t, app.Registry(), dir, "video", "sheet", "line.mkv", "--count", "1", "--rect", "10,0,1,1080", "--max", "640", "-o", "line.png", "--force")
		if o.Code != 0 || !strings.Contains(o.Stdout, "reduced from 1x1080 to 1x640") {
			t.Fatalf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
		}
		m := readPicture(t, filepath.Join(dir, "line.png"))
		brightest := uint32(0)
		for y := 4; y < 4+640; y++ {
			r, _, _, _ := m.At(4, y).RGBA()
			brightest = max(brightest, r>>8)
		}
		if brightest < 60 {
			t.Errorf("row %d: the brightest pixel is %d; the line is gone", row, brightest)
		}
	}
}

// The labels of a long video are wider. They stay in their cells: before, they
// were drawn over the next one, by several workers at once.
func TestLongLabels(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	cmd := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s=64x48:r=1/20:d=4000", "-c:v", "mpeg4", "long.mkv")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for name, args := range map[string][]string{
		"close-up":     {"--rect", "31,0,1,48"},
		"narrow tiles": {"--max", "300"},
	} {
		var first []byte
		for i := range 3 {
			args := append([]string{"video", "sheet", "long.mkv", "--from", "1:00:00", "--count", "24", "-o", "s.png", "--force"}, args...)
			if o := testutil.Exec(t, app.Registry(), dir, args...); o.Code != 0 {
				t.Fatalf("%s: exit %d\n%s", name, o.Code, o.Stderr)
			}
			b := mustRead(t, filepath.Join(dir, "s.png"))
			if i == 0 {
				first = b
			} else if !bytes.Equal(b, first) {
				t.Errorf("%s: two runs give different pictures", name)
			}
		}
	}
	// Between two cells there is only background.
	if o := testutil.Exec(t, app.Registry(), dir, "video", "sheet", "long.mkv", "--from", "1:00:00", "--count", "2", "--rect", "31,0,1,48", "--max", "200", "-o", "two.png"); o.Code != 0 {
		t.Fatal(o.Stderr)
	}
	m := readPicture(t, filepath.Join(dir, "two.png"))
	cell := (m.Bounds().Dx() - 4) / 2
	if cell < 4+11*7+8 { // "1:00:00.000", 7 pixels each
		t.Fatalf("a cell is %d pixels wide, too narrow for its label", cell)
	}
	for y := range m.Bounds().Dy() {
		for x := cell; x < cell+4; x++ {
			if got := color.RGBAModel.Convert(m.At(x, y)); got != (color.RGBA{32, 32, 32, 255}) {
				t.Fatalf("pixel %d,%d between the cells is %v", x, y, got)
			}
		}
	}
}

// With several video streams, all actions look at the one that probe names
// first; ffmpeg alone would take the largest.
func TestFirstVideoStream(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	cmd := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "color=c=red:s=32x24:r=5:d=1", "-f", "lavfi", "-i", "color=c=blue:s=64x48:r=5:d=1",
		"-map", "0", "-map", "1", "-c:v", "mpeg2video", "-r", "25", "two.ts")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "sheet", "two.ts", "--count", "1", "--rect", "8,8,8,8", "-o", "s.png"); o.Code != 0 {
		t.Fatal(o.Stderr)
	}
	if r, _, b, _ := readPicture(t, filepath.Join(dir, "s.png")).At(10, 10).RGBA(); r>>8 < 240 || b>>8 > 15 {
		t.Errorf("the picture has red %d and blue %d, want red, the first stream", r>>8, b>>8)
	}
}

// sample reads regions of the picture over time.
func TestSample(t *testing.T) {
	dir := flip(t)
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		// Odd width and position: column 31 is red or blue, 32 and 33 white.
		{Name: "sample", Args: []string{"video", "sample", "flip.mkv", "--every", "250ms", "--rect", "0,0,32,48=#FF0000", "--rect", "31,0,3,48", "--rect", "30,0,4,48=#FFFFFF"}},
		// One sample, at the exact time of the change: the first frame at or
		// after 1 s is blue, as with frames --at 1.
		{Name: "sample_exact", Args: []string{"video", "sample", "flip.mkv", "--from", "1", "--to", "1.01", "--rect", "0,0,32,48=#0000FF"}},
		{Name: "sample_csv", Args: []string{"video", "sample", "flip.mkv", "--count", "4", "--rect", "0,0,8,8=#FF0000~10", "-o", "s.csv"}},
		{Name: "sample_json", Args: []string{"video", "sample", "flip.mkv", "--count", "2", "--rect", "0,0,8,8", "--json"}},
		{Name: "sample_paged", Args: []string{"video", "sample", "flip.mkv", "--every", "100ms", "--rect", "0,0,8,8", "--limit", "3"}},
		{Name: "sample_no_rect", Args: []string{"video", "sample", "flip.mkv"}},
		{Name: "sample_outside", Args: []string{"video", "sample", "flip.mkv", "--rect", "60,0,8,8"}},
		{Name: "sample_bad_colour", Args: []string{"video", "sample", "flip.mkv", "--rect", "0,0,8,8=red"}},
		{Name: "sample_at", Args: []string{"video", "sample", "flip.mkv", "--at", "1", "--rect", "0,0,8,8"}},
		{Name: "sample_not_csv", Args: []string{"video", "sample", "flip.mkv", "--rect", "0,0,8,8", "-o", "s.txt"}},
		{Name: "sample_too_many", Args: []string{"video", "sample", "flip.mkv", "--every", "0.00001", "--rect", "0,0,8,8"}},
	}, mask)
	b, err := os.ReadFile(filepath.Join(dir, "s.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "time_s,A\n0,100\n0.5,100\n1,0\n1.5,0\n"; string(b) != want {
		t.Errorf("s.csv:\n%s\nwant:\n%s", b, want)
	}
}

// oneFPS makes five seconds with one frame each.
func oneFPS(t *testing.T, ff, name string) string {
	t.Helper()
	dir := t.TempDir()
	out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=64x64:rate=1:duration=5", "-c:v", "mpeg4", filepath.Join(dir, name)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return dir
}

// The last frame is what a player shows until the end.
func TestSlowFrameRate(t *testing.T) {
	dir := oneFPS(t, needFFmpeg(t), "slow.mp4")
	for _, args := range [][]string{
		{"video", "frames", "slow.mp4", "-o", "a"},
		{"video", "frames", "slow.mp4", "-o", "b", "--every", "0.5"},
		{"video", "sheet", "slow.mp4", "-o", "sheet.png"},
	} {
		if o := testutil.Exec(t, app.Registry(), dir, args...); o.Code != 0 {
			t.Errorf("%v: exit %d\n%s", args, o.Code, o.Stderr)
		}
	}
}

// --force changes the file that a link points to, and keeps it private.
func TestForceKeepsLinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs links and permissions")
	}
	dir := oneFPS(t, needFFmpeg(t), "in.mp4")
	real := filepath.Join(dir, "real.mp4")
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.mp4", filepath.Join(dir, "link.mp4")); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "cut", "in.mp4", "--to", "2", "-o", "link.mp4", "--force"); o.Code != 0 {
		t.Fatalf("exit %d\n%s", o.Code, o.Stderr)
	}
	if st, err := os.Lstat(filepath.Join(dir, "link.mp4")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone (%v)", err)
	}
	if st, err := os.Stat(real); err != nil || st.Mode().Perm() != 0o600 || st.Size() < 100 {
		t.Errorf("the file: %v (%v)", st, err)
	}
}

// ffmpeg and ffprobe start in their own folder, and not in that of kx.
func TestToolsAtHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts")
	}
	ff := needFFmpeg(t)
	probe, err := exttool.Find(gate.Free(false), exttool.FFprobe)
	if err != nil {
		t.Fatal(err)
	}
	dir := oneFPS(t, ff, "in.mp4")
	testutil.AtHome(t, "KX_FFMPEG", ff)
	testutil.AtHome(t, "KX_FFPROBE", probe)
	for _, args := range [][]string{
		{"info", "in.mp4"},
		{"frames", "in.mp4", "--at", "0", "-o", "frames"},
		{"sample", "in.mp4", "--rect", "0,0,4,4"},
	} {
		if o := testutil.Exec(t, app.Registry(), dir, append([]string{"video"}, args...)...); o.Code != 0 {
			t.Errorf("%v: exit %d\n%s", args, o.Code, o.Stderr)
		}
	}
}

// In a folder that is a link, .. is above the folder itself, for ffmpeg as for kx.
func TestUpFromALink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows goes by the text")
	}
	dir := oneFPS(t, needFFmpeg(t), "in.mp4")
	link := filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "sub"), 0o755), os.Symlink(filepath.Join(dir, "sub"), link)); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	t.Chdir(link)
	for _, args := range [][]string{
		{"info", "../in.mp4"},
		{"frames", "../in.mp4", "--at", "0", "-o", "../frames"},
		{"convert", "../in.mp4", "-o", "../out.gif"},
	} {
		if o := testutil.Exec(t, app.Registry(), "", append([]string{"video"}, args...)...); o.Code != 0 {
			t.Errorf("%v: exit %d\n%s", args, o.Code, o.Stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "out.gif")); err != nil {
		t.Error(err)
	}
}

// ffmpeg takes this name for a numbered series.
func TestPercentName(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=32x32:rate=1:duration=3", filepath.Join(dir, "a%d.png")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "info", "a%d.png"); o.Code == 0 {
		t.Errorf("a file that is not there is described:\n%s", o.Stdout)
	}
	if err := os.Rename(filepath.Join(dir, "a2.png"), filepath.Join(dir, "a%d.png")); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "info", "a%d.png"); !strings.Contains(o.Stdout, "0.04 s") {
		t.Errorf("not one picture:\n%s%s", o.Stdout, o.Stderr)
	}
}

// A pattern can be in the folder, too, and there are more kinds of pictures than one thinks.
func TestPercentFolder(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	for name, look := range map[string]string{"dir%d": "red:size=16x16", "dir0": "blue:size=64x64"} { // dir0 is what ffmpeg makes of the other
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "color="+look, "-frames:v", "1", "a.png")
		cmd.Dir = filepath.Join(dir, name)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, ext := range []string{"pns", "mng", "jps", "mpo", "vbn", "pct"} {
			if err := os.WriteFile(filepath.Join(dir, name, "a."+ext), mustRead(t, filepath.Join(dir, name, "a.png")), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, ext := range []string{"png", "pns", "mng", "jps", "mpo", "vbn", "pct"} {
		o := testutil.Exec(t, app.Registry(), dir, "video", "info", "dir%d/a."+ext)
		if strings.Contains(o.Stdout, "64x64") || ext == "png" && !strings.Contains(o.Stdout, "16x16") {
			t.Errorf("%s: exit %d\n%s%s", ext, o.Code, o.Stdout, o.Stderr)
		}
	}

	// Each command gives the path to ffmpeg itself. What it makes is red.
	for _, tt := range []struct {
		made string // a picture, or nothing if the answer has the colour
		call []string
	}{
		{"frames/*", []string{"video", "frames", "dir%d/a.png", "--at", "0", "-o", "frames"}},
		{"sheet.png", []string{"video", "sheet", "dir%d/a.png", "--count", "1", "-o", "sheet.png"}},
		{"", []string{"video", "sample", "dir%d/a.png", "--rect", "0,0,9,9"}},
		{"cut.png", []string{"video", "cut", "dir%d/a.png", "--to", "1", "-o", "cut.mkv"}},
		{"convert.png", []string{"video", "convert", "dir%d/a.png", "-o", "convert.mkv"}},
	} {
		o := testutil.Exec(t, app.Registry(), dir, tt.call...)
		if o.Code != 0 {
			t.Errorf("%q: exit %d\n%s", tt.call, o.Code, o.Stderr)
			continue
		}
		if tt.made == "" {
			if !regexp.MustCompile(`#F[0-9A-F]0[0-9A-F]0[0-9A-F]`).MatchString(o.Stdout) {
				t.Errorf("%q: not red\n%s", tt.call, o.Stdout)
			}
			continue
		}
		if film := strings.TrimSuffix(tt.made, ".png") + ".mkv"; slices.Contains(tt.call, film) {
			cmd := exec.Command(ff, "-loglevel", "error", "-i", film, "-frames:v", "1", tt.made)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		made, err := filepath.Glob(filepath.Join(dir, tt.made))
		if err != nil || len(made) != 1 {
			t.Fatalf("%q made %q, %v", tt.call, made, err)
		}
		p := readPicture(t, made[0])
		mid := p.Bounds().Min.Add(p.Bounds().Size().Div(2))
		if r, _, b, _ := p.At(mid.X, mid.Y).RGBA(); r < 0xc000 || b > 0x4000 {
			t.Errorf("%q: not red, but %v", tt.call, p.At(mid.X, mid.Y))
		}
	}
}

// The reader for pictures of ffmpeg 6 cuts a path with a pattern off. What is left can be the
// name of another file, and that one was read.
func TestPercentLongPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("paths are shorter there")
	}
	ff := needFFmpeg(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	picture := func(name, size string) []byte {
		cmd := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "color=red:size="+size, "-frames:v", "1", name)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return mustRead(t, filepath.Join(dir, name))
	}
	small, large := picture("small.png", "16x16"), picture("large.png", "64x64")
	for _, sign := range []string{"%d", "-"} {
		folder := filepath.Join(dir, sign)
		for left := 1023 - len("file:/a.png") - len(folder); left > 0; left = 1023 - len("file:/a.png") - len(folder) {
			n := min(left-1, 200)
			if left-1-n == 1 { // a slash alone is no folder
				n--
			}
			folder += "/" + strings.Repeat("x", n)
		}
		cutOff := filepath.Join(folder, "a.png")
		if len("file:"+cutOff) != 1023 {
			t.Fatalf("the path has %d bytes", len("file:"+cutOff))
		}
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Skip("no long paths here:", err)
		}
		if err := errors.Join(os.WriteFile(cutOff, large, 0o600), os.WriteFile(cutOff+"-b.png", small, 0o600)); err != nil {
			t.Skip("no long paths here:", err)
		}
		want := map[string]int{"%d": core.ExitPrecondition, "-": 0}[sign]
		if o := testutil.Exec(t, app.Registry(), dir, "video", "info", cutOff+"-b.png"); o.Code != want || strings.Contains(o.Stdout, "64x64") || want == 0 && !strings.Contains(o.Stdout, "16x16") {
			t.Errorf("with %s: exit %d, want %d\n%.200s%.200s", sign, o.Code, want, o.Stdout, o.Stderr)
		}
		if o := testutil.Exec(t, app.Registry(), dir, "video", "info", cutOff); o.Code != 0 || !strings.Contains(o.Stdout, "64x64") {
			t.Errorf("with %s, the longest path that fits: exit %d\n%.200s%.200s", sign, o.Code, o.Stdout, o.Stderr)
		}
	}
}

// Older versions of ffmpeg take these names for patterns, and leave out the %. A pattern in
// the name of a file that is no picture does not matter, also if kx does not know its extension.
func TestPercentSigns(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	put := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(ff, append(append([]string{"-loglevel", "error"}, args...), "made")...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755), os.Rename(filepath.Join(dir, "made"), filepath.Join(dir, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"d%]/a.png", "a%}.png", "a%[.png", "a%{.png"} {
		put(name, "-f", "lavfi", "-i", "color=red:size=16x16", "-frames:v", "1", "-c:v", "png", "-f", "image2")
		put(strings.ReplaceAll(name, "%", ""), "-f", "lavfi", "-i", "color=red:size=64x64", "-frames:v", "1", "-c:v", "png", "-f", "image2")
		if o := testutil.Exec(t, app.Registry(), dir, "video", "info", name); !strings.Contains(o.Stdout, "16x16") {
			t.Errorf("%s: exit %d\n%s%s", name, o.Code, o.Stdout, o.Stderr)
		}
		// The answer has both files: the size of the new one is that of the picture.
		if o := testutil.Exec(t, app.Registry(), dir, "video", "convert", name, "-o", "out.mp4", "--force"); o.Code != 0 || !strings.Contains(o.Stdout, "16x16") {
			t.Errorf("%s: exit %d\n%s%s", name, o.Code, o.Stdout, o.Stderr)
		}
	}
	for _, name := range []string{"My%20demo.m4r", "100%done/a.heic", "a%d.part", "a%5d.mp4"} {
		put(name, "-f", "lavfi", "-i", "testsrc=size=32x32:rate=5:duration=2", "-f", "lavfi", "-i", "sine=duration=2", "-c:v", "mpeg4", "-c:a", "aac", "-f", "mp4")
		for _, call := range [][]string{
			{"video", "info", name},
			{"video", "frames", name, "--at", "1", "-o", "frames", "--force"},
			{"video", "sheet", name, "-o", "sheet.png", "--force"},
			{"video", "sample", name, "--rect", "0,0,9,9", "--every", "500ms"},
			{"video", "cut", name, "--to", "1", "-o", "cut.mp4", "--force"},
			{"video", "convert", name, "-o", "sound.wav", "--force"},
			{"video", "audio-extract", name, "-o", "sound.m4a", "--force"},
			{"audio", "wave", name, "-o", "wave.png", "--force"},
		} {
			if o := testutil.Exec(t, app.Registry(), dir, call...); o.Code != 0 {
				t.Errorf("%q: exit %d\n%s", call, o.Code, o.Stderr)
			}
		}
	}
}

// In a folder with a pattern in its name, ffprobe goes by the extension of a picture. What is
// something else ends there, and ffmpeg does not try to read it.
func TestPercentOtherKind(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "My%20demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-f", "lavfi", "-i", "color=red:size=16x16", "-frames:v", "1", "a.png"},
		{"-f", "lavfi", "-i", "color=red:size=16x16", "-frames:v", "1", "a.jpg"},
		{"-f", "lavfi", "-i", "testsrc=size=32x32:rate=5:duration=1", "-c:v", "mpeg4", "a.mp4"},
		{"-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", "sound.mp4"},
	} {
		cmd := exec.Command(ff, append([]string{"-loglevel", "error"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	// In a folder without one it is as it always was: ffprobe shows a broken picture.
	if err := os.WriteFile(filepath.Join(dir, "broken.jpg"), append(mustRead(t, filepath.Join(dir, "a.jpg"))[:20:20], "broken"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "info", "broken.jpg"); o.Code != 0 {
		t.Errorf("a broken picture: exit %d\n%s", o.Code, o.Stderr)
	}
	for _, tt := range []struct {
		from, name string
		code       int
	}{
		{"a.png", "a.png", 0}, {"a.jpg", "a.jpg", 0}, {"a.mp4", "a.mp4", 0}, {"a.mp4", "a.m4r", 0}, {"sound.mp4", "sound.m4r", 0},
		{"a.png", "b.jpg", core.ExitPrecondition}, {"a.mp4", "c.jpg", core.ExitPrecondition}, {"a.mp4", "d.jxl", core.ExitPrecondition},
	} {
		name := "My%20demo/" + tt.name
		data, err := os.ReadFile(filepath.Join(dir, tt.from))
		if err := errors.Join(err, os.WriteFile(filepath.Join(dir, name), data, 0o600)); err != nil {
			t.Fatal(err)
		}
		out := "out.mp4"
		if tt.from == "sound.mp4" {
			out = "out.wav"
		}
		for _, call := range [][]string{{"video", "info", name}, {"video", "convert", name, "-o", out, "--force"}} {
			if o := testutil.Exec(t, app.Registry(), dir, call...); o.Code != tt.code {
				// No other file after this one: ffmpeg takes all memory for the .jxl.
				t.Fatalf("%q, from %s: exit %d, want %d\n%s", call, tt.from, o.Code, tt.code, o.Stderr)
			}
		}
	}
}

// ffmpeg writes many files for some extensions, over those that are there.
func TestOneFileIsWritten(t *testing.T) {
	ff := needFFmpeg(t)
	dir := clips(t, ff)
	if err := os.Mkdir(filepath.Join(dir, "o%d"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := func() (list []string) {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				list = append(list, filepath.ToSlash(strings.TrimPrefix(p, dir+string(filepath.Separator))))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	for _, action := range []string{"cut", "convert", "audio-extract"} {
		for _, out := range []string{"x.mpd", "x.M3U8", "x.chk", "o%d/x.jpg", "o%d/x.png", "x%d.bmp", "x.pix", "x.webp"} {
			before := files()
			if o := testutil.Exec(t, app.Registry(), dir, "video", action, "clip.mp4", "-o", out); o.Code != core.ExitUsage {
				t.Errorf("%s -o %s: exit %d\n%s%s", action, out, o.Code, o.Stdout, o.Stderr)
			}
			if after := files(); !slices.Equal(before, after) {
				t.Errorf("%s -o %s: there are now %q", action, out, after)
			}
		}
	}
	for _, out := range []string{"o%d/x%d.mp4", "x.MKV", "x.ts", "x.avi", "x%03d.nut"} {
		before := files()
		if o := testutil.Exec(t, app.Registry(), dir, "video", "cut", "clip.mp4", "--to", "1", "-o", out); o.Code != core.ExitOK {
			t.Errorf("cut -o %s: exit %d\n%s", out, o.Code, o.Stderr)
		}
		want := append([]string{out}, before...)
		slices.Sort(want)
		after := files()
		if slices.Sort(after); !slices.Equal(want, after) {
			t.Errorf("cut -o %s: there are now %q", out, after)
		}
	}
}

// The folder of the frames is the one that the text says, as it always was: nothing is made on
// the way to it, and whoever is asked is told that one.
func TestFramesBehindDots(t *testing.T) {
	dir, err := filepath.EvalSymlinks(clips(t, needFFmpeg(t)))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{"a/../b", dir + "/a/../b"}
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "sub", "deep"), 0o755), os.Symlink(filepath.Join("sub", "deep"), filepath.Join(dir, "link"))); err == nil {
		out = append(out, "link/../b", dir+"/link/../b") // for the system, this is sub/b
	}
	for _, out := range out {
		var told []string
		check := func(_ context.Context, g *gate.Gate) error {
			for _, a := range g.Accesses() {
				if a.Kind == gate.Write {
					told = append(told, a.Target)
				}
			}
			return nil
		}
		for name, env := range map[string]core.Env{"free": {Dir: dir}, "held": {Dir: dir, Check: check}} {
			o := core.Exec(t.Context(), app.Registry(), []string{"video", "frames", "clip.mp4", "--at", "1", "-o", out}, env)
			if o.Code != 0 || name == "held" && !slices.Equal(told, []string{filepath.Join(dir, "b")}) {
				t.Errorf("-o %s, %s: exit %d, told %q\n%s", out, name, o.Code, told, o.Stderr)
			}
			if frames, _ := filepath.Glob(filepath.Join(dir, "b", "*.jpg")); len(frames) != 1 {
				t.Errorf("-o %s, %s: frames %q", out, name, frames)
			}
			for _, p := range []string{"a", "sub/b"} {
				if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
					t.Errorf("-o %s, %s: there is a folder %s now", out, name, p)
				}
			}
			if err := os.RemoveAll(filepath.Join(dir, "b")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A tool that the system does not start has written nothing about it.
func TestToolThatDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	name := "ffprobe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for p, text := range map[string]string{name: "#!/nowhere/sh\n", "a.mp4": "x"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFPROBE", filepath.Join(dir, name))
	o := testutil.Exec(t, app.Registry(), dir, "video", "info", "a.mp4")
	if o.Code == 0 || strings.Contains(o.Stderr, "failed: ") || !strings.Contains(o.Stderr, filepath.Join(filepath.Base(dir), name)) { // the reason names it
		t.Errorf("exit %d, %q", o.Code, o.Stderr)
	}
}

// Without the list of encoders, no other encoder is taken in silence.
func TestEncodersUnknown(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"ffprobe": `echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":64,"height":64}],"format":{"format_long_name":"fake","duration":"9"}}'`,
		"ffmpeg":  `case "$*" in *-encoders*) echo broken >&2; exit 1;; *) for last; do :; done; echo made > "${last#file:}";; esac`,
		"in.mp4":  "x",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	if o := testutil.Exec(t, app.Registry(), dir, "video", "convert", "in.mp4", "-o", "out.mp4"); o.Code == 0 || !strings.Contains(o.Stderr, "broken") {
		t.Errorf("exit %d\n%s%s", o.Code, o.Stdout, o.Stderr)
	}
}

// A script by the same path can have other encoders in the environment of another call.
func TestEncodersByEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"ffprobe": `echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":64,"height":64}],"format":{"format_long_name":"fake","duration":"9"}}'`,
		"ffmpeg":  `case "$*" in *-encoders*) echo " V....D $HAS  the one";; *) for last; do :; done; echo "$*" > "${last#file:}";; esac`,
		"in.mp4":  "x",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := gate.Environ{"KX_FFPROBE=" + filepath.Join(dir, "ffprobe"), "KX_FFMPEG=" + filepath.Join(dir, "ffmpeg"), "HAS=mpeg4"}
	for _, kv := range e {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	t.Setenv("HAS", "libx264")
	for i, e := range []gate.Environ{e, nil, e} { // nil is the process
		has := "mpeg4"
		if e == nil {
			has = "libx264"
		}
		out := fmt.Sprint(i, ".mp4")
		o := core.RunJSON(t.Context(), app.Registry().Get("video"), []byte(`{"action":"convert","file":["in.mp4"],"out":"`+out+`"}`), 200,
			core.Env{Dir: dir, Mode: core.ModeMCP, Settings: gate.Settings{Environ: e}, Check: func(context.Context, *gate.Gate) error { return nil }})
		got, err := os.ReadFile(filepath.Join(dir, out))
		if err != nil || !strings.Contains(string(got), " "+has+" ") {
			t.Errorf("call %d, with %s: exit %d, ffmpeg got %q, error %v\n%s", i, has, o.Code, got, err, o.Stderr)
		}
	}
}

// The last frame may start long before the end of the file.
func TestFramesPastTheLast(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	for name, args := range map[string][]string{
		"one.mp4":  {"-f", "lavfi", "-i", "testsrc=size=64x64:rate=1:duration=1", "-c:v", "mpeg4"},
		"long.mkv": {"-f", "lavfi", "-i", "testsrc=size=64x64:rate=10:duration=1", "-f", "lavfi", "-i", "sine=duration=6", "-c:v", "mpeg4", "-c:a", "aac"},
		"start.ts": {"-f", "lavfi", "-i", "testsrc=size=64x64:rate=10:duration=2", "-c:v", "mpeg2video"},
	} {
		if out, err := exec.Command(ff, append(append([]string{"-loglevel", "error"}, args...), filepath.Join(dir, name))...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		for _, call := range [][]string{{"frames", name, "-o", name + ".d"}, {"sheet", name, "-o", name + ".png"}} {
			if o := testutil.Exec(t, app.Registry(), dir, append([]string{"video"}, call...)...); o.Code != 0 {
				t.Errorf("%v: exit %d\n%s", call, o.Code, o.Stderr)
			}
		}
	}
}

func TestForceOnReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses to replace a read-only file")
	}
	dir := oneFPS(t, needFFmpeg(t), "in.mp4")
	p := filepath.Join(dir, "ro.mp4")
	if err := os.WriteFile(p, []byte("old"), 0o444); err != nil {
		t.Fatal(err)
	}
	if o := testutil.Exec(t, app.Registry(), dir, "video", "cut", "in.mp4", "--to", "2", "-o", "ro.mp4", "--force"); o.Code != 0 {
		t.Fatalf("exit %d\n%s", o.Code, o.Stderr)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o444 || st.Size() < 100 {
		t.Errorf("%v (%v)", st, err)
	}
}
