// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // data: URIs in <image>
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"

	_ "golang.org/x/image/webp" // DecodeConfig only; pixels via img.DecodeWebP

	"github.com/christiankakesa/kitnix/internal/img"
)

// Limits on the work one render may do.
const (
	// MaxPixels bounds the output: each layer costs 16 bytes per pixel.
	MaxPixels   = 25_000_000
	maxOps      = 1_000_000     // shapes, glyphs and references drawn
	layerBudget = 1_500_000_000 // bytes for nested layers (opacity, clip, mask)
	// maxNesting bounds the elements being drawn inside each other, references
	// included: a chain of <use> is deeper than the document, and running out
	// of stack cannot be recovered from.
	maxNesting   = 4000
	maxChars     = maxOps        // characters in one <text>
	maxDashes    = 2_000_000     // in one shape
	maxPoints    = 20_000_000    // in the lines of one shape, or of all paths with text on them
	tolerance    = 0.1           // flattening error, device pixels
	filterBudget = 1_000_000_000 // bytes for the results a filter keeps
	maxImageDim  = 1 << 14       // embedded raster images
)

// errInternal is a panic while rendering.
var errInternal = errors.New("internal error")

// Options control the output size. Zero means "from the document".
type Options struct {
	Width, Height int
	Background    *rgba
}

// Report describes a render.
type Report struct {
	Width, Height int     // output pixels
	DocW, DocH    float64 // the document's own size, in px
	Notes         map[string]int
	Missing       int // characters with no glyph in the embedded fonts
	// Fonts are the fonts the document asks for that were drawn with an
	// embedded one of other letter widths: "serif", "sans" or "mono".
	Fonts map[string]string
}

type renderer struct {
	ctx       context.Context
	doc       *document
	w, h      int
	target    *layer
	ops       int
	layers    int
	nesting   int
	maxLayers int
	notes     map[string]int
	missing   int
	fonts     map[string]string // Report.Fonts
	active    map[*node]bool    // references being expanded (cycle guard)
	boxing    map[*node]bool    // the same for bboxOf, which also measures what is being drawn
	styles    map[*node]*style
	rootStyle *style
	canvas    image.Rectangle
	rb        *rasterBuf     // scratch for rasterize; masks are used at once
	tiles     *tileCache     // pattern tiles, shared by nested renderers
	textPaths *textPaths     // the same for paths with text on them
	cutMarker map[*node]bool // whether a marker draws outside its tile
	patDepth  int            // patterns being drawn inside patterns
}

func (r *renderer) raster(polys [][]point, rule int) *mask {
	return rasterizeInto(r.rb, polys, rule, r.canvas)
}

type timeoutErr struct{ error }

// ParseColor reads a CSS color for --background.
func ParseColor(s string) (*rgba, bool) {
	c, ok := parseColor(s)
	return &c, ok
}

// Size reads the document's size without rendering.
func Size(ctx context.Context, data []byte) (float64, float64, error) {
	doc, err := parseDocument(ctx, data)
	if err != nil {
		return 0, 0, err
	}
	w, h, _ := docSize(doc.root)
	return w, h, nil
}

// docSize is the intrinsic size and the viewBox (synthesized when absent).
func docSize(root *node) (float64, float64, rect) {
	vb, hasVB := parseViewBox(root.attr("viewBox"))
	lc := lengthCtx{vw: 100, vh: 100, fontSize: 16}
	dim := func(attr string, axis int, fromVB float64) (float64, bool) {
		l, ok := parseLength(root.attr(attr))
		if !ok || l.v <= 0 {
			return 0, false
		}
		if l.unit == "%" {
			if hasVB {
				return l.v / 100 * fromVB, true
			}
			return 0, false
		}
		return lc.resolve(l, axis), true
	}
	w, okW := dim("width", axisX, vb.w)
	h, okH := dim("height", axisY, vb.h)
	switch {
	case okW && okH:
	case hasVB && okW:
		h = w * vb.h / vb.w
	case hasVB && okH:
		w = h * vb.w / vb.h
	case hasVB:
		w, h = vb.w, vb.h
	default:
		if !okW {
			w = 100
		}
		if !okH {
			h = 100
		}
	}
	if !hasVB {
		vb = rect{0, 0, w, h}
	}
	return w, h, vb
}

