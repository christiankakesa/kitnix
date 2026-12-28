// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"image"
	"slices"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// selection is what --layers asks for.
type selection struct {
	draw    map[*psdfile.Layer]bool
	numbers []int            // of the layers that are drawn, sorted
	hidden  []int            // painted layers in a range or a group, left out
	missing map[string][]int // what is not drawn, by layer
	notes   []string
}

// choose finds the layers to draw: without specs, all that are visible. A
// number stands for a layer, also a hidden one, or for all that is visible in
// a group. A range stands for the visible layers with these numbers.
func choose(f *psdfile.File, specs []string) (*selection, error) {
	visible := map[*psdfile.Layer]bool{}
	pick(f.Layers, visible)
	s := &selection{draw: map[*psdfile.Layer]bool{}, missing: map[string][]int{}}
	byNumber := map[int]*psdfile.Layer{}
	parent := map[*psdfile.Layer]*psdfile.Layer{}
	most := 0
	f.Walk(func(l *psdfile.Layer, _ int) {
		byNumber[l.Number], byNumber[l.Last] = l, l
		most = max(most, l.Last)
		for _, c := range l.Layers {
			parent[c] = l
		}
	})
	if len(specs) == 0 {
		s.draw = visible
	}
	hidden := map[*psdfile.Layer]bool{}
	// inside takes the layers of a group, or leaves them out as hidden.
	var inside func(ls []*psdfile.Layer, shown bool)
	inside = func(ls []*psdfile.Layer, shown bool) {
		for _, l := range ls {
			on := shown && !l.Hidden
			if on {
				s.draw[l] = true
			} else {
				hidden[l] = true
			}
			inside(l.Layers, on)
		}
	}
	for part := range strings.SplitSeq(strings.Join(specs, ","), ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		a, b, err := span(part, most)
		if err != nil {
			return nil, err
		}
		if l := byNumber[a]; a == b {
			s.draw[l] = true
			inside(l.Layers, true)
			continue
		}
		for n := a; n <= b; n++ {
			if l := byNumber[n]; l.Kind != psdfile.Group && visible[l] {
				s.draw[l] = true
			} else if l.Kind != psdfile.Group {
				hidden[l] = true
			}
		}
	}
	s.list(f, hidden, parent)
	switch {
	case len(s.numbers) > 0:
		return s, nil
	case len(s.hidden) > 0:
		return nil, core.Errf(core.ExitNoMatch, "name one by itself to draw it", "nothing to merge: layer %s is hidden", core.Ranges(s.hidden, core.ShownRanges))
	}
	return nil, core.Errf(core.ExitNoMatch, "kx psd info lists them", "nothing to merge: no painted layer there")
}

// span reads a number or a range of numbers from 1 to most.
func span(part string, most int) (a, b int, err error) {
	from, to, isRange := strings.Cut(part, ":")
	a, err = core.ParseInt(from)
	b = a
	if err == nil && isRange {
		b, err = core.ParseInt(to)
	}
	switch {
	case err != nil:
		return 0, 0, core.UsageErr("numbers and ranges from kx psd info, e.g. 12,14:20", "bad --layers %q", part)
	case b < a:
		return 0, 0, core.UsageErr("the lower number comes first", "bad --layers %q", part)
	case a < 1 || b > most:
		return 0, 0, core.UsageErr("kx psd info lists them", "no layer %s: they are numbered from 1 to %d", part, most)
	}
	return a, b, nil
}

// list fills in what the output says about the layers that are drawn, and
// about those that are not.
func (s *selection) list(f *psdfile.File, hidden map[*psdfile.Layer]bool, parent map[*psdfile.Layer]*psdfile.Layer) {
	canvas := image.Rect(0, 0, f.Width, f.Height)
	concerned := map[*psdfile.Layer]bool{} // and their groups
	var lowest *psdfile.Layer
	f.Walk(func(l *psdfile.Layer, _ int) {
		painted := l.Kind == psdfile.Pixels && !l.Empty()
		switch {
		case !s.draw[l]:
			if hidden[l] && painted {
				s.hidden = append(s.hidden, l.Number)
			}
			return
		case painted && !l.Rect.Overlaps(canvas):
			s.missing["outside the canvas"] = append(s.missing["outside the canvas"], l.Number)
			return
		case painted:
			s.numbers = append(s.numbers, l.Number)
			if lowest == nil {
				lowest = l
			}
		case l.Kind != psdfile.Adjustment:
			return
		}
		for g := l; g != nil; g = parent[g] {
			concerned[g] = true
		}
	})
	f.Walk(func(l *psdfile.Layer, _ int) {
		if concerned[l] {
			for _, k := range l.NotDrawn() {
				s.missing[k] = append(s.missing[k], l.Number)
			}
		}
	})
	if lowest != nil && lowest.Blend != "norm" && lowest.Blend.Drawn() {
		s.notes = append(s.notes, "nothing that is chosen lies below layer "+core.Ranges([]int{lowest.Number}, core.ShownRanges)+", so its mode "+lowest.Blend.String()+" does nothing")
	}
	slices.Sort(s.hidden)
}
