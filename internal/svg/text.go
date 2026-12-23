// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"embed"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// The embedded faces: subsets of Liberation Fonts 2.1.5, metric
// compatible with Times New Roman, Arial and Courier New (see
// fonts/gen.sh and fonts/OFL.txt).
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

const (
	famSerif = iota
	famSans
	famMono
)

var famNames = [3]string{"serif", "sans", "mono"}

type face struct {
	f       *sfnt.Font
	upem    float64
	ppem    fixed.Int26_6
	ascent  float64 // em units, positive
	descent float64
	xHeight float64
	mu      sync.Mutex
	buf     sfnt.Buffer
	glyphs  map[sfnt.GlyphIndex]*glyph
}

type glyph struct {
	p   *path // em units, y down
	adv float64
}

var (
	facesOnce sync.Once
	faces     [3][2]*face // family, bold
	facesErr  error
)

func loadFaces() error {
	facesOnce.Do(func() {
		for fam, name := range famNames {
			for b, w := range []string{"regular", "bold"} {
				data, err := fontFiles.ReadFile("fonts/" + name + "-" + w + ".ttf")
				if err != nil {
					facesErr = err
					return
				}
				f, err := sfnt.Parse(data)
				if err != nil {
					facesErr = err
					return
				}
				fc := &face{f: f, upem: float64(f.UnitsPerEm()), glyphs: map[sfnt.GlyphIndex]*glyph{}}
				fc.ppem = fixed.I(int(f.UnitsPerEm()))
				m, err := f.Metrics(&fc.buf, fc.ppem, font.HintingNone)
				if err == nil {
					fc.ascent = float64(m.Ascent) / 64 / fc.upem
					fc.descent = float64(m.Descent) / 64 / fc.upem
					fc.xHeight = float64(m.XHeight) / 64 / fc.upem
				}
				if fc.xHeight <= 0 {
					fc.xHeight = 0.5
				}
				faces[fam][b] = fc
			}
		}
	})
	return facesErr
}

// pickFace maps a CSS font-family list onto the embedded faces.
func pickFace(families string, weight int) *face {
	b := 0
	if weight >= 600 {
		b = 1
	}
	return faces[pickFamily(families)][b]
}

func pickFamily(families string) int {
	for _, f := range strings.Split(families, ",") {
		if k, ok := familyOf(strings.ToLower(familyName(f))); ok {
			return k
		}
	}
	return famSerif // as browsers do
}

// familyName is one entry of a font-family list without its quotes.
func familyName(f string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(f), `"'`))
}

// replacedFont is the first font of a font-family list, if the embedded one
// drawn for it has other letter widths; else "".
func replacedFont(families string) string {
	first, _, _ := strings.Cut(families, ",")
	name := familyName(first)
	if sameWidths[strings.ToLower(name)] {
		return ""
	}
	return name
}

// sameWidths are the names that the embedded fonts stand for: the CSS generic
// ones, which leave the choice to the renderer, and those of fonts with the
// same letter widths.
var sameWidths = map[string]bool{
	"serif": true, "sans-serif": true, "sans": true, "monospace": true, "cursive": true, "fantasy": true,
	"system-ui": true, "ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true,
	"-apple-system": true, "blinkmacsystemfont": true,
	"times": true, "times new roman": true, "liberation serif": true, "tinos": true, "nimbus roman": true,
	"arial": true, "helvetica": true, "liberation sans": true, "arimo": true, "nimbus sans": true,
	"courier": true, "courier new": true, "liberation mono": true, "cousine": true, "nimbus mono": true,
}

func familyOf(f string) (int, bool) {
	switch f {
	case "serif", "times", "times new roman", "georgia", "cambria", "garamond", "palatino",
		"palatino linotype", "book antiqua", "liberation serif", "tinos", "dejavu serif",
		"noto serif", "nimbus roman", "computer modern", "cmr10", "ui-serif", "baskerville":
		return famSerif, true
	case "monospace", "courier", "courier new", "consolas", "menlo", "monaco", "lucida console",
		"liberation mono", "cousine", "ui-monospace", "sf mono", "andale mono", "fixed":
		return famMono, true
	case "sans-serif", "sans", "arial", "helvetica", "helvetica neue", "verdana", "tahoma",
		"trebuchet ms", "segoe ui", "roboto", "open sans", "lato", "inter", "system-ui",
		"-apple-system", "blinkmacsystemfont", "ui-sans-serif", "liberation sans", "arimo",
		"dejavu sans", "noto sans", "ubuntu", "cantarell", "bitstream vera sans", "calibri",
		"lucida grande", "geneva", "source sans pro", "fira sans", "nimbus sans", "cursive", "fantasy":
		return famSans, true
	}
	switch {
	case strings.Contains(f, "mono") || strings.Contains(f, "code") || strings.Contains(f, "courier"):
		return famMono, true
	case strings.Contains(f, "sans"):
		return famSans, true
	case strings.Contains(f, "serif"):
		return famSerif, true
	}
	return 0, false
}