// Render draws the SVG document.
func Render(ctx context.Context, data []byte, opt Options) (img *image.RGBA, rep *Report, err error) {
	doc, err := parseDocument(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	dw, dh, vb := docSize(doc.root)
	// As floats up to the check: the size a document asks for may not fit an int.
	fw, fh := float64(opt.Width), float64(opt.Height)
	switch {
	case fw > 0 && fh > 0:
	case fw > 0:
		fh = math.Round(fw * dh / dw)
	case fh > 0:
		fw = math.Round(fh * dw / dh)
	default:
		fw, fh = math.Ceil(dw-1e-9), math.Ceil(dh-1e-9)
	}
	fw, fh = math.Max(fw, 1), math.Max(fh, 1)
	rep = &Report{DocW: dw, DocH: dh}
	if !(fw*fh <= MaxPixels) { // also if it is not a number
		return nil, rep, &limitErr{fmt.Sprintf("%.15gx%.15g is more than %d pixels", fw, fh, MaxPixels)}
	}
	w, h := int(fw), int(fh)
	rep.Width, rep.Height = w, h
	r := &renderer{ctx: ctx, doc: doc, w: w, h: h, notes: map[string]int{}, fonts: map[string]string{}, active: map[*node]bool{}, boxing: map[*node]bool{},
		styles: map[*node]*style{}, canvas: image.Rect(0, 0, w, h), rb: &rasterBuf{},
		tiles: &tileCache{m: map[tileKey]*layer{}}, textPaths: &textPaths{m: map[*node]*alongPath{}}}
	r.rb.check = r.checkDeadline
	r.maxLayers = max(2, min(64, layerBudget/(w*h*16)))
	r.target = newLayer(w, h)
	if bg := opt.Background; bg != nil && bg.a > 0 {
		full := &mask{r: r.canvas, a: ones(w * h), lo: make([]int, h), hi: make([]int, h)}
		for y := range full.hi {
			full.hi[y] = w
		}
		r.target.fill(full, solidOf(*bg, 1))
	}
	defer func() {
		if v := recover(); v != nil {
			switch e := v.(type) {
			case *limitErr:
				err = e
			case timeoutErr:
				err = e.error
			default:
				err = fmt.Errorf("%w: %v\n%s", errInternal, v, debug.Stack())
			}
			img = nil
		}
	}()
	root := doc.root
	var anim func(n *node)
	anim = func(n *node) {
		for _, c := range n.children {
			if c.name != "" && !c.foreign {
				if animation[c.name] {
					r.note("animation")
				}
				anim(c)
			}
		}
	}
	anim(root)
	if doc.imports {
		r.note("external stylesheet")
	}
	ctm := viewBoxTransform(vb, parseAspect(root.attr("preserveAspectRatio")), 0, 0, float64(w), float64(h))
	st := computeStyle(root, initialStyle(vb.w, vb.h))
	st.vw, st.vh = vb.w, vb.h
	r.rootStyle = st
	r.styles[root] = st
	if st.display {
		if st.hasTransform {
			ctm = ctm.mul(st.transform)
		}
		r.group(root, st, ctm, nil, 1, func(op float64) {
			for _, c := range root.children {
				r.renderNode(c, st, ctm)
			}
		})
	}
	if n := len(doc.outside); n > 0 {
		r.notes["external reference"] = n
	}
	rep.Notes, rep.Missing, rep.Fonts = r.notes, r.missing, r.fonts
	return r.target.image(), rep, nil
}

func ones(n int) []float32 {
	a := make([]float32, n)
	for i := range a {
		a[i] = 1
	}
	return a
}

// checkDeadline stops a long operation (a huge dashed stroke) on time.
func (r *renderer) checkDeadline() {
	if r.ctx.Err() != nil {
		panic(timeoutErr{r.ctx.Err()})
	}
}

func (r *renderer) tick() {
	r.ops++
	if r.ops > maxOps {
		panic(&limitErr{fmt.Sprintf("more than %d shapes, glyphs and references to draw", maxOps)})
	}
	if r.ctx.Err() != nil {
		panic(timeoutErr{r.ctx.Err()})
	}
}

// nest counts one level of nesting until the returned function is called.
func (r *renderer) nest() func() {
	if r.nesting++; r.nesting > maxNesting {
		panic(&limitErr{fmt.Sprintf("elements and references nested deeper than %d", maxNesting)})
	}
	return func() { r.nesting-- }
}

func (r *renderer) note(k string) { r.notes[k]++ }

func (r *renderer) computeStyle(n *node, parent *style) *style { return computeStyle(n, parent) }

// styleOf is n's style in the document tree (for elements reached by
// reference: gradients, markers, clip paths, masks).
func (r *renderer) styleOf(n *node) *style {
	if s, ok := r.styles[n]; ok {
		return s
	}
	parent := r.rootStyle
	if n.parent != nil {
		parent = r.styleOf(n.parent)
	}
	s := computeStyle(n, parent)
	r.styles[n] = s
	return s
}

// nonRendering elements are drawn only through references, or never.
var nonRendering = map[string]bool{
	"defs": true, "symbol": true, "marker": true, "clipPath": true, "mask": true, "pattern": true,
	"linearGradient": true, "radialGradient": true, "style": true, "title": true, "desc": true,
	"metadata": true, "script": true, "filter": true, "font": true, "font-face": true, "view": true,
	"cursor": true, "stop": true,
}

var animation = map[string]bool{"animate": true, "animateTransform": true, "animateMotion": true, "set": true, "animateColor": true}

func (r *renderer) renderNode(n *node, parent *style, ctm matrix) {
	if n.name == "" || n.foreign || nonRendering[n.name] {
		return
	}
	if animation[n.name] {
		return // counted once in Render
	}
	defer r.nest()()
	st := r.computeStyle(n, parent)
	if !st.display {
		return
	}
	r.tick()
	if st.hasTransform {
		ctm = ctm.mul(st.transform)
	}
	if !ctm.valid() {
		return
	}
	if st.blend {
		r.note("mix-blend-mode")
	}
	switch n.name {
	case "g", "a":
		r.group(n, st, ctm, nil, 0, func(float64) {
			for _, c := range n.children {
				r.renderNode(c, st, ctm)
			}
		})
	case "switch":
		r.group(n, st, ctm, nil, 0, func(float64) {
			for _, c := range elements(n) {
				if c.foreign || c.name == "foreignObject" || c.has("requiredExtensions") || !langOK(c) {
					continue
				}
				r.renderNode(c, st, ctm)
				return
			}
		})
	case "svg":
		r.viewport(n, st, ctm, n, 0, 0, false)
	case "use":
		r.use(n, st, ctm)
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		p := r.shapePath(n, st)
		if p == nil || p.empty() {
			return
		}
		markers := (n.name == "path" || n.name == "line" || n.name == "polyline" || n.name == "polygon") &&
			(st.markerStart != "" || st.markerMid != "" || st.markerEnd != "")
		single := !markers && (st.fill.kind == paintNone || st.stroke.kind == paintNone || st.strokeWidth <= 0)
		r.group(n, st, ctm, nil, b2f(single), func(op float64) {
			r.drawShape(st, ctm, p, op, markers)
		})
	case "text":
		if st.vertical {
			r.note("vertical text")
		}
		if turnsGlyphs(n) {
			r.note("rotated glyphs")
		}
		r.group(n, st, ctm, nil, 0, func(op float64) {
			r.drawText(r.layoutText(n, st), ctm, op)
		})
	case "image":
		r.group(n, st, ctm, nil, 1, func(op float64) { r.drawImage(n, st, ctm, op) })
	case "foreignObject":
		r.foreignObject(n, st, ctm)
	case "video", "audio", "canvas", "iframe":
		r.note("video, audio or other HTML")
	}
}

// turnsGlyphs reports whether a rotate attribute turns the glyphs of a text.
func turnsGlyphs(n *node) bool {
	if strings.Trim(n.attr("rotate"), "0., \t\n\r") != "" {
		return true
	}
	return slices.ContainsFunc(elements(n), turnsGlyphs)
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// langOK evaluates systemLanguage for <switch>: English, or any.
func langOK(n *node) bool {
	v, ok := n.attrs["systemLanguage"]
	if !ok {
		return true
	}
	for _, l := range strings.Split(v, ",") {
		if l = strings.TrimSpace(strings.ToLower(l)); l == "en" || strings.HasPrefix(l, "en-") {
			return true
		}
	}
	return false
}

// group draws content, through a layer when opacity, clip-path, mask or
// clipPoly (a device polygon, for viewports) require it. When foldable
// is 1, group opacity is passed to draw instead of using a layer (one
// painted thing cannot overlap itself).
func (r *renderer) group(n *node, st *style, ctm matrix, clipPoly [][]point, foldable float64, draw func(opacity float64)) {
	var filt *node
	if st.filter != "" {
		if f := r.doc.lookup(st.filter); f != nil && f.name == "filter" {
			filt = f
		} else if !strings.HasPrefix(strings.TrimSpace(st.filter), "url(") {
			r.note("CSS filter function")
		}
	}
	hasClip := st.clipPath != "" && r.doc.lookup(st.clipPath) != nil
	if st.clipPath != "" && !hasClip && !strings.HasPrefix(strings.TrimSpace(st.clipPath), "url(") {
		r.note("clip-path shape") // basic shapes like circle(50%)
	}
	hasMask := st.mask != "" && r.doc.lookup(st.mask) != nil
	if !hasClip && !hasMask && clipPoly == nil && filt == nil {
		if st.opacity >= 1 {
			draw(1)
			return
		}
		if st.opacity <= 0 {
			return
		}
		if foldable == 1 {
			draw(st.opacity)
			return
		}
	}
	if r.layers >= r.maxLayers {
		panic(&limitErr{fmt.Sprintf("more than %d nested groups with opacity, clip or mask at %dx%d", r.maxLayers, r.w, r.h)})
	}
	saved := r.target
	r.target = newLayer(r.w, r.h)
	r.layers++
	draw(1)
	lay := r.target
	r.target = saved
	if filt != nil {
		if out := r.applyFilter(filt, lay, n, st, ctm); out != nil {
			lay = out
		} else {
			r.note("filter")
		}
	}
	var factor []float32
	mul := func(f []float32) {
		if factor == nil {
			factor = f
			return
		}
		for i := range factor {
			factor[i] *= f[i]
		}
	}
	if clipPoly != nil {
		f := make([]float32, r.w*r.h)
		if m := r.raster(clipPoly, ruleNonZero); m != nil {
			spread(f, m, r.w)
		}
		mul(f)
	}
	if hasClip {
		mul(r.clipFactor(st.clipPath, n, st, ctm, 0))
	}
	if hasMask {
		mul(r.maskFactor(st.mask, n, st, ctm))
	}
	r.layers--
	r.target.composite(lay, float32(st.opacity), factor)
}

// spread copies a mask into a canvas-sized factor array.
func spread(dst []float32, m *mask, w int) {
	m.rows(func(y, x0, x1 int, cov []float32) { copy(dst[y*w+x0:y*w+x1], cov) })
}

func (r *renderer) length(n *node, st *style, attr string, axis int, def float64) float64 {
	v, ok := n.attrs[attr]
	if !ok {
		return def
	}
	l, ok := parseLength(v)
	if !ok {
		return def
	}
	return st.lc().resolve(l, axis)
}

// shapePath builds the element's geometry in user units.
func (r *renderer) shapePath(n *node, st *style) *path {
	p := &path{}
	switch n.name {
	case "path":
		return parsePathData(n.attr("d"))
	case "rect":
		x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
		w, h := r.length(n, st, "width", axisX, 0), r.length(n, st, "height", axisY, 0)
		if w <= 0 || h <= 0 {
			return nil
		}
		rx, ry := r.length(n, st, "rx", axisX, -1), r.length(n, st, "ry", axisY, -1)
		switch {
		case rx < 0 && ry < 0:
			rx, ry = 0, 0
		case rx < 0:
			rx = ry
		case ry < 0:
			ry = rx
		}
		rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
		if rx <= 0 || ry <= 0 {
			p.moveTo(point{x, y})
			p.lineTo(point{x + w, y})
			p.lineTo(point{x + w, y + h})
			p.lineTo(point{x, y + h})
			p.closePath()
			return p
		}
		p.moveTo(point{x + rx, y})
		p.lineTo(point{x + w - rx, y})
		p.arcTo(point{x + w - rx, y}, rx, ry, 0, false, true, point{x + w, y + ry})
		p.lineTo(point{x + w, y + h - ry})
		p.arcTo(point{x + w, y + h - ry}, rx, ry, 0, false, true, point{x + w - rx, y + h})
		p.lineTo(point{x + rx, y + h})
		p.arcTo(point{x + rx, y + h}, rx, ry, 0, false, true, point{x, y + h - ry})
		p.lineTo(point{x, y + ry})
		p.arcTo(point{x, y + ry}, rx, ry, 0, false, true, point{x + rx, y})
		p.closePath()
	case "circle", "ellipse":
		cx, cy := r.length(n, st, "cx", axisX, 0), r.length(n, st, "cy", axisY, 0)
		var rx, ry float64
		if n.name == "circle" {
			rx = r.length(n, st, "r", axisDiag, 0)
			ry = rx
		} else {
			rx, ry = r.length(n, st, "rx", axisX, -1), r.length(n, st, "ry", axisY, -1)
			if rx < 0 {
				rx = ry
			}
			if ry < 0 {
				ry = rx
			}
		}
		if rx <= 0 || ry <= 0 {
			return nil
		}
		p.moveTo(point{cx + rx, cy})
		p.arcTo(point{cx + rx, cy}, rx, ry, 0, false, true, point{cx, cy + ry})
		p.arcTo(point{cx, cy + ry}, rx, ry, 0, false, true, point{cx - rx, cy})
		p.arcTo(point{cx - rx, cy}, rx, ry, 0, false, true, point{cx, cy - ry})
		p.arcTo(point{cx, cy - ry}, rx, ry, 0, false, true, point{cx + rx, cy})
		p.closePath()
	case "line":
		p.moveTo(point{r.length(n, st, "x1", axisX, 0), r.length(n, st, "y1", axisY, 0)})
		p.lineTo(point{r.length(n, st, "x2", axisX, 0), r.length(n, st, "y2", axisY, 0)})
	case "polyline", "polygon":
		v := numbers(n.attr("points"))
		if len(v) < 2 {
			return nil
		}
		p.moveTo(point{v[0], v[1]})
		for i := 2; i+1 < len(v); i += 2 {
			p.lineTo(point{v[i], v[i+1]})
		}
		if n.name == "polygon" {
			p.closePath()
		}
	}
	return p
}

// bboxOf is n's object bounding box in its own user space.
func (r *renderer) bboxOf(n *node, st *style) bbox {
	r.tick()
	defer r.nest()()
	switch n.name {
	case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		if p := r.shapePath(n, st); p != nil {
			return p.bounds()
		}
	case "text":
		return r.layoutText(n, st).box
	case "image":
		x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
		w, h := r.length(n, st, "width", axisX, 0), r.length(n, st, "height", axisY, 0)
		var b bbox
		b.addPoint(point{x, y})
		b.addPoint(point{x + w, y + h})
		return b
	case "use":
		ref := r.doc.follow(n.href())
		if ref == nil || r.boxing[ref] {
			return bbox{}
		}
		r.boxing[ref] = true
		defer delete(r.boxing, ref)
		cs := r.computeStyle(ref, st)
		x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
		var b bbox
		switch ref.name { // as in use
		case "symbol":
			m := identity
			if cs.hasTransform {
				m = cs.transform
			}
			b.addBox(r.placedBox(ref, cs, n, x, y, true), m)
		case "svg":
			b.addBox(r.placedBox(ref, cs, n, 0, 0, true), translate(x, y))
		default:
			m := translate(x, y)
			if cs.hasTransform {
				m = m.mul(cs.transform)
			}
			b.addBox(r.bboxOf(ref, cs), m)
		}
		return b
	case "svg":
		if n != r.doc.root {
			return r.placedBox(n, st, n, 0, 0, false)
		}
		return r.contentBox(n, st)
	case "g", "a", "switch":
		return r.contentBox(n, st)
	}
	return bbox{}
}

// contentBox is the box around n's children.
func (r *renderer) contentBox(n *node, st *style) bbox {
	var b bbox
	for _, c := range elements(n) {
		if c.foreign || nonRendering[c.name] {
			continue
		}
		cs := r.computeStyle(c, st)
		if !cs.display {
			continue
		}
		m := identity
		if cs.hasTransform {
			m = cs.transform
		}
		b.addBox(r.bboxOf(c, cs), m)
	}
	return b
}

// placedBox is the box of what viewport draws, before it is clipped.
func (r *renderer) placedBox(n *node, st *style, sizeFrom *node, x, y float64, fromUse bool) bbox {
	var b bbox
	if p, ok := r.place(n, st, sizeFrom, x, y, fromUse); ok {
		b.addBox(r.contentBox(n, &p.st), p.inner)
	}
	return b
}

// paintSource resolves fill or stroke paint; nil paints nothing.
func (r *renderer) paintSource(p paint, st *style, ctm matrix, box func() bbox, opacity float64) source {
	switch p.kind {
	case paintNone:
		return nil
	case paintColor:
		return solidOf(p.color, opacity)
	case paintCurrent:
		return solidOf(st.color, opacity)
	case paintURL:
		ref := r.doc.lookup(p.url)
		if ref != nil {
			switch ref.name {
			case "linearGradient", "radialGradient":
				return r.resolveGradient(ref, ctm, box(), opacity, st)
			case "pattern":
				if src := r.resolvePattern(ref, ctm, box(), opacity, st); src != nil {
					return src
				}
				return nil
			}
		}
		if p.fallback != nil { // a color, never another reference
			return r.paintSource(*p.fallback, st, ctm, box, opacity)
		}
	}
	return nil
}

// fillPolys flattens a path to device polygons.
func fillPolys(p *path, ctm matrix, check func()) [][]point {
	lines := p.transform(ctm).flatten(tolerance, check)
	out := make([][]point, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.pts)
	}
	return out
}

func (r *renderer) fillPath(p *path, st *style, ctm matrix, op float64, box func() bbox) {
	src := r.paintSource(st.fill, st, ctm, box, st.fillOpacity*op)
	if src == nil {
		return
	}
	r.target.fill(r.raster(fillPolys(p, ctm, r.checkDeadline), st.fillRule), src)
}

func (r *renderer) strokePath(p *path, st *style, ctm matrix, op float64, box func() bbox) {
	if st.strokeWidth <= 0 {
		return
	}
	src := r.paintSource(st.stroke, st, ctm, box, st.strokeOpacity*op)
	if src == nil {
		return
	}
	o := strokeOpts{width: st.strokeWidth, cap: st.lineCap, join: st.lineJoin, miterLimit: st.miterLimit,
		dash: st.dash, dashOffset: st.dashOffset, check: r.checkDeadline}
	var polys [][]point
	if st.nonScaling {
		o.tol = tolerance
		polys = strokePolys(p.transform(ctm).flatten(tolerance, r.checkDeadline), o)
	} else {
		s := ctm.maxScale()
		if s <= 0 {
			return
		}
		o.tol = tolerance / s
		polys = strokePolys(p.flatten(o.tol, r.checkDeadline), o)
		for _, poly := range polys {
			for i, q := range poly {
				poly[i] = ctm.apply(q)
			}
		}
	}
	r.target.fill(r.raster(polys, ruleNonZero), src)
}

func (r *renderer) drawShape(st *style, ctm matrix, p *path, op float64, markers bool) {
	if !st.visible {
		return
	}
	var box *bbox
	boxFn := func() bbox {
		if box == nil {
			b := p.bounds()
			box = &b
		}
		return *box
	}
	if st.strokeFirst {
		r.strokePath(p, st, ctm, op, boxFn)
		r.fillPath(p, st, ctm, op, boxFn)
	} else {
		r.fillPath(p, st, ctm, op, boxFn)
		r.strokePath(p, st, ctm, op, boxFn)
	}
	if markers {
		r.drawMarkers(p, st, ctm)
	}
}

// vertex is a marker position with incoming and outgoing directions.
type vertex struct {
	p       point
	in, out point
}

func (r *renderer) drawMarkers(p *path, st *style, ctm matrix) {
	vs := make([]vertex, 0, len(p.ops))
	var cur, start point
	startIdx := -1
	i := 0
	for _, op := range p.ops {
		switch op {
		case segMove:
			cur, start = p.pts[i], p.pts[i]
			vs = append(vs, vertex{p: cur})
			startIdx = len(vs) - 1
			i++
		case segLine:
			e := p.pts[i]
			d := e.sub(cur)
			vs[len(vs)-1].out = d
			vs = append(vs, vertex{p: e, in: d})
			cur = e
			i++
		case segQuad:
			c, e := p.pts[i], p.pts[i+1]
			vs[len(vs)-1].out = firstNonZero(c.sub(cur), e.sub(cur))
			vs = append(vs, vertex{p: e, in: firstNonZero(e.sub(c), e.sub(cur))})
			cur = e
			i += 2
		case segCubic:
			c1, c2, e := p.pts[i], p.pts[i+1], p.pts[i+2]
			vs[len(vs)-1].out = firstNonZero(c1.sub(cur), c2.sub(cur), e.sub(cur))
			vs = append(vs, vertex{p: e, in: firstNonZero(e.sub(c2), e.sub(c1), e.sub(cur))})
			cur = e
			i += 3
		case segClose:
			d := start.sub(cur)
			if d.len() > 0 {
				vs[len(vs)-1].out = d
				vs = append(vs, vertex{p: start, in: d})
			} else {
				d = vs[len(vs)-1].in
			}
			// The closing vertex and the subpath start share directions.
			if startIdx >= 0 {
				vs[len(vs)-1].out = vs[startIdx].out
				vs[startIdx].in = d
			}
			cur = start
		}
	}
	if len(vs) == 0 {
		return
	}
	angle := func(v vertex) float64 {
		a, b := v.in.unit(), v.out.unit()
		d := a.add(b)
		switch {
		case a == point{}:
			d = b
		case b == point{}:
			d = a
		case d.len() < 1e-9:
			d = a
		}
		return math.Atan2(d.y, d.x) * 180 / math.Pi
	}
	for k, v := range vs {
		ref := st.markerMid
		if k == 0 {
			ref = st.markerStart
		} else if k == len(vs)-1 {
			ref = st.markerEnd
		}
		if ref == "" {
			continue
		}
		m := r.doc.lookup(ref)
		if m == nil || m.name != "marker" || r.active[m] {
			continue
		}
		r.drawMarker(m, v.p, angle(v), k == 0, st, ctm)
	}
}

func firstNonZero(ds ...point) point {
	for _, d := range ds {
		if d.len() > 1e-12 {
			return d
		}
	}
	return point{}
}

// markerIsCut reports whether m's shapes reach out of its tile, where viewers
// cut them off and kx does not.
func (r *renderer) markerIsCut(m *node, ms *style, vbT matrix, w, h float64) bool {
	cut, ok := r.cutMarker[m]
	if !ok {
		var b bbox
		b.addBox(r.contentBox(m, ms), vbT)
		slack := 0.02 * max(w, h) // nothing to see
		cut = b.ok && (b.x0 < -slack || b.y0 < -slack || b.x1 > w+slack || b.y1 > h+slack)
		if r.cutMarker == nil {
			r.cutMarker = map[*node]bool{}
		}
		r.cutMarker[m] = cut
	}
	return cut
}

func (r *renderer) drawMarker(m *node, at point, auto float64, isStart bool, st *style, ctm matrix) {
	ms := r.styleOf(m)
	lc := ms.lc()
	get := func(k string, def float64, axis int) float64 {
		if l, ok := parseLength(m.attr(k)); ok {
			return lc.resolve(l, axis)
		}
		return def
	}
	mw, mh := get("markerWidth", 3, axisX), get("markerHeight", 3, axisY)
	if mw <= 0 || mh <= 0 {
		return
	}
	angle := 0.0
	switch o := strings.TrimSpace(m.attr("orient")); o {
	case "auto":
		angle = auto
	case "auto-start-reverse":
		angle = auto
		if isStart {
			angle += 180
		}
	default:
		o = strings.TrimSuffix(o, "deg")
		if f, ok := num(o); ok {
			angle = f
		}
	}
	t := ctm.mul(translate(at.x, at.y)).mul(rotate(angle))
	if m.attr("markerUnits") != "userSpaceOnUse" {
		t = t.mul(scale(st.strokeWidth, st.strokeWidth))
	}
	vbT := identity
	if vb, ok := parseViewBox(m.attr("viewBox")); ok {
		vbT = viewBoxTransform(vb, parseAspect(m.attr("preserveAspectRatio")), 0, 0, mw, mh)
	}
	if !ms.overflowVisible && r.markerIsCut(m, ms, vbT, mw, mh) {
		r.note("marker clipping")
	}
	ref := vbT.apply(point{get("refX", 0, axisX), get("refY", 0, axisY)})
	t = t.mul(translate(-ref.x, -ref.y)).mul(vbT)
	if !t.valid() {
		return
	}
	r.active[m] = true
	defer delete(r.active, m)
	for _, c := range m.children {
		r.renderNode(c, ms, t)
	}
}

// placement is where a nested <svg> or a <symbol> puts its content.
type placement struct {
	x, y, w, h float64
	inner      matrix // from the content to the outer coordinates
	st         style  // with the size that % refers to
}

// place finds the placement of n. sizeFrom is n, or the use element that
// gives the size. ok is false if nothing is shown.
func (r *renderer) place(n *node, st *style, sizeFrom *node, x, y float64, fromUse bool) (p placement, ok bool) {
	x += r.length(n, st, "x", axisX, 0)
	y += r.length(n, st, "y", axisY, 0)
	w := r.length(sizeFrom, st, "width", axisX, -1)
	h := r.length(sizeFrom, st, "height", axisY, -1)
	if w < 0 {
		w = r.length(n, st, "width", axisX, st.vw)
		if fromUse && !n.has("width") {
			w = st.vw
		}
	}
	if h < 0 {
		h = r.length(n, st, "height", axisY, st.vh)
		if fromUse && !n.has("height") {
			h = st.vh
		}
	}
	if w <= 0 || h <= 0 {
		return p, false
	}
	p = placement{x: x, y: y, w: w, h: h, inner: translate(x, y), st: *st}
	p.st.vw, p.st.vh = w, h
	if vb, ok := parseViewBox(n.attr("viewBox")); ok {
		p.inner = viewBoxTransform(vb, parseAspect(n.attr("preserveAspectRatio")), x, y, w, h)
		p.st.vw, p.st.vh = vb.w, vb.h
	}
	return p, true
}

// viewport renders a nested <svg> (or a <symbol> through <use>, with
// the use element's size) as a new viewport.
func (r *renderer) viewport(n *node, st *style, ctm matrix, sizeFrom *node, x, y float64, fromUse bool) {
	p, ok := r.place(n, st, sizeFrom, x, y, fromUse)
	if !ok {
		return
	}
	x, y, w, h := p.x, p.y, p.w, p.h
	inner := ctm.mul(p.inner)
	var clip [][]point
	if !st.overflowVisible {
		c := []point{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
		for i := range c {
			c[i] = ctm.apply(c[i])
		}
		// An axis-aligned clip that covers the canvas changes nothing.
		if !coversCanvas(c, r.w, r.h) {
			clip = [][]point{c}
		}
	}
	r.group(n, st, ctm, clip, 0, func(float64) {
		for _, c := range n.children {
			r.renderNode(c, &p.st, inner)
		}
	})
}

func coversCanvas(c []point, w, h int) bool {
	var b bbox
	for _, p := range c {
		b.addPoint(p)
	}
	axis := (c[0].y == c[1].y || c[0].x == c[1].x)
	return axis && b.x0 <= 0 && b.y0 <= 0 && b.x1 >= float64(w) && b.y1 >= float64(h)
}

func (r *renderer) use(n *node, st *style, ctm matrix) {
	href := n.href()
	ref := r.doc.follow(href)
	if ref == nil {
		return
	}
	if r.active[ref] || isAncestor(ref, n) {
		return // a reference cycle draws nothing
	}
	x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
	r.active[ref] = true
	defer delete(r.active, ref)
	r.group(n, st, ctm, nil, 0, func(float64) {
		switch ref.name {
		case "symbol":
			rs := r.computeStyle(ref, st)
			if !rs.display {
				return
			}
			m := ctm
			if rs.hasTransform {
				m = m.mul(rs.transform)
			}
			r.viewport(ref, rs, m, n, x, y, true)
		case "svg":
			r.renderNodeAt(ref, st, ctm.mul(translate(x, y)), n)
		default:
			r.renderNode(ref, st, ctm.mul(translate(x, y)))
		}
	})
}

// renderNodeAt draws a referenced <svg> with the use element's size.
func (r *renderer) renderNodeAt(ref *node, st *style, ctm matrix, use *node) {
	rs := r.computeStyle(ref, st)
	if !rs.display {
		return
	}
	r.tick()
	r.viewport(ref, rs, ctm, use, 0, 0, true)
}

func isAncestor(a, n *node) bool {
	for p := n; p != nil; p = p.parent {
		if p == a {
			return true
		}
	}
	return false
}

// clipFactor computes a clipPath as per-pixel coverage.
func (r *renderer) clipFactor(ref string, n *node, st *style, ctm matrix, depth int) []float32 {
	out := make([]float32, r.w*r.h)
	cp := r.doc.lookup(ref)
	if cp == nil || cp.name != "clipPath" || depth > 8 || r.active[cp] {
		return out
	}
	r.active[cp] = true
	defer delete(r.active, cp)
	cps := r.styleOf(cp)
	m := ctm
	if cps.hasTransform {
		m = m.mul(cps.transform)
	}
	if cp.attr("clipPathUnits") == "objectBoundingBox" {
		b := r.bboxOf(n, st).rect()
		if b.empty() {
			return out
		}
		m = m.mul(translate(b.x, b.y)).mul(scale(b.w, b.h))
	}
	for _, c := range elements(cp) {
		if c.foreign {
			continue
		}
		cs := r.computeStyle(c, cps)
		if !cs.display || !cs.visible {
			continue
		}
		cm := m
		if cs.hasTransform {
			cm = cm.mul(cs.transform)
		}
		var polys [][]point
		target := c
		if c.name == "use" {
			target = r.doc.follow(c.href())
			if target == nil || r.active[target] {
				continue
			}
			cm = cm.mul(translate(r.length(c, cs, "x", axisX, 0), r.length(c, cs, "y", axisY, 0)))
			cs = r.computeStyle(target, cs)
			if cs.hasTransform {
				cm = cm.mul(cs.transform)
			}
		}
		r.tick()
		switch target.name {
		case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
			if p := r.shapePath(target, cs); p != nil {
				polys = fillPolys(p, cm, r.checkDeadline)
			}
		case "text":
			tl := r.layoutText(target, cs)
			points := 0
			for _, g := range tl.glyphs {
				if g.hidden {
					continue
				}
				r.checkDeadline()
				for _, poly := range fillPolys(g.fc.glyph(g.gi).p, cm.mul(g.matrix()), r.checkDeadline) {
					if points += len(poly); points > maxPoints {
						panic(tooManyPoints())
					}
					polys = append(polys, poly)
				}
			}
		}
		mk := r.raster(polys, cs.clipRule)
		if mk == nil {
			continue
		}
		mk.rows(func(y, x0, x1 int, cov []float32) {
			for i, v := range cov {
				o := &out[y*r.w+x0+i]
				*o = *o + v - *o*v
			}
		})
	}
	if cps.clipPath != "" {
		f := r.clipFactor(cps.clipPath, n, st, ctm, depth+1)
		for i := range out {
			out[i] *= f[i]
		}
	}
	return out
}

// maskFactor renders a mask and returns its luminance (or alpha).
func (r *renderer) maskFactor(ref string, n *node, st *style, ctm matrix) []float32 {
	out := make([]float32, r.w*r.h)
	mk := r.doc.lookup(ref)
	if mk == nil || mk.name != "mask" || r.active[mk] {
		return out
	}
	r.active[mk] = true
	defer delete(r.active, mk)
	ms := r.styleOf(mk)
	var box rect
	needBox := mk.attr("maskUnits") != "userSpaceOnUse" || mk.attr("maskContentUnits") == "objectBoundingBox"
	if needBox {
		box = r.bboxOf(n, st).rect()
		if box.empty() {
			return out
		}
	}
	// The mask region.
	var region rect
	if mk.attr("maskUnits") == "userSpaceOnUse" {
		region = rect{r.length(mk, st, "x", axisX, -0.1*st.vw), r.length(mk, st, "y", axisY, -0.1*st.vh),
			r.length(mk, st, "width", axisX, 1.2*st.vw), r.length(mk, st, "height", axisY, 1.2*st.vh)}
	} else {
		frac := func(k string, def float64) float64 {
			l, ok := parseLength(mk.attr(k))
			if !ok {
				return def
			}
			if l.unit == "%" {
				return l.v / 100
			}
			return l.v
		}
		region = rect{box.x + frac("x", -0.1)*box.w, box.y + frac("y", -0.1)*box.h, frac("width", 1.2) * box.w, frac("height", 1.2) * box.h}
	}
	if region.empty() {
		return out
	}
	content := ctm
	if mk.attr("maskContentUnits") == "objectBoundingBox" {
		content = content.mul(translate(box.x, box.y)).mul(scale(box.w, box.h))
	}
	if r.layers >= r.maxLayers {
		panic(&limitErr{fmt.Sprintf("more than %d nested groups with opacity, clip or mask at %dx%d", r.maxLayers, r.w, r.h)})
	}
	saved := r.target
	r.target = newLayer(r.w, r.h)
	r.layers++
	for _, c := range mk.children {
		r.renderNode(c, ms, content)
	}
	lay := r.target
	r.target = saved
	r.layers--
	poly := []point{{region.x, region.y}, {region.x + region.w, region.y}, {region.x + region.w, region.y + region.h}, {region.x, region.y + region.h}}
	for i := range poly {
		poly[i] = ctm.apply(poly[i])
	}
	reg := r.raster([][]point{poly}, ruleNonZero)
	if reg == nil {
		return out
	}
	spread(out, reg, r.w)
	for i := range out {
		if out[i] == 0 {
			continue
		}
		p := lay.pix[4*i : 4*i+4]
		v := p[3]
		if !ms.maskAlpha {
			v = 0.2125*p[0] + 0.7154*p[1] + 0.0721*p[2]
		}
		out[i] *= v
	}
	return out
}

// replaced notes a font once, as it was first spelled: names have no case.
func (r *renderer) replaced(name, by string) {
	for n := range r.fonts {
		if strings.EqualFold(n, name) {
			return
		}
	}
	r.fonts[name] = by
}

func (r *renderer) drawText(tl *textLayout, ctm matrix, op float64) {
	if tl.path {
		r.note("textPath")
	}
	r.missing += tl.missing
	box := func() bbox { return tl.box }
	for i := 0; i < len(tl.glyphs); {
		j := i
		for j < len(tl.glyphs) && tl.glyphs[j].st == tl.glyphs[i].st {
			j++
		}
		gs := tl.glyphs[i].st
		if gs.visible {
			if name := replacedFont(gs.fontFamily); name != "" {
				r.replaced(name, famNames[pickFamily(gs.fontFamily)])
			}
			p := &path{}
			for _, g := range tl.glyphs[i:j] {
				if g.hidden {
					continue
				}
				r.tick()
				p.appendPath(g.fc.glyph(g.gi).p.transform(g.matrix()))
				if len(p.ops) > maxPoints { // each gives a point or more
					panic(tooManyPoints())
				}
			}
			if !p.empty() {
				if gs.strokeFirst {
					r.strokePath(p, gs, ctm, op, box)
					r.fillPath(p, gs, ctm, op, box)
				} else {
					r.fillPath(p, gs, ctm, op, box)
					r.strokePath(p, gs, ctm, op, box)
				}
			}
		}
		i = j
	}
	for _, d := range tl.decos {
		if !d.st.visible {
			continue
		}
		p := &path{}
		p.moveTo(point{d.r.x, d.r.y})
		p.lineTo(point{d.r.x + d.r.w, d.r.y})
		p.lineTo(point{d.r.x + d.r.w, d.r.y + d.r.h})
		p.lineTo(point{d.r.x, d.r.y + d.r.h})
		p.closePath()
		if src := r.paintSource(d.st.fill, d.st, ctm, box, d.st.fillOpacity*op); src != nil {
			r.target.fill(r.raster(fillPolys(p, ctm, r.checkDeadline), ruleNonZero), src)
		}
	}
}

func (r *renderer) drawImage(n *node, st *style, ctm matrix, op float64) {
	if !st.visible {
		return
	}
	href := n.href()
	if !strings.HasPrefix(href, "data:") {
		if href != "" {
			r.note("external image")
		}
		return
	}
	m, kind := decodeDataImage(href)
	if m == nil {
		switch kind {
		case "svg":
			r.note("SVG inside <image>")
		case "large":
			r.note("image too large")
		default:
			r.note("unreadable image")
		}
		return
	}
	ib := m.Bounds()
	iw, ih := float64(ib.Dx()), float64(ib.Dy())
	x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
	w, h := r.length(n, st, "width", axisX, -1), r.length(n, st, "height", axisY, -1)
	switch {
	case w < 0 && h < 0:
		w, h = iw, ih
	case w < 0:
		w = h * iw / ih
	case h < 0:
		h = w * ih / iw
	}
	if w <= 0 || h <= 0 {
		return
	}
	a := parseAspect(n.attr("preserveAspectRatio"))
	t := ctm.mul(viewBoxTransform(rect{0, 0, iw, ih}, a, x, y, w, h))
	inv, ok := t.invert()
	if !ok {
		return
	}
	// Draw the image rectangle, clipped to the viewport for "slice".
	var poly []point
	if a.slice {
		poly = []point{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
		for i := range poly {
			poly[i] = ctm.apply(poly[i])
		}
	} else {
		poly = []point{t.apply(point{0, 0}), t.apply(point{iw, 0}), t.apply(point{iw, ih}), t.apply(point{0, ih})}
	}
	r.target.fill(r.raster([][]point{poly}, ruleNonZero), &imageSource{m: m, inv: inv, opacity: float32(op), nearest: st.pixelated})
}

// pixelSize is the memory for a decoded pixel. A PNG may have 16 bits per
// channel.
func pixelSize(m color.Model) int {
	switch m {
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	}
	return 4
}

// decodeDataImage decodes a data: URI raster image.
func decodeDataImage(uri string) (image.Image, string) {
	comma := strings.IndexByte(uri, ',')
	if comma < 0 {
		return nil, ""
	}
	meta := strings.ToLower(uri[5:comma])
	payload := uri[comma+1:]
	if strings.Contains(meta, "svg") {
		return nil, "svg"
	}
	var data []byte
	if strings.HasSuffix(meta, ";base64") {
		clean := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, payload)
		b, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(clean, "="))
			if err != nil {
				return nil, ""
			}
		}
		data = b
	} else {
		s, err := url.PathUnescape(payload)
		if err != nil {
			return nil, ""
		}
		data = []byte(s)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && img.TooBig(cfg.Width, cfg.Height*pixelSize(cfg.ColorModel)/4) {
		return nil, "large"
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageDim || cfg.Height > maxImageDim {
		return nil, ""
	}
	if format == "webp" {
		// The registered x/image decoder gets lossy colors wrong; see
		// img.DecodeWebP.
		m, err := img.DecodeWebP(data, cfg.Width, cfg.Height)
		if err != nil {
			return nil, ""
		}
		return m, ""
	}
	m, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ""
	}
	return m, ""
}

// foreignObject holds HTML, which kx does not lay out. Its text is drawn
// as centered lines in the object's box, which is how diagram tools
// (Mermaid, draw.io) use it; anything else is reported.
func (r *renderer) foreignObject(n *node, st *style, ctm matrix) {
	var lines []string
	var cur strings.Builder
	flush := func() {
		if s := strings.Join(strings.Fields(cur.String()), " "); s != "" {
			lines = append(lines, s)
		}
		cur.Reset()
	}
	blocks := map[string]bool{"div": true, "p": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "ul": true, "ol": true, "table": true}
	var walk func(c *node)
	walk = func(c *node) {
		if c.name == "" {
			cur.WriteString(c.text)
			return
		}
		switch strings.ToLower(c.name) {
		case "br":
			flush()
			return
		case "style", "script", "img", "svg":
			return
		}
		if blocks[strings.ToLower(c.name)] {
			flush()
		}
		for _, k := range c.children {
			walk(k)
		}
		if blocks[strings.ToLower(c.name)] {
			flush()
		}
	}
	for _, c := range n.children {
		walk(c)
	}
	flush()
	if len(lines) == 0 {
		r.note("foreignObject")
		return
	}
	r.note("foreignObject as plain text")
	if err := loadFaces(); err != nil {
		return
	}
	x, y := r.length(n, st, "x", axisX, 0), r.length(n, st, "y", axisY, 0)
	w, h := r.length(n, st, "width", axisX, 0), r.length(n, st, "height", axisY, 0)
	ts := *st
	ts.anchor = anchorMiddle
	ts.baseline = ""
	fc := pickFace(ts.fontFamily, ts.fontWeight)
	lh := ts.fontSize * 1.2
	top := y + (h-lh*float64(len(lines)))/2
	tb := &textBuilder{r: r}
	var xs, ys []float64
	for i, l := range lines {
		k := len(tb.chars)
		tb.addText(l, &ts, 0)
		for len(xs) < len(tb.chars) {
			xs, ys = append(xs, math.NaN()), append(ys, math.NaN())
		}
		if k < len(tb.chars) {
			xs[k] = x + w/2
			ys[k] = top + float64(i)*lh + (lh-(fc.ascent+fc.descent)*ts.fontSize)/2 + fc.ascent*ts.fontSize
		}
	}
	tb.x, tb.y, tb.dx, tb.dy = xs, ys, nans(len(xs)), nans(len(xs))
	r.group(n, st, ctm, nil, 0, func(op float64) {
		r.drawText(tb.layout(), ctm, op)
	})
}

// ErrLimit is wrapped by errors from limits (exit 8).
var ErrLimit = errLimit

// IsLimit reports whether err is a limit error.
func IsLimit(err error) bool { return errors.Is(err, errLimit) }
