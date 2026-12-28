// SPDX-License-Identifier: Apache-2.0

// Package cut gives each pixel of a painting to one of its parts, from marks
// on some of them.
package cut

import (
	"context"
	"image"
)

// Painting is what is cut. All slices have a value for each pixel, row by row.
type Painting struct {
	Image *image.NRGBA // starts at 0,0 and has no gap between its rows
	Group []uint16     // the painter's group at each pixel, or nil
}

// Part is the number of a part. Parts are numbered from 1, back first; 0 is none.
type Part = uint16

// Steps through the painting have a length, in 1/unit of a pixel.
const (
	unit     = 32
	diagonal = 45               // unit times the square root of 2
	perShade = 21               // for each of 255 steps of a colour: a black line is worth 500 pixels
	perGroup = 40 * unit        // for a step into another group
	buckets  = 1 << 15          // more than the longest step
	solid    = 128              // opacity from which a pixel is painted, and not a soft edge
	none     = int64(1)<<62 - 1 // no way there

	// A painted line is darker than what lies on both sides of it.
	lineDepth = 20 // by how much, of 255
	lineReach = 3  // how far from its middle, and how much of it the part in front takes
)

// Cut gives every pixel that is not fully transparent to a part. marks has the
// part of the marked pixels, 0 for the others. A pixel goes to the mark with
// the shortest way through the painting, where crossing a line or leaving a
// group makes it longer. The line between two parts goes to the one in front.
//
// far has the pixels that no way leads to; they go to the nearest part. If no
// painted pixel is marked, all stay without one.
func Cut(ctx context.Context, p Painting, marks []Part) (parts []Part, far []int, err error) {
	w, h := p.Image.Rect.Dx(), p.Image.Rect.Dy()
	g := &grower{w: w, h: h, parts: make([]Part, w*h), dist: make([]int64, w*h), next: make([]int32, w*h), prev: make([]int32, w*h)}
	pix := p.Image.Pix
	alpha := func(i int) uint8 { return pix[i*4+3] }
	for i, m := range marks {
		if alpha(i) > 0 {
			g.parts[i] = m
		}
	}
	// The solid paint, along its lines and groups.
	err = g.grow(ctx, func(i int) bool { return alpha(i) >= solid }, func(i, j int) int64 {
		c := int64(0)
		for k := range 3 {
			c += int64(max(pix[i*4+k], pix[j*4+k]) - min(pix[i*4+k], pix[j*4+k]))
		}
		c *= perShade
		if p.Group != nil && p.Group[i] != p.Group[j] {
			c += perGroup
		}
		return c
	})
	if err != nil {
		return nil, nil, err
	}
	g.lines(p.Image, marks)
	for i, part := range g.parts {
		if part == 0 && alpha(i) >= solid {
			far = append(far, i)
		}
	}
	// The soft edges, then what is left.
	flat := func(int, int) int64 { return 0 }
	if err := g.grow(ctx, func(i int) bool { return alpha(i) > 0 }, flat); err != nil {
		return nil, nil, err
	}
	for i, part := range g.parts {
		if part == 0 && alpha(i) > 0 && alpha(i) < solid {
			far = append(far, i)
		}
	}
	if len(far) > 0 {
		if err := g.grow(ctx, func(int) bool { return true }, flat); err != nil {
			return nil, nil, err
		}
		for i := range g.parts {
			if alpha(i) == 0 {
				g.parts[i] = 0
			}
		}
	}
	return g.parts, far, nil
}

// grower is Dijkstra's algorithm with a ring of buckets, each a linked list.
type grower struct {
	w, h       int
	parts      []Part
	dist       []int64 // of each pixel to its mark, in 1/unit of a pixel
	next, prev []int32 // in the list of the bucket; -1 ends it
	heads      [buckets]int32
}

func (g *grower) push(i int) {
	b := &g.heads[g.dist[i]%buckets]
	g.next[i], g.prev[i] = *b, -1
	if *b >= 0 {
		g.prev[*b] = int32(i)
	}
	*b = int32(i)
}

