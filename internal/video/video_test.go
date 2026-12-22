// SPDX-License-Identifier: Apache-2.0

package video_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

// needFFmpeg skips when ffmpeg or ffprobe is missing, except where
// KX_REQUIRE_FFMPEG=1 (the local CI image), so a passing run there always
// means these tests ran.
func needFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err1 := exttool.Find(exttool.FFmpeg)
	_, err2 := exttool.Find(exttool.FFprobe)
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
		{Name: "convert_dash_name", Args: []string{"video", "convert", "-o", "dash:copy.flac", "--", "-dash.wav"}},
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
	for _, f := range []string{"shots/f0004-00003.500s.jpg", "at/f0002-00002.500s.jpg", "sheet.png", "part.mp4", "exact.wav", "clip.gif", "dash:copy.flac", "clip.m4a", "mid.wav", "dual.mka", "dual.m4a"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("expected output %s: %v", f, err)
		}
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".kx-*"))
	if len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestToolMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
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
}

// sample reads regions of the picture over time. flip.mkv is red for 1 s
// then blue for 1 s on its left half, white on its right half. It is made
// and stored in RGB, losslessly, so every pixel and every value is exact.
func TestSample(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-filter_complex", "color=c=red:s=32x48:r=25:d=1[r];color=c=blue:s=32x48:r=25:d=1[b];color=c=white:s=32x48:r=25:d=2[w];"+
			"[r][b]concat=n=2:v=1:a=0[l];[l][w]hstack=inputs=2",
		"-c:v", "ffv1", "-pix_fmt", "bgr0", "-bitexact", "flip.mkv")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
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
