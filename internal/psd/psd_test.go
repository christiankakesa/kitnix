// SPDX-License-Identifier: Apache-2.0

package psd_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/christiankakesa/kitnix/internal/app"
	"github.com/christiankakesa/kitnix/internal/core"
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
		"figure.psd":  psdtest.File(40, 30, figure, finished),
		"special.psd": psdtest.File(40, 30, special, glow),
		"flat.psd":    psdtest.File(40, 30, nil, finished),
		"blank.psd":   psdtest.File(40, 30, figure, fill(0, 0, 40, 30, white)),
		// Takes longer than a tick of the clock on Windows, about 16 ms.
		"large.psd": psdtest.File(6000, 6000, []psdtest.Layer{{Name: "x", Image: fill(0, 0, 6000, 6000, red)}}, nil),
		"wide.psd":  psdtest.File(17000, 1, []psdtest.Layer{{Name: "line", Image: fill(0, 0, 17000, 1, red)}}, nil),
		"many.psd":  psdtest.File(40, 30, many, nil),
		"cut.psd":   psdtest.File(40, 30, figure, finished)[:700],
		"deep.psd":  psdtest.Header(1, 3, 40, 30, 16, 3),
		"note.txt":  []byte("not a picture\n"),
		"taken.png": []byte("something\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Create(filepath.Join(dir, "photo.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, finished); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGolden(t *testing.T) {
	testutil.RunGolden(t, app.Registry(), samples(t), []testutil.Case{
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
		{Name: "unknown_action", Args: []string{"psd", "cut", "figure.psd"}},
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
