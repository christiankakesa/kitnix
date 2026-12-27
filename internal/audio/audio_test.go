// SPDX-License-Identifier: Apache-2.0

package audio_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func mask(s string) string {
	return testutil.Mask(s, `, \d+\.\d s$`, ", T s", `(?m), \d+\.\d s\b`, ", T s")
}

// fixtures copies testdata/audio into a temp dir.
func fixtures(t *testing.T) string {
	t.Helper()
	return testutil.Copy(t, "audio")
}

func TestGolden(t *testing.T) {
	dir := fixtures(t)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not audio\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sfx", "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "none"), 0o755); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{"tone.wav": "sfx/hit.WAV", "tone.ogg": "sfx/ui/click.ogg", "notes.txt": "sfx/broken.mp3", "tone_u8.wav": "sfx/readme.txt"} {
		b, err := os.ReadFile(filepath.Join(dir, from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, to), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "") // no ffmpeg: what kx decodes itself
	t.Setenv("KX_FFMPEG", "")
	t.Setenv("KX_FFPROBE", "")
	t.Setenv("KX_WHISPER_MODEL", "")
	reg := app.Registry()
	cases := []testutil.Case{
		{Name: "info", Args: []string{"audio", "info", "tone.wav", "tone_u8.wav", "tone_s24.wav", "tone_f32.wav", "tone_ext.wav",
			"tone.mp3", "tone.flac", "tone.ogg", "tone.opus", "tone51.opus"}},
		{Name: "info_json", Args: []string{"audio", "info", "tone.mp3", "--json"}},
		{Name: "info_mixed", Args: []string{"audio", "info", "tone.wav", "gone.wav", "notes.txt"}},
		{Name: "info_no_ffmpeg", Args: []string{"audio", "info", "notes.txt"}},
		{Name: "info_folder", Args: []string{"audio", "info", "sfx"}},
		{Name: "info_folder_and_files", Args: []string{"audio", "info", "tone.flac", "sfx/ui/", "gone.wav"}},
		{Name: "info_folder_one_json", Args: []string{"audio", "info", "sfx/ui", "--json"}},
		{Name: "info_folder_paged", Args: []string{"audio", "info", "sfx", "--limit", "1", "--offset", "1"}},
		{Name: "info_folder_none", Args: []string{"audio", "info", "none"}},
		{Name: "info_folder_page_unreadable", Args: []string{"audio", "info", ".", "--limit", "1"}},
		{Name: "silence_default", Args: []string{"audio", "silence", "tone.wav"}},
		{Name: "silence_none", Args: []string{"audio", "silence", "tone.wav", "--min", "2"}},
		{Name: "silence_range", Args: []string{"audio", "silence", "tone.flac", "--from", "0.2", "--to", "0.95", "--min", "0.05"}},
		{Name: "silence_json", Args: []string{"audio", "silence", "tone.ogg", "--min", "0.05", "--json"}},
		{Name: "silence_bad_threshold", Args: []string{"audio", "silence", "tone.wav", "--threshold", "6"}},
		{Name: "wave_text", Args: []string{"audio", "wave", "tone.opus", "--size", "40x2"}},
		{Name: "wave_text_51", Args: []string{"audio", "wave", "tone51.opus", "--size", "20x1"}},
		{Name: "wave_png", Args: []string{"audio", "wave", "tone.mp3", "-o", "w.png", "--size", "400x120"}},
		{Name: "wave_exists", Args: []string{"audio", "wave", "tone.mp3", "-o", "w.png"}},
		{Name: "spectro", Args: []string{"audio", "spectro", "tone.flac", "-o", "s.png", "--size", "300x200"}},
		{Name: "spectro_no_out", Args: []string{"audio", "spectro", "tone.flac"}},
		{Name: "bad_size", Args: []string{"audio", "spectro", "tone.flac", "-o", "s2.png", "--size", "big"}},
		{Name: "past_end", Args: []string{"audio", "wave", "tone.wav", "--from", "5"}},
		{Name: "transcribe_no_model", Args: []string{"audio", "transcribe", "tone.wav"}},
		{Name: "transcribe_missing_model", Args: []string{"audio", "transcribe", "tone.wav", "--model", "nope.bin"}},
		{Name: "unknown_action", Args: []string{"audio", "play", "tone.wav"}},
		{Name: "two_inputs", Args: []string{"audio", "wave", "tone.wav", "tone.mp3"}},
		{Name: "directory", Args: []string{"audio", "silence", "."}},
	}
	testutil.RunGolden(t, reg, dir, cases, mask)
	for _, f := range []string{"w.png", "s.png"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
}

// A stand-in whisper-cli: checks it gets a 16 kHz mono WAV, then writes
// the JSON whisper-cli writes for -oj.
const fakeWhisper = `#!/bin/sh
while [ $# -gt 0 ]; do
  case "$1" in
    -f) wav="$2"; shift;;
    -of) out="$2"; shift;;
    -l) lang="$2"; shift;;
  esac
  shift
done
# bytes 22-27 of the WAV header: channels (1) and sample rate (16000)
# (word-split, as od pads its columns differently on Linux and macOS)
set -- $(od -A n -t u2 -j 22 -N 4 "$wav")
[ "$1 $2" = "1 16000" ] || { echo "bad wav header: $*" >&2; exit 3; }
size=$(($(wc -c < "$wav")))  # arithmetic drops the padding BSD wc adds
cat > "$out.json" <<JSON
{"result": {"language": "$lang"},
 "transcription": [
  {"offsets": {"from": 0, "to": 250}, "text": " Hello there."},
  {"offsets": {"from": 600, "to": 900}, "text": " ($size bytes)"},
  {"offsets": {"from": 900, "to": 1000}, "text": " "}
 ]}
JSON
`

func TestTranscribeFake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake whisper-cli")
	}
	dir := fixtures(t)
	bin := filepath.Join(dir, "whisper-cli")
	if err := os.WriteFile(bin, []byte(fakeWhisper), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model.bin"), []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KX_WHISPER", bin)
	t.Setenv("KX_WHISPER_MODEL", "")
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		// 1 s at 16 kHz mono 16-bit = 32044 bytes with the header, from
		// any input rate and channel count.
		{Name: "transcribe", Args: []string{"audio", "transcribe", "tone51.opus", "--model", "model.bin", "--lang", "en"}},
		{Name: "transcribe_range", Args: []string{"audio", "transcribe", "tone.mp3", "--model", "model.bin", "--from", "0.5"}},
		{Name: "transcribe_json", Args: []string{"audio", "transcribe", "tone_u8.wav", "--model", "model.bin", "--json"}},
	}, mask)
	// whisper is stopped at --timeout: exit 6, no temporary files left.
	slow := filepath.Join(dir, "slow-whisper")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nexec sleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KX_WHISPER", slow)
	t.Setenv("TMPDIR", t.TempDir())
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "transcribe_timeout", Args: []string{"audio", "transcribe", "tone.wav", "--model", "model.bin", "-t", "300ms"}},
	}, mask)
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "kx-whisper-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
	t.Setenv("KX_WHISPER", filepath.Join(dir, "nope"))
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "transcribe_no_whisper", Args: []string{"audio", "transcribe", "tone.wav", "--model", "model.bin"}},
	}, mask)
}

// Formats kx does not decode go through ffmpeg, and the output says so.
func TestFFmpegFallback(t *testing.T) {
	ff, err := exttool.Find(exttool.FFmpeg)
	if err != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg required here")
		}
		t.Skip("ffmpeg not installed")
	}
	dir := fixtures(t)
	cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-nostdin", "-i", "tone.wav", "-c:a", "aac", "-bitexact", "tone.m4a")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "ffmpeg_silence", Args: []string{"audio", "silence", "tone.m4a", "--min", "0.2"}},
	}, func(s string) string {
		// AAC adds priming samples whose trimming differs between builds.
		return testutil.Mask(mask(s), `\d:\d\d\.\d\d\d`, "M:SS.mmm", `\d+\.\d\d s`, "N.NN s")
	})
}
