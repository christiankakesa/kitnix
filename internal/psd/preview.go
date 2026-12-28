// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/cut"
)

const (
	enlarged  = 1000 // about the size that a region is enlarged to
	minZoom   = 2    // so that a border does not hide a pixel
	maxZoom   = 40
	rowHeight = 17
	leftEdge  = 36 // for the coordinates of an enlarged region
)

// preview is the painting with each part in its colour, and the names at the
// right. A region, if there is one, is enlarged, with its coordinates and the
// strokes.
func preview(ctx context.Context, m *image.NRGBA, owner []cut.Part, g *guide, region image.Rectangle) (*image.NRGBA, error) {
	view, zoom, at := m.Rect, 1, image.Point{}
	if !region.Empty() {
		view, at = region, image.Pt(leftEdge, rowHeight)
		zoom = max(minZoom, min(maxZoom, enlarged/max(view.Dx(), view.Dy())))
	}
	size := view.Size().Mul(zoom)
	names := 0
	for _, p := range g.parts {
		names = max(names, font.MeasureString(basicfont.Face7x13, p.name).Ceil())
	}
	names += 34
	perColumn := max(20, (at.Y+size.Y)/rowHeight-1)
	columns := (len(g.parts) + perColumn - 1) / perColumn
	w, h := at.X+size.X+columns*names, max(at.Y+size.Y, (min(perColumn, len(g.parts))+1)*rowHeight)
	if img.TooBig(w, h) {
		return nil, core.Errf(core.ExitLimit, "a smaller region with --rect", "a preview of %dx%d is over 100 megapixels", w, h)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Rect, image.NewUniform(color.NRGBA{250, 250, 250, 255}), image.Point{}, draw.Src)

	width := m.Rect.Dx()
	part := func(x, y int) cut.Part {
		if !(image.Point{X: x, Y: y}).In(m.Rect) {
			return 0
		}
		return owner[y*width+x]
	}
	set := func(x, y int, c color.NRGBA) {
		k := out.PixOffset(at.X+x, at.Y+y)
		copy(out.Pix[k:k+4], []uint8{c.R, c.G, c.B, 255})
	}
	for y := range size.Y {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := range size.X {
			px, py := view.Min.X+x/zoom, view.Min.Y+y/zoom
			n := part(px, py)
			c := tint(m.NRGBAAt(px, py), n, g)
			// The border between two parts is a white line, at the edge of
			// the one that is further back.
			if zoom > 1 && n != 0 {
				if (x%zoom == 0 && part(px-1, py) > n) || (x%zoom == zoom-1 && part(px+1, py) > n) ||
					(y%zoom == 0 && part(px, py-1) > n) || (y%zoom == zoom-1 && part(px, py+1) > n) {
					c = color.NRGBA{255, 255, 255, 255}
				}
			}
			set(x, y, c)
		}
	}
	if !region.Empty() {
		drawGrid(out, view, zoom, at)
		// A thin line in the middle of each stroke: dark at its sides.
		inner := image.Rect(0, 0, size.X, size.Y)
		scale := func(p cut.Point) cut.Point {
			half := float64(zoom-1) / 2
			return cut.Point{X: (p.X-float64(view.Min.X))*float64(zoom) + half, Y: (p.Y-float64(view.Min.Y))*float64(zoom) + half}
		}
		for _, s := range g.strokes {
			for _, pass := range []struct {
				r float64
				c color.NRGBA
			}{{2.6, color.NRGBA{0, 0, 0, 255}}, {1.3, g.parts[s.Part-1].colour}} {
				for i := range s.Points {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					cut.Segment(scale(s.Points[max(0, i-1)]), scale(s.Points[i]), pass.r, inner, func(x, y int) { set(x, y, pass.c) })
				}
			}
		}
	}
	for i, p := range g.parts {
		x, y := at.X+size.X+10+i/perColumn*names, i%perColumn*rowHeight+5
		draw.Draw(out, image.Rect(x, y, x+12, y+12), image.NewUniform(p.colour), image.Point{}, draw.Src)
		write(out, x+18, y+11, p.name)
	}
	return out, nil
}

// tint mixes the painting with the colour of its part, so that also its dark
// lines show whose they are.
func tint(c color.NRGBA, n cut.Part, g *guide) color.NRGBA {
	const paper = 235
	if n == 0 {
		return color.NRGBA{paper, paper, paper, 255}
	}
	p := g.parts[n-1].colour
	mix := func(own, part uint8) uint8 {
		v := (int(own)*45 + int(part)*55) / 100
		return uint8((v*int(c.A) + paper*(255-int(c.A))) / 255)
	}
	return color.NRGBA{mix(c.R, p.R), mix(c.G, p.G), mix(c.B, p.B), 255}
}

// drawGrid draws a line at round coordinates, and writes them at the edges.
func drawGrid(out *image.NRGBA, view image.Rectangle, zoom int, at image.Point) {
	step := 1
	for _, s := range []int{1, 2, 5, 10, 20, 50, 100, 200, 500, 1000} {
		if step = s; s*zoom >= 60 {
			break
		}
	}
	line := image.NewUniform(color.NRGBA{0, 0, 0, 70})
	size := view.Size().Mul(zoom)
	for x := (view.Min.X + step - 1) / step * step; x < view.Max.X; x += step {
		k := at.X + (x-view.Min.X)*zoom
		draw.Draw(out, image.Rect(k, at.Y, k+1, at.Y+size.Y), line, image.Point{}, draw.Over)
		write(out, k, at.Y-4, strconv.Itoa(x))
	}
	for y := (view.Min.Y + step - 1) / step * step; y < view.Max.Y; y += step {
		k := at.Y + (y-view.Min.Y)*zoom
		draw.Draw(out, image.Rect(at.X, k, at.X+size.X, k+1), line, image.Point{}, draw.Over)
		write(out, 2, k+10, strconv.Itoa(y))
	}
}

func write(out *image.NRGBA, x, y int, text string) {
	d := font.Drawer{Dst: out, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(x, y)}
	d.DrawString(text)
}