func (fc *face) index(r rune) (sfnt.GlyphIndex, bool) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	gi, err := fc.f.GlyphIndex(&fc.buf, r)
	return gi, err == nil && gi != 0
}

func (fc *face) glyph(gi sfnt.GlyphIndex) *glyph {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if g, ok := fc.glyphs[gi]; ok {
		return g
	}
	g := &glyph{p: &path{}}
	if gi == 0 {
		// Characters the fonts lack show as an outlined box ("tofu").
		g.adv = 0.6
		box := func(x0, y0, x1, y1 float64, cw bool) {
			g.p.moveTo(point{x0, y0})
			if cw {
				g.p.lineTo(point{x1, y0})
				g.p.lineTo(point{x1, y1})
				g.p.lineTo(point{x0, y1})
			} else {
				g.p.lineTo(point{x0, y1})
				g.p.lineTo(point{x1, y1})
				g.p.lineTo(point{x1, y0})
			}
			g.p.closePath()
		}
		box(0.08, -0.7, 0.52, 0, true)
		box(0.13, -0.65, 0.47, -0.05, false)
		fc.glyphs[gi] = g
		return g
	}
	if adv, err := fc.f.GlyphAdvance(&fc.buf, gi, fc.ppem, font.HintingNone); err == nil {
		g.adv = float64(adv) / 64 / fc.upem
	}
	segs, err := fc.f.LoadGlyph(&fc.buf, gi, fc.ppem, nil)
	if err == nil {
		k := 1 / (64 * fc.upem)
		pt := func(p fixed.Point26_6) point { return point{float64(p.X) * k, float64(p.Y) * k} }
		for _, s := range segs {
			switch s.Op {
			case sfnt.SegmentOpMoveTo:
				if !g.p.empty() {
					g.p.closePath()
				}
				g.p.moveTo(pt(s.Args[0]))
			case sfnt.SegmentOpLineTo:
				g.p.lineTo(pt(s.Args[0]))
			case sfnt.SegmentOpQuadTo:
				g.p.quadTo(pt(s.Args[0]), pt(s.Args[1]))
			case sfnt.SegmentOpCubeTo:
				g.p.cubeTo(pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2]))
			}
		}
		if !g.p.empty() {
			g.p.closePath()
		}
	}
	fc.glyphs[gi] = g
	return g
}

func (fc *face) kern(a, b sfnt.GlyphIndex) float64 {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	k, err := fc.f.Kern(&fc.buf, a, b, fc.ppem, font.HintingNone)
	if err != nil {
		return 0
	}
	return float64(k) / 64 / fc.upem
}

// placed is a positioned glyph.
type placed struct {
	fc     *face
	gi     sfnt.GlyphIndex
	x, y   float64
	size   float64
	italic bool
	sx     float64 // horizontal stretch (textLength with spacingAndGlyphs); 0 means 1
	st     *style
	adv    float64
	on     *alongPath // nil unless the glyph follows a textPath
	hidden bool       // off the end of its path
	rot    float64    // degrees, for glyphs on a path
	yoff   float64    // offset across the path (baseline, dy)
}

// alongPath is a textPath's geometry, flattened, with lengths.
type alongPath struct {
	pts    []point
	cum    []float64
	offset float64
}

// textPaths holds the lines of each path with text on it: many <textPath> can
// refer to the same one.
type textPaths struct {
	m      map[*node]*alongPath
	points int
}

// textPath gives the line for text along ref, a <path>; nil if it has none.
func (r *renderer) textPath(ref *node, offset string, lc lengthCtx) *alongPath {
	line, ok := r.textPaths.m[ref]
	if !ok {
		line = &alongPath{}
		if lines := parsePathData(ref.attr("d")).transform(r.styleOf(ref).transform).flatten(0.05, r.checkDeadline); len(lines) > 0 {
			line.pts = lines[0].pts // text follows the first subpath
		}
		if r.textPaths.points += len(line.pts); r.textPaths.points > maxPoints {
			panic(tooManyPoints())
		}
		line.cum = make([]float64, len(line.pts))
		for i := 1; i < len(line.pts); i++ {
			line.cum[i] = line.cum[i-1] + line.pts[i].sub(line.pts[i-1]).len()
		}
		r.textPaths.m[ref] = line
	}
	if len(line.pts) < 2 {
		return nil
	}
	ap := &alongPath{pts: line.pts, cum: line.cum}
	if l, ok := parseLength(offset); ok {
		if l.unit == "%" {
			ap.offset = l.v / 100 * ap.cum[len(ap.cum)-1]
		} else {
			ap.offset = lc.resolve(l, axisX)
		}
	}
	return ap
}

