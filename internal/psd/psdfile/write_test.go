// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math/rand"
	"strings"
	"testing"
)

// checkPacked: a packed row decodes to itself, and is never much longer.
func checkPacked(t *testing.T, row []byte) {
	t.Helper()
	packed, got := packRow(nil, row), make([]byte, len(row))
	if !unpackRow(packed, got) || !bytes.Equal(got, row) {
		t.Fatalf("%v came back as %v, packed %v", row, got, packed)
	}
	if most := len(row) + len(row)/128 + 1; len(packed) > most {
		t.Fatalf("%d bytes for %d", len(packed), len(row))
	}
	for i := 0; i < len(packed); { // 128 is reserved, and some readers fail on it
		switch n := int(packed[i]); {
		case n == 128:
			t.Fatalf("packet 128 in %v", packed)
		case n < 128:
			i += n + 2
		default:
			i += 2
		}
	}
}

func TestPackRow(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	for _, w := range []int{0, 1, 2, 3, 127, 128, 129, 130, 255, 256, 257, 30000} {
		checkPacked(t, make([]byte, w)) // one run
		noise := make([]byte, w)
		rng.Read(noise)
		checkPacked(t, noise)
	}
	for range 5000 { // runs next to other bytes
		var row []byte
		for range rng.Intn(12) {
			row = append(row, bytes.Repeat([]byte{uint8(rng.Intn(3))}, 1+rng.Intn(4)*rng.Intn(50))...)
		}
		checkPacked(t, row)
	}
}

func FuzzPackRow(f *testing.F) {
	f.Add([]byte{1, 1, 2, 3, 3, 3, 4})
	f.Fuzz(func(t *testing.T, row []byte) { checkPacked(t, row) })
}

// random is a picture with runs, soft edges and transparent pixels, which are
// all black as far as they are at the sides.
func random(rng *rand.Rand, r image.Rectangle) *image.NRGBA {
	m := image.NewNRGBA(r)
	for i := 0; i < len(m.Pix); i += 4 {
		switch rng.Intn(4) {
		case 0:
			rng.Read(m.Pix[i : i+4])
		case 1, 2:
			if i > 0 {
				copy(m.Pix[i:i+4], m.Pix[i-4:i])
			}
		}
	}
	return m
}

