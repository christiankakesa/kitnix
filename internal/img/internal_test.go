// SPDX-License-Identifier: Apache-2.0

package img

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func runImg(t *testing.T, dir string, args ...string) core.Outcome {
	t.Helper()
	return core.Exec(context.Background(), core.NewRegistry(Command()), args, core.Env{Dir: dir, Mode: core.ModeCLI})
}

// Still WebP is lossy by default (alpha kept) and lossless on request.
func TestWebPStill(t *testing.T) {
	dir := testutil.Copy(t, "img")
	for _, c := range []struct {
		args     []string
		detail   string
		lossless bool
	}{
		{[]string{"-q", "60"}, "lossy quality 60", false},
		{[]string{"--lossless"}, "lossless", true},
	} {
		args := append([]string{"img", "convert", "alpha.png", "-o", "a.webp", "--force"}, c.args...)
		o := runImg(t, dir, args...)
		if o.Code != 0 || !strings.Contains(o.Stdout, c.detail) {
			t.Fatalf("%v: code %d\n%s%s", c.args, o.Code, o.Stdout, o.Stderr)
		}
		b, err := os.ReadFile(filepath.Join(dir, "a.webp"))
		if err != nil {
			t.Fatal(err)
		}
		inf, err := Probe(b, "a.webp")
		if err != nil || *inf.Lossless != c.lossless || !inf.Alpha || inf.Width != 50 {
			t.Fatalf("%v: probe %+v %v", c.args, inf, err)
		}
		m, err := load(b, inf)
		if err != nil {
			t.Fatal(err)
		}
		if c.lossless {
			src, _ := os.ReadFile(filepath.Join(dir, "alpha.png"))
			si, _ := Probe(src, "alpha.png")
			sp, _ := load(src, si)
			want, err := sp.first()
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.first()
			if err != nil {
				t.Fatal(err)
			}
			a, b := toNRGBA(want), toNRGBA(got)
			for i := 0; i < len(a.Pix); i += 4 {
				if a.Pix[i+3] != b.Pix[i+3] || (a.Pix[i+3] != 0 && string(a.Pix[i:i+4]) != string(b.Pix[i:i+4])) {
					t.Fatalf("lossless WebP differs at pixel %d", i/4)
				}
			}
		}
	}
}

func TestOrientation(t *testing.T) {
	for o := 1; o <= 8; o++ {
		src := toNRGBA(applyOrientation(gradientForTest(3, 2), 1))
		got := applyOrientation(src, o).Bounds()
		w, h := 3, 2
		if swapsAxes(o) {
			w, h = 2, 3
		}
		if got.Dx() != w || got.Dy() != h {
			t.Errorf("orientation %d: %v", o, got)
		}
	}
	// Orientation 6 (90° CW): the stored top-left pixel ends up top-right.
	src := gradientForTest(3, 2)
	got := applyOrientation(src, 6)
	if got.At(1, 0) != src.At(0, 0) {
		t.Errorf("orientation 6 moved the top-left pixel wrongly")
	}
}

func gradientForTest(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, color.NRGBA{uint8(x * 80), uint8(y * 80), 0, 255})
		}
	}
	return m
}

// Animated output with transparency: frame 2 must not show frame 1 through
// its transparent pixels, and a play-once source stays play-once.
func TestAnimatedTransparency(t *testing.T) {
	dir := testutil.Copy(t, "img")
	o := runImg(t, dir, "img", "resize", "ghost.gif", "--scale", "2", "-o", "g.gif")
	if o.Code != 0 {
		t.Fatalf("gif: %s%s", o.Stdout, o.Stderr)
	}
	b, err := os.ReadFile(filepath.Join(dir, "g.gif"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	p, err := load(b, &Info{Path: "g.gif", Format: "GIF"})
	if err != nil {
		t.Fatal(err)
	}
	fr := frames(p)
	if len(fr) != 2 || p.loop != -1 || g.LoopCount != -1 {
		t.Fatalf("%d frames, loop %d", len(fr), p.loop)
	}
	f2 := fr[1]
	if _, _, _, a := f2.At(9, 9).RGBA(); a != 0 {
		t.Errorf("GIF frame 2 shows frame 1's square (alpha %d)", a)
	}
	if r, _, _, a := f2.At(29, 9).RGBA(); a == 0 || r < 0xc000 {
		t.Errorf("GIF frame 2 lost its own square")
	}

	o = runImg(t, dir, "img", "convert", "ghost.gif", "-o", "g.webp")
	if o.Code != 0 {
		t.Fatalf("webp: %s%s", o.Stdout, o.Stderr)
	}
	b, err = os.ReadFile(filepath.Join(dir, "g.webp"))
	if err != nil {
		t.Fatal(err)
	}
	inf, err := Probe(b, "g.webp")
	if err != nil || inf.Frames != 2 || inf.Loop != "once" {
		t.Fatalf("probe %+v %v", inf, err)
	}
	// ANMF payload: X, Y, W-1, H-1, duration (3 bytes each), then flags whose
	// bit 0 is "dispose to background".
	for i, n := 0, 0; ; n++ {
		j := bytes.Index(b[i:], []byte("ANMF"))
		if j < 0 {
			if n != 2 {
				t.Errorf("%d ANMF chunks", n)
			}
			break
		}
		i += j
		if b[i+8+15]&1 != 1 {
			t.Errorf("WebP frame %d is not disposed to background", n+1)
		}
		i += 4
	}
}

func frames(p *picture) []image.Image {
	var out []image.Image
	_ = p.each(func(_ int, m image.Image) error { out = append(out, m); return nil })
	return out
}

// GIF → GIF without resampling is exact, frame by frame, with deltas.
func TestGIFDeltaRoundTrip(t *testing.T) {
	dir := testutil.Copy(t, "img")
	if o := runImg(t, dir, "img", "convert", "anim.gif", "-o", "c.gif"); o.Code != 0 {
		t.Fatalf("%s%s", o.Stdout, o.Stderr)
	}
	src, _ := os.ReadFile(filepath.Join(dir, "anim.gif"))
	out, _ := os.ReadFile(filepath.Join(dir, "c.gif"))
	a, err1 := load(src, &Info{Path: "a", Format: "GIF"})
	b, err2 := load(out, &Info{Path: "b", Format: "GIF"})
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if len(out) >= len(src)*2 {
		t.Errorf("output %d bytes vs source %d: deltas not used?", len(out), len(src))
	}
	fa, fb := frames(a), frames(b)
	if len(fa) != len(fb) {
		t.Fatalf("%d frames vs %d", len(fa), len(fb))
	}
	for i := range fa {
		if !bytes.Equal(toNRGBA(fa[i]).Pix, toNRGBA(fb[i]).Pix) {
			t.Errorf("frame %d differs", i+1)
		}
	}
}

// Identical consecutive frames are merged, keeping the total duration.
func TestGIFMergesUnchangedFrames(t *testing.T) {
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := range 4 {
		f := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
		if i >= 2 {
			f.SetColorIndex(3, 3, 1)
		}
		g.Image = append(g.Image, f)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "d.gif"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	o := runImg(t, dir, "img", "convert", "d.gif", "-o", "e.gif")
	if o.Code != 0 || !strings.Contains(o.Stdout, "2 frames") || !strings.Contains(o.Stdout, "2 unchanged frames merged") {
		t.Fatalf("%s%s", o.Stdout, o.Stderr)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "e.gif"))
	inf, err := Probe(b, "e.gif")
	if err != nil || inf.Frames != 2 || inf.DurationMs != 400 {
		t.Fatalf("%+v %v", inf, err)
	}
}
