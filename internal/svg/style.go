// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

type paintKind uint8

const (
	paintNone paintKind = iota
	paintColor
	paintCurrent // currentColor
	paintURL
)

type paint struct {
	kind     paintKind
	color    rgba
	url      string
	fallback *paint // after url(#x): a color, currentColor or none
}

const (
	ruleNonZero = iota
	ruleEvenOdd
)

const (
	capButt = iota
	capRound
	capSquare
)

const (
	joinMiter = iota
	joinRound
	joinBevel
)

const (
	anchorStart = iota
	anchorMiddle
	anchorEnd
)

// style is a computed style. Lengths are in user units of the element.
type style struct {
	fill, stroke                      paint
	fillOpacity, strokeOpacity        float64
	opacity                           float64
	fillRule, clipRule                int
	strokeWidth                       float64
	lineCap, lineJoin                 int
	miterLimit                        float64
	dash                              []float64
	dashOffset                        float64
	color                             rgba
	fontFamily                        string
	fontSize                          float64
	fontWeight                        int
	italic                            bool
	anchor                            int
	baseline                          string // dominant-baseline
	alignBaseline                     string
	baselineShift                     string
	letterSpacing, wordSpacing        float64
	decoration                        string
	display, visible                  bool
	clipPath, mask, filter            string
	markerStart, markerMid, markerEnd string
	stopColor                         paint
	stopOpacity                       float64
	overflowVisible                   bool
	blend                             bool // mix-blend-mode: not normal
	vertical                          bool // writing-mode
	strokeFirst                       bool // paint-order: stroke before fill
	nonScaling                        bool // vector-effect: non-scaling-stroke
	maskAlpha                         bool
	colorInterp                       string // color-interpolation-filters
	pixelated                         bool   // image-rendering: pixelated, crisp-edges, optimizeSpeed
	preserveSpace                     bool
	transform                         matrix
	hasTransform                      bool
	vw, vh                            float64 // viewport, for % lengths
}

func initialStyle(vw, vh float64) *style {
	return &style{
		fill:          paint{kind: paintColor, color: black},
		fillOpacity:   1,
		strokeOpacity: 1,
		opacity:       1,
		strokeWidth:   1,
		miterLimit:    4,
		color:         black,
		fontFamily:    "serif",
		fontSize:      16,
		fontWeight:    400,
		display:       true,
		visible:       true,
		stopColor:     paint{kind: paintColor, color: black},
		stopOpacity:   1,
		transform:     identity,
		vw:            vw,
		vh:            vh,
	}
}

func (s *style) lc() lengthCtx { return lengthCtx{vw: s.vw, vh: s.vh, fontSize: s.fontSize} }