// What is written is read back: each layer, and the finished picture.
func TestWriter(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	names := []string{"tail", "", "Œil 目 🦊", strings.Repeat("é", 200), "a\nb"}
	for turn := range 60 {
		canvas := image.Rect(0, 0, 1+rng.Intn(200), 1+rng.Intn(30))
		w, err := NewWriter(canvas.Dx(), canvas.Dy())
		if err != nil {
			t.Fatal(err)
		}
		var in []*image.NRGBA
		for i := range 1 + rng.Intn(5) {
			m := random(rng, canvas)
			if i == 2 {
				clear(m.Pix) // an empty layer
			}
			in = append(in, m)
			if err := w.Add(t.Context(), names[i], m); err != nil {
				t.Fatal(err)
			}
		}
		data, err := w.Finish(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		f, err := Parse(data)
		if err != nil || len(f.Layers) != len(in) {
			t.Fatalf("turn %d: %d layers of %d, %v", turn, len(f.Layers), len(in), err)
		}
		all := map[*Layer]bool{}
		for i, l := range f.Layers {
			all[l] = true
			if l.Name != names[i] || l.Rect != Painted(in[i]) || l.Hidden || l.Opacity != 255 || l.Blend != normal || l.NotDrawn() != nil {
				t.Errorf("turn %d, layer %d: %+v", turn, i, l)
			}
			got, err := f.Merge(t.Context(), map[*Layer]bool{l: true})
			if err != nil {
				t.Fatal(err)
			}
			for k := 0; k < len(got.Pix); k += 4 {
				if a, b := [4]byte(got.Pix[k:]), [4]byte(in[i].Pix[k:]); a != b && (a[3] != 0 || b[3] != 0) {
					t.Fatalf("turn %d, layer %d: %v, want %v at pixel %d", turn, i, a, b, k/4)
				}
			}
		}
		merged, err1 := f.Merge(t.Context(), all)
		stored, err2 := f.Stored()
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
		if n, where := Differ(merged, stored); n > 0 {
			t.Errorf("turn %d: the finished picture differs in %d pixels in %v", turn, n, where)
		}
	}
}

// The bounds of a picture are its place, also over the edges of the canvas.
func TestWriterPlace(t *testing.T) {
	t.Parallel()
	w, err := NewWriter(10, 10)
	if err != nil {
		t.Fatal(err)
	}
	m := random(rand.New(rand.NewSource(2)), image.Rect(-3, 4, 5, 14))
	if err := w.Add(t.Context(), "x", m); err != nil {
		t.Fatal(err)
	}
	data, err := w.Finish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(data)
	if err != nil || f.Layers[0].Rect != Painted(m) {
		t.Errorf("%v, %v", f, err)
	}
}

// finish is a file with one layer, and its layer info.
func finish(t *testing.T, name string, m *image.NRGBA) (data []byte, section, info *reader) {
	t.Helper()
	w, err := NewWriter(9, 9)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(t.Context(), name, m); err != nil {
		t.Fatal(err)
	}
	if data, err = w.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	section = (&reader{b: data[34:]}).sized()
	return data, section, section.sized()
}

// What our own reader does not depend on, but others do: the fields of a
// record, and that lengths are even.
func TestWriterFields(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, short string }{
		{"", "\x00\x00\x00\x00"}, {"a", "\x01a\x00\x00"}, {"tail", "\x04tail\x00\x00\x00"}, {"é🦊", "\x02??\x00"},
		{strings.Repeat("n", 40), "\x1f" + strings.Repeat("n", 31)},
	} {
		for width := range 10 {
			m := image.NewNRGBA(image.Rect(0, 0, width, min(1, width)))
			for i := range m.Pix {
				m.Pix[i] = uint8(40*i + 1)
				if i%4 == 3 { // compresses, so not all channels have the same length
					m.Pix[i] = 200
				}
			}
			_, section, info := finish(t, tt.name, m)
			if len(info.b)%4 != 0 || len(section.b) != 4 {
				t.Errorf("%q, %d pixels: %d bytes of layers, %d after them", tt.name, width, len(info.b), len(section.b))
			}
			if n := int16(info.u16()); n != -1 {
				t.Errorf("layer count %d", n)
			}
			info.take(16 + 2 + 4*6)
			if s := string(info.take(12)); s != "8BIMnorm\xff\x00\x08\x00" {
				t.Errorf("blending %q", s)
			}
			extra := info.sized()
			extra.take(8) // no mask, no blending ranges
			if short := string(extra.take(len(tt.short))); short != tt.short {
				t.Errorf("short name %q, want %q", short, tt.short)
			}
			key, long := string(extra.take(8)), extra.sized()
			if key != "8BIMluni" || len(long.b)%4 != 0 || extra.failed || len(extra.b) != 0 {
				t.Errorf("%q: long name in %q, %d bytes, %d after it", tt.name, key, len(long.b), len(extra.b))
			}
		}
	}
}

// The finished picture is stored as it looks on white, as in Photoshop.
func TestWriterOnWhite(t *testing.T) {
	t.Parallel()
	m := image.NewNRGBA(image.Rect(0, 0, 9, 9))
	for i := 0; i < len(m.Pix); i += 4 {
		copy(m.Pix[i:], []uint8{100, 50, 0, 128})
	}
	data, _, _ := finish(t, "", m)
	var want []byte // 9 times the same in each of 9 rows
	for _, v := range []byte{177, 152, 127, 128} {
		want = append(want, bytes.Repeat([]byte{257 - 9, v}, 9)...)
	}
	if !bytes.HasSuffix(data, want) {
		t.Errorf("stored %v, want %v", data[len(data)-len(want):], want)
	}
}

func TestWriterLimits(t *testing.T) {
	t.Parallel()
	for _, size := range []image.Point{{0, 1}, {1, -1}, {30001, 1}, {30000, 30000}} {
		if _, err := NewWriter(size.X, size.Y); !errors.Is(err, ErrLimit) {
			t.Errorf("%v: %v", size, err)
		}
	}
	w, err := NewWriter(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Finish(t.Context()); err == nil {
		t.Error("wrote a file without layers")
	}
	dot := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	for range maxLayers {
		if err := w.Add(t.Context(), "", dot); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Add(t.Context(), "", dot); !errors.Is(err, ErrLimit) {
		t.Errorf("one layer too many: %v", err)
	}
	for _, full := range []*Writer{{width: 1, height: 1, most: 20}, {width: 1, height: 1, most: maxWritten, work: maxWork}} {
		red := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		copy(red.Pix, []uint8{255, 0, 0, 255})
		if err := full.Add(t.Context(), "", red); !errors.Is(err, ErrLimit) {
			t.Errorf("over a limit: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.Finish(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("went on: %v", err)
	}
}
