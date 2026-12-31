// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/cut"
)

// maxGuide bounds a guide in text form.
const maxGuide = 16 << 20

// part is one of the parts that a painting is cut into.
type part struct {
	name   string
	colour color.NRGBA // in the preview, and in a guide that is a picture
	mask   string      // a picture with the marks of this part alone
	inked  bool        // the colour is one of the guide
}

// guide is what marks the parts.
type guide struct {
	parts   []part // back first
	marks   []cut.Part
	strokes []cut.Stroke
	drawn   []bool // the parts that have a stroke on the painting
	notes   []string
}

// readGuide reads the parts, and their marks on a painting.
func readGuide(ctx context.Context, in *core.Input, m *image.NRGBA) (*guide, error) {
	g := &guide{marks: make([]cut.Part, m.Rect.Dx()*m.Rect.Dy())}
	var picture *image.NRGBA
	src := in.String("guide")
	if src != "" {
		data, err := in.Gate.ReadFile(in.Path(src), maxInput)
		if err != nil {
			return nil, core.PathErr(src, err)
		}
		if img.Sniff(data) != "" {
			var notes []string
			if picture, notes, err = sized(data, src, m); err != nil {
				return nil, err
			}
			g.notes = append(g.notes, notes...)
		} else if err := g.readText(data, src); err != nil {
			return nil, err
		}
	}
	if err := g.addParts(in, picture != nil); err != nil {
		return nil, err
	}
	if len(g.parts) == 0 {
		return nil, core.UsageErr("--guide strokes.txt, or --guide guide.png with --part name=#RRGGBB for each part, back first", "cut needs marks for the parts")
	}
	if len(g.parts) > cut.MaxParts {
		return nil, core.Errf(core.ExitLimit, "", "%d parts, over %d", len(g.parts), cut.MaxParts)
	}
	seen := map[string]string{}
	for _, p := range g.parts {
		if err := fileName(p.name); err != nil {
			return nil, err
		}
		low := strings.ToLower(p.name)
		if old, ok := seen[low]; ok {
			return nil, core.UsageErr("each part once; the names become files, so capitals do not count", "two parts named %s and %s", old, p.name)
		}
		seen[low] = p.name
	}
	g.colour()
	if picture != nil {
		if err := g.readColours(src, picture, m); err != nil {
			return nil, err
		}
	}
	if err := g.readMasks(ctx, in, m); err != nil {
		return nil, err
	}
	if err := g.drawStrokes(ctx, m); err != nil {
		return nil, err
	}
	return g, g.complete(m)
}

// colour gives a colour to the parts that have none in the guide.
func (g *guide) colour() {
	used := map[color.NRGBA]bool{}
	for _, p := range g.parts {
		if p.inked {
			used[p.colour] = true
		}
	}
	next := 0
	for i := range g.parts {
		if g.parts[i].inked {
			continue
		}
		c := shade(next)
		for next++; used[c] && next < 2*cut.MaxParts; next++ {
			c = shade(next)
		}
		g.parts[i].colour = c
	}
}

// sized decodes a picture that must be as large as the painting.
func sized(data []byte, src string, m *image.NRGBA) (*image.NRGBA, []string, error) {
	p, notes, err := img.Decode(data, src)
	if err != nil {
		return nil, nil, err
	}
	if p.Rect != m.Rect {
		return nil, nil, core.Errf(core.ExitPrecondition, "make it on the picture that kx psd export gives", "%s is %dx%d, the painting %dx%d",
			filepath.ToSlash(src), p.Rect.Dx(), p.Rect.Dy(), m.Rect.Dx(), m.Rect.Dy())
	}
	return p, notes, nil
}

func (g *guide) readText(data []byte, src string) error {
	if fsx.IsBinary(data) {
		return core.Errf(core.ExitPrecondition, "a PNG picture or a text file", "%s is neither a picture that kx reads nor text", filepath.ToSlash(src))
	}
	if len(data) > maxGuide {
		return core.Errf(core.ExitLimit, "", "%s is over %s", filepath.ToSlash(src), fsx.HumanSize(maxGuide))
	}
	s, err := cut.ParseStrokes(string(data))
	var bad *cut.SyntaxError
	if errors.As(err, &bad) {
		place := filepath.ToSlash(src)
		if bad.Line > 0 {
			place += ":" + strconv.Itoa(bad.Line)
		}
		return core.UsageErr("kx help psd shows the form of a guide", "%s: %s", place, bad.Text)
	}
	if err != nil {
		return err
	}
	g.strokes = s.List
	for _, name := range s.Parts {
		g.parts = append(g.parts, part{name: name})
	}
	return nil
}

