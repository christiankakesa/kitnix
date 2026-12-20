// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/christiankakesa/kitnix/internal/exttool"
)

func needFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err := exttool.Find(exttool.FFmpeg)
	if err != nil {
		if os.Getenv("KX_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg required here (KX_REQUIRE_FFMPEG=1)")
		}
		t.Skip("ffmpeg not installed")
	}
	return ff
}

func ffDecode(t *testing.T, ff, p string, rate, ch int) []float32 {
	t.Helper()
	out, err := exec.Command(ff, "-v", "error", "-i", p, "-f", "f32le", "-ar", strconv.Itoa(rate), "-ac", strconv.Itoa(ch), "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	f := make([]float32, len(out)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(out[4*i:]))
	}
	return f
}

func kxDecode(t *testing.T, p string) (*Source, []float32) {
	t.Helper()
	s, err := Open(context.Background(), p, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, readAll(t, s)
}

// TestAgainstFFmpeg keeps the README's accuracy claims tested: kx's
// decoders give ffmpeg's length and samples, and loudness matches ebur128.
func TestAgainstFFmpeg(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	gen := func(name string, args ...string) string {
		p := filepath.Join(dir, name)
		a := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-f", "lavfi", "-i",
			"aevalsrc='0.4*sin(2*PI*220*t)*sin(2*PI*1.3*t)+0.2*sin(2*PI*1760*t)|0.3*sin(2*PI*330*t)':s=44100:d=4"}, args...)
		if out, err := exec.Command(ff, append(a, p)...).CombinedOutput(); err != nil {
			t.Skipf("this ffmpeg cannot make %s: %s", name, out)
		}
		return p
	}
	for _, c := range []struct {
		name   string
		args   []string
		minSNR float64 // dB against ffmpeg's decode
		exact  bool    // same length as ffmpeg
	}{
		{"pcm.wav", []string{"-c:a", "pcm_s16le"}, math.Inf(1), true},
		{"s24.flac", []string{"-c:a", "flac", "-sample_fmt", "s32"}, math.Inf(1), true},
		{"gapless.mp3", []string{"-c:a", "libmp3lame", "-b:a", "128k"}, 100, true},
		{"noxing.mp3", []string{"-c:a", "libmp3lame", "-b:a", "128k", "-write_xing", "0"}, 0, false},
		{"q4.ogg", []string{"-c:a", "libvorbis", "-q:a", "4"}, 100, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := gen(c.name, c.args...)
			s, got := kxDecode(t, p)
			ref := ffDecode(t, ff, p, s.Rate, s.Channels)
			if c.exact && len(got) != len(ref) {
				t.Errorf("kx decodes %d frames, ffmpeg %d", len(got)/s.Channels, len(ref)/s.Channels)
			}
			if !c.exact {
				// No header: kx estimates the duration and cannot know
				// the encoder delay; report how far it is off.
				t.Logf("no Xing header: kx %d frames (header estimate %d, approx %v), ffmpeg %d",
					len(got)/s.Channels, s.Frames, s.Approx, len(ref)/s.Channels)
				if !s.Approx {
					t.Error("duration without a header should be marked approximate")
				}
				if d := math.Abs(float64(len(got)-len(ref)) / float64(s.Channels*s.Rate)); d > 0.1 {
					t.Errorf("length off by %.3f s", d)
				}
				return
			}
			var sig, noise float64
			for i := range min(len(got), len(ref)) {
				d := float64(got[i] - ref[i])
				sig += float64(ref[i]) * float64(ref[i])
				noise += d * d
			}
			if snr := 10 * math.Log10(sig/noise); snr < c.minSNR {
				t.Errorf("SNR %.1f dB against ffmpeg, want >= %.0f", snr, c.minSNR)
			}
		})
	}
	t.Run("loudness", func(t *testing.T) {
		p := gen("loud.wav", "-c:a", "pcm_s16le")
		s, err := Open(context.Background(), p, p)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		a, err := Analyze(context.Background(), s, Options{Loudness: true})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command(ff, "-hide_banner", "-nostats", "-i", p, "-af", "ebur128", "-f", "null", "-").CombinedOutput()
		m := regexp.MustCompile(`I:\s+(-?[\d.]+) LUFS`).FindAllStringSubmatch(string(out), -1)
		if len(m) == 0 {
			t.Skip("no ebur128 summary from this ffmpeg")
		}
		want, _ := strconv.ParseFloat(m[len(m)-1][1], 64)
		if math.Abs(a.LUFS-want) > 0.051 { // ffmpeg prints one decimal
			t.Errorf("kx %.2f LUFS, ffmpeg %s", a.LUFS, fmt.Sprint(want))
		}
	})
}
