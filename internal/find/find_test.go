// SPDX-License-Identifier: Apache-2.0

package find

import (
	"context"
	"errors"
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

// A match may start on one line of a printed page and end on the next.
func TestAcross(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, re, a, b string
		want           int
	}{
		{"with_a_space", "one two", "x one", "two y", 1},
		{"broken_word", "programme", "a pro-", "gramme b", 1},
		{"word_with_a_hyphen", "multi-line", "multi-", "line", 1},
		{"broken_word_with_a_typeset_hyphen", "programme", "a pro\u2010", "gramme b", 1},
		{"alone_on_the_first", "one.*", "one", "two", 0},
		{"alone_on_the_second", "x? ?two", "x", "two", 0},
		{"everything", ".*", "one", "two", 0},
		{"another_paragraph", "one two", "one", "", 0},
		{"only_the_space", " ", "one", "two", 0},
		{"none", "three", "one", "two", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := &Finder{re: regexp.MustCompile(tt.re), Wrapped: true}
			if got := f.across(tt.a, tt.b); got != tt.want {
				t.Errorf("%q in %q, %q: %d, want %d", tt.re, tt.a, tt.b, got, tt.want)
			}
		})
	}
	f := &Finder{re: regexp.MustCompile("one two"), Wrapped: true}
	lines, matches, hits := f.find(t.Context(), []string{"a", "one", "two", "b"})
	if matches != 1 || hits != 2 || len(lines) != 2 || !lines[0].Match || !lines[1].Match || lines[0].Line != 2 {
		t.Errorf("%d matches in %d lines: %+v", matches, hits, lines)
	}
}

func TestLonger(t *testing.T) {
	t.Parallel()
	pages := []Page{{Number: 1, Lines: []string{"the terms", "of the", "licence. The"}}, {Number: 2, Lines: []string{"end"}}, {Number: 4, Lines: []string{"far"}}}
	for re, want := range map[string]string{"terms of the licence": "page 1", "The end": "page 1", "end far": "", "other": "", "x*": ""} {
		f := &Finder{re: regexp.MustCompile(re), Wrapped: true}
		if got := f.longer(t.Context(), pages); (got == "") != (want == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q in it", re, got, want)
		}
	}
}

// A search ends when its time is over.
func TestShowEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &Finder{re: regexp.MustCompile("a")}
	if _, err := f.Show(ctx, nil, []Page{{Lines: []string{"a"}}}, nil, nil, map[string]any{}, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
}

// Each line is there once and in order, as a match if it has one.
func TestFindContext(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := range 2000 {
		body := make([]string, rng.Intn(30))
		for k := range body {
			body[k] = []string{"a", "a", "a", "x"}[rng.Intn(4)]
		}
		f := &Finder{re: regexp.MustCompile("x"), context: rng.Intn(4)}
		lines, _, _ := f.find(t.Context(), body)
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
