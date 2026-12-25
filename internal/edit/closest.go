// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
)

// closest is the place in a file that the old text almost matches.
type closest struct {
	from, to int // its lines in the file, 1-based
	lines    int // of the old text
	differ   int // how many of them differ
	// The line of the file to show, one that differs, and that line in the file
	// and in the old text.
	at         int
	file, text string
	// left is the last of the lines from at on that the old text leaves out; 0
	// if it does not leave out any there.
	left int
}

// effort limits the work of findClosest for all edits of one call, about in
// bytes compared.
type effort int

// newEffort is some tenths of a second.
func newEffort() *effort {
	e := effort(1_000_000_000)
	return &e
}

// take reports whether there is enough left for n more, and uses it.
func (e *effort) take(n int) bool {
	if e == nil || n < 0 || effort(n) > *e {
		return false
	}
	*e -= effort(n)
	return true
}

// findClosest looks for the lines of content most like old, leaving out the
// spaces around them. whole says that old is whole lines; without it, the first
// may start and the last may end inside a line.
func findClosest(content, old string, whole bool, work *effort) (closest, bool) {
	want := splitLines(old)
	n := strings.Count(content, "\n") + 1
	if len(want) == 0 || len(want) > n || len(content)+16*n > int(*newEffort())/len(want) || !work.take((len(content)+16*n)*len(want)) {
		return closest{}, false
	}
	have := splitLines(content)
	times := make(map[string]int, len(want)) // that a line of old is in the file
	for k, l := range want {
		want[k] = strings.TrimSpace(l)
		times[want[k]] = 0
	}
	for i, l := range have {
		have[i] = strings.TrimSpace(l)
		if c, ok := times[have[i]]; ok {
			times[have[i]] = c + 1
		}
	}
	// A line like "return nil" is in many places and tells little about which
	// one is meant; one like "}" tells nothing.
	weight, total := make([]float64, len(want)), 0.0
	for k, l := range want {
		for _, r := range l {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				weight[k]++
			}
		}
		weight[k] /= float64(max(1, times[l]))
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
				continue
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
	c := closest{from: start + 1, to: start + len(want), lines: len(want)}
	first, show, matched := -1, -1, false
	for k := range want {
		switch {
		case !same(start, k):
			c.differ++
			if first < 0 {
				first = k
			}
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
	if !matched {
		show = first
	}
	c.at, c.file, c.text = start+show+1, have[start+show], want[show]
	if !matched || weight[show] == 0 {
		return c, true
	}
	// When the line is there as it is a little farther, away from the lines
	// that match, the old text leaves out the lines between; unless it has one
	// of them elsewhere, as when two lines are swapped.
	const far = 10
	i := start + show
	leftOut := func(from, to int) bool {
		return !slices.ContainsFunc(have[from:to], func(l string) bool {
			_, ok := times[l]
			return ok && l != ""
		})
	}
	if first == show && show > 0 { // the lines before it match
		d := slices.Index(have[i:min(len(have), i+far+1)], want[show])
		if d > 0 && leftOut(i, i+d) {
			c.left, c.to = i+d, c.to+d
		}
	} else {
		for j := i - 1; j >= max(0, i-far); j-- {
			if have[j] == want[show] {
				if leftOut(j+1, i+1) {
					c.at, c.left, c.file, c.from = j+2, i+1, have[j+1], max(1, c.from-(i-j))
				}
				break
			}
		}
	}
	c.to = min(c.to, len(have))
	return c, true
}

// closestPart looks for old, a part of one line, by its halves: with one typo,
// one of them is in the file as it is.
func closestPart(content, old string) (closest, bool) {
	old = strings.TrimSpace(old)
	half := len(old) / 2
	for half > 0 && !utf8.RuneStart(old[half]) {
		half--
	}
	if half < 6 || strings.Contains(old, "\n") {
		return closest{}, false
	}
	found := func(at, end int) (closest, bool) {
		line := strings.Count(content[:at], "\n") + 1
		return closest{from: line, to: line, lines: 1, differ: 1, at: line, file: strings.TrimSpace(content[at:end]), text: old}, true
	}
	if head := old[:half]; strings.Count(content, head) == 1 {
		at := strings.Index(content, head)
		end := len(content)
		if n := strings.IndexByte(content[at:], '\n'); n >= 0 {
			end = at + n
		}
		return found(at, end)
	}
	if tail := old[half:]; strings.Count(content, tail) == 1 {
		// From the start of a word, about as far back as old starts.
		q := strings.Index(content, tail)
		start := strings.LastIndexByte(content[:q], '\n') + 1
		if from := q - half; from > start {
			start += strings.LastIndexByte(content[start:from+1], ' ') + 1
		}
		return found(start, q+len(tail))
	}
	return closest{}, false
}

// alike is the part of two lines that is the same at their start and end, from
// 0 to 1; 0 if it is less than half.
func alike(a, b string) float64 {
	long, short := max(len(a), len(b)), min(len(a), len(b))
	if short*2 < long {
		return 0
	}
	if n := common(a, b); n*2 >= long {
		return float64(n) / float64(long)
	}
	return 0
}

// common counts the bytes that are the same at the start and at the end.
func common(a, b string) int {
	from, to, n := prefix(a, b), 0, min(len(a), len(b))
	for to < n-from && a[len(a)-1-to] == b[len(b)-1-to] {
		to++
	}
	return from + to
}

// prefix counts the bytes that are the same at the start.
func prefix(a, b string) int {
	n := 0
	for n < min(len(a), len(b)) && a[n] == b[n] {
		n++
	}
	return n
}

// describe says where the place is and shows one line that differs. name is
// what the old text is called.
func (c closest) describe(name string) string {
	const width = 160
	where := lineRange(c.from, c.to) + " is close"
	label := fmt.Sprintf("L%d", c.at)
	if c.left > 0 {
		verb := "is"
		if c.left > c.at {
			verb = "are"
		}
		return fmt.Sprintf("%s, but %s %s not in the old text\n  %s  %s", where, lineRange(c.at, c.left), verb,
			label, visible(core.ClipLine(c.file, width)))
	}
	if c.lines > 1 {
		where += fmt.Sprintf(", %d of %d lines differ", c.differ, c.lines)
		if c.differ == 1 {
			where += "s"
		}
	}
	from := prefix(c.file, c.text)
	file := visible(core.ClipAround(c.file, from, from, width))
	text := visible(core.ClipAround(c.text, from, from, width))
	pad := max(len(label), len(name))
	out := fmt.Sprintf("%s\n  %-*s  %s\n  %-*s  %s", where, pad, label, file, pad, name, text)
	// Letters of two alphabets can look the same, and some characters only
	// change the one before.
	a, plainA := charAt(c.file, from)
	b, plainB := charAt(c.text, from)
	if !plainA || !plainB {
		out += fmt.Sprintf("\n  the first difference: %s in the file, %s in the old text", a, b)
	}
	return out
}

func lineRange(from, to int) string {
	if from == to {
		return fmt.Sprintf("L%d", from)
	}
	return fmt.Sprintf("L%d:%d", from, to)
}

// charAt names the character that the byte at i belongs to. plain says that it
// is ASCII, or the end.
func charAt(s string, i int) (name string, plain bool) {
	if i >= len(s) {
		return "the end of the line", true
	}
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && size == 1 {
		return fmt.Sprintf("the byte %02X", s[i]), false
	}
	return fmt.Sprintf("U+%04X", r), r < utf8.RuneSelf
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