// at gives the point and direction (degrees) at distance d.
func (ap *alongPath) at(d float64) (point, float64, bool) {
	total := ap.cum[len(ap.cum)-1]
	if d < 0 || d > total {
		return point{}, 0, false
	}
	// The first point at or after d, from the second to the last.
	i := 1 + sort.SearchFloat64s(ap.cum[1:len(ap.cum)-1], d)
	a, b := ap.pts[i-1], ap.pts[i]
	seg := ap.cum[i] - ap.cum[i-1]
	t := 0.0
	if seg > 0 {
		t = (d - ap.cum[i-1]) / seg
	}
	dir := b.sub(a)
	return a.lerp(b, t), math.Atan2(dir.y, dir.x) * 180 / math.Pi, true
}

func (g *placed) matrix() matrix {
	var m matrix
	if g.on != nil {
		m = translate(g.x, g.y).mul(rotate(g.rot)).mul(translate(-g.adv/2, g.yoff)).mul(scale(g.size, g.size))
	} else {
		sx := g.size
		if g.sx != 0 {
			sx *= g.sx
		}
		m = translate(g.x, g.y).mul(scale(sx, g.size))
	}
	if g.italic {
		m = m.mul(matrix{1, 0, -0.2, 1, 0, 0})
	}
	return m
}

type decoration struct {
	r  rect
	st *style
}

type textLayout struct {
	glyphs  []placed
	decos   []decoration
	box     bbox
	missing int
	path    bool // a textPath referred to no path
}

// tchar is one character after white-space processing.
type tchar struct {
	r     rune
	st    *style
	shift float64 // baseline-shift, user units, positive is up
	on    *alongPath
}

// textBuilder collects characters and per-character positions.
type textBuilder struct {
	r            *renderer
	chars        []tchar
	x, y, dx, dy []float64 // NaN when not set
	textPath     bool
	on           *alongPath // set while collecting a textPath's characters
	pathStarts   []int      // first character of each textPath
	lengths      []fitSpan  // textLength adjustments, innermost first
}

// fitSpan is an element with textLength: its characters [start, end)
// are spread (or stretched) to length.
type fitSpan struct {
	start, end int
	length     float64
	glyphs     bool // lengthAdjust="spacingAndGlyphs"
}

func (r *renderer) layoutText(n *node, st *style) *textLayout {
	if err := loadFaces(); err != nil {
		return &textLayout{}
	}
	tb := &textBuilder{r: r}
	type span struct {
		n          *node
		st         *style
		start, end int
	}
	var spans []span
	var walk func(n *node, st *style, shift float64)
	walk = func(n *node, st *style, shift float64) {
		r.checkDeadline()
		start := len(tb.chars)
		shift += baselineShift(st)
		for _, c := range n.children {
			if c.name == "" {
				tb.addText(c.text, st, shift)
				continue
			}
			if c.foreign {
				continue
			}
			switch c.name {
			case "tspan", "a", "textPath", "tref":
				cs := r.computeStyle(c, st)
				if !cs.display {
					continue
				}
				if c.name == "textPath" {
					ref := r.doc.follow(c.href())
					var ap *alongPath
					if ref != nil && ref.name == "path" {
						ap = r.textPath(ref, c.attr("startOffset"), cs.lc())
					}
					if ap == nil {
						tb.textPath = true // drawn straight
					}
					saved := tb.on
					tb.on = ap
					tb.pathStarts = append(tb.pathStarts, len(tb.chars))
					walk(c, cs, shift)
					tb.on = saved
					continue
				}
				walk(c, cs, shift)
			}
		}
		spans = append(spans, span{n, st, start, len(tb.chars)})
		if v, ok := n.attrs["textLength"]; ok {
			if l, ok := parseLength(v); ok && l.v > 0 {
				tb.lengths = append(tb.lengths, fitSpan{start, len(tb.chars), st.lc().resolve(l, axisX), n.attr("lengthAdjust") == "spacingAndGlyphs"})
			}
		}
	}
	walk(n, st, 0)
	// Trailing white space is dropped (leading was never added).
	for len(tb.chars) > 0 && !tb.chars[len(tb.chars)-1].st.preserveSpace && tb.chars[len(tb.chars)-1].r == ' ' {
		tb.chars = tb.chars[:len(tb.chars)-1]
	}
	count := len(tb.chars)
	tb.x, tb.y, tb.dx, tb.dy = nans(count), nans(count), nans(count), nans(count)
	// Spans were appended innermost first; apply outermost first so that
	// inner attributes win.
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		if s.n.name == "textPath" {
			continue // textPath has no x, y, dx or dy
		}
		lc := s.st.lc()
		apply := func(attr string, dst []float64, axis int) {
			v, ok := s.n.attrs[attr]
			if !ok {
				return
			}
			k := s.start
			for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
				if k >= s.end || k >= count {
					break
				}
				if l, ok := parseLength(f); ok {
					dst[k] = lc.resolve(l, axis)
				}
				k++
			}
		}
		apply("x", tb.x, axisX)
		apply("y", tb.y, axisY)
		apply("dx", tb.dx, axisX)
		apply("dy", tb.dy, axisY)
	}
	return tb.layout()
}

