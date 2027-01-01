// SPDX-License-Identifier: Apache-2.0

package psd_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/psdtest"
	"github.com/christiankakesa/kitnix/internal/testutil"
)

var (
	red   = color.NRGBA{255, 0, 0, 255}
	green = color.NRGBA{0, 255, 0, 255}
	blue  = color.NRGBA{0, 0, 255, 255}
	grey  = color.NRGBA{128, 128, 128, 255}
	white = color.NRGBA{255, 255, 255, 255}
)

func fill(x, y, w, h int, c color.NRGBA) *image.NRGBA {
	return psdtest.Fill(image.Rect(x, y, x+w, y+h), c)
}

// samples writes the files of the tests to a folder.
func samples(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	figure := []psdtest.Layer{
		{Name: "Sketch", Image: fill(0, 0, 40, 30, white), Hidden: true},
		{Name: "Body", Group: []psdtest.Layer{
			{Name: "Paint Layer 1", Image: fill(10, 10, 8, 8, red)},
			{Name: "Paint Layer 1", Image: fill(12, 12, 4, 4, green)},
			{Name: "old eye", Image: fill(12, 12, 1, 1, blue), Hidden: true},
			{Name: "", Image: fill(10, 10, 8, 4, grey), Blend: "mul ", Opacity: 153},
		}},
		{Name: "Lights", Hidden: true, Group: []psdtest.Layer{{Name: "ray", Image: fill(0, 0, 2, 2, white)}}},
		{Name: "tail", Image: fill(30, 20, 20, 5, blue)},
		{Name: "nothing"},
	}
	finished := fill(0, 0, 40, 30, color.NRGBA{})
	for y := 10; y < 18; y++ {
		for x := 10; x < 18; x++ {
			c := red
			if x >= 12 && x < 16 && y >= 12 && y < 16 {
				c = green
			}
			if y < 14 { // 60% of a half
				c.R, c.G = uint8(int(c.R)*179/255), uint8(int(c.G)*179/255)
			}
			finished.SetNRGBA(x, y, c)
		}
	}
	for y := 20; y < 25; y++ {
		for x := 30; x < 40; x++ {
			finished.SetNRGBA(x, y, blue)
		}
	}
	special := []psdtest.Layer{
		{Name: "base", Image: fill(0, 0, 40, 30, grey)},
		{Name: "glow", Image: fill(5, 5, 4, 4, red), Blocks: []psdtest.Block{{Key: "lfx2"}}},
		{Name: "shade", Image: fill(5, 5, 4, 4, blue), Clipped: true, Blend: "lum "},
		{Name: "levels", Blocks: []psdtest.Block{{Key: "levl"}}},
		{Name: "line\nbreak ", Blocks: []psdtest.Block{{Key: "lfx2"}}, Hidden: true},
		{Name: "away", Image: fill(40, 0, 4, 4, red), Blocks: []psdtest.Block{{Key: "iOpa", Data: []byte{51, 0, 0, 0}}}},
	}
	glow := fill(0, 0, 40, 30, grey)
	glow.SetNRGBA(20, 20, white)
	many := make([]psdtest.Layer, 30)
	for i := range many {
		many[i] = psdtest.Layer{Name: "dot", Image: fill(i, 0, 1, 1, red), Hidden: i%2 == 1}
	}
	for name, data := range map[string][]byte{
		"figure.psd":   psdtest.File(40, 30, figure, finished),
		"special.psd":  psdtest.File(40, 30, special, glow),
		"flat.psd":     psdtest.File(40, 30, nil, finished),
		"blank.psd":    psdtest.File(40, 30, figure, fill(0, 0, 40, 30, white)),
		"rig.psd":      psdtest.File(40, 30, rig(), nil),
		"guide.txt":    []byte("# back first\nparts tail head\ntail 3 4,13 10,13\nhead 2 25,13 # the nose\n"),
		"tail.txt":     []byte("parts tail\ntail 3 4,13\n"),
		"crossing.txt": []byte("parts tail head\ntail 3 4,13 28,13\nhead 2 25,9 25,17\nhead 1 39,29\n"),
		"unmarked.txt": []byte("parts tail head ear\ntail 3 4,13\nhead 2 0,0\n"),
		"bad.txt":      []byte("parts tail head\ntail 3 4,13\nhaed 2 25,13\n"),
		"wide.psd":     psdtest.File(17000, 1, []psdtest.Layer{{Name: "line", Image: fill(0, 0, 17000, 1, red)}}, nil),
		"many.psd":     psdtest.File(40, 30, many, nil),
		"cut.psd":      psdtest.File(40, 30, figure, finished)[:700],
		"deep.psd":     psdtest.Header(1, 3, 40, 30, 16, 3),
		"note.txt":     []byte("not a picture\n"),
		"taken.png":    []byte("something\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marks := fill(0, 0, 40, 30, color.NRGBA{})
	paint := func(m *image.NRGBA, x, y, w, h int, c color.NRGBA) {
		for i := range w * h {
			m.SetNRGBA(x+i%w, y+i/w, c)
		}
	}
	paint(marks, 3, 12, 3, 3, blue)
	paint(marks, 24, 10, 6, 6, color.NRGBA{255, 0, 255, 255})
	paint(marks, 23, 9, 8, 1, color.NRGBA{255, 0, 255, 120}) // a soft edge is no mark
	eye := fill(0, 0, 40, 30, color.NRGBA{0, 0, 0, 255})     // light on dark
	paint(eye, 22, 9, 2, 2, white)
	ear := fill(0, 0, 40, 30, color.NRGBA{}) // painted on nothing
	paint(ear, 23, 8, 2, 2, color.NRGBA{0, 0, 0, 255})
	// The other forms that a PNG can have.
	greys, deep := image.NewGray(eye.Rect), image.NewNRGBA64(eye.Rect)
	coloured := image.NewPaletted(eye.Rect, color.Palette{color.NRGBA{}, red, color.NRGBA{0, 0, 255, 99}})
	for i := range greys.Pix {
		x, y := i%40, i/40
		greys.Pix[i], coloured.Pix[i] = uint8(i), uint8(i/7%3)
		deep.SetNRGBA64(x, y, color.NRGBA64{uint16(i * 50), uint16(x * 1000), uint16(y * 2000), uint16(i * 54)})
	}
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]image.Image{
		"photo.png": finished, "guide.png": marks, "eye.png": eye, "ear.png": ear, "small.png": fill(0, 0, 9, 9, red),
		"grey.png": greys, "deep.png": deep, "palette.png": coloured, "nothing.png": fill(0, 0, 40, 30, color.NRGBA{}), "a/eye.png": eye,
	} {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(png.Encode(f, m), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// rig is a tail, 2 to 16 across, that meets a head, 17 to 32 across, in a dark
// line of two pixels. A speck lies apart.
func rig() []psdtest.Layer {
	return []psdtest.Layer{
		{Name: "body", Image: fill(2, 8, 30, 10, grey)},
		{Name: "line", Image: fill(16, 8, 2, 10, color.NRGBA{0, 0, 0, 255})},
		{Name: "speck", Image: fill(36, 2, 2, 1, color.NRGBA{9, 8, 7, 40})},
	}
}

func TestGolden(t *testing.T) {
	dir := samples(t)
	for name, data := range map[string][]byte{
		// Takes longer than a tick of the clock on Windows, about 16 ms.
		"large.psd": psdtest.File(4000, 4000, []psdtest.Layer{{Name: "x", Image: fill(0, 0, 4000, 4000, red)}}, nil),
		"huge.psd":  psdtest.File(6000, 6000, []psdtest.Layer{{Name: "x", Image: fill(0, 0, 9, 9, red)}}, nil),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var large bytes.Buffer
	if err := errors.Join(png.Encode(&large, fill(0, 0, 4000, 4000, red)), os.WriteFile(filepath.Join(dir, "large.png"), large.Bytes(), 0o600)); err != nil {
		t.Fatal(err)
	}
	testutil.RunGolden(t, app.Registry(), dir, []testutil.Case{
		{Name: "help", Args: []string{"help", "psd"}},
		{Name: "info", Args: []string{"psd", "info", "figure.psd"}},
		{Name: "info_page", Args: []string{"psd", "info", "figure.psd", "--limit", "3", "--offset", "2"}},
		{Name: "info_json", Args: []string{"psd", "info", "special.psd", "--json"}},
		{Name: "info_special", Args: []string{"psd", "info", "special.psd"}},
		{Name: "info_flat", Args: []string{"psd", "info", "flat.psd"}},
		{Name: "info_16_bit", Args: []string{"psd", "info", "deep.psd"}},
		{Name: "info_cut_off", Args: []string{"psd", "info", "cut.psd"}},
		{Name: "info_missing", Args: []string{"psd", "info", "gone.psd"}},
		{Name: "info_text", Args: []string{"psd", "info", "note.txt"}},
		{Name: "info_png", Args: []string{"psd", "info", "photo.png"}},
		{Name: "info_flag", Args: []string{"psd", "info", "figure.psd", "-o", "x.png"}},
		{Name: "export", Args: []string{"psd", "export", "figure.psd", "-o", "all.png"}},
		{Name: "export_crop", Args: []string{"psd", "export", "figure.psd", "--layers", "11", "--crop", "-o", "tail.png"}},
		{Name: "export_group", Args: []string{"psd", "export", "figure.psd", "--layers", "2", "-o", "body.webp"}},
		{Name: "export_range", Args: []string{"psd", "export", "figure.psd", "--layers", "1,5:11", "-o", "range.png"}},
		{Name: "export_json", Args: []string{"psd", "export", "figure.psd", "--layers", "3", "--layers", "11", "--crop", "-o", "two.png", "--json"}},
		{Name: "export_special", Args: []string{"psd", "export", "special.psd", "-o", "special.png"}},
		{Name: "export_flat", Args: []string{"psd", "export", "flat.psd", "-o", "flat.png"}},
		{Name: "export_flat_layers", Args: []string{"psd", "export", "flat.psd", "--layers", "1", "-o", "flat2.png"}},
		{Name: "export_many", Args: []string{"psd", "export", "many.psd", "-o", "many.png"}},
		{Name: "export_nothing", Args: []string{"psd", "export", "figure.psd", "--layers", "12", "-o", "none.png"}},
		{Name: "export_bad_layers", Args: []string{"psd", "export", "figure.psd", "--layers", "Body", "-o", "none.png"}},
		{Name: "export_no_such_layer", Args: []string{"psd", "export", "figure.psd", "--layers", "9:44", "-o", "none.png"}},
		{Name: "export_reversed", Args: []string{"psd", "export", "figure.psd", "--layers", "5:3", "-o", "none.png"}},
		{Name: "export_hidden", Args: []string{"psd", "export", "figure.psd", "--layers", "8:9", "-o", "none.png"}},
		{Name: "export_blended", Args: []string{"psd", "export", "figure.psd", "--layers", "6", "-o", "shade.jpg"}},
		{Name: "export_blank", Args: []string{"psd", "export", "blank.psd", "-o", "blank.png"}},
		{Name: "export_wide", Args: []string{"psd", "export", "wide.psd", "-o", "wide.webp"}},
		{Name: "export_timeout", Args: []string{"psd", "export", "large.psd", "-o", "late.png", "--timeout", "1ns"}},
		{Name: "export_no_out", Args: []string{"psd", "export", "figure.psd"}},
		{Name: "export_bad_out", Args: []string{"psd", "export", "figure.psd", "-o", "all.psd"}},
		{Name: "export_gif", Args: []string{"psd", "export", "figure.psd", "-o", "all.gif"}},
		{Name: "info_timeout", Args: []string{"psd", "info", "figure.psd", "-t", "5s"}},
		{Name: "export_exists", Args: []string{"psd", "export", "figure.psd", "-o", "taken.png"}},
		{Name: "export_force", Args: []string{"psd", "export", "figure.psd", "-o", "taken.png", "--force"}},
		{Name: "cut_text", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "parts"}},
		{Name: "cut_again", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "parts"}},
		{Name: "cut_picture", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.png", "--part", "tail=#0000FF", "--part", "head=#ff00ff", "--part", "eye=eye.png", "-o", "parts", "--force", "--json"}},
		{Name: "cut_picture_notes", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.png", "--part", "tail=#0000FF", "--part", "eye=eye.png", "--part", "ear=ear.png", "-o", "parts", "--force"}},
		{Name: "cut_preview", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "--preview", "look.png"}},
		{Name: "cut_preview_rect", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "--preview", "close.png", "--rect", "10,5,20,20"}},
		{Name: "cut_layers", Args: []string{"psd", "cut", "rig.psd", "--layers", "1", "--guide", "tail.txt", "-o", "one"}},
		{Name: "cut_crossing", Args: []string{"psd", "cut", "rig.psd", "--guide", "crossing.txt", "--preview", "x.png"}},
		{Name: "cut_unmarked", Args: []string{"psd", "cut", "rig.psd", "--guide", "unmarked.txt", "-o", "two"}},
		{Name: "cut_bad_text", Args: []string{"psd", "cut", "rig.psd", "--guide", "bad.txt", "-o", "two"}},
		{Name: "cut_bad_colour", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.png", "--part", "tail=#0000FE", "-o", "two"}},
		{Name: "cut_bad_name", Args: []string{"psd", "cut", "rig.psd", "--part", "../tail=eye.png", "-o", "two"}},
		{Name: "cut_same_name", Args: []string{"psd", "cut", "rig.psd", "--part", "tail=eye.png", "--part", "Tail=eye.png", "-o", "two"}},
		{Name: "cut_same_colour", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.png", "--part", "a=#0000FF", "--part", "b=#0000ff", "-o", "two"}},
		{Name: "cut_colour_without_picture", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "--part", "tail=#0000FF", "-o", "two"}},
		{Name: "cut_part_not_listed", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "--part", "ear=ear.png", "-o", "two"}},
		{Name: "cut_guide_size", Args: []string{"psd", "cut", "rig.psd", "--guide", "small.png", "--part", "a=#FF0000", "-o", "two"}},
		{Name: "cut_no_guide", Args: []string{"psd", "cut", "rig.psd", "-o", "two"}},
		{Name: "cut_no_out", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt"}},
		{Name: "cut_out_is_a_file", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "note.txt"}},
		{Name: "cut_rect_without_preview", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "two", "--rect", "0,0,9,9"}},
		{Name: "cut_rect_outside", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "--preview", "y.png", "--rect", "30,0,20,9"}},
		{Name: "cut_missing_guide", Args: []string{"psd", "cut", "rig.psd", "--guide", "gone.txt", "-o", "two"}},
		{Name: "cut_crop", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "two", "--crop"}},
		{Name: "cut_timeout", Args: []string{"psd", "cut", "large.psd", "--guide", "guide.txt", "-o", "two", "-t", "1ns"}},
		{Name: "write", Args: []string{"psd", "write", "new.psd", "grey.png", "ear.png", "eye.png"}},
		{Name: "write_read_back", Args: []string{"psd", "info", "new.psd"}},
		{Name: "write_export", Args: []string{"psd", "export", "new.psd", "-o", "new.png"}},
		{Name: "write_again", Args: []string{"psd", "write", "new.psd", "eye.png"}},
		{Name: "write_json", Args: []string{"psd", "write", "new.psd", "nothing.png", "deep.png", "a/eye.png", "eye.png", "--force", "--json"}},
		{Name: "write_notes", Args: []string{"psd", "write", "new.psd", "nothing.png", "deep.png", "a/eye.png", "eye.png", "--force"}},
		{Name: "write_limit", Args: []string{"psd", "write", "new.psd", "nothing.png", "deep.png", "a/eye.png", "eye.png", "--force", "--limit", "2"}},
		{Name: "write_limit_json", Args: []string{"psd", "write", "new.psd", "a/eye.png", "eye.png", "--force", "--limit", "1", "--json"}},
		{Name: "write_other_size", Args: []string{"psd", "write", "two.psd", "eye.png", "small.png"}},
		{Name: "write_picture_first", Args: []string{"psd", "write", "eye.png", "ear.png"}},
		{Name: "write_no_picture", Args: []string{"psd", "write", "two.psd"}},
		{Name: "write_out", Args: []string{"psd", "write", "eye.png", "ear.png", "-o", "two.psd"}},
		{Name: "write_a_psd", Args: []string{"psd", "write", "two.psd", "rig.psd"}},
		{Name: "write_missing", Args: []string{"psd", "write", "two.psd", "eye.png", "gone.png"}},
		{Name: "write_timeout", Args: []string{"psd", "write", "two.psd", "large.png", "-t", "1ns"}},
		{Name: "info_two_files", Args: []string{"psd", "info", "rig.psd", "figure.psd"}},
		{Name: "export_two_files", Args: []string{"psd", "export", "rig.psd", "figure.psd", "-o", "two.png"}},
		{Name: "cut_two_files", Args: []string{"psd", "cut", "rig.psd", "figure.psd", "--guide", "guide.txt", "-o", "two"}},
		{Name: "cut_too_large", Args: []string{"psd", "cut", "huge.psd", "--guide", "guide.txt", "-o", "two"}},
		{Name: "cut_over_its_mask", Args: []string{"psd", "cut", "rig.psd", "--part", "eye=eye.png", "-o", ".", "--force"}},
		{Name: "cut_preview_is_a_part", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "parts", "--preview", "parts/head.png", "--force"}},
		{Name: "cut_preview_beside_the_parts", Args: []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "three", "--preview", "three/look.png"}},
		{Name: "export_guide", Args: []string{"psd", "export", "rig.psd", "--guide", "guide.txt", "-o", "two.png"}},
		{Name: "unknown_action", Args: []string{"psd", "split", "figure.psd"}},
		{Name: "img_info", Args: []string{"img", "info", "figure.psd"}},
		{Name: "img_info_two", Args: []string{"img", "info", "figure.psd", "photo.png"}},
		{Name: "img_resize", Args: []string{"img", "resize", "figure.psd", "--max", "9", "-o", "x.png"}},
		{Name: "read", Args: []string{"read", "flat.psd"}},
	}, nil)
}

