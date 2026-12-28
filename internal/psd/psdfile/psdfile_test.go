// SPDX-License-Identifier: Apache-2.0

package psdfile_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
	"github.com/christiankakesa/kitnix/internal/psd/psdtest"
)

func box(x, y, w, h int) image.Rectangle { return image.Rect(x, y, x+w, y+h) }

func parse(t *testing.T, data []byte) *psdfile.File {
	t.Helper()
	f, err := psdfile.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// all has every layer of a file.
func all(f *psdfile.File) map[*psdfile.Layer]bool {
	m := map[*psdfile.Layer]bool{}
	f.Walk(func(l *psdfile.Layer, _ int) { m[l] = true })
	return m
}

func merge(t *testing.T, f *psdfile.File) *image.NRGBA {
	t.Helper()
	m, err := f.Merge(t.Context(), all(f))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The format package can move to a module of its own: it needs nothing else.
func TestImportsStandardLibraryOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 4 {
		t.Fatalf("%d files: %v", len(files), err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if first, _, _ := strings.Cut(strings.Trim(i.Path.Value, `"`), "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s", name, i.Path.Value)
			}
		}
	}
}

func TestParse(t *testing.T) {
	dot := psdtest.Fill(box(1, 2, 3, 4), color.NRGBA{1, 2, 3, 255})
	f := parse(t, psdtest.File(20, 10, []psdtest.Layer{
		{Name: "back", Image: dot},
		{Name: "outer", Blend: "pass", Group: []psdtest.Layer{
			{Name: "Élan 雷", Image: dot, Hidden: true, Opacity: 128, Blend: "mul "},
			{Name: "inner", Hidden: true, Group: []psdtest.Layer{{Name: "empty"}}},
		}},
		{Name: "levels", Clipped: true, Blocks: []psdtest.Block{{Key: "levl"}}},
		{Name: "glow", Image: dot, Blocks: []psdtest.Block{{Key: "odd1", Data: []byte{1, 2, 3}}, {Key: "lfx2", Data: []byte{0, 0}}}},
		{Name: "shape", Image: dot, Blocks: []psdtest.Block{{Key: "SoCo"}, {Key: "vmsk"}}},
		{Name: "fill", Blocks: []psdtest.Block{{Key: "SoCo"}, {Key: "vmsk"}}},
	}, nil))
	var got []string
	f.Walk(func(l *psdfile.Layer, depth int) {
		got = append(got, fmt.Sprintf("%d-%d %s%s kind %d %v hidden %v %d %s effects %v clipped %v vector %v rule %q",
			l.Number, l.Last, strings.Repeat(".", depth), l.Name, l.Kind, l.Rect, l.Hidden, l.Opacity, l.Blend, l.Effects, l.Clipped, l.VectorMask, l.Rule))
	})
	want := []string{
		`1-1 back kind 0 (1,2)-(4,6) hidden false 255 normal effects false clipped false vector false rule ""`,
		`2-7 outer kind 1 (0,0)-(0,0) hidden false 255 pass through effects false clipped false vector false rule ""`,
		`3-3 .Élan 雷 kind 0 (1,2)-(4,6) hidden true 128 multiply effects false clipped false vector false rule ""`,
		`4-6 .inner kind 1 (0,0)-(0,0) hidden true 255 normal effects false clipped false vector false rule ""`,
		`5-5 ..empty kind 0 (0,0)-(0,0) hidden false 255 normal effects false clipped false vector false rule ""`,
		`8-8 levels kind 2 (0,0)-(0,0) hidden false 255 normal effects false clipped true vector false rule "levels"`,
		`9-9 glow kind 0 (1,2)-(4,6) hidden false 255 normal effects true clipped false vector false rule ""`,
		`10-10 shape kind 0 (1,2)-(4,6) hidden false 255 normal effects false clipped false vector false rule ""`,
		`11-11 fill kind 2 (0,0)-(0,0) hidden false 255 normal effects false clipped false vector true rule "solid colour"`,
	}
	if g, w := strings.Join(got, "\n"), strings.Join(want, "\n"); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}

