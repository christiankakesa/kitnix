// SPDX-License-Identifier: Apache-2.0

// Command webpfixtures regenerates testdata/libwebp: animated WebP files
// written by libwebp and, for each, libwebp's own decoded frames stacked
// top to bottom in ref_<name>.png. TestAgainstLibwebp compares kx's
// decoder with them, so the references must come from libwebp, never
// from kx.
//
// Development only. It runs libwebp's command-line tools (img2webp,
// cwebp, webpmux, anim_dump, dwebp; Debian and Ubuntu package "webp") as
// subprocesses, from the repository root (`make webp-fixtures`):
//
//	go run ./ci/webpfixtures
//
// The source frames are drawn here with the standard library.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const w, h = 64, 48

var out = filepath.Join("testdata", "libwebp")

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "webpfixtures:", err)
		os.Exit(1)
	}
}

func run() error {
	for _, tool := range []string{"img2webp", "cwebp", "webpmux", "anim_dump", "dwebp"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s not found: install libwebp 1.3.2's tools (Debian/Ubuntu: apt install webp); or run: make webp-fixtures DOCKER=1", tool)
		}
	}
	if _, err := os.Stat(out); err != nil {
		return fmt.Errorf("%w (run from the repository root)", err)
	}
	tmp, err := os.MkdirTemp("", "webpfixtures-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	steps := []func(string) error{lossyAlpha, blend, alphaBlend, stillLossy}
	for _, step := range steps {
		if err := step(tmp); err != nil {
			return err
		}
	}
	for _, name := range []string{"lossy_alpha", "blend_lossy", "blend_lossless", "alpha_blend"} {
		if err := animReference(tmp, name); err != nil {
			return err
		}
	}
	if err := sh("dwebp", filepath.Join(out, "still_lossy.webp"), "-o", filepath.Join(out, "ref_still_lossy.png")); err != nil {
		return err
	}
	fmt.Println("wrote", out)
	return nil
}

// lossyAlpha: lossy frames with an alpha plane, encoder-chosen
// sub-rectangles and dispose, no blending.
func lossyAlpha(tmp string) error {
	args := []string{"-loop", "0", "-kmin", "1", "-kmax", "3", "-lossy", "-q", "70"}
	for i, d := range []int{80, 120, 80, 120, 80, 200} {
		m := canvas(color.NRGBA{})
		ellipse(m, 4+i*8, 8, 20+i*8, 24, color.NRGBA{230, 57, 70, 255})
		rect(m, 40-i*4, 26, 56-i*4, 40, color.NRGBA{42, 157, 143, 160})
		if i%2 == 1 {
			line(m, 0, h-1, w-1, 0, 2, color.NRGBA{29, 53, 87, 255})
		}
		p, err := save(tmp, fmt.Sprintf("la%d.png", i), m)
		if err != nil {
			return err
		}
		args = append(args, "-d", strconv.Itoa(d), p)
	}
	return sh("img2webp", append(args, "-o", filepath.Join(out, "lossy_alpha.webp"))...)
}

// blend: opaque frames, so the encoder blends small changed rectangles
// over the previous canvas and disposes some; lossy and lossless.
func blend(tmp string) error {
	var frames []string
	for i := range 6 {
		m := canvas(color.NRGBA{250, 240, 220, 255})
		for x := 0; x < w; x += 8 {
			rect(m, x, 0, x, h-1, color.NRGBA{200, 190, 170, 255})
		}
		ellipse(m, 4+i*8, 14, 18+i*8, 28, color.NRGBA{230, 57, 70, 255})
		p, err := save(tmp, fmt.Sprintf("bl%d.png", i), m)
		if err != nil {
			return err
		}
		frames = append(frames, "-d", "90", p)
	}
	common := []string{"-kmin", "1", "-kmax", "6", "-min_size"}
	lossy := append(append([]string{"-loop", "2"}, common...), "-lossy", "-q", "75")
	if err := sh("img2webp", append(append(lossy, frames...), "-o", filepath.Join(out, "blend_lossy.webp"))...); err != nil {
		return err
	}
	lossless := append(append([]string{"-loop", "0"}, common...), "-lossless")
	return sh("img2webp", append(append(lossless, frames...), "-o", filepath.Join(out, "blend_lossless.webp"))...)
}

