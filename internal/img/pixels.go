// SPDX-License-Identifier: Apache-2.0

package img

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// pixels reads an image row by row as 8-bit RGBA, not premultiplied, whatever
// the image holds.
type pixels struct {
	m      image.Image
	min    image.Point
	w, h   int
	opaque bool
	info   *Info
	notes  []string
}

// open decodes the first frame of an image as a viewer would show it.
func open(in *core.Input, src string) (*pixels, error) {
	data, err := fsx.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	return decode(data, src)
}

func decode(data []byte, src string) (*pixels, error) {
	info, err := Probe(data, src)
	if err != nil {
		return nil, unreadable(src, data, err)
	}
	pic, err := load(data, info)
	if err != nil {
		return nil, err
	}
	m, err := pic.first()
	if err != nil {
		return nil, err
	}
	b := m.Bounds()
	p := &pixels{m: m, min: b.Min, w: b.Dx(), h: b.Dy(), opaque: opaque(m), info: info}
	notes := pic.notes
	if n := pic.count(); n > 1 {
		notes = append(notes, fmt.Sprintf("first frame only (of %d)", n))
	}
	switch m.(type) {
	case *image.Gray16, *image.RGBA64, *image.NRGBA64:
		notes = append(notes, "16 bits per channel, read as 8")
	}
	for _, n := range notes {
		p.notes = append(p.notes, filepath.ToSlash(src)+": "+n)
	}
	return p, nil
}

// row reads the pixels of row y from x on into dst, 4 bytes for each.
func (p *pixels) row(x, y int, dst []uint8) {
	n := len(dst) / 4
	x, y = p.min.X+x, p.min.Y+y
	if m, ok := p.m.(*image.NRGBA); ok {
		copy(dst, m.Pix[m.PixOffset(x, y):])
		return
	}
	if p.opaque { // premultiplied is the same, and draw is fast
		strip := &image.RGBA{Pix: dst, Stride: len(dst), Rect: image.Rect(0, 0, n, 1)}
		draw.Draw(strip, strip.Rect, p.m, image.Pt(x, y), draw.Src)
		return
	}
	for i := range n {
		c := color.NRGBAModel.Convert(p.m.At(x+i, y)).(color.NRGBA)
		dst[4*i], dst[4*i+1], dst[4*i+2], dst[4*i+3] = c.R, c.G, c.B, c.A
	}
}

// parsePoint reads x,y. A place for another image may be negative.
func parsePoint(s string) (image.Point, error) {
	xs, ys, ok := strings.Cut(s, ",")
	x, errX := strconv.Atoi(strings.TrimSpace(xs))
	y, errY := strconv.Atoi(strings.TrimSpace(ys))
	const far = 1 << 30
	if !ok || errX != nil || errY != nil || max(x, y) > far || min(x, y) < -far {
		return image.Point{}, core.UsageErr("x,y in displayed pixels, e.g. 645,490", "bad --at %q", s)
	}
	return image.Pt(x, y), nil
}

// asked reports whether a flag is given and says something: some clients fill
// in every flag with its default.
func asked(in *core.Input, f core.Flag) bool {
	switch {
	case !in.IsSet(f.Name):
		return false
	case f.Kind == core.Bool:
		return in.Bool(f.Name)
	case f.Kind == core.Int && f.Default != "":
		return strconv.Itoa(in.Int(f.Name)) != f.Default
	default:
		return true
	}
}

// takes checks that an action gets no flag it would ignore.
func takes(in *core.Input, action string, flags ...string) error {
next:
	for _, f := range in.Cmd.Flags {
		if !asked(in, f) {
			continue
		}
		for _, ok := range flags {
			if f.Name == ok {
				continue next
			}
		}
		return core.UsageErr(action+" takes --"+strings.Join(flags, ", --"), "%s does not take --%s", action, f.Name)
	}
	return nil
}

func rectList(r image.Rectangle) []int { return []int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()} }

func rectText(r image.Rectangle) string {
	return fmt.Sprintf("%d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
}

// Decode decodes the first frame of an image, as a viewer would show it, for
// other packages. src is its name, for the errors and for the notes, which say
// what was lost.
func Decode(data []byte, src string) (*image.NRGBA, []string, error) {
	p, err := decode(data, src)
	if err != nil {
		return nil, nil, err
	}
	m := image.NewNRGBA(image.Rect(0, 0, p.w, p.h))
	for y := range p.h {
		p.row(0, y, m.Pix[y*m.Stride:(y+1)*m.Stride])
	}
	return m, p.notes, nil
}