// The expected colours are worked out by hand, from below 100,150,200 and
// above 50,200,250.
func TestMergeBlendModes(t *testing.T) {
	below, above := color.NRGBA{100, 150, 200, 255}, color.NRGBA{50, 200, 250, 255}
	for _, tt := range []struct {
		blend   string
		opacity uint8
		want    color.NRGBA
	}{
		{"norm", 255, above},
		{"norm", 51, color.NRGBA{90, 160, 210, 255}},  // a fifth of the way
		{"mul ", 255, color.NRGBA{20, 118, 196, 255}}, // 100*50/255 = 19.6
		{"mul ", 51, color.NRGBA{84, 144, 199, 255}},
		{"scrn", 255, color.NRGBA{130, 232, 254, 255}}, // 150-19.6
		{"over", 255, color.NRGBA{39, 210, 253, 255}},  // 2*19.6; 255-2*105*55/255
		{"div ", 255, color.NRGBA{124, 255, 255, 255}}, // 100/(1-50/255)
		{"hue ", 255, above},                           // not known: normal
	} {
		f := parse(t, psdtest.File(4, 4, []psdtest.Layer{
			{Name: "below", Image: psdtest.Fill(box(0, 0, 4, 4), below)},
			{Name: "above", Image: psdtest.Fill(box(0, 0, 4, 4), above), Blend: tt.blend, Opacity: tt.opacity},
		}, nil))
		got := merge(t, f).NRGBAAt(2, 2)
		if n, _ := psdfile.Differ(psdtest.Fill(box(0, 0, 1, 1), got), psdtest.Fill(box(0, 0, 1, 1), tt.want)); n > 0 {
			t.Errorf("%s at %d: %v, want %v", tt.blend, tt.opacity, got, tt.want)
		}
	}
}

// A multiply layer in a group acts on what is below the group only if the
// group is passed through.
func TestMergeGroups(t *testing.T) {
	grey, half := color.NRGBA{200, 200, 200, 255}, color.NRGBA{128, 128, 128, 255}
	for _, tt := range []struct {
		blend   string
		opacity uint8
		want    uint8
	}{
		{"norm", 255, 128}, {"pass", 255, 100}, {"mul ", 255, 100},
		{"norm", 128, 164}, {"pass", 128, 150}, // half of the way from 200
	} {
		f := parse(t, psdtest.File(4, 4, []psdtest.Layer{
			{Name: "below", Image: psdtest.Fill(box(0, 0, 4, 4), grey)},
			{Name: "group", Blend: tt.blend, Opacity: tt.opacity, Group: []psdtest.Layer{
				{Name: "shade", Image: psdtest.Fill(box(1, 1, 2, 2), half), Blend: "mul "},
			}},
		}, nil))
		m := merge(t, f)
		if got := m.NRGBAAt(1, 1); max(got.R, tt.want)-min(got.R, tt.want) > 1 || got.A != 255 {
			t.Errorf("%s at %d: %v, want %d", tt.blend, tt.opacity, got, tt.want)
		}
		if got := m.NRGBAAt(0, 0); got != grey {
			t.Errorf("%s at %d: beside the group %v", tt.blend, tt.opacity, got)
		}
	}
}

// Opacities that leave next to nothing do not turn into black.
func TestMergeFaintGroups(t *testing.T) {
	white := psdtest.Fill(box(0, 0, 2, 2), color.NRGBA{255, 255, 255, 255})
	faint := []psdtest.Layer{{Name: "x", Image: white}}
	for i := range 40 {
		faint = []psdtest.Layer{{Name: "g", Opacity: 1, Blend: []string{"mul ", "norm"}[i%2], Group: faint}}
	}
	m := merge(t, parse(t, psdtest.File(2, 2, append([]psdtest.Layer{{Name: "below", Image: white}}, faint...), nil)))
	if got := m.NRGBAAt(1, 1); got != (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("got %v", got)
	}
}

// What a file claims does not decide how much memory is used.
func TestHostileSizes(t *testing.T) {
	long := parse(t, psdtest.File(2, 2, []psdtest.Layer{{Name: strings.Repeat("\u0001", 1<<20)}}, nil))
	if n := len([]rune(long.Layers[0].Name)); n > 1001 {
		t.Errorf("a name of %d characters", n)
	}
	// A million rows, of which the canvas shows two.
	tall := psdtest.File(1, 2, []psdtest.Layer{{Name: "x", Image: psdtest.Fill(box(0, 0, 1, 1<<20), color.NRGBA{1, 2, 3, 255})}}, nil)
	f := parse(t, tall)
	draw := all(f)
	if used := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := f.Merge(b.Context(), draw); err != nil {
				b.Fatal(err)
			}
		}
	}).AllocedBytesPerOp(); used > int64(len(tall)/4) {
		t.Errorf("%d bytes used for a file of %d", used, len(tall))
	}
	// A layer from the lowest number to the highest.
	wide := psdtest.File(2, 2, []psdtest.Layer{{Name: "x", Image: psdtest.Fill(box(3, 5, 7, 11), color.NRGBA{1, 2, 3, 255})}}, nil)
	at := bytes.Index(wide, []byte{0, 0, 0, 5, 0, 0, 0, 3, 0, 0, 0, 16, 0, 0, 0, 10})
	copy(wide[at:], "\x80\x00\x00\x00\x80\x00\x00\x00\x7f\xff\xff\xff\x7f\xff\xff\xff")
	if _, err := psdfile.Parse(wide); !errors.Is(err, psdfile.ErrDamaged) {
		t.Errorf("a layer over everything: %v", err)
	}
}