// computeStyle derives n's style from its parent's.
func computeStyle(n *node, parent *style) *style {
	s := *parent
	// Properties that are not inherited.
	s.opacity = 1
	s.clipPath, s.mask, s.filter = "", "", ""
	s.stopColor = paint{kind: paintColor, color: black}
	s.stopOpacity = 1
	s.baselineShift = ""
	s.alignBaseline = ""
	s.overflowVisible = false
	s.blend = false
	s.nonScaling = false
	s.maskAlpha = false
	s.transform, s.hasTransform = identity, false
	s.display = true
	if v := n.attrs["xml:space"]; v != "" {
		s.preserveSpace = v == "preserve"
	}
	d := n.decls
	get := func(k string) (string, bool) {
		v, ok := d[k]
		if !ok {
			return "", false
		}
		return strings.TrimSpace(v.value), true
	}
	// font-size first: em lengths depend on it.
	if v, ok := get("font-size"); ok {
		s.fontSize = fontSize(v, parent)
	}
	for k, dv := range d {
		v := strings.TrimSpace(dv.value)
		if v == "inherit" {
			inheritProp(&s, parent, k)
			continue
		}
		switch k {
		case "fill":
			if p, ok := parsePaint(v); ok {
				s.fill = p
			}
		case "stroke":
			if p, ok := parsePaint(v); ok {
				s.stroke = p
			}
		case "fill-opacity":
			s.fillOpacity = opacityValue(v, s.fillOpacity)
		case "stroke-opacity":
			s.strokeOpacity = opacityValue(v, s.strokeOpacity)
		case "opacity":
			s.opacity = opacityValue(v, 1)
		case "fill-rule":
			s.fillRule = ruleValue(v, s.fillRule)
		case "clip-rule":
			s.clipRule = ruleValue(v, s.clipRule)
		case "stroke-width":
			if l, ok := parseLength(v); ok && l.v >= 0 {
				s.strokeWidth = s.lc().resolve(l, axisDiag)
			}
		case "stroke-linecap":
			switch v {
			case "butt":
				s.lineCap = capButt
			case "round":
				s.lineCap = capRound
			case "square":
				s.lineCap = capSquare
			}
		case "stroke-linejoin":
			switch v {
			case "miter", "miter-clip", "arcs":
				s.lineJoin = joinMiter
			case "round":
				s.lineJoin = joinRound
			case "bevel":
				s.lineJoin = joinBevel
			}
		case "stroke-miterlimit":
			if f, ok := num(v); ok && f >= 1 {
				s.miterLimit = f
			}
		case "stroke-dasharray":
			s.dash = dashArray(v, &s)
		case "stroke-dashoffset":
			if l, ok := parseLength(v); ok {
				s.dashOffset = s.lc().resolve(l, axisDiag)
			}
		case "color":
			if c, ok := parseColor(v); ok {
				s.color = c
			}
		case "font-family":
			s.fontFamily = v
		case "font-weight":
			s.fontWeight = fontWeight(v, parent.fontWeight)
		case "font-style":
			s.italic = v == "italic" || strings.HasPrefix(v, "oblique")
		case "text-anchor":
			switch v {
			case "start":
				s.anchor = anchorStart
			case "middle":
				s.anchor = anchorMiddle
			case "end":
				s.anchor = anchorEnd
			}
		case "dominant-baseline":
			s.baseline = v
		case "alignment-baseline":
			s.alignBaseline = v
		case "baseline-shift":
			s.baselineShift = v
		case "letter-spacing":
			s.letterSpacing = spacing(v, &s)
		case "word-spacing":
			s.wordSpacing = spacing(v, &s)
		case "text-decoration", "text-decoration-line":
			s.decoration = v
		case "display":
			s.display = v != "none"
		case "visibility":
			s.visible = v == "visible"
		case "clip-path":
			s.clipPath = noneToEmpty(v)
		case "mask":
			s.mask = noneToEmpty(v)
		case "filter":
			s.filter = noneToEmpty(v)
		case "marker-start":
			s.markerStart = noneToEmpty(v)
		case "marker-mid":
			s.markerMid = noneToEmpty(v)
		case "marker-end":
			s.markerEnd = noneToEmpty(v)
		case "stop-color":
			if p, ok := parsePaint(v); ok && (p.kind == paintColor || p.kind == paintCurrent) {
				s.stopColor = p
			}
		case "stop-opacity":
			s.stopOpacity = opacityValue(v, 1)
		case "overflow":
			s.overflowVisible = v == "visible" || v == "auto"
		case "paint-order":
			f := strings.Fields(v)
			s.strokeFirst = len(f) > 0 && f[0] == "stroke" || len(f) > 1 && f[0] == "markers" && f[1] == "stroke"
		case "vector-effect":
			s.nonScaling = v == "non-scaling-stroke"
		case "image-rendering":
			s.pixelated = v == "pixelated" || v == "crisp-edges" || v == "optimizeSpeed" || v == "optimizespeed"
		case "color-interpolation-filters":
			s.colorInterp = v
		case "mix-blend-mode":
			s.blend = !slices.Contains([]string{"normal", "initial", "unset", "revert", "inherit"}, v)
		case "writing-mode":
			s.vertical = strings.HasPrefix(v, "tb") || strings.HasPrefix(v, "vertical") || strings.HasPrefix(v, "sideways")
		case "mask-type":
			s.maskAlpha = v == "alpha"
		case "white-space":
			s.preserveSpace = v == "pre" || v == "pre-wrap" || v == "break-spaces"
		case "transform":
			if m, ok := parseTransform(v); ok {
				s.transform, s.hasTransform = m, true
			}
		}
	}
	return &s
}