func (g *grower) remove(i int) {
	n, p := g.next[i], g.prev[i]
	if p >= 0 {
		g.next[p] = n
	} else {
		g.heads[g.dist[i]%buckets] = n
	}
	if n >= 0 {
		g.prev[n] = p
	}
}

// grow spreads the parts from the pixels that have one to the others that are
// inside, each by the shortest way. Of two parts that are as near, the one in
// front wins, so the result does not depend on the order of the steps.
func (g *grower) grow(ctx context.Context, inside func(i int) bool, extra func(i, j int) int64) error {
	for b := range g.heads {
		g.heads[b] = -1
	}
	left := 0
	for i, part := range g.parts {
		g.dist[i] = none
		if part != 0 && inside(i) {
			g.dist[i] = 0
			g.push(i)
			left++
		}
	}
	for d := int64(0); left > 0; d++ {
		if d%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		for g.heads[d%buckets] >= 0 {
			i := int(g.heads[d%buckets])
			g.remove(i)
			left--
			x, y := i%g.w, i/g.w
			for dy := max(-y, -1); dy <= min(g.h-1-y, 1); dy++ {
				for dx := max(-x, -1); dx <= min(g.w-1-x, 1); dx++ {
					j := i + dy*g.w + dx
					if j == i || !inside(j) {
						continue
					}
					step := int64(unit)
					if dx != 0 && dy != 0 {
						step = diagonal
					}
					nd := d + step
					if nd > g.dist[j] {
						continue
					}
					nd += extra(i, j)
					switch {
					case nd < g.dist[j]:
						if g.dist[j] == none {
							left++
						} else {
							g.remove(j)
						}
						g.dist[j], g.parts[j] = nd, g.parts[i]
						g.push(j)
					case nd == g.dist[j] && nd > 0:
						g.parts[j] = max(g.parts[j], g.parts[i])
					}
				}
			}
		}
	}
	return nil
}

// lines gives the painted lines between two parts to the one in front. What is
// transparent counts as white: so the outline of a part is a line all around,
// and so is a part that is only a few pixels thick.
func (g *grower) lines(m *image.NRGBA, marks []Part) {
	n := g.w * g.h
	lum := make([]uint8, n)
	for i := range lum {
		c := m.Pix[i*4 : i*4+4]
		a := int(c[3])
		lum[i] = uint8((int(c[0])*77+int(c[1])*150+int(c[2])*29)/256*a/255 + 255 - a)
	}
	closed := spread(spread(lum, g.w, g.h, lineReach, true), g.w, g.h, lineReach, false)
	now := make([]Part, n)
	var line []int
	for i := range lum {
		switch {
		case g.parts[i] == 0 || m.Pix[i*4+3] < solid:
		case marks[i] != 0 || int(closed[i])-int(lum[i]) < lineDepth:
			now[i] = g.parts[i]
		default:
			line = append(line, i)
		}
	}
	then := make([]Part, len(line))
	for range lineReach {
		for k, i := range line {
			x, y := i%g.w, i/g.w
			best := now[i]
			for dy := max(-y, -1); dy <= min(g.h-1-y, 1); dy++ {
				for dx := max(-x, -1); dx <= min(g.w-1-x, 1); dx++ {
					best = max(best, now[i+dy*g.w+dx])
				}
			}
			then[k] = best
		}
		for k, i := range line {
			now[i] = then[k]
		}
	}
	for _, i := range line {
		if now[i] != 0 {
			g.parts[i] = now[i]
		}
	}
}

// spread replaces each value by the highest, or the lowest, at most r away.
func spread(v []uint8, w, h, r int, highest bool) []uint8 {
	pass := func(v []uint8, count, length, stride, step int) []uint8 {
		out := make([]uint8, len(v))
		for c := range count {
			for x := range length {
				b := v[c*step+x*stride]
				for k := max(0, x-r); k <= min(length-1, x+r); k++ {
					q := v[c*step+k*stride]
					if (q > b) == highest && q != b {
						b = q
					}
				}
				out[c*step+x*stride] = b
			}
		}
		return out
	}
	return pass(pass(v, h, w, 1, w), w, h, w, 1)
}
