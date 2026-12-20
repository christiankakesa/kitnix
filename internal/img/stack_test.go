// SPDX-License-Identifier: Apache-2.0

package img_test

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

func TestStack(t *testing.T) {
	dir := testutil.Copy(t, "img")
	red, green, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}, color.NRGBA{0, 0, 255, 255}
	for name, p := range map[string]struct {
		w, h int
		c    color.NRGBA
	}{"red.png": {40, 20, red}, "green.png": {20, 30, green}, "blue.png": {40, 20, blue}} {
		m := image.NewNRGBA(image.Rect(0, 0, p.w, p.h))
		draw.Draw(m, m.Bounds(), image.NewUniform(p.c), image.Point{}, draw.Src)
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, m); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "stack_down", Args: []string{"img", "stack", "red.png", "green.png", "blue.png", "-o", "down.png"}},
		{Name: "stack_grid", Args: []string{"img", "stack", "red.png", "green.png", "blue.png", "--cols", "2", "-o", "grid.png"}},
		{Name: "stack_max", Args: []string{"img", "stack", "red.png", "blue.png", "--cols", "9", "--max", "40", "-o", "row.png"}},
		{Name: "stack_mixed_jpeg", Args: []string{"img", "stack", "photo.jpg", "anim.gif", "-o", "mixed.jpg"}},
		{Name: "stack_one", Args: []string{"img", "stack", "red.png", "-o", "x.png"}},
		{Name: "stack_onto_input", Args: []string{"img", "stack", "red.png", "blue.png", "-o", "blue.png"}},
		{Name: "stack_width", Args: []string{"img", "stack", "red.png", "blue.png", "--width", "9", "-o", "x.png"}},
		{Name: "stack_bad_cols", Args: []string{"img", "stack", "red.png", "blue.png", "--cols", "0", "-o", "x.png"}},
		{Name: "stack_not_image", Args: []string{"img", "stack", "red.png", "notes.txt", "-o", "x.png"}},
		{Name: "stack_missing", Args: []string{"img", "stack", "red.png", "nope.png", "-o", "x.png"}},
	}, func(s string) string { return sizeRe.ReplaceAllString(s, "SIZE") })

	clear := color.NRGBA{}
	for _, c := range []struct {
		file string
		w, h int
		at   map[image.Point]color.NRGBA
	}{
		{"down.png", 40, 70, map[image.Point]color.NRGBA{{39, 19}: red, {0, 20}: green, {19, 49}: green, {20, 30}: clear, {0, 50}: blue, {39, 69}: blue}},
		{"grid.png", 60, 50, map[image.Point]color.NRGBA{{39, 19}: red, {40, 0}: green, {59, 29}: green, {0, 25}: clear, {0, 30}: blue, {50, 40}: clear}},
		{"row.png", 40, 10, map[image.Point]color.NRGBA{{0, 0}: red, {19, 9}: red, {20, 0}: blue, {39, 9}: blue}},
	} {
		f, err := os.Open(filepath.Join(dir, c.file))
		if err != nil {
			t.Error(err)
			continue
		}
		m, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Error(err)
			continue
		}
		if s := m.Bounds().Size(); s != image.Pt(c.w, c.h) {
			t.Errorf("%s is %v, want %dx%d", c.file, s, c.w, c.h)
		}
		for p, want := range c.at {
			if got := color.NRGBAModel.Convert(m.At(p.X, p.Y)); got != want {
				t.Errorf("%s at %v = %v, want %v", c.file, p, got, want)
			}
		}
	}
}
