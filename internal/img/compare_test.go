// SPDX-License-Identifier: Apache-2.0

package img_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func writePNG(t *testing.T, path string, m image.Image) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// filled is a picture of one colour with rectangles of others on it.
func filled(w, h int, c color.NRGBA, on map[image.Rectangle]color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, c)
			for r, rc := range on {
				if (image.Point{X: x, Y: y}).In(r) {
					m.SetNRGBA(x, y, rc)
				}
			}
		}
	}
	return m
}

func TestCompareSampleGolden(t *testing.T) {
	dir := testutil.Copy(t, "img")
	grey, blue := color.NRGBA{R: 32, G: 48, B: 64, A: 255}, color.NRGBA{R: 0x16, G: 0x99, B: 0xB6, A: 255}
	near, white := color.NRGBA{R: 0x18, G: 0x99, B: 0xB5, A: 255}, color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	button := image.Rect(10, 5, 30, 15)
	writePNG(t, filepath.Join(dir, "a.png"), filled(60, 40, grey, map[image.Rectangle]color.NRGBA{button: blue}))
	writePNG(t, filepath.Join(dir, "b.png"), filled(60, 40, grey, map[image.Rectangle]color.NRGBA{button: near, image.Rect(50, 30, 51, 31): white}))
	writePNG(t, filepath.Join(dir, "button.png"), filled(24, 14, white, map[image.Rectangle]color.NRGBA{image.Rect(2, 2, 22, 12): near}))
	deep := image.NewNRGBA64(image.Rect(0, 0, 4, 4))
	for i := range deep.Pix {
		deep.Pix[i] = 0xFF
	}
	writePNG(t, filepath.Join(dir, "deep.png"), deep)
	// A black square on a transparent ground that hides white, or black.
	square := map[image.Rectangle]color.NRGBA{image.Rect(2, 2, 8, 8): {A: 255}}
	writePNG(t, filepath.Join(dir, "hides_white.png"), filled(10, 10, color.NRGBA{R: 255, G: 255, B: 255}, square))
	writePNG(t, filepath.Join(dir, "hides_black.png"), filled(10, 10, color.NRGBA{}, square))
	writePNG(t, filepath.Join(dir, "faint.png"), filled(10, 10, color.NRGBA{R: 255, G: 255, B: 255, A: 1}, square))
	writePNG(t, filepath.Join(dir, "white.png"), filled(10, 10, white, nil))
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "compare_hidden_colour", Args: []string{"img", "compare", "hides_white.png", "hides_black.png"}},
		{Name: "compare_white_hides_white", Args: []string{"img", "compare", "white.png", "hides_white.png"}},
		{Name: "compare_white_hides_black", Args: []string{"img", "compare", "white.png", "hides_black.png"}},
		{Name: "compare_faint", Args: []string{"img", "compare", "hides_black.png", "faint.png", "--tolerance", "5"}},
		{Name: "compare_ignore_hidden", Args: []string{"img", "compare", "white.png", "hides_white.png", "--ignore", "#FFFFFF"}},
		{Name: "compare_outside_the_image", Args: []string{"img", "compare", "a.png", "b.png", "--outside", "0,0,99,1"}},
		{Name: "compare_quality_without_out", Args: []string{"img", "compare", "a.png", "b.png", "-q", "50"}},
		{Name: "compare_defaults", Args: []string{"img", "compare", "a.png", "a.png", "--lossless=false", "--force=false", "--cols", "1"}},
		{Name: "compare", Args: []string{"img", "compare", "a.png", "b.png"}},
		{Name: "compare_json", Args: []string{"img", "compare", "a.png", "b.png", "--json"}},
		{Name: "compare_same", Args: []string{"img", "compare", "a.png", "a.png"}},
		{Name: "compare_tolerance", Args: []string{"img", "compare", "a.png", "b.png", "--tolerance", "2", "-o", "diff.png"}},
		{Name: "compare_within_tolerance", Args: []string{"img", "compare", "a.png", "b.png", "--tolerance", "2", "--rect", "10,5,20,10"}},
		{Name: "compare_outside", Args: []string{"img", "compare", "a.png", "b.png", "--outside", "10,5,20,10"}},
		{Name: "compare_at_ignore", Args: []string{"img", "compare", "a.png", "button.png", "--at", "8,3", "--ignore", "#FFFFFF"}},
		{Name: "compare_at_partly_outside", Args: []string{"img", "compare", "a.png", "button.png", "--at=-4,-3", "--rect", "0,0,30,3"}},
		{Name: "compare_alpha", Args: []string{"img", "compare", "alpha.png", "alpha.png", "--at", "10,0"}},
		{Name: "compare_sizes", Args: []string{"img", "compare", "a.png", "button.png"}},
		{Name: "compare_no_overlap", Args: []string{"img", "compare", "a.png", "button.png", "--at", "60,0"}},
		{Name: "compare_nothing_left", Args: []string{"img", "compare", "a.png", "b.png", "--outside", "0,0,60,40"}},
		{Name: "compare_onto_input", Args: []string{"img", "compare", "a.png", "b.png", "-o", "b.png"}},
		{Name: "compare_bad_flag", Args: []string{"img", "compare", "a.png", "b.png", "--max", "3"}},
		{Name: "compare_bad_ignore", Args: []string{"img", "compare", "a.png", "b.png", "--ignore", "white"}},
		{Name: "compare_one", Args: []string{"img", "compare", "a.png"}},
		{Name: "compare_animation", Args: []string{"img", "compare", "anim.gif", "anim.gif"}},
		{Name: "sample", Args: []string{"img", "sample", "a.png", "--at", "0,0", "--at", "12,6", "--rect", "10,5,20,10", "--rect", "0,5,20,10", "--rect", "0,0,60,40=#1699B6"}},
		{Name: "sample_json", Args: []string{"img", "sample", "a.png", "--at", "12,6", "--rect", "0,5,20,10", "--rect", "0,0,60,40=#203040~5", "--json"}},
		{Name: "sample_alpha", Args: []string{"img", "sample", "alpha.png", "--at", "25,25", "--rect", "0,0,50,50", "--rect", "25,25,1,1"}},
		{Name: "sample_whole", Args: []string{"img", "sample", "photo.jpg"}},
		{Name: "sample_deep", Args: []string{"img", "sample", "deep.png"}},
		{Name: "sample_paged", Args: []string{"img", "sample", "a.png", "--at", "0,0", "--at", "1,1", "--at", "2,2", "--limit", "1", "--offset", "1"}},
		{Name: "sample_outside", Args: []string{"img", "sample", "a.png", "--at", "60,0"}},
		{Name: "sample_bad_at", Args: []string{"img", "sample", "a.png", "--at", "12"}},
		{Name: "sample_bad_colour", Args: []string{"img", "sample", "a.png", "--rect", "0,0,5,5=blue"}},
		{Name: "resize_at", Args: []string{"img", "resize", "a.png", "--max", "5", "--at", "1,1", "-o", "x.png"}},
		{Name: "crop_two_rects", Args: []string{"img", "crop", "a.png", "--rect", "0,0,5,5", "--rect", "1,1,5,5", "-o", "x.png"}},
	}, func(s string) string { return sizeRe.ReplaceAllString(s, "SIZE") })

	// The picture has the size of the first image; what differs is red.
	b, err := os.ReadFile(filepath.Join(dir, "diff.png"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	red := 0
	for y := range m.Bounds().Dy() {
		for x := range m.Bounds().Dx() {
			if r, g, _, _ := m.At(x, y).RGBA(); r>>8 == 230 && g == 0 {
				red++
			}
		}
	}
	if m.Bounds() != image.Rect(0, 0, 60, 40) || red != 1 {
		t.Errorf("%v with %d red pixels, want 60x40 with 1", m.Bounds(), red)
	}
}

// Random pictures, places and regions give what a plain loop over the pixels
// gives.
func TestCompareIsRight(t *testing.T) {
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(1))
	picture := func(w, h int) *image.NRGBA {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range m.Pix {
			m.Pix[i] = 99 + uint8(rng.Intn(3))
			if i%4 == 3 {
				m.Pix[i] = []uint8{0, 100, 101, 254, 255}[rng.Intn(5)]
			}
		}
		return m
	}
	for i := range 300 {
		a, b := picture(1+rng.Intn(9), 1+rng.Intn(9)), picture(1+rng.Intn(9), 1+rng.Intn(9))
		writePNG(t, filepath.Join(dir, "a.png"), a)
		writePNG(t, filepath.Join(dir, "b.png"), b)
		at := image.Pt(rng.Intn(9)-4, rng.Intn(9)-4)
		w, h := a.Rect.Dx(), a.Rect.Dy()
		part := func() image.Rectangle {
			x, y := rng.Intn(w), rng.Intn(h)
			return image.Rect(x, y, x+1+rng.Intn(w-x), y+1+rng.Intn(h-y))
		}
		rect, outside, tolerance := part(), part(), rng.Intn(3)
		pixels, differ, ignored, largest, bounds := 0, 0, 0, 0, image.Rectangle{}
		for y := range h {
			for x := range w {
				p := image.Pt(x, y)
				if !p.In(rect) || p.In(outside) || !p.Sub(at).In(b.Rect) {
					continue
				}
				ca, cb := a.NRGBAAt(x, y), b.NRGBAAt(x-at.X, y-at.Y)
				if cb.R == 100 && cb.G == 100 && cb.B == 100 && cb.A > 0 {
					ignored++
					continue
				}
				pixels++
				seen := func(c, alpha uint8) int { return int(math.Round(float64(c) * float64(alpha) / 255)) }
				most := 0
				for _, d := range []int{seen(ca.R, ca.A) - seen(cb.R, cb.A), seen(ca.G, ca.A) - seen(cb.G, cb.A), seen(ca.B, ca.A) - seen(cb.B, cb.A), int(ca.A) - int(cb.A)} {
					most = max(most, d, -d)
				}
				largest = max(largest, most)
				if most > tolerance {
					differ++
					bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		rs := func(r image.Rectangle) string {
			return fmt.Sprintf("%d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
		}
		args := []string{"img", "compare", "a.png", "b.png", fmt.Sprintf("--at=%d,%d", at.X, at.Y), "--rect", rs(rect), "--outside", rs(outside),
			"--ignore", "646464", "--tolerance", fmt.Sprint(tolerance), "--json"}
		o := core.Exec(context.Background(), app.Registry(), args, core.Env{Dir: dir})
		if pixels == 0 {
			if o.Code != core.ExitUsage && o.Code != core.ExitPrecondition {
				t.Fatalf("%d: %v: exit %d with nothing to compare", i, args, o.Code)
			}
			continue
		}
		var got struct {
			Data struct {
				Pixels, Differ, Ignored int
				Bounds                  []int
				Largest                 struct{ R, G, B, A int }
			}
		}
		if err := json.Unmarshal([]byte(o.Stdout), &got); err != nil {
			t.Fatalf("%d: %v: %v\n%s%s", i, args, err, o.Stdout, o.Stderr)
		}
		d := got.Data
		box := strings.Trim(strings.ReplaceAll(fmt.Sprint(d.Bounds), " ", ","), "[]")
		if differ == 0 {
			bounds, box = image.Rectangle{}, "0,0,0,0"
		}
		if d.Pixels != pixels || d.Differ != differ || d.Ignored != ignored || max(d.Largest.R, d.Largest.G, d.Largest.B, d.Largest.A) != largest ||
			box != rs(bounds) || (o.Code == core.ExitNoMatch) != (differ > 0) {
			t.Fatalf("%d: %v: got %+v, exit %d; want %d pixels, %d differ, %d ignored, largest %d, in %v", i, args, d, o.Code, pixels, differ, ignored, largest, bounds)
		}
	}
}