// alphaBlend: libwebp's encoder never blends frames with partial alpha,
// so this one is assembled with webpmux: partially transparent 20x20
// frames blended over a partially transparent background, every other one
// disposed to transparent.
func alphaBlend(tmp string) error {
	bg := canvas(color.NRGBA{40, 90, 200, 128})
	rect(bg, 0, 0, w-1, 10, color.NRGBA{250, 250, 250, 60})
	p, err := save(tmp, "ab_bg.png", bg)
	if err != nil {
		return err
	}
	if err := sh("cwebp", "-quiet", "-lossless", "-exact", p, "-o", p+".webp"); err != nil {
		return err
	}
	// +duration+x+y+dispose then -b (no blending) or +b (blending).
	args := []string{"-frame", p + ".webp", "+70+0+0+0-b"}
	for k := range 5 {
		s := image.NewNRGBA(image.Rect(0, 0, 20, 20))
		ellipse(s, 0, 0, 19, 19, color.NRGBA{230, 57, 70, 128})
		rect(s, 6, 6, 13, 13, color.NRGBA{255, 200, 0, 200})
		s.SetNRGBA(10, 2, color.NRGBA{10, 250, 10, 1})
		fp, err := save(tmp, fmt.Sprintf("ab%d.png", k), s)
		if err != nil {
			return err
		}
		if err := sh("cwebp", "-quiet", "-lossless", "-exact", fp, "-o", fp+".webp"); err != nil {
			return err
		}
		x, y := 4+k*8, (8+k*4)/2*2 // offsets are stored halved: even only
		args = append(args, "-frame", fp+".webp", fmt.Sprintf("+70+%d+%d+%d+b", x, y, k%2))
	}
	args = append(args, "-loop", "0", "-bgcolor", "0,0,0,0", "-o", filepath.Join(out, "alpha_blend.webp"))
	return sh("webpmux", args...)
}

// stillLossy: the lossy still with alpha from the image tests.
func stillLossy(string) error {
	b, err := os.ReadFile(filepath.Join("testdata", "img", "lossy.webp"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "still_lossy.webp"), b, 0o644)
}

// animReference stacks libwebp's decoded canvases into ref_<name>.png.
func animReference(tmp, name string) error {
	dir := filepath.Join(tmp, "dump_"+name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if err := sh("anim_dump", "-folder", dir, "-prefix", "f_", filepath.Join(out, name+".webp")); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "f_*.png"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("anim_dump wrote no frames for %s", name)
	}
	sort.Strings(files)
	strip := image.NewNRGBA(image.Rect(0, 0, w, h*len(files)))
	for i, f := range files {
		m, err := load(f)
		if err != nil {
			return err
		}
		if m.Bounds().Dx() != w || m.Bounds().Dy() != h {
			return fmt.Errorf("%s: frame is %v, want %dx%d", f, m.Bounds(), w, h)
		}
		draw.Draw(strip, image.Rect(0, i*h, w, (i+1)*h), m, m.Bounds().Min, draw.Src)
	}
	_, err = save(out, "ref_"+name+".png", strip)
	return err
}

func canvas(c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
	return m
}

// rect sets the pixels of the inclusive box (x0,y0)-(x1,y1).
func rect(m *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	draw.Draw(m, image.Rect(x0, y0, x1+1, y1+1).Intersect(m.Bounds()), &image.Uniform{c}, image.Point{}, draw.Src)
}

// ellipse sets the pixels whose centers are inside the ellipse inscribed
// in the inclusive box (x0,y0)-(x1,y1).
func ellipse(m *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	cx, cy := float64(x0+x1)/2, float64(y0+y1)/2
	rx, ry := float64(x1-x0+1)/2, float64(y1-y0+1)/2
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
			if dx*dx+dy*dy <= 1 && image.Pt(x, y).In(m.Bounds()) {
				m.SetNRGBA(x, y, c)
			}
		}
	}
}

// line sets the pixels within width/2 of the segment.
func line(m *image.NRGBA, x0, y0, x1, y1 int, width float64, c color.NRGBA) {
	ax, ay, bx, by := float64(x0), float64(y0), float64(x1), float64(y1)
	l2 := (bx-ax)*(bx-ax) + (by-ay)*(by-ay)
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px, py := float64(x), float64(y)
			t := math.Max(0, math.Min(1, ((px-ax)*(bx-ax)+(py-ay)*(by-ay))/l2))
			if math.Hypot(px-(ax+t*(bx-ax)), py-(ay+t*(by-ay))) <= width/2 {
				m.SetNRGBA(x, y, c)
			}
		}
	}
}

func save(dir, name string, m image.Image) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	return p, os.WriteFile(p, buf.Bytes(), 0o644)
}

func load(p string) (image.Image, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return png.Decode(f)
}

func sh(name string, args ...string) error {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &stderr, &stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, stderr.String())
		}
		return err
	}
	return nil
}
