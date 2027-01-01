// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// wavBytes builds a WAV file by hand: header fields, extra chunks before
// the data, and an explicit data size field.
func wavBytes(tag uint16, ch, rate, bits int, dataSize uint32, extra []byte, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(0)) // RIFF size: ignored by kx
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, tag)
	_ = binary.Write(&b, binary.LittleEndian, uint16(ch))
	_ = binary.Write(&b, binary.LittleEndian, uint32(rate))
	_ = binary.Write(&b, binary.LittleEndian, uint32(rate*ch*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(ch*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.Write(extra)
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, dataSize)
	b.Write(data)
	return b.Bytes()
}

func readAll(t *testing.T, s *Source) []float32 {
	t.Helper()
	var out []float32
	buf := make([]float32, 7*s.Channels) // odd block size on purpose
	for {
		n, err := s.Read(buf)
		out = append(out, buf[:n*s.Channels]...)
		if errors.Is(err, io.EOF) || (n == 0 && err == nil) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func openBytes(t *testing.T, b []byte) (*Source, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.wav")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return Open(context.Background(), gate.Free(false), p, "x.wav")
}

func TestWAVVariants(t *testing.T) {
	pcm16 := []byte{0x00, 0x40, 0x00, 0xC0, 0xFF, 0x7F} // 0.5, -0.5, ~1
	odd := []byte("LIST\x03\x00\x00\x00abc\x00")        // odd size + pad byte
	cases := []struct {
		name   string
		file   []byte
		want   []float32
		frames int64
	}{
		{"s16", wavBytes(1, 1, 8000, 16, 6, nil, pcm16), []float32{0.5, -0.5, 32767.0 / 32768}, 3},
		{"chunk before data", wavBytes(1, 1, 8000, 16, 6, odd, pcm16), []float32{0.5, -0.5, 32767.0 / 32768}, 3},
		{"size 0 (streamed)", wavBytes(1, 1, 8000, 16, 0, nil, pcm16), []float32{0.5, -0.5, 32767.0 / 32768}, 3},
		{"size FFFFFFFF", wavBytes(1, 1, 8000, 16, 0xFFFFFFFF, nil, pcm16), []float32{0.5, -0.5, 32767.0 / 32768}, 3},
		{"size past end", wavBytes(1, 1, 8000, 16, 1000, nil, pcm16), []float32{0.5, -0.5, 32767.0 / 32768}, 3},
		{"u8", wavBytes(1, 1, 8000, 8, 3, nil, []byte{128, 192, 64}), []float32{0, 0.5, -0.5}, 3},
		{"s24", wavBytes(1, 1, 8000, 24, 6, nil, []byte{0, 0, 0x40, 0, 0, 0xC0}), []float32{0.5, -0.5}, 2},
		{"s32", wavBytes(1, 1, 8000, 32, 4, nil, []byte{0, 0, 0, 0x40}), []float32{0.5}, 1},
		{"f32", wavBytes(3, 1, 8000, 32, 4, nil, binary.LittleEndian.AppendUint32(nil, math.Float32bits(0.25))), []float32{0.25}, 1},
		{"f64", wavBytes(3, 1, 8000, 64, 8, nil, binary.LittleEndian.AppendUint64(nil, math.Float64bits(-0.25))), []float32{-0.25}, 1},
		{"trailing half frame", wavBytes(1, 2, 8000, 16, 6, nil, pcm16), []float32{0.5, -0.5}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := openBytes(t, c.file)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if s.Frames != c.frames {
				t.Errorf("frames = %d, want %d", s.Frames, c.frames)
			}
			got := readAll(t, s)
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			for i := range got {
				if math.Abs(float64(got[i]-c.want[i])) > 1e-6 {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
		})
	}
	for name, b := range map[string][]byte{
		"adpcm":   wavBytes(2, 1, 8000, 4, 4, nil, []byte{1, 2, 3, 4}),
		"no data": wavBytes(1, 1, 8000, 16, 0, nil, nil)[:36],
		"0 rate":  wavBytes(1, 1, 0, 16, 2, nil, []byte{0, 0}),
		"12 bits": wavBytes(1, 1, 8000, 12, 2, nil, []byte{0, 0}),
		"0 chans": wavBytes(1, 0, 8000, 16, 2, nil, []byte{0, 0}),
		"garbage": []byte("RIFF\x00\x00\x00\x00WAVEjunk"),
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			if _, err := openBytes(t, b); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestFixturesDecode(t *testing.T) {
	// Every fixture holds the same signal; each decoder must give its
	// length exactly and a -6 dBFS peak.
	dir := filepath.Join("..", "..", "testdata", "audio")
	files, _ := filepath.Glob(filepath.Join(dir, "tone*"))
	if len(files) < 10 {
		t.Fatalf("fixtures missing: %v", files)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			s, err := Open(context.Background(), gate.Free(false), f, f)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			a, err := Analyze(context.Background(), s, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if a.Frames != s.Frames || s.Approx {
				t.Errorf("decoded %d frames, header says %d (approx %v)", a.Frames, s.Frames, s.Approx)
			}
			if math.Abs(a.Seconds-1) > 1e-9 {
				t.Errorf("duration %.6f s, want 1", a.Seconds)
			}
			if math.Abs(a.PeakDB+6.02) > 1 { // lossy codecs overshoot a little
				t.Errorf("peak %.2f dBFS, want about -6", a.PeakDB)
			}
		})
	}
}

func TestLoudnessSine(t *testing.T) {
	// BS.1770: a full-scale 1 kHz sine in one channel reads -3.01 LUFS.
	for _, rate := range []int{8000, 44100, 48000, 96000} {
		n := rate * 3
		data := make([]byte, 2*n)
		for i := range n {
			v := int16(math.Round(32767 * math.Sin(2*math.Pi*1000*float64(i)/float64(rate))))
			binary.LittleEndian.PutUint16(data[2*i:], uint16(v))
		}
		s, err := openBytes(t, wavBytes(1, 1, rate, 16, uint32(len(data)), nil, data))
		if err != nil {
			t.Fatal(err)
		}
		a, err := Analyze(context.Background(), s, Options{Loudness: true})
		_ = s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(a.LUFS+3.01) > 0.05 {
			t.Errorf("%d Hz: %.3f LUFS, want -3.01", rate, a.LUFS)
		}
	}
}

func TestResampler(t *testing.T) {
	// A 1 kHz sine from 48 kHz to 16 kHz keeps its frequency and level;
	// an 11 kHz sine (above the new Nyquist) is removed.
	for _, c := range []struct {
		freq    float64
		wantRMS float64
	}{{1000, math.Sqrt(0.5)}, {11000, 0}} {
		in := make([]float32, 48000)
		for i := range in {
			in[i] = float32(math.Sin(2 * math.Pi * c.freq * float64(i) / 48000))
		}
		r := newResampler(48000, 16000)
		var out []float32
		for i := 0; i < len(in); i += 1000 {
			out = append(out, r.process(in[i:i+1000], false)...)
		}
		out = append(out, r.process(nil, true)...)
		if len(out) != 16000 {
			t.Errorf("%v Hz: %d samples out, want 16000", c.freq, len(out))
		}
		var sum, cross float64
		for i, v := range out[1000:15000] {
			sum += float64(v) * float64(v)
			cross += float64(v) * math.Sin(2*math.Pi*c.freq*float64(i+1000)/16000)
		}
		rms := math.Sqrt(sum / 14000)
		if math.Abs(rms-c.wantRMS) > 0.01 {
			t.Errorf("%v Hz: RMS %.4f, want %.4f", c.freq, rms, c.wantRMS)
		}
		if c.freq == 1000 && cross/14000 < 0.49 { // in phase with the original
			t.Errorf("1 kHz: correlation %.3f, want 0.5", cross/14000)
		}
	}
}

func TestFFT(t *testing.T) {
	x := make([]complex128, 64)
	for i := range x {
		x[i] = complex(math.Cos(2*math.Pi*5*float64(i)/64), 0)
	}
	fft(x)
	for k, v := range x {
		want := 0.0
		if k == 5 || k == 59 {
			want = 32
		}
		if math.Abs(real(v)-want) > 1e-9 || math.Abs(imag(v)) > 1e-9 {
			t.Fatalf("bin %d = %v, want %v", k, v, want)
		}
	}
}

func TestMP3Gapless(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "audio", "tone.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	b = b[mp3Start(b):]
	g, ok := readGapless(b)
	if !ok || !g.lame || g.delay == 0 || g.frames == 0 {
		t.Fatalf("gapless info = %+v, ok %v", g, ok)
	}
	if _, ok := readGapless(b[g.infoSize:]); ok {
		t.Error("an audio frame read as an Info frame")
	}
}

func FuzzOpen(f *testing.F) {
	for _, name := range []string{"tone.wav", "tone.mp3", "tone.flac", "tone.ogg", "tone.opus"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "audio", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:min(len(b), 4096)])
	}
	dir := f.TempDir()
	t := filepath.Join(dir, "in")
	f.Setenv("PATH", "") // no ffmpeg fallback: test kx's own decoders only
	f.Setenv("KX_FFMPEG", "")
	f.Fuzz(func(tt *testing.T, b []byte) {
		if err := os.WriteFile(t, b, 0o644); err != nil {
			tt.Fatal(err)
		}
		start := time.Now()
		defer func() {
			if d := time.Since(start); d > 2*time.Second {
				tt.Fatalf("took %s on %d bytes", d, len(b))
			}
		}()
		s, err := Open(context.Background(), gate.Free(false), t, "in")
		if err != nil {
			return
		}
		defer func() { _ = s.Close() }()
		_, _ = Analyze(context.Background(), s, Options{SilenceMin: 0.1, SilenceDB: -50})
	})
}
