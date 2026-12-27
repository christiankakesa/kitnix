// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var marks = regexp.MustCompile(`^(?:\((\d+) chars\)…)?([^…]*)(?:…\(\+(\d+) chars\))?$`)

// Whatever the width, each match starts in a part, the parts are text of the line
// in order, and the characters left out are counted right.
func TestExcerpts(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	re := regexp.MustCompile(`b+é?`)
	for i := range 3000 {
		var b strings.Builder
		for range 1 + rng.Intn(120) {
			b.WriteString([]string{"a", "a", "a", "é", "一", "b"}[rng.Intn(6)])
		}
		s, width := b.String(), 1+rng.Intn(30)
		locs := re.FindAllStringIndex(s, -1)
		total := utf8.RuneCountInString(s)
		shown := make([]bool, len(s))
		for _, part := range excerpts(s, locs, width) {
			m := marks.FindStringSubmatch(part)
			if m == nil {
				t.Fatalf("%d: part %q", i, part)
			}
			before, after := number(m[1]), number(m[3])
			n := utf8.RuneCountInString(m[2])
			if n > width || before+n+after != total {
				t.Fatalf("%d: %q, width %d: part %q does not add up to %d", i, s, width, part, total)
			}
			from := len(string([]rune(s)[:before]))
			if s[from:from+len(m[2])] != m[2] {
				t.Fatalf("%d: %q: part %q is not at %d", i, s, part, before)
			}
			for k := from; k < from+len(m[2]); k++ {
				shown[k] = true
			}
		}
		for _, loc := range locs {
			if !shown[loc[0]] {
				t.Fatalf("%d: %q, width %d: the match at %d is in no part", i, s, width, loc[0])
			}
		}
	}
}

func number(s string) int {
	n := 0
	for _, c := range s {
		n = 10*n + int(c-'0')
	}
	return n
}

// Each line is there once and in order, as a match if it has one.
func TestFindContext(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := range 2000 {
		body := make([]string, rng.Intn(30))
		for k := range body {
			body[k] = []string{"a", "a", "a", "x"}[rng.Intn(4)]
		}
		f := &finder{re: regexp.MustCompile("x"), context: rng.Intn(4)}
		lines, _, _ := f.find(body)
		got := map[int]bool{}
		last := 0
		for _, l := range lines {
			if l.Line <= last || l.Text != body[l.Line-1] || l.Match != (l.Text == "x") {
				t.Fatalf("%d: %q: %+v", i, body, lines)
			}
			last, got[l.Line] = l.Line, true
		}
		for k := range body {
			near := false
			for j := max(0, k-f.context); j <= min(len(body)-1, k+f.context); j++ {
				near = near || body[j] == "x"
			}
			if near != got[k+1] {
				t.Fatalf("%d: %q, context %d: line %d: %+v", i, body, f.context, k+1, lines)
			}
		}
	}
}
