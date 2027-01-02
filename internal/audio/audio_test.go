// SPDX-License-Identifier: Apache-2.0

package audio_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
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

// A stand-in whisper-cli: checks it starts in its own folder and gets a
// model and a 16 kHz mono WAV, then writes the JSON whisper-cli writes for -oj.
const fakeWhisper = `#!/bin/sh
[ "$(pwd -P)" = "$(cd "$(dirname "$0")" && pwd -P)" ] || { echo "started in $(pwd)" >&2; exit 3; }
while [ $# -gt 0 ]; do
  case "$1" in
    -m) [ -f "$2" ] || { echo "no model $2" >&2; exit 3; }; shift;;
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

// A script around whisper-cli can leave a program behind that keeps its output open. transcribe does
// not wait for that one, after a timeout and when whisper has ended well.
func TestTranscribeLeavesTheChildBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake whisper-cli")
	}
	dir := fixtures(t)
	bin := filepath.Join(t.TempDir(), "whisper-cli")
	script := strings.Replace(fakeWhisper, "\n", "\ncase \"$*\" in *hangs.bin*) sleep 10; exit;; esac\nsleep 10 &\n", 1)
	for name, text := range map[string]string{bin: script, filepath.Join(dir, "hangs.bin"): "fake", filepath.Join(dir, "ends.bin"): "fake"} {
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_WHISPER", bin)
	testutil.Together(t, dir, 7*time.Second, []testutil.Wanted{
		{Args: []string{"audio", "transcribe", "tone_u8.wav", "--model", "hangs.bin", "-t", "300ms"}, Code: core.ExitTimeout, Says: "error: whisper did not finish in 300ms\n"},
		{Args: []string{"audio", "transcribe", "tone_u8.wav", "--model", "ends.bin"}, Code: core.ExitOK, Says: "Hello there."},
	}, app.Registry())
}

// The same for sound that ffmpeg decodes, when what stays holds its errors only.
func TestDecodeLeavesTheChildBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as fake tools")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"ffprobe": `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"audio","codec_name":"aac","sample_rate":"8000","channels":1}],"format":{"format_long_name":"fake","duration":"2"}}'
`,
		"ffmpeg": "#!/bin/sh\nsleep 10 >/dev/null &\ncase \"$*\" in *short.m4a*) head -c 16000 /dev/zero; exit 0;; esac\n" +
			"head -c 64000 /dev/zero\ncase \"$*\" in *broken.m4a*) echo broken >&2; exit 1;; esac\n",
		"a.m4a": "x", "broken.m4a": "x", "short.m4a": "x",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil { //nolint:gosec // it has to be started
			t.Fatal(err)
		}
	}
	t.Setenv("KX_FFPROBE", filepath.Join(dir, "ffprobe"))
	t.Setenv("KX_FFMPEG", filepath.Join(dir, "ffmpeg"))
	testutil.Together(t, dir, 7*time.Second, []testutil.Wanted{
		{Args: []string{"audio", "silence", "a.m4a"}, Code: core.ExitOK, Says: "1 silence of 0.5 s or more"},
		{Args: []string{"audio", "silence", "broken.m4a"}, Code: core.ExitFailed, Says: "error: ffmpeg failed decoding broken.m4a: broken"},
		{Args: []string{"audio", "silence", "short.m4a"}, Code: core.ExitFailed, Says: "error: ffmpeg gave 0.50 s of the 2.00 s of short.m4a"},
	}, app.Registry())
}

func TestTranscribeFake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake whisper-cli")
	}
	dir := fixtures(t)
	bin := filepath.Join(t.TempDir(), "whisper-cli")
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
	// Paths from the folder of kx lead to the same files, though whisper starts in another one. The folder
	// is a link, and what is above it is not what is above the folder itself.
	t.Run("paths from here", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		if err := errors.Join(os.Mkdir(filepath.Join(dir, "sub"), 0o755), os.Mkdir(filepath.Join(dir, "tmp"), 0o755), os.Symlink(filepath.Join(dir, "sub"), link)); err != nil {
			t.Fatal(err)
		}
		t.Chdir(link)
		t.Setenv("KX_WHISPER_MODEL", "../model.bin")
		for _, tmp := range []string{"../tmp", link + "/../tmp"} {
			t.Setenv("TMPDIR", tmp)
			// As in kx itself: a program that imports the commands has to give whole paths in an environment.
			env := core.Env{Mode: core.ModeCLI, Stdin: strings.NewReader("")}
			if out := core.Exec(t.Context(), app.Registry(), []string{"audio", "transcribe", "../tone.wav"}, env); out.Code != core.ExitOK || !strings.Contains(out.Stdout, "Hello there.") {
				t.Errorf("with TMPDIR=%s: %+v", tmp, out)
			}
		}
		if left, err := os.ReadDir(filepath.Join(dir, "tmp")); err != nil || len(left) > 0 {
			t.Errorf("temporary files left: %v, %v", left, err)
		}
	})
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

// On Windows, a batch file in the place of a tool is not started, and the error says what to do.
func TestBatchTools(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("there are batch files on Windows only")
	}
	dir := t.TempDir()
	tone := "RIFF\x64\x06\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x40\x06\x00\x00" + strings.Repeat("\x80\x90", 800)
	for name, text := range map[string]string{"a.mp4": "?", "m.bin": "?", "a.wav": tone} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	batch := filepath.Join(dir, "tool.cmd")
	if err := os.WriteFile(batch, []byte("@echo x > \""+filepath.Join(dir, "ran")+"\"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"KX_FFPROBE": {"video", "probe", "a.mp4"},
		"KX_FFMPEG":  {"audio", "wave", "a.mp4"},
		"KX_WHISPER": {"audio", "transcribe", "a.wav", "--model", "m.bin"},
	} {
		t.Setenv(name, batch)
		if out := testutil.Exec(t, app.Registry(), dir, args...); out.Code != core.ExitToolMissing || !strings.Contains(out.Stderr, name+" to the program itself") {
			t.Errorf("%s: %+v", name, out)
		}
		if out := testutil.Exec(t, app.Registry(), dir, "doctor"); !strings.Contains(out.Stdout, name+" to the program itself") {
			t.Errorf("kx doctor with %s: %+v", name, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("it was started")
	}
}

// Formats kx does not decode go through ffmpeg, and the output says so.
func TestFFmpegFallback(t *testing.T) {
	ff, err := exttool.Find(gate.Free(false), exttool.FFmpeg)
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
	if runtime.GOOS == "windows" { // it goes by the text
		return
	}
	testutil.AtHome(t, "KX_FFMPEG", ff) // it starts in its own folder, and not in that of kx
	// In a folder that is a link, .. is above the folder itself, for ffmpeg as for kx.
	link := filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "sub"), 0o755), os.Symlink(filepath.Join(dir, "sub"), link)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(link)
	if out := testutil.Exec(t, app.Registry(), "", "audio", "silence", "../tone.m4a", "--min", "0.2"); out.Code != core.ExitOK {
		t.Errorf("in a folder that is a link: %+v", out)
	}
}