// Merging stops soon after its time is over, also within a row.
func TestMergeStops(t *testing.T) {
	line := psdtest.Fill(box(0, 0, 20000, 1), color.NRGBA{1, 2, 3, 200})
	layers := make([]psdtest.Layer, 8000)
	for i := range layers {
		layers[i] = psdtest.Layer{Name: "x", Image: line}
	}
	f := parse(t, psdtest.File(20000, 1, layers, nil))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := f.Merge(ctx, all(f)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("after %v: %v", time.Since(start), err)
	}
}

func noise(rng *rand.Rand, r image.Rectangle) *image.NRGBA {
	m := image.NewNRGBA(r)
	for i := 0; i < len(m.Pix); i += 4 {
		if i > 0 && rng.Intn(3) > 0 { // runs of the same colour
			copy(m.Pix[i:i+4], m.Pix[i-4:i])
			continue
		}
		rng.Read(m.Pix[i : i+4])
	}
	return m
}

// A single layer comes out as it went in, compressed or not, and cut at the
// edges of the canvas.
func TestMergeOneLayer(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := range 200 {
		w, h := 1+rng.Intn(300), 1+rng.Intn(20)
		in := noise(rng, box(rng.Intn(60)-30, rng.Intn(20)-10, w, h))
		canvas := box(0, 0, 100, 30)
		m := merge(t, parse(t, psdtest.File(100, 30, []psdtest.Layer{{Name: "x", Image: in, Raw: i%2 == 0}}, nil)))
		for y := range 30 {
			for x := range 100 {
				want := color.NRGBA{}
				if p := image.Pt(x, y); p.In(in.Rect) && p.In(canvas) {
					want = in.NRGBAAt(x, y)
				}
				if got := m.NRGBAAt(x, y); got != want && (want.A != 0 || got.A != 0) {
					t.Fatalf("turn %d, layer %v: %v at %d,%d, want %v", i, in.Rect, got, x, y, want)
				}
			}
		}
	}
}

// Only the chosen layers are drawn.
func TestMergeChosen(t *testing.T) {
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	f := parse(t, psdtest.File(4, 1, []psdtest.Layer{
		{Name: "red", Image: psdtest.Fill(box(0, 0, 2, 1), red)}, {Name: "blue", Image: psdtest.Fill(box(1, 0, 2, 1), blue)},
	}, nil))
	m, err := f.Merge(t.Context(), map[*psdfile.Layer]bool{f.Layers[0]: true})
	if err != nil {
		t.Fatal(err)
	}
	if m.NRGBAAt(1, 0) != red || m.NRGBAAt(2, 0) != (color.NRGBA{}) {
		t.Errorf("got %v", m.Pix)
	}
}

func TestStored(t *testing.T) {
	plain := image.NewNRGBA(box(0, 0, 3, 1))
	copy(plain.Pix, []uint8{10, 20, 30, 255, 100, 50, 0, 128, 0, 0, 0, 0})
	white := image.NewNRGBA(plain.Rect) // the same as it looks on white
	copy(white.Pix, []uint8{10, 20, 30, 255, 177, 152, 127, 128, 255, 255, 255, 0})
	for name, in := range map[string]*image.NRGBA{"plain": plain, "on white": white} {
		layer := []psdtest.Layer{{Name: "x", Image: plain}}
		got, err := parse(t, psdtest.File(3, 1, layer, in)).Stored()
		if err != nil {
			t.Fatal(err)
		}
		if n, where := psdfile.Differ(got, plain); n > 0 {
			t.Errorf("%s: %v differs at %v", name, got.Pix, where)
		}
	}
}

func TestDiffer(t *testing.T) {
	a, b := psdtest.Fill(box(0, 0, 9, 9), color.NRGBA{100, 100, 100, 255}), psdtest.Fill(box(0, 0, 9, 9), color.NRGBA{103, 97, 100, 255})
	if n, _ := psdfile.Differ(a, b); n != 0 {
		t.Errorf("rounding counts: %d", n)
	}
	b.SetNRGBA(2, 3, color.NRGBA{104, 100, 100, 255})
	b.SetNRGBA(7, 5, color.NRGBA{100, 100, 100, 250})
	if n, where := psdfile.Differ(a, b); n != 2 || where != image.Rect(2, 3, 8, 6) {
		t.Errorf("%d in %v", n, where)
	}
	// Nobody sees the colour of a transparent pixel.
	if n, _ := psdfile.Differ(psdtest.Fill(box(0, 0, 1, 1), color.NRGBA{9, 9, 9, 0}), psdtest.Fill(box(0, 0, 1, 1), color.NRGBA{200, 0, 0, 0})); n != 0 {
		t.Error("transparent pixels differ")
	}
}