func nans(n int) []float64 {
	s := make([]float64, n)
	for i := range s {
		s[i] = math.NaN()
	}
	return s
}

func baselineShift(st *style) float64 {
	switch v := st.baselineShift; v {
	case "", "baseline":
		return 0
	case "super":
		return st.fontSize * 0.33
	case "sub":
		return -st.fontSize * 0.2
	default:
		if l, ok := parseLength(v); ok {
			if l.unit == "%" {
				return l.v / 100 * st.fontSize
			}
			return st.lc().resolve(l, axisY)
		}
	}
	return 0
}

func (tb *textBuilder) addText(s string, st *style, shift float64) {
	for _, r := range s {
		if !st.preserveSpace {
			switch r {
			case '\n', '\r':
				continue
			case '\t':
				r = ' '
			}
			if r == ' ' {
				// Collapse runs of spaces; drop leading ones.
				if len(tb.chars) == 0 || tb.chars[len(tb.chars)-1].r == ' ' {
					continue
				}
			}
		} else if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if len(tb.chars) >= maxChars {
			panic(&limitErr{fmt.Sprintf("more than %d characters in one text", maxChars)})
		}
		tb.chars = append(tb.chars, tchar{r: r, st: st, shift: shift, on: tb.on})
	}
}

// baselineOffset is how far below the given y the alphabetic baseline
// lies for a dominant-baseline value.
func baselineOffset(v string, fc *face, size float64) float64 {
	switch v {
	case "middle":
		return fc.xHeight / 2 * size
	case "central":
		return (fc.ascent - fc.descent) / 2 * size
	case "hanging":
		return fc.ascent * 0.8 * size
	case "text-before-edge", "text-top", "before-edge":
		return fc.ascent * size
	case "text-after-edge", "text-bottom", "after-edge", "ideographic":
		return -fc.descent * size
	case "mathematical":
		return fc.xHeight / 2 * size
	}
	return 0
}