// addParts reads --part. If the guide is a text, that has the names, and
// --part can only add masks.
func (g *guide) addParts(in *core.Input, picture bool) error {
	listed := len(g.parts) > 0
	for _, spec := range in.Strings("part") {
		name, value, ok := splitPart(spec)
		if !ok {
			return core.UsageErr("name=#RRGGBB for a colour of the guide, or name=mask.png", "bad --part %q", spec)
		}
		p := part{name: name}
		if strings.HasPrefix(value, "#") {
			c, err := img.ParseColour(value, spec)
			if err != nil || strings.Contains(value, "~") {
				return core.UsageErr("name=#RRGGBB, e.g. head=#FF0000", "bad --part %q", spec)
			}
			if !picture {
				return core.UsageErr("--guide guide.png", "--part %q is a colour, and there is no picture as the guide", spec)
			}
			rgb := c.RGB()
			p.colour, p.inked = color.NRGBA{rgb[0], rgb[1], rgb[2], 255}, true
			for _, q := range g.parts {
				if q.inked && q.colour == p.colour {
					return core.UsageErr("a colour of its own for each part", "%s and %s have the same colour", q.name, name)
				}
			}
		} else {
			p.mask = value
		}
		if !listed {
			g.parts = append(g.parts, p)
			continue
		}
		i := slices.IndexFunc(g.parts, func(q part) bool { return q.name == name })
		if i < 0 {
			return core.UsageErr("add it there: its place says what it is in front of", "--part %s is not in the parts line of the guide", name)
		}
		if g.parts[i].mask != "" {
			return core.UsageErr("one mask for each part", "two masks for %s", name)
		}
		g.parts[i].mask = p.mask
	}
	return nil
}

// splitPart reads a --part: a name, and a colour or the file of a mask.
func splitPart(spec string) (name, value string, ok bool) {
	name, value, _ = strings.Cut(spec, "=")
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	return name, value, name != "" && value != ""
}

// fileName refuses names that are not one everywhere.
func fileName(s string) error {
	bad := ""
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch {
	case strings.ContainsAny(s, `/\:*?"<>|`) || strings.ContainsFunc(s, unicode.IsControl):
		bad = `one of / \ : * ? " < > |`
	case strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.TrimSpace(s) != s:
		bad = "a dot or a space at an end"
	case len(s) > 100:
		bad = "over 100 bytes"
	case slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base),
		len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT") && base[3] >= '0' && base[3] <= '9':
		bad = "a name that Windows keeps for itself"
	default:
		return nil
	}
	return core.UsageErr("each part becomes a file with its name", "bad part name %q: %s", s, bad)
}

// readColours takes the pixels with exactly the colour of a part as its marks.
// Others are not: soft edges, or the painting under the marks.
func (g *guide) readColours(src string, p, m *image.NRGBA) error {
	index := map[[3]uint8]cut.Part{}
	for i, q := range g.parts {
		if q.inked {
			index[[3]uint8{q.colour.R, q.colour.G, q.colour.B}] = cut.Part(i + 1)
		}
	}
	found := make([]int, len(g.parts)+1)
	others := map[[3]uint8]int{}
	all := 0
	for i := range g.marks {
		c, own := p.Pix[i*4:i*4+4], m.Pix[i*4:i*4+4]
		if own[3] > 0 {
			all++
		}
		if c[3] != 255 {
			continue
		}
		rgb := [3]uint8{c[0], c[1], c[2]}
		if n := index[rgb]; n != 0 {
			g.marks[i] = n
			found[n]++
		} else if own[3] > 0 && rgb != [3]uint8{own[0], own[1], own[2]} {
			others[rgb]++
		}
	}
	type flat struct {
		rgb [3]uint8
		n   int
	}
	var large []flat // areas that look like marks
	for rgb, n := range others {
		if n*200 >= all {
			large = append(large, flat{rgb, n})
		}
	}
	slices.SortFunc(large, func(a, b flat) int {
		if a.n != b.n {
			return b.n - a.n
		}
		return slices.Compare(a.rgb[:], b.rgb[:])
	})
	var names []string
	for _, f := range large[:min(5, len(large))] {
		names = append(names, fmt.Sprintf("#%02X%02X%02X (%d px)", f.rgb[0], f.rgb[1], f.rgb[2], f.n))
	}
	for i, q := range g.parts {
		if q.inked && found[i+1] == 0 {
			next := "marks must have exactly this colour"
			if len(names) > 0 {
				next += "; others in the guide: " + strings.Join(names, ", ")
			}
			return core.UsageErr(next, "%s has no pixel of #%02X%02X%02X for %s", filepath.ToSlash(src), q.colour.R, q.colour.G, q.colour.B, q.name)
		}
	}
	if len(names) > 0 {
		g.notes = append(g.notes, "colours of the guide that no --part names: "+strings.Join(names, ", "))
	}
	return nil
}

