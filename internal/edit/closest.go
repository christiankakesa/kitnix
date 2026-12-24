// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/christiankakesa/kitnix/internal/core"
)

// closest is the place in a file that the old text almost matches.
type closest struct {
	line       int    // of the file, 1-based, where the old text would start
	lines      int    // of the old text
	differ     int    // how many of them differ
	at         int    // the line of the file to show, one that differs
	file, text string // that line in the file, and in the old text
}

// maxCompared limits the pairs of lines that findClosest compares: about a
// tenth of a second.
const maxCompared = 10_000_000

// findClosest looks for the lines of content most like old, leaving out the
// spaces around them. whole says that old is whole lines; without it, the first
// may start and the last may end inside a line.
func findClosest(content, old string, whole bool) (closest, bool) {
	want := splitLines(old)
	if n := strings.Count(content, "\n") + 1; len(want) == 0 || len(want) > n || n > maxCompared/len(want) {
		return closest{}, false
	}
	have := splitLines(content)
	for i, l := range have {
		have[i] = strings.TrimSpace(l)
	}
	weight, total := make([]float64, len(want)), 0.0
	for k, l := range want {
		want[k] = strings.TrimSpace(l)
		for _, r := range want[k] {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				weight[k]++
			}
		}
		total += weight[k]
	}
	same := func(i, k int) bool {
		h, w := have[i+k], want[k]
		return h == w || !whole && w != "" &&
			(k == 0 && strings.HasSuffix(h, w) || k == len(want)-1 && strings.HasPrefix(h, w))
	}
	best, start := 0.0, 0
	for i := 0; i+len(want) <= len(have); i++ {
		score := 0.0
		for k := range want {
			if weight[k] == 0 {
				continue // a line like "}" is everywhere
			}
			if same(i, k) {
				score += weight[k]
			} else {
				score += weight[k] * alike(have[i+k], want[k])
			}
		}
		if score > best {
			best, start = score, i
		}
	}
	// Less than that is chance. Half of the lines may be off by one line, as
	// when the old text leaves one out.
	enough := 0.4
	if len(want) == 1 {
		enough = 0.6
	}
	if total == 0 || best < enough*total {
		return closest{}, false
	}
	// Show a line that differs next to one that matches: farther away, the
	// lines may only be shifted.
	c, show, matched := closest{line: start + 1, lines: len(want)}, -1, false
	for k := range want {
		switch {
		case !same(start, k):
			c.differ++
			if show < 0 || !matched {
				show = k
			}
		case weight[k] > 0:
			matched = true
		}
	}
	if show < 0 {
		return closest{}, false
	}
	if !matched { // no line is the same: the first one that differs
		for show = 0; same(start, show); show++ {
		}
	}
	c.at, c.file, c.text = start+show+1, have[start+show], want[show]
	return c, true
}

// alike is the part of two lines that is the same at their start and end, from
// 0 to 1; 0 if it is less than half.
func alike(a, b string) float64 {
	long, short := max(len(a), len(b)), min(len(a), len(b))
	if short*2 < long {
		return 0
	}
	from, to := common(a, b)
	if n := from + to; n*2 >= long {
		return float64(n) / float64(long)
	}
	return 0
}

// common counts the bytes that are the same at the start and at the end.
func common(a, b string) (from, to int) {
	n := min(len(a), len(b))
	for from < n && a[from] == b[from] {
		from++
	}
	for to < n-from && a[len(a)-1-to] == b[len(b)-1-to] {
		to++
	}
	return from, to
}

// describe says where the place is and shows one line that differs. name is
// what the old text is called.
func (c closest) describe(name string) string {
	where := fmt.Sprintf("L%d is close", c.line)
	if c.lines > 1 {
		where = fmt.Sprintf("L%d:%d is close, %d of %d lines differ", c.line, c.line+c.lines-1, c.differ, c.lines)
		if c.differ == 1 {
			where += "s"
		}
	}
	const width = 160
	from, _ := common(c.file, c.text)
	file := visible(core.ClipAround(c.file, from, from, width))
	text := visible(core.ClipAround(c.text, from, from, width))
	label := fmt.Sprintf("L%d", c.at)
	pad := max(len(label), len(name))
	return fmt.Sprintf("%s\n  %-*s  %s\n  %-*s  %s", where, pad, label, file, pad, name, text)
}

// visible writes characters that do not show, such as U+FEFF, as escapes.
func visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\t' || unicode.IsGraphic(r) && (r == ' ' || !unicode.IsSpace(r)) {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "<U+%04X>", r)
		}
	}
	return b.String()
}
