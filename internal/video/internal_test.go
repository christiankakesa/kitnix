// SPDX-License-Identifier: Apache-2.0

package video

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
)

func TestParseTime(t *testing.T) {
	for in, want := range map[string]float64{"90": 90, "90.5": 90.5, "1:30": 90, "1:02:03.5": 3723.5, "2s": 2, "1m30s": 90, "500ms": 0.5, "0:05": 5} {
		got, err := ParseTime(in)
		if err != nil || got != want {
			t.Errorf("ParseTime(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-1", "1:xx", "abc", "-2s", "Inf"} {
		if _, err := ParseTime(in); err == nil {
			t.Errorf("ParseTime(%q): want an error", in)
		}
	}
}

func TestClock(t *testing.T) {
	for in, want := range map[float64]string{0: "0:00.000", 5.5: "0:05.500", 90: "1:30.000", 3723.5: "1:02:03.500", 59.9996: "1:00.000"} {
		if got := clock(in); got != want {
			t.Errorf("clock(%v) = %q; want %q", in, got, want)
		}
	}
}

func TestParseProbe(t *testing.T) {
	b, err := os.ReadFile("testdata/phone.json")
	if err != nil {
		t.Fatal(err)
	}
	info, err := parseProbe(b, "phone.mov")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(info.Lines(), "\n")
	want := `phone.mov: QuickTime / MOV, 61.50 s (1:01.500), 111.6 MB, 15220 kb/s
  #0 video hevc (Main) 1920x1080, 29.97 fps, yuv420p, rotated -90° (players turn it), 15000 kb/s
  #1 audio aac (LC), 48000 Hz, stereo, 192 kb/s, lang fra
  #2 cover mjpeg 300x300`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if v := info.Video(); v == nil || v.Codec != "hevc" {
		t.Errorf("Video() = %+v", v)
	}
	if _, err := parseProbe([]byte(`{"streams":[],"format":{}}`), "x"); err == nil {
		t.Error("empty probe: want an error")
	}
}

func TestFileArg(t *testing.T) {
	for _, p := range []string{"-i.mp4", "a:b.mp4", "http://x"} {
		if got := fileArg(p); !strings.HasPrefix(got, "file:") || strings.HasPrefix(got, "file:-") {
			t.Errorf("fileArg(%q) = %q", p, got)
		}
	}
}

// ffmpeg reads the path of a picture as a pattern, unless it is told not to. Only its picture
// formats know that option.
func TestInputArgs(t *testing.T) {
	none := []string{"-pattern_type", "none"}
	picture, film, unknown := append([]string{"-f", "image2"}, none...), []string{"-f", "mov"}, none
	for _, tt := range []struct {
		path                          string
		probe, picture, film, unknown []string // before -i, by what ffprobe has found
	}{
		{"a.png", nil, nil, nil, nil},
		{"100%.png", nil, nil, nil, nil},
		{"a%s.png", nil, nil, nil, nil},
		{"a%d.mp4", nil, picture, film, unknown},
		{"dir%d/a.MKV", nil, picture, film, unknown},
		{"a%d", nil, picture, film, unknown}, // no picture without an extension
		{"a%d.d/b", nil, picture, film, unknown},
		{"a%d.png", none, picture, film, unknown},
		{"a%03d.JPG", none, picture, film, unknown},
		{"a%%d.png", none, picture, film, unknown},
		{"dir%d/a.png", none, picture, film, unknown},
		{"dir%5d/a.pns", none, picture, film, unknown},
		{"a%*.mpo", none, picture, film, unknown},
		{"a%?.png", none, picture, film, unknown},
		{"a%[.png", none, picture, film, unknown},
		{"d%]/a.png", none, picture, film, unknown},
		{"a%{.png", none, picture, film, unknown},
		{"a%}.png", none, picture, film, unknown},
		{"My%20demo.new", none, picture, film, unknown},
	} {
		file := []string{"-i", fileArg(tt.path)}
		for name, c := range map[string]struct{ got, want []string }{
			"ffprobe":           {probeArgs(tt.path), tt.probe},
			"ffmpeg, a picture": {(&Info{demuxer: "image2"}).InputArgs(tt.path), tt.picture},
			"ffmpeg, a film":    {(&Info{demuxer: "mov,mp4,m4a"}).InputArgs(tt.path), tt.film},
			"ffmpeg, not known": {(&Info{}).InputArgs(tt.path), tt.unknown},
		} {
			if want := slices.Concat(c.want, file); !slices.Equal(c.got, want) {
				t.Errorf("%s, %s: %q, want %q", tt.path, name, c.got, want)
			}
		}
	}
	if got := (&Info{demuxer: "mov", held: true}).InputArgs("a%d.mp4"); got[0] != "-format_whitelist" || !slices.Equal(got[2:], (&Info{demuxer: "mov"}).InputArgs("a%d.mp4")) {
		t.Errorf("for a call that is held: %q", got)
	}
}

// What ffmpeg has here is either in the list or left out on purpose. A name that is new is only
// shown, since it is then not used for a held call.
func TestOneFileFormats(t *testing.T) {
	known := strings.Split(oneFileFormats, ",")
	for _, name := range strings.Fields("hls dash concat imf vobsub mlv avisynth vapoursynth rtp rtsp sap sdp dvdvideo lavfi webm_dash_manifest") {
		if slices.Contains(known, name) {
			t.Errorf("%s is in the list", name)
		}
	}
	ffmpeg, err := findTool(gate.Free(false), exttool.FFmpeg)
	if err != nil {
		t.Skip(err)
	}
	out, err := runTool(t.Context(), gate.Free(false), ffmpeg, time.Minute, json.Valid, "-v", "error", "-demuxers")
	if err != nil {
		t.Fatal(err)
	}
	list, n := regexp.MustCompile(`(?m)^ D[d ]* +(\S+)`).FindAllStringSubmatch(string(out), -1), 0
	for _, m := range list {
		if name, _, _ := strings.Cut(m[1], ","); slices.Contains(known, name) {
			n++
		} else {
			t.Log("not used for a held call:", name)
		}
	}
	if n < 100 {
		t.Errorf("only %d of %d are in the list", n, len(list))
	}
}

// No output that is cut is taken for a whole one. That of the encoders is whole for its use when
// those for video and sound are there.
func TestWhole(t *testing.T) {
	g := gate.Free(false)
	ffmpeg, err1 := findTool(g, exttool.FFmpeg)
	ffprobe, err2 := findTool(g, exttool.FFprobe)
	if err := errors.Join(err1, err2); err != nil {
		t.Skip(err)
	}
	film := t.TempDir() + "/film.mkv"
	used := regexp.MustCompile(`(?m)^ [VA]\S{5} [^=]`)
	for _, tt := range []struct {
		name, tool string
		done       whole
		args       []string
	}{
		{"wholeFile", ffmpeg, wholeFile, []string{"-nostdin", "-v", "error", "-progress", "pipe:1", "-f", "lavfi", "-i", "color=s=32x32:r=25:d=2", "-c:v", "mpeg4", film}},
		{"wholePNG", ffmpeg, wholePNG, []string{"-nostdin", "-v", "error", "-i", film, "-frames:v", "1", "-f", "image2pipe", "-c:v", "png", "pipe:1"}},
		{"wholeTimes", ffprobe, wholeTimes, []string{"-v", "error", "-select_streams", "v:0", "-show_entries", "format=start_time:packet=pts_time", "-of", "csv", film}},
		{"json.Valid", ffprobe, json.Valid, []string{"-v", "error", "-of", "json", "-show_format", "-show_streams", film}},
		{"wholeEncoders", ffmpeg, wholeEncoders, []string{"-hide_banner", "-encoders"}},
	} {
		out, err := runTool(t.Context(), g, tt.tool, time.Minute, tt.done, tt.args...)
		if err != nil || !tt.done(out) {
			t.Errorf("%s is false for all of the output: %v\n%s", tt.name, err, out)
			continue
		}
		end := strings.TrimSpace(string(out))
		for n := range len(end) {
			if !tt.done(out[:n]) || tt.name == "wholeTimes" && strings.Contains(end[:n], "\nformat,") {
				continue
			}
			if all := len(used.FindAll(out, -1)); tt.name != "wholeEncoders" || all < 10 || len(used.FindAll(out[:n], -1)) != all {
				t.Errorf("%s is true for %d of %d bytes", tt.name, n, len(out))
			}
			break
		}
	}
}

// The name of a file is in what ffmpeg says, too, and kx itself never holds it to one file.
func TestRefusal(t *testing.T) {
	held := gate.Settings{}.Hold(t.Context(), t.TempDir(), nil)
	said := "[in#0 @ 0x1] Format not on whitelist '" + oneFileFormats + "'\nError opening input file a.mp4."
	for _, tt := range []struct {
		name string
		g    *gate.Gate
		said string
		want bool
	}{
		{"Refusal_held_returns_error", held, said, true},
		{"Refusal_name_of_a_file_returns_nil", held, "Error opening input file Format not on whitelist 'a.mp4.", false},
		{"Refusal_free_returns_nil", gate.Free(false), said, false},
	} {
		err := Refusal(tt.g, "a.mp4", tt.said)
		var ke *core.Error
		if (err != nil) != tt.want || tt.want && (!errors.As(err, &ke) || ke.Code != core.ExitPrecondition || !errors.Is(err, errNotOneFile)) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

func TestParseTimeHuge(t *testing.T) {
	for _, in := range []string{"99999999999999999999:00", "9999999999:00:00", "1e300", "1e10", "inf", "nan"} {
		if got, err := ParseTime(in); err == nil {
			t.Errorf("ParseTime(%q) = %v", in, got)
		}
	}
}