// readMasks adds the marks of the parts that have a picture of their own: what
// is painted in it, or what is light if nothing is transparent.
func (g *guide) readMasks(ctx context.Context, in *core.Input, m *image.NRGBA) error {
	shared := 0
	masked := make([]bool, len(g.marks))
	for n, q := range g.parts {
		if q.mask == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := in.Gate.ReadFile(in.Path(q.mask), maxInput)
		if err != nil {
			return core.PathErr(q.mask, err)
		}
		p, notes, err := sized(data, q.mask, m)
		if err != nil {
			return err
		}
		g.notes = append(g.notes, notes...)
		opaque := p.Opaque()
		for i := range g.marks {
			c := p.Pix[i*4 : i*4+4]
			on := c[3] >= 128
			if opaque {
				on = int(c[0])*77+int(c[1])*150+int(c[2])*29 >= 128*256
			}
			if !on || m.Pix[i*4+3] == 0 {
				continue
			}
			if masked[i] {
				shared++
			}
			g.marks[i], masked[i] = cut.Part(n+1), true
		}
	}
	if shared > 0 {
		g.notes = append(g.notes, fmt.Sprintf("%d px are in two masks: they go to the part in front", shared))
	}
	return nil
}

// drawStrokes adds the strokes, a later one over an earlier one.
func (g *guide) drawStrokes(ctx context.Context, m *image.NRGBA) error {
	type pair struct{ over, under cut.Part }
	type crossing struct{ px, x, y, line int }
	crossed := map[pair]*crossing{}
	var order []pair
	var off []string
	w := m.Rect.Dx()
	g.drawn = make([]bool, len(g.parts))
	for _, s := range g.strokes {
		hit := false
		err := s.Each(ctx, m.Rect, func(x, y int) {
			i := y*w + x
			if m.Pix[i*4+3] == 0 {
				return
			}
			hit = true
			g.drawn[s.Part-1] = true
			if old := g.marks[i]; old != 0 && old != s.Part {
				k := pair{s.Part, old}
				if crossed[k] == nil {
					crossed[k] = &crossing{x: x, y: y, line: s.Line}
					order = append(order, k)
				}
				crossed[k].px++
			}
			g.marks[i] = s.Part
		})
		if err != nil {
			return err
		}
		if !hit {
			off = append(off, strconv.Itoa(s.Line))
		}
	}
	for i, k := range order {
		if i == 10 {
			g.notes = append(g.notes, fmt.Sprintf("strokes cross the marks of another part %d more times", len(order)-i))
			break
		}
		c := crossed[k]
		g.notes = append(g.notes, fmt.Sprintf("a stroke of %s (line %d) crosses the marks of %s at %d,%d, and takes %d px of them",
			g.parts[k.over-1].name, c.line, g.parts[k.under-1].name, c.x, c.y, c.px))
	}
	if len(off) > 0 {
		more := ""
		if len(off) > 20 {
			off, more = off[:20], " and more"
		}
		g.notes = append(g.notes, "no paint under the strokes in line "+strings.Join(off, ", ")+more)
	}
	return nil
}

// complete makes sure that each part has a mark on the painting.
func (g *guide) complete(m *image.NRGBA) error {
	marked := make([]bool, len(g.parts)+1)
	for i, n := range g.marks {
		if m.Pix[i*4+3] > 0 {
			marked[n] = true
		}
	}
	var none []string
	for i, p := range g.parts {
		switch {
		case marked[i+1]:
		case g.drawn[i]:
			none = append(none, p.name+" (later strokes cover its own)")
		default:
			none = append(none, p.name)
		}
	}
	if len(none) > 0 {
		return core.Errf(core.ExitPrecondition, "mark each part where it is painted", "no mark on the painting for %s", strings.Join(none, ", "))
	}
	return nil
}

// shade is the colour of a part in the preview, if the guide has none: colours
// that are easy to tell apart, then others around the circle of hues.
func shade(i int) color.NRGBA {
	first := []uint32{0xe6194b, 0x3cb44b, 0xffe119, 0x0082c8, 0xf58231, 0x911eb4, 0x46f0f0, 0xf032e6, 0xd2f53c, 0xfabed4, 0x008080, 0xdcbeff, 0xaa6e28, 0x800000, 0x000080, 0x808000}
	if i < len(first) {
		v := first[i]
		return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
	}
	h := i * 137 % 360
	top := []int{255, 190, 130}[i%3]
	ramp := func(shift int) uint8 {
		k := (h + shift) % 360 // 0 to 60 and 300 to 360 are full
		d := min(k, 360-k)
		return uint8(top * max(0, min(60, 120-d)) / 60)
	}
	return color.NRGBA{ramp(0), ramp(240), ramp(120), 255}
}