func (tb *textBuilder) layout() *textLayout {
	tl := &textLayout{path: tb.textPath}
	for _, k := range tb.pathStarts {
		if k < len(tb.chars) && tb.chars[k].on != nil && math.IsNaN(tb.x[k]) {
			tb.x[k] = 0 // a textPath starts at the path's start
		}
	}
	type chunk struct {
		start, end int
		x0         float64
	}
	var chunks []chunk
	penX, penY := 0.0, 0.0
	absY := 0.0 // the last absolute y: on a path only dy and baselines offset
	var prev *placed
	for i, c := range tb.chars {
		newChunk := i == 0
		if !math.IsNaN(tb.x[i]) {
			penX = tb.x[i]
			newChunk = true
		}
		if !math.IsNaN(tb.y[i]) {
			penY = tb.y[i]
			absY = penY
			newChunk = true
		}
		if !math.IsNaN(tb.dx[i]) {
			penX += tb.dx[i]
		}
		if !math.IsNaN(tb.dy[i]) {
			penY += tb.dy[i]
		}
		if newChunk {
			if len(chunks) > 0 {
				chunks[len(chunks)-1].end = len(tl.glyphs)
			}
			chunks = append(chunks, chunk{start: len(tl.glyphs), x0: penX})
			prev = nil
		}
		st := c.st
		fc := pickFace(st.fontFamily, st.fontWeight)
		gi, ok := fc.index(c.r)
		if !ok && !unicode.IsSpace(c.r) && unicode.IsPrint(c.r) {
			// Try the other families before giving up.
			found := false
			for fam := range faces {
				if alt := faces[fam][0]; alt != fc {
					if g2, ok2 := alt.index(c.r); ok2 {
						fc, gi, found = alt, g2, true
						break
					}
				}
			}
			if !found {
				tl.missing++
			}
		}
		size := st.fontSize
		if prev != nil && prev.fc == fc && prev.size == size {
			penX += fc.kern(prev.gi, gi) * size
		}
		g := fc.glyph(gi)
		base := st.baseline
		if st.alignBaseline != "" && st.alignBaseline != "auto" && st.alignBaseline != "baseline" {
			base = st.alignBaseline
		}
		y := penY + baselineOffset(base, fc, size) - c.shift
		pg := placed{fc: fc, gi: gi, x: penX, y: y, size: size, italic: st.italic, st: st, adv: g.adv * size, on: c.on}
		if c.on != nil {
			pg.yoff = y - absY
		}
		tl.glyphs = append(tl.glyphs, pg)
		prev = &tl.glyphs[len(tl.glyphs)-1]
		penX += g.adv*size + st.letterSpacing
		if c.r == ' ' {
			penX += st.wordSpacing
		}
	}
	if len(chunks) > 0 {
		chunks[len(chunks)-1].end = len(tl.glyphs)
	}
	// textLength: spread or stretch, and move what follows in the chunk.
	chunkStart := make([]bool, len(tl.glyphs)+1)
	for _, ch := range chunks {
		chunkStart[ch.start] = true
	}
	for _, f := range tb.lengths {
		tb.r.checkDeadline()
		end := min(f.end, len(tl.glyphs))
		if end-f.start < 1 {
			continue
		}
		first, last := tl.glyphs[f.start], tl.glyphs[end-1]
		w := last.x + last.adv - first.x
		if w <= 0 {
			continue
		}
		delta := f.length - w
		if f.glyphs {
			k := f.length / w
			for i := f.start; i < end; i++ {
				g := &tl.glyphs[i]
				g.x = first.x + (g.x-first.x)*k
				g.adv *= k
				if g.sx == 0 {
					g.sx = 1
				}
				g.sx *= k
			}
		} else if n := end - f.start; n > 1 {
			for i := f.start; i < end; i++ {
				tl.glyphs[i].x += delta * float64(i-f.start) / float64(n-1)
			}
		} else {
			continue
		}
		for i := end; i < len(tl.glyphs) && !chunkStart[i]; i++ {
			tl.glyphs[i].x += delta
		}
	}
	for _, ch := range chunks {
		if ch.end <= ch.start {
			continue
		}
		first := tl.glyphs[ch.start]
		last := tl.glyphs[ch.end-1]
		w := last.x + last.adv - ch.x0
		shift := 0.0
		switch first.st.anchor {
		case anchorMiddle:
			shift = -w / 2
		case anchorEnd:
			shift = -w
		}
		for k := ch.start; k < ch.end; k++ {
			tl.glyphs[k].x += shift
		}
	}
	// Glyphs on a path: place each by the distance of its middle.
	for i := range tl.glyphs {
		g := &tl.glyphs[i]
		if g.on == nil {
			continue
		}
		p, deg, ok := g.on.at(g.on.offset + g.x + g.adv/2)
		if !ok {
			g.hidden = true
			continue
		}
		g.x, g.y, g.rot = p.x, p.y, deg
	}
	for _, g := range tl.glyphs {
		if g.hidden {
			continue
		}
		if g.on != nil {
			m := g.matrix()
			tl.box.addBox(bbox{0, -g.fc.ascent, g.adv / g.size, g.fc.descent, true}, m)
			continue
		}
		tl.box.addPoint(point{g.x, g.y - g.fc.ascent*g.size})
		tl.box.addPoint(point{g.x + g.adv, g.y + g.fc.descent*g.size})
		if d := g.st.decoration; d != "" && d != "none" {
			th := g.size * 0.06
			for _, kind := range strings.Fields(d) {
				var y float64
				switch kind {
				case "underline":
					y = g.y + g.size*0.1
				case "line-through":
					y = g.y - g.fc.xHeight*g.size/2 - th/2
				case "overline":
					y = g.y - g.fc.ascent*g.size
				default:
					continue
				}
				tl.decos = append(tl.decos, decoration{rect{g.x, y, g.adv, th}, g.st})
			}
		}
	}
	return tl
}