func inheritProp(s, p *style, k string) {
	switch k {
	case "fill":
		s.fill = p.fill
	case "stroke":
		s.stroke = p.stroke
	case "opacity":
		s.opacity = p.opacity
	case "clip-path":
		s.clipPath = p.clipPath
	case "mask":
		s.mask = p.mask
	case "stop-color":
		s.stopColor = p.stopColor
	case "stop-opacity":
		s.stopOpacity = p.stopOpacity
	case "display":
		s.display = p.display
	}
	// The rest are inherited anyway: keeping the parent's value is right.
}

func noneToEmpty(v string) string {
	if v == "none" || v == "initial" || v == "unset" {
		return ""
	}
	return v
}

func opacityValue(v string, def float64) float64 {
	if strings.HasSuffix(v, "%") {
		if f, err := strconv.ParseFloat(v[:len(v)-1], 64); err == nil {
			return clamp01(f / 100)
		}
		return def
	}
	if f, ok := num(v); ok {
		return clamp01(f)
	}
	return def
}

func ruleValue(v string, def int) int {
	switch v {
	case "nonzero":
		return ruleNonZero
	case "evenodd":
		return ruleEvenOdd
	}
	return def
}

func parsePaint(v string) (paint, bool) {
	v = strings.TrimSpace(v)
	switch v {
	case "none":
		return paint{kind: paintNone}, true
	case "currentColor", "currentcolor":
		return paint{kind: paintCurrent}, true
	case "context-fill", "context-stroke":
		return paint{kind: paintNone}, true
	}
	if strings.HasPrefix(v, "url(") {
		end := strings.IndexByte(v, ')')
		if end < 0 {
			return paint{}, false
		}
		p := paint{kind: paintURL, url: v[:end+1]}
		// The fallback is a color. Another url() is not one, and parsing it
		// would go as deep as the value has of them.
		if rest := strings.TrimSpace(v[end+1:]); rest != "" && !strings.HasPrefix(rest, "url(") {
			if fb, ok := parsePaint(rest); ok {
				p.fallback = &fb
			}
		}
		return p, true
	}
	if c, ok := parseColor(v); ok {
		return paint{kind: paintColor, color: c}, true
	}
	return paint{}, false
}

func fontSize(v string, parent *style) float64 {
	keywords := map[string]float64{"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48}
	if k, ok := keywords[v]; ok {
		return k
	}
	switch v {
	case "smaller":
		return parent.fontSize / 1.2
	case "larger":
		return parent.fontSize * 1.2
	}
	l, ok := parseLength(v)
	if !ok || l.v < 0 {
		return parent.fontSize
	}
	lc := parent.lc()
	if l.unit == "%" {
		return l.v / 100 * parent.fontSize
	}
	return lc.resolve(l, axisDiag)
}

func fontWeight(v string, parent int) int {
	switch v {
	case "normal":
		return 400
	case "bold":
		return 700
	case "bolder":
		if parent < 600 {
			return 700
		}
		return 900
	case "lighter":
		if parent > 500 {
			return 400
		}
		return 100
	}
	if f, ok := num(v); ok && f >= 1 && f <= 1000 {
		return int(f)
	}
	return parent
}

func spacing(v string, s *style) float64 {
	if v == "normal" {
		return 0
	}
	if l, ok := parseLength(v); ok {
		return s.lc().resolve(l, axisX)
	}
	return 0
}

// dashArray returns nil for a solid line (none, empty, all zero, or any
// negative value, which the spec makes an error).
func dashArray(v string, s *style) []float64 {
	if v == "none" {
		return nil
	}
	var out []float64
	sum := 0.0
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		l, ok := parseLength(f)
		if !ok {
			return nil
		}
		d := s.lc().resolve(l, axisDiag)
		if d < 0 || math.IsNaN(d) {
			return nil
		}
		out = append(out, d)
		sum += d
	}
	if sum <= 0 {
		return nil
	}
	if len(out)%2 == 1 {
		out = append(out, out...)
	}
	return out
}