func TestParseErrors(t *testing.T) {
	ok := psdtest.File(8, 8, []psdtest.Layer{{Name: "x", Image: psdtest.Fill(box(0, 0, 8, 8), color.NRGBA{1, 2, 3, 255})}}, nil)
	deep := []psdtest.Layer{{Name: "x"}}
	for range 101 {
		deep = []psdtest.Layer{{Name: "g", Group: deep}}
	}
	// A marker below a group whose record is missing, and the reverse.
	open := bytes.Replace(psdtest.File(8, 8, []psdtest.Layer{{Name: "g", Group: []psdtest.Layer{}}}, nil), []byte("lsct\x00\x00\x00\x0c\x00\x00\x00\x01"), []byte("lsct\x00\x00\x00\x0c\x00\x00\x00\x03"), 1)
	closed := bytes.Replace(psdtest.File(8, 8, []psdtest.Layer{{Name: "g", Group: []psdtest.Layer{}}}, nil), []byte("lsct\x00\x00\x00\x0c\x00\x00\x00\x03"), []byte("lsct\x00\x00\x00\x0c\x00\x00\x00\x01"), 1)
	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, psdfile.ErrNotPSD},
		{"png", []byte("\x89PNG\r\n\x1a\n"), psdfile.ErrNotPSD},
		{"header only", ok[:20], psdfile.ErrDamaged},
		{"large document", psdtest.Header(2, 3, 8, 8, 8, 3), psdfile.ErrUnsupported},
		{"16 bits", psdtest.Header(1, 3, 8, 8, 16, 3), psdfile.ErrUnsupported},
		{"CMYK", psdtest.Header(1, 4, 8, 8, 8, 4), psdfile.ErrUnsupported},
		{"no canvas", psdtest.Header(1, 3, 0, 8, 8, 3), psdfile.ErrDamaged},
		{"huge canvas", psdtest.Header(1, 3, 30001, 8, 8, 3), psdfile.ErrDamaged},
		{"two channels in RGB", psdtest.Header(1, 2, 8, 8, 8, 3), psdfile.ErrDamaged},
		{"groups too deep", psdtest.File(8, 8, deep, nil), psdfile.ErrLimit},
		{"group not closed", open, psdfile.ErrDamaged},
		{"group not opened", closed, psdfile.ErrDamaged},
	} {
		if _, err := psdfile.Parse(tt.data); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	for n := range ok {
		if _, err := psdfile.Parse(ok[:n]); err == nil {
			t.Errorf("no error for the first %d of %d bytes", n, len(ok))
		}
	}
}

func TestMergeErrors(t *testing.T) {
	image8 := psdtest.Fill(box(0, 0, 8, 8), color.NRGBA{1, 2, 3, 255})
	file := func(raw bool) []byte {
		return psdtest.File(8, 8, []psdtest.Layer{{Name: "x", Image: image8, Raw: raw}}, nil)
	}
	big := file(false)
	binary.BigEndian.PutUint32(big[14:], 30000)
	binary.BigEndian.PutUint32(big[18:], 30000)
	zip := bytes.Replace(file(true), append([]byte{0, 0}, bytes.Repeat([]byte{1}, 64)...), append([]byte{0, 2}, bytes.Repeat([]byte{1}, 64)...), 1)
	badRow := bytes.Replace(file(false), []byte{249, 1}, []byte{250, 1}, 1) // 7 pixels instead of 8
	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{"900 megapixels", big, psdfile.ErrLimit},
		{"ZIP", zip, psdfile.ErrUnsupported},
		{"short row", badRow, psdfile.ErrDamaged},
	} {
		f := parse(t, tt.data)
		if _, err := f.Merge(t.Context(), all(f)); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	if _, err := parse(t, big).Stored(); !errors.Is(err, psdfile.ErrLimit) {
		t.Errorf("Stored: %v", err)
	}
	if _, err := parse(t, file(false)).Stored(); !errors.Is(err, psdfile.ErrDamaged) {
		t.Errorf("no stored picture: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := parse(t, file(false))
	if _, err := f.Merge(ctx, all(f)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
