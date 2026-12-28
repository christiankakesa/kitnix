// SPDX-License-Identifier: Apache-2.0

package psdfile

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
)

const (
	// maxPixels bounds a canvas: 400 MB of RGBA.
	maxPixels = 100_000_000
	// maxWork bounds the pixels of all layers that are merged.
	maxWork = 50 * maxPixels
)

func (f *File) fits() error {
	if f.Width*f.Height > maxPixels {
		return fmt.Errorf("%w: a canvas of %dx%d, over %d megapixels", ErrLimit, f.Width, f.Height, maxPixels/1_000_000)
	}
	return nil
}

// node is what Merge draws: a layer with its planes, or a group with what is
// left of it.
type node struct {
	*Layer
	area     image.Rectangle // what it paints, within the canvas
	opacity  float32
	planes   [4]*plane // red, green, blue, transparency; the last may be nil
	children []*node
}

// Merge draws the layers that are in draw, from back to front, as if all
// others were hidden: the opacity and the blend mode of their groups count.
// Whether a layer is hidden does not. Groups and adjustments in draw are
// ignored.
func (f *File) Merge(ctx context.Context, draw map[*Layer]bool) (*image.NRGBA, error) {
	if err := f.fits(); err != nil {
		return nil, err
	}
	canvas := image.Rect(0, 0, f.Width, f.Height)
	nodes, work := f.nodes(f.Layers, draw, canvas)
	if work > maxWork {
		return nil, tooMuch(work)
	}
	if err := open(ctx, nodes, f.Mode); err != nil {
		return nil, err
	}
	m := image.NewNRGBA(canvas)
	return m, eachRow(f.Height, func() func(y int) error {
		p := &painter{width: f.Width}
		return func(y int) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			line := p.line(0)
			clear(line)
			if err := p.draw(ctx, nodes, y, line, 0); err != nil {
				return err
			}
			store(m.Pix[y*m.Stride:][:4*f.Width], line)
			return nil
		}
	})
}

func tooMuch(work int64) error {
	return fmt.Errorf("%w: %.1f gigapixels to merge, over %d", ErrLimit, float64(work)/1e9, int64(maxWork)/1e9)
}

// nodes prepares the layers that are drawn, and counts the pixels to go
// through.
func (f *File) nodes(ls []*Layer, draw map[*Layer]bool, canvas image.Rectangle) (out []*node, work int64) {
	for _, l := range ls {
		n := &node{Layer: l, opacity: float32(l.Opacity) / 255 * float32(l.Fill) / 255}
		switch {
		case l.Kind == Group:
			var inside int64
			n.children, inside = f.nodes(l.Layers, draw, canvas)
			for _, c := range n.children {
				n.area = n.area.Union(c.area)
			}
			work += inside + int64(n.area.Dx())*int64(n.area.Dy())
		case l.Kind == Pixels && draw[l]:
			n.area = l.Rect.Intersect(canvas)
			work += int64(l.Rect.Dx())*int64(n.area.Dy()) + int64(l.Rect.Dy())
		}
		if !n.area.Empty() {
			out = append(out, n)
		}
	}
	return out, work
}