// The pictures themselves: which layers they hold, and where.
func TestExportPixels(t *testing.T) {
	dir := samples(t)
	clear := color.NRGBA{}
	for _, tt := range []struct {
		args []string
		at   map[image.Point]color.NRGBA
	}{
		{nil, map[image.Point]color.NRGBA{{X: 0, Y: 0}: clear, {X: 10, Y: 17}: red, {X: 13, Y: 15}: green, {X: 12, Y: 12}: {0, 179, 0, 255}, {X: 39, Y: 24}: blue}},
		{[]string{"--layers", "3"}, map[image.Point]color.NRGBA{{X: 10, Y: 10}: red, {X: 13, Y: 13}: red, {X: 35, Y: 22}: clear}},
		{[]string{"--layers", "3,5"}, map[image.Point]color.NRGBA{{X: 10, Y: 10}: red, {X: 12, Y: 12}: blue}},               // 5 is hidden, but named
		{[]string{"--layers", "3:5"}, map[image.Point]color.NRGBA{{X: 10, Y: 10}: red, {X: 12, Y: 12}: green}},              // in a range it is not
		{[]string{"--layers", "2:3"}, map[image.Point]color.NRGBA{{X: 10, Y: 10}: red, {X: 12, Y: 12}: red}},                // the group adds nothing to a range
		{[]string{"--layers", "7:11"}, map[image.Point]color.NRGBA{{X: 10, Y: 17}: clear, {X: 35, Y: 22}: blue}},            // nor does its upper end
		{[]string{"--layers", "8"}, map[image.Point]color.NRGBA{{X: 1, Y: 1}: white, {X: 10, Y: 10}: clear}},                // a hidden group
		{[]string{"--layers", "7"}, map[image.Point]color.NRGBA{{X: 1, Y: 1}: clear, {X: 10, Y: 17}: red}},                  // the upper end of the group 2
		{[]string{"--layers", "11", "--crop"}, map[image.Point]color.NRGBA{{X: 0, Y: 0}: blue, {X: 9, Y: 4}: blue}},         // cut at the edge
		{[]string{"--layers", "6"}, map[image.Point]color.NRGBA{{X: 10, Y: 10}: {128, 128, 128, 153}, {X: 9, Y: 9}: clear}}, // nothing below to multiply
	} {
		args := append([]string{"psd", "export", "figure.psd", "-o", "out.png", "--force"}, tt.args...)
		if o := testutil.Exec(t, app.Registry(), dir, args...); o.Code != core.ExitOK {
			t.Fatalf("%q: exit %d: %s", args, o.Code, o.Stderr)
		}
		f, err := os.Open(filepath.Join(dir, "out.png"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		for p, want := range tt.at {
			if got := color.NRGBAModel.Convert(m.At(p.X, p.Y)); got != want {
				t.Errorf("%q: %v at %v, want %v", tt.args, got, p, want)
			}
		}
	}
}

func readPNG(t *testing.T, path string) *image.NRGBA {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewNRGBA(m.Bounds())
	for y := range m.Bounds().Dy() {
		for x := range m.Bounds().Dx() {
			out.Set(x, y, m.At(x, y))
		}
	}
	return out
}

// The parts, laid together, are what export makes of the same layers, and no
// pixel is in two of them. The line between two parts goes to the front one.
func TestCutPixels(t *testing.T) {
	dir := samples(t)
	run := func(args ...string) {
		t.Helper()
		if o := testutil.Exec(t, app.Registry(), dir, append([]string{"psd"}, args...)...); o.Code != core.ExitOK {
			t.Fatalf("%q: exit %d: %s", args, o.Code, o.Stderr)
		}
	}
	run("export", "rig.psd", "-o", "whole.png")
	whole := readPNG(t, filepath.Join(dir, "whole.png"))
	for _, tt := range []struct {
		order string
		edge  int // the first column of the head
	}{{"tail head", 16}, {"head tail", 18}} {
		guide := "parts " + tt.order + "\ntail 3 4,13 10,13\nhead 2 25,13\n"
		if err := os.WriteFile(filepath.Join(dir, "order.txt"), []byte(guide), 0o600); err != nil {
			t.Fatal(err)
		}
		run("cut", "rig.psd", "--guide", "order.txt", "-o", "cut", "--force")
		tail, head := readPNG(t, filepath.Join(dir, "cut", "tail.png")), readPNG(t, filepath.Join(dir, "cut", "head.png"))
		for y := range 30 {
			for x := range 40 {
				a, b, want := tail.NRGBAAt(x, y), head.NRGBAAt(x, y), whole.NRGBAAt(x, y)
				if a.A > 0 && b.A > 0 {
					t.Fatalf("%s: %d,%d is in both parts", tt.order, x, y)
				}
				if a != want && b != want {
					t.Fatalf("%s: %d,%d is %v and %v, want %v", tt.order, x, y, a, b, want)
				}
				if want.A > 0 && (b.A > 0) != (x >= tt.edge) {
					t.Fatalf("%s: %d,%d is in the wrong part", tt.order, x, y)
				}
			}
		}
	}
}

// If one file cannot be written, none is, and what is read is never replaced.
func TestCutAllOrNone(t *testing.T) {
	t.Parallel()
	cut := func(more ...string) []string {
		return append([]string{"psd", "cut", "rig.psd", "--guide", "guide.txt"}, more...)
	}
	for _, tt := range []struct {
		name  string
		setup func(dir string) error
		args  []string
		code  int
	}{
		{"Cut_folder_in_the_way", func(dir string) error {
			return errors.Join(os.MkdirAll(filepath.Join(dir, "p", "head.png"), 0o755), os.WriteFile(filepath.Join(dir, "p", "tail.png"), []byte("old"), 0o600))
		}, cut("-o", "p", "--force"), core.ExitNotFound},
		{"Cut_parent_is_a_file", nil, cut("-o", "guide.txt/p"), core.ExitNotFound},
		{"Cut_preview_that_cannot_be_written", nil, cut("-o", "p", "--preview", "guide.txt/look.png"), core.ExitNotFound},
		{"Cut_preview_is_a_part_by_another_path", nil, cut("-o", "p", "--preview", "./q/../p/head.png"), core.ExitUsage},
		{"Cut_preview_is_a_part_by_a_link", func(dir string) error {
			return errors.Join(os.Mkdir(filepath.Join(dir, "p"), 0o755), os.Symlink("p", filepath.Join(dir, "q")))
		}, cut("-o", "p", "--preview", "q/head.png"), core.ExitUsage},
		{"Cut_preview_is_a_link_to_the_psd", func(dir string) error {
			return os.Symlink("rig.psd", filepath.Join(dir, "look.png"))
		}, cut("--preview", "look.png", "--force"), core.ExitUsage},
		{"Cut_part_is_the_psd", func(dir string) error {
			return errors.Join(os.Mkdir(filepath.Join(dir, "p"), 0o755), os.Link(filepath.Join(dir, "rig.psd"), filepath.Join(dir, "p", "head.png")))
		}, cut("-o", "p", "--force"), core.ExitUsage},
		{"Cut_part_is_a_link_to_nothing", func(dir string) error {
			return errors.Join(os.Mkdir(filepath.Join(dir, "p"), 0o755), os.Symlink("gone", filepath.Join(dir, "p", "head.png")))
		}, cut("-o", "p"), core.ExitUsage},
		{"Cut_two_masks_for_a_part", nil, cut("--part", "head=eye.png", "--part", "head=ear.png", "-o", "p"), core.ExitUsage},
		{"Write_over_a_picture", func(dir string) error {
			return os.Symlink("eye.png", filepath.Join(dir, "new.psd"))
		}, []string{"psd", "write", "new.psd", "ear.png", "eye.png", "--force"}, core.ExitUsage},
		{"Write_over_a_folder", func(dir string) error { return os.Mkdir(filepath.Join(dir, "new.psd"), 0o755) },
			[]string{"psd", "write", "new.psd", "eye.png", "--force"}, core.ExitNotFound},
		{"Write_in_a_file", nil, []string{"psd", "write", "note.txt/new.psd", "eye.png"}, core.ExitNotFound},
		{"Export_over_the_psd", func(dir string) error {
			return os.Symlink("rig.psd", filepath.Join(dir, "look.png"))
		}, []string{"psd", "export", "rig.psd", "-o", "look.png", "--force"}, core.ExitUsage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := samples(t)
			if tt.setup != nil {
				if err := tt.setup(dir); err != nil {
					t.Skipf("no links here: %v", err)
				}
			}
			before := snapshot(t, dir)
			o := testutil.Exec(t, app.Registry(), dir, tt.args...)
			if o.Code != tt.code {
				t.Errorf("exit %d, want %d: %v", o.Code, tt.code, o)
			}
			if after := snapshot(t, dir); !maps.Equal(before, after) {
				t.Errorf("the folder changed: %d files, now %d", len(before), len(after))
			}
		})
	}
}

// Each picture is a layer that looks the same, and the parts of a painting
// give the painting again.
func TestWritePixels(t *testing.T) {
	t.Parallel()
	dir := samples(t)
	run := func(args ...string) string {
		t.Helper()
		o := testutil.Exec(t, app.Registry(), dir, append([]string{"psd"}, args...)...)
		if o.Code != core.ExitOK {
			t.Fatalf("%v: %+v", args, o)
		}
		return o.Stdout
	}
	same := func(a, b *image.NRGBA) bool {
		for i := 0; i < len(a.Pix); i += 4 {
			if p, q := [4]byte(a.Pix[i:]), [4]byte(b.Pix[i:]); p != q && (p[3] != 0 || q[3] != 0) {
				return false
			}
		}
		return a.Rect == b.Rect
	}
	names := []string{"grey.png", "palette.png", "deep.png", "guide.png"}
	run(append([]string{"write", "forms.psd"}, names...)...)
	for i, name := range names {
		out := fmt.Sprintf("layer%d.png", i)
		run("export", "forms.psd", "--layers", fmt.Sprint(i+1), "-o", out)
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		want, _, err := img.Decode(data, name)
		if err != nil {
			t.Fatal(err)
		}
		if !same(readPNG(t, filepath.Join(dir, out)), want) {
			t.Errorf("%s came back different", name)
		}
	}

	run("cut", "rig.psd", "--guide", "guide.txt", "-o", "parts")
	run("write", "parts.psd", "parts/tail.png", "parts/head.png")
	run("export", "rig.psd", "-o", "before.png")
	if said := run("export", "parts.psd", "-o", "after.png"); strings.Contains(said, "note:") {
		t.Errorf("the finished picture is not as merged:\n%s", said)
	}
	if !same(readPNG(t, filepath.Join(dir, "before.png")), readPNG(t, filepath.Join(dir, "after.png"))) {
		t.Error("the parts do not give the painting")
	}
}

// snapshot is every file under dir with its content, and every folder and link.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			out[p] = d.Type().String()
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A written file keeps its permissions, and a link stays a link.
func TestCutReplaces(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("permissions and links are different there")
	}
	dir := samples(t)
	real, link := filepath.Join(dir, "real.png"), filepath.Join(dir, "p", "head.png")
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "p"), 0o755), os.WriteFile(real, []byte("old"), 0o600), os.Symlink("../real.png", link)); err != nil {
		t.Fatal(err)
	}
	args := []string{"psd", "cut", "rig.psd", "--guide", "guide.txt", "-o", "p", "--force"}
	check := func(context.Context, *gate.Gate) error { return nil }
	o := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: dir, Check: check})
	if b, err := os.ReadFile(real); o.Code != core.ExitPrecondition || !strings.Contains(o.Stderr, "p/head.png: not among") || err != nil || string(b) != "old" {
		t.Errorf("a call that is held to the folder: exit %d, %s; %q, %v", o.Code, o.Stderr, b, err)
	}
	if o := core.Exec(t.Context(), app.Registry(), args, core.Env{Dir: dir}); o.Code != core.ExitOK {
		t.Fatalf("exit %d: %v", o.Code, o)
	}
	l, err1 := os.Lstat(link)
	r, err2 := os.Stat(real)
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	if l.Mode()&fs.ModeSymlink == 0 || r.Mode().Perm() != 0o600 || r.Size() < 60 {
		t.Errorf("link %v, file %v with %d bytes", l.Mode(), r.Mode(), r.Size())
	}
}

// A small guide with endless work ends at the time limit.
func TestCutKeepsItsTime(t *testing.T) {
	t.Parallel()
	dir := samples(t)
	var b strings.Builder
	b.WriteString("parts tail head\nhead 900")
	for i := range 20000 {
		fmt.Fprintf(&b, " %d,%d", i%2*40, i%30)
	}
	b.WriteString("\ntail 3 4,13")
	if err := os.WriteFile(filepath.Join(dir, "long.txt"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	o := testutil.Exec(t, app.Registry(), dir, "psd", "cut", "rig.psd", "--guide", "long.txt", "--preview", "long.png", "--rect", "0,0,39,29", "-t", "300ms")
	if took := time.Since(start); o.Code != core.ExitTimeout || took > 5*time.Second {
		t.Errorf("exit %d after %v: %+v", o.Code, took, o)
	}
}
