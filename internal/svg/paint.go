// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
)

// gradient is a resolved linear or radial gradient.
type gradient struct {
	radial                bool
	x1, y1, x2, y2        float64 // linear
	cx, cy, r, fx, fy, fr float64 // radial
	spread                int     // 0 pad, 1 reflect, 2 repeat
	inv                   matrix  // device -> gradient space
	lut                   [256][4]float32
}

const lutSize = 256

func (g *gradient) at(x, y float64) [4]float32 {
	p := g.inv.apply(point{x, y})
	var t float64
	if !g.radial {
		dx, dy := g.x2-g.x1, g.y2-g.y1
		l := dx*dx + dy*dy
		if l == 0 {
			t = 1
		} else {
			t = ((p.x-g.x1)*dx + (p.y-g.y1)*dy) / l
		}
	} else {
		t = g.radialT(p)
	}
	switch g.spread {
	case 1:
		t = math.Mod(math.Abs(t), 2)
		if t > 1 {
			t = 2 - t
		}
	case 2:
		t -= math.Floor(t)
	}
	if t < 0 || math.IsNaN(t) {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return g.lut[int(t*(lutSize-1)+0.5)]
}

// radialT solves for the largest t where p is on the circle interpolated
// from the focal circle (fx, fy, fr) to (cx, cy, r).
func (g *gradient) radialT(p point) float64 {
	cdx, cdy := g.cx-g.fx, g.cy-g.fy
	dr := g.r - g.fr
	px, py := p.x-g.fx, p.y-g.fy
	a := cdx*cdx + cdy*cdy - dr*dr
	b := px*cdx + py*cdy + g.fr*dr
	c := px*px + py*py - g.fr*g.fr
	if math.Abs(a) < 1e-12 {
		if b == 0 {
			return 0
		}
		return c / (2 * b)
	}
	disc := b*b - a*c
	if disc < 0 {
		return 0
	}
	s := math.Sqrt(disc)
	t := (b + s) / a
	if g.fr+t*dr < 0 {
		t = (b - s) / a
	}
	return t
}

type stop struct {
	offset float64
	color  rgba
}

// resolveGradient builds the paint for a gradient element, or nil when
// it paints nothing. bbox is the painted element's box (user space),
// ctm maps user space to device.
func (r *renderer) resolveGradient(n *node, ctm matrix, box bbox, opacity float64, cur *style) source {
	// Attributes and stops come from the first element in the href chain
	// that has them.
	chain := []*node{n}
	seen := map[*node]bool{n: true}
	for c := n; len(chain) < 32; {
		next := r.doc.lookup(c.href())
		if next == nil || seen[next] || (next.name != "linearGradient" && next.name != "radialGradient") {
			break
		}
		seen[next] = true
		chain = append(chain, next)
		c = next
	}
	attr := func(k string) (string, bool) {
		for _, c := range chain {
			if v, ok := c.attrs[k]; ok {
				return v, true
			}
		}
		return "", false
	}
	var stops []stop
	for _, c := range chain {
		var els []*node
		for _, e := range elements(c) {
			if e.name == "stop" {
				els = append(els, e)
			}
		}
		if len(els) == 0 {
			continue
		}
		gs := r.styleOf(c)
		last := 0.0
		for _, e := range els {
			st := computeStyle(e, gs)
			off := 0.0
			if v, ok := e.attrs["offset"]; ok {
				v = strings.TrimSpace(v)
				if strings.HasSuffix(v, "%") {
					f, _ := num(v[:len(v)-1])
					off = f / 100
				} else {
					off, _ = num(v)
				}
			}
			off = clamp01(off)
			if off < last {
				off = last
			}
			last = off
			col := st.stopColor.color
			if st.stopColor.kind == paintCurrent {
				col = st.color
			}
			col.a *= st.stopOpacity
			stops = append(stops, stop{off, col})
		}
		break
	}
	if len(stops) == 0 {
		return nil
	}
	if len(stops) == 1 {
		return solidOf(stops[0].color, opacity)
	}
	units, _ := attr("gradientUnits")
	bboxUnits := units != "userSpaceOnUse"
	g := &gradient{radial: n.name == "radialGradient"}
	if v, ok := attr("spreadMethod"); ok {
		switch v {
		case "reflect":
			g.spread = 1
		case "repeat":
			g.spread = 2
		}
	}
	space := ctm
	lc := lengthCtx{vw: cur.vw, vh: cur.vh, fontSize: cur.fontSize}
	if bboxUnits {
		rb := box.rect()
		if !box.ok || rb.w <= 0 || rb.h <= 0 {
			return nil // spec: a zero-size box paints nothing
		}
		space = space.mul(translate(rb.x, rb.y)).mul(scale(rb.w, rb.h))
		lc = lengthCtx{vw: 1, vh: 1, fontSize: cur.fontSize}
	}
	if v, ok := attr("gradientTransform"); ok {
		if m, ok := parseTransform(v); ok {
			space = space.mul(m)
		}
	}
	coord := func(k, def string, axis int) float64 {
		v, ok := attr(k)
		if !ok {
			v = def
		}
		l, ok := parseLength(v)
		if !ok {
			l, _ = parseLength(def)
		}
		if bboxUnits && l.unit == "%" {
			return l.v / 100
		}
		return lc.resolve(l, axis)
	}
	if g.radial {
		g.cx, g.cy = coord("cx", "50%", axisX), coord("cy", "50%", axisY)
		g.r = coord("r", "50%", axisDiag)
		g.fx, g.fy = g.cx, g.cy
		if _, ok := attr("fx"); ok {
			g.fx = coord("fx", "50%", axisX)
		}
		if _, ok := attr("fy"); ok {
			g.fy = coord("fy", "50%", axisY)
		}
		g.fr = coord("fr", "0", axisDiag)
		if g.r <= 0 {
			last := stops[len(stops)-1]
			return solidOf(last.color, opacity)
		}
	} else {
		g.x1, g.y1 = coord("x1", "0%", axisX), coord("y1", "0%", axisY)
		g.x2, g.y2 = coord("x2", "100%", axisX), coord("y2", "0%", axisY)
	}
	inv, ok := space.invert()
	if !ok {
		return nil
	}
	g.inv = inv
	g.buildLUT(stops, opacity)
	return g
}

func (g *gradient) buildLUT(stops []stop, opacity float64) {
	sort.SliceStable(stops, func(i, j int) bool { return stops[i].offset < stops[j].offset })
	for i := 0; i < lutSize; i++ {
		t := float64(i) / (lutSize - 1)
		var c rgba
		switch {
		case t <= stops[0].offset:
			c = stops[0].color
		case t >= stops[len(stops)-1].offset:
			c = stops[len(stops)-1].color
		default:
			for k := 1; k < len(stops); k++ {
				if t <= stops[k].offset {
					a, b := stops[k-1], stops[k]
					f := 0.0
					if b.offset > a.offset {
						f = (t - a.offset) / (b.offset - a.offset)
					}
					// SVG interpolates color and opacity separately.
					c = rgba{a.color.r + (b.color.r-a.color.r)*f, a.color.g + (b.color.g-a.color.g)*f,
						a.color.b + (b.color.b-a.color.b)*f, a.color.a + (b.color.a-a.color.a)*f}
					g.lut[i] = solidOf(c, opacity)
					c.a = -1
					break
				}
			}
		}
		if c.a >= 0 {
			g.lut[i] = solidOf(c, opacity)
		}
	}
}

// imageSource samples a raster image (bilinear) through inv, which maps
// device to image pixel coordinates.
type imageSource struct {
	m       image.Image
	inv     matrix
	opacity float32
	nearest bool
}

func (s *imageSource) at(x, y float64) [4]float32 {
	p := s.inv.apply(point{x, y})
	b := s.m.Bounds()
	if s.nearest {
		ix := max(0, min(b.Dx()-1, int(math.Floor(p.x))))
		iy := max(0, min(b.Dy()-1, int(math.Floor(p.y))))
		r, g, bl, a := s.m.At(b.Min.X+ix, b.Min.Y+iy).RGBA()
		k := s.opacity / 65535
		return [4]float32{float32(r) * k, float32(g) * k, float32(bl) * k, float32(a) * k}
	}
	fx, fy := p.x-0.5, p.y-0.5
	x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := float32(fx-float64(x0)), float32(fy-float64(y0))
	get := func(x, y int) [4]float32 {
		x = max(0, min(b.Dx()-1, x))
		y = max(0, min(b.Dy()-1, y))
		r, g, bl, a := s.m.At(b.Min.X+x, b.Min.Y+y).RGBA() // premultiplied
		return [4]float32{float32(r) / 65535, float32(g) / 65535, float32(bl) / 65535, float32(a) / 65535}
	}
	c00, c10, c01, c11 := get(x0, y0), get(x0+1, y0), get(x0, y0+1), get(x0+1, y0+1)
	var out [4]float32
	for i := range out {
		top := c00[i] + (c10[i]-c00[i])*tx
		bot := c01[i] + (c11[i]-c01[i])*tx
		out[i] = (top + (bot-top)*ty) * s.opacity
	}
	return out
}

// patternSource repeats a rendered tile. inv maps device pixels to the
// pattern space, where the tile is (x, y, w, h); the tile image covers it
// at tw x th pixels.
type patternSource struct {
	inv        matrix
	x, y, w, h float64
	sx, sy     float64 // tile pixels per pattern unit
	tile       *layer
	opacity    float32
}

func (s *patternSource) at(dx, dy float64) [4]float32 {
	p := s.inv.apply(point{dx, dy})
	u := math.Mod(p.x-s.x, s.w)
	v := math.Mod(p.y-s.y, s.h)
	if u < 0 {
		u += s.w
	}
	if v < 0 {
		v += s.h
	}
	// Bilinear, wrapping around the tile's edges.
	tw, th := s.tile.w, s.tile.h
	fx := u*s.sx - 0.5
	fy := v*s.sy - 0.5
	x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
	ax, ay := float32(fx-float64(x0)), float32(fy-float64(y0))
	wrap := func(i, n int) int { return ((i % n) + n) % n }
	xa, xb := wrap(x0, tw), wrap(x0+1, tw)
	ya, yb := wrap(y0, th), wrap(y0+1, th)
	var out [4]float32
	for c := range 4 {
		p00 := s.tile.pix[4*(ya*tw+xa)+c]
		p10 := s.tile.pix[4*(ya*tw+xb)+c]
		p01 := s.tile.pix[4*(yb*tw+xa)+c]
		p11 := s.tile.pix[4*(yb*tw+xb)+c]
		top := p00 + (p10-p00)*ax
		bot := p01 + (p11-p01)*ax
		out[c] = (top + (bot-top)*ay) * s.opacity
	}
	return out
}

// Pattern limits: a tile's side, patterns nested in patterns, and the
// memory of all tiles of one render.
const (
	maxTile         = 2048
	maxPatternDepth = 8
	tileBudget      = 256 << 20
)

// tileKey identifies a rendered tile: the same content at the same
// size and transform is drawn once.
type tileKey struct {
	n      *node
	tw, th int
	ct     matrix
}

type tileCache struct {
	m     map[tileKey]*layer
	bytes int
}

func (r *renderer) resolvePattern(n *node, ctm matrix, box bbox, opacity float64, cur *style) source {
	chain := []*node{n}
	seen := map[*node]bool{n: true}
	for c := n; len(chain) < 32; {
		next := r.doc.lookup(c.href())
		if next == nil || seen[next] || next.name != "pattern" {
			break
		}
		seen[next] = true
		chain = append(chain, next)
		c = next
	}
	attr := func(k string) (string, bool) {
		for _, c := range chain {
			if v, ok := c.attrs[k]; ok {
				return v, true
			}
		}
		return "", false
	}
	var content *node
	for _, c := range chain {
		if len(elements(c)) > 0 {
			content = c
			break
		}
	}
	if content == nil || r.active[content] {
		return nil
	}
	rb := box.rect()
	units, _ := attr("patternUnits")
	cunits, _ := attr("patternContentUnits")
	if (units != "userSpaceOnUse" || cunits == "objectBoundingBox") && (!box.ok || rb.w <= 0 || rb.h <= 0) {
		return nil
	}
	val := func(k string, axis int) float64 {
		v, _ := attr(k)
		l, ok := parseLength(v)
		if !ok {
			return 0
		}
		if units != "userSpaceOnUse" {
			f := l.v
			if l.unit == "%" {
				f /= 100
			}
			if axis == axisX {
				return f * rb.w
			}
			return f * rb.h
		}
		return cur.lc().resolve(l, axis)
	}
	x, y, w, h := val("x", axisX), val("y", axisY), val("width", axisX), val("height", axisY)
	if units != "userSpaceOnUse" {
		x, y = x+rb.x, y+rb.y
	}
	if w <= 0 || h <= 0 {
		return nil
	}
	space := ctm
	if v, ok := attr("patternTransform"); ok {
		if m, ok := parseTransform(v); ok {
			space = space.mul(m)
		}
	}
	inv, ok := space.invert()
	if !ok {
		return nil
	}
	s := space.maxScale()
	tw := max(1, min(maxTile, int(math.Ceil(w*s))))
	th := max(1, min(maxTile, int(math.Ceil(h*s))))
	// Content coordinates: origin at the tile's corner.
	// The tile has the device's scale, so a pattern drawn unrotated
	// samples pixel centers exactly; only an oversized tile is shrunk.
	sx, sy := s, s
	if w*s > maxTile {
		sx = float64(tw) / w
	}
	if h*s > maxTile {
		sy = float64(th) / h
	}
	ct := scale(sx, sy)
	if vbs, ok := attr("viewBox"); ok {
		if vb, ok := parseViewBox(vbs); ok {
			pa, _ := attr("preserveAspectRatio")
			ct = ct.mul(viewBoxTransform(vb, parseAspect(pa), 0, 0, w, h))
		}
	} else if cunits == "objectBoundingBox" {
		ct = ct.mul(scale(rb.w, rb.h))
	}
	if r.patDepth >= maxPatternDepth {
		return nil
	}
	key := tileKey{content, tw, th, ct}
	if t := r.tiles.m[key]; t != nil {
		return &patternSource{inv: inv, x: x, y: y, w: w, h: h, sx: sx, sy: sy, tile: t, opacity: float32(opacity)}
	}
	if r.tiles.bytes += tw * th * 16; r.tiles.bytes > tileBudget {
		panic(&limitErr{fmt.Sprintf("pattern tiles need more than %d MB", tileBudget>>20)})
	}
	// Render the tile with a renderer of its own size.
	sub := *r
	sub.patDepth++
	sub.w, sub.h = tw, th
	sub.canvas = image.Rect(0, 0, tw, th)
	sub.rb = &rasterBuf{check: r.checkDeadline}
	sub.target = newLayer(tw, th)
	sub.layers = 0
	sub.maxLayers = max(2, min(64, layerBudget/(tw*th*16)))
	r.active[content] = true
	ps := r.styleOf(content)
	for _, c := range content.children {
		sub.renderNode(c, ps, ct)
	}
	delete(r.active, content)
	r.ops, r.missing = sub.ops, sub.missing
	r.tiles.m[key] = sub.target
	return &patternSource{inv: inv, x: x, y: y, w: w, h: h, sx: sx, sy: sy, tile: sub.target, opacity: float32(opacity)}
}