// open finds the rows of all layers.
func open(ctx context.Context, nodes []*node, mode Mode) error {
	for _, n := range nodes {
		err := ctx.Err()
		if err == nil && n.Kind == Group {
			err = open(ctx, n.children, mode)
		} else if err == nil {
			if err = n.open(mode); err != nil {
				err = fmt.Errorf("layer %d: %w", n.Number, err)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (n *node) open(mode Mode) error {
	for _, c := range n.channels {
		at := int(c.id)
		if at == -1 {
			at = 3
		} else if at < 0 || at >= mode.colours() {
			continue // a mask, or a spot colour
		}
		p, err := openPlane(c.data, n.Rect.Dx(), n.Rect.Dy(), 1)
		if err != nil {
			return err
		}
		n.planes[at] = p
	}
	if mode == Grey {
		n.planes[1], n.planes[2] = n.planes[0], n.planes[0]
	}
	for _, p := range n.planes[:3] {
		if p == nil {
			return damaged("a colour is missing")
		}
	}
	return nil
}

// errPanic is a bug of this package.
var errPanic = errors.New("merging failed")

// eachRow calls a function made by worker for every row, on several cores. A
// function is used by one goroutine only.
func eachRow(rows int, worker func() func(y int) error) error {
	const block = 16
	var next atomic.Int64
	workers := min(runtime.GOMAXPROCS(0), 8, (rows+block-1)/block)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			defer func() {
				if r := recover(); r != nil { // it would end the program
					errs[i] = fmt.Errorf("%w: %v", errPanic, r)
					next.Store(int64(rows))
				}
			}()
			do := worker()
			for {
				from := int(next.Add(block)) - block
				if from >= rows {
					return
				}
				for y := from; y < min(from+block, rows); y++ {
					if err := do(y); err != nil {
						errs[i] = err
						next.Store(int64(rows)) // the others stop, too
						return
					}
				}
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// pixel is a colour from 0 to 1, multiplied by its opacity, and the opacity.
type pixel [4]float32

// painter draws one row at a time. It keeps what it needs for that.
type painter struct {
	width int
	lines [][]pixel // a row of the canvas for each group that is open
	bufs  [4][]byte // a decoded row for each channel
}

func (p *painter) line(depth int) []pixel {
	for len(p.lines) <= depth {
		p.lines = append(p.lines, make([]pixel, p.width))
	}
	return p.lines[depth]
}

func (p *painter) draw(ctx context.Context, nodes []*node, y int, dst []pixel, depth int) error {
	for _, n := range nodes {
		if y < n.area.Min.Y || y >= n.area.Max.Y || n.opacity == 0 {
			continue
		}
		if err := ctx.Err(); err != nil { // a row may have thousands of layers
			return err
		}
		x0, x1 := n.area.Min.X, n.area.Max.X
		var err error
		switch {
		case n.Kind != Group:
			err = p.layer(n, y, dst[x0:x1])
		case n.Blend == PassThrough && n.opacity == 1:
			err = p.draw(ctx, n.children, y, dst, depth)
		case n.Blend == PassThrough: // between the picture without and with it
			line := p.line(depth + 1)
			copy(line[x0:x1], dst[x0:x1])
			if err = p.draw(ctx, n.children, y, line, depth+1); err == nil {
				for x := x0; x < x1; x++ {
					for c := range dst[x] {
						dst[x][c] += (line[x][c] - dst[x][c]) * n.opacity
					}
				}
			}
		default:
			line := p.line(depth + 1)
			clear(line[x0:x1])
			if err = p.draw(ctx, n.children, y, line, depth+1); err == nil {
				blend := blendFuncs[n.Blend]
				for x := x0; x < x1; x++ {
					s := line[x]
					for c := range s {
						s[c] *= n.opacity
					}
					if s[3] > 0 { // what is left may be too little for a number
						over(&dst[x], s, blend)
					}
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *painter) layer(n *node, y int, dst []pixel) error {
	var rows [4][]byte
	for i, pl := range n.planes {
		if pl == nil {
			continue
		}
		row, err := pl.row(y-n.Rect.Min.Y, p.bufs[i])
		if err != nil {
			return fmt.Errorf("layer %d: %w", n.Number, err)
		}
		if pl.raw == nil {
			p.bufs[i] = row
		}
		rows[i] = row[n.area.Min.X-n.Rect.Min.X:][:len(dst)]
	}
	blend := blendFuncs[n.Blend]
	r, g, b, a := rows[0], rows[1], rows[2], rows[3]
	for x := range dst {
		alpha := n.opacity
		if a != nil {
			if a[x] == 0 {
				continue
			}
			alpha *= float32(a[x]) / 255
		}
		k := alpha / 255
		over(&dst[x], pixel{float32(r[x]) * k, float32(g[x]) * k, float32(b[x]) * k, alpha}, blend)
	}
	return nil
}

// over puts s on d. Where both are painted, blend makes the colour; nil is
// the normal mode.
func over(d *pixel, s pixel, blend func(below, above float32) float32) {
	rest := 1 - s[3]
	if blend == nil || d[3] == 0 {
		for c := range d {
			d[c] = s[c] + d[c]*rest
		}
		return
	}
	both := s[3] * d[3]
	for c := range 3 {
		mixed := blend(d[c]/d[3], s[c]/s[3])
		d[c] = s[c]*(1-d[3]) + d[c]*rest + mixed*both
	}
	d[3] = s[3] + d[3]*rest
}

// blendFuncs has the modes that are drawn, but for the normal one: the colour
// that comes from the one below and the one above.
var blendFuncs = map[Blend]func(below, above float32) float32{
	"mul ": func(b, s float32) float32 { return b * s },
	"scrn": func(b, s float32) float32 { return b + s - b*s },
	"over": func(b, s float32) float32 {
		if b <= 0.5 {
			return 2 * b * s
		}
		return 1 - 2*(1-b)*(1-s)
	},
	"div ": func(b, s float32) float32 {
		switch {
		case b <= 0:
			return 0
		case s >= 1:
			return 1
		}
		return min(1, b/(1-s))
	},
}

// store writes a row as 8-bit colours that are not multiplied.
func store(dst []uint8, line []pixel) {
	for x, p := range line {
		if p[3] <= 0 {
			continue
		}
		o := dst[4*x : 4*x+4 : 4*x+4]
		k := 255 / p[3]
		o[0], o[1], o[2] = round(p[0]*k), round(p[1]*k), round(p[2]*k)
		o[3] = round(p[3] * 255)
	}
}

func round(v float32) uint8 { return uint8(max(0, min(255, v+0.5))) }
