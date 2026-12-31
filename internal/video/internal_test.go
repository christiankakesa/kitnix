// SPDX-License-Identifier: Apache-2.0

package video

import (
	"os"
	"slices"
	"strings"
	"testing"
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
// formats know that option, so files of the known others do not get it.
func TestInputArgs(t *testing.T) {
	for p, pattern := range map[string]bool{
		"a.png": false, "a%d.mp4": false, "dir%d/a.MKV": false, "100%.png": false, "a%s.png": false, "a%d": false, "a%d.d/b": false,
		"a%d.png": true, "a%03d.JPG": true, "a%%d.png": true, "dir%d/a.png": true, "dir%5d/a.pns": true, "a%*.mpo": true, "a%d.new": true,
	} {
		args := InputArgs(p)
		if n := len(args); args[n-2] != "-i" || args[n-1] != fileArg(p) {
			t.Errorf("InputArgs(%q) = %q", p, args)
		}
		if got := slices.Equal(args[:len(args)-2], []string{"-pattern_type", "none"}); got != pattern || !got && len(args) != 2 {
			t.Errorf("InputArgs(%q) = %q; want the option: %v", p, args, pattern)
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
