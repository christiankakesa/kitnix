// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// Small files that ask for endless work, or for more memory or stack than
// there is, end soon: drawn, with a limit, or at the deadline.
func TestLimits(t *testing.T) {
	rep := strings.Repeat
	uses := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `<use id="u%d" href="#u%d"/>`, i, i+1)
		}
		return b.String()
	}
	var merge, results strings.Builder
	for i := range 400 {
		fmt.Fprintf(&results, `<feOffset dx="1" result="r%d"/>`, i)
		fmt.Fprintf(&merge, `<feMergeNode in="r%d"/>`, i)
	}
	var curves, onCurves strings.Builder
	for i := range 100 {
		fmt.Fprintf(&curves, `<path id="c%d" d="M0 0q9e9 0 1 1%s"/>`, i, rep("t1 1 2 2", 300))
		fmt.Fprintf(&onCurves, `<textPath href="#c%d">a</textPath>`, i)
	}
	const big = `width="4000" height="4000"`
	for _, c := range []struct {
		name, attrs, body string
		want              error // nil: drawn
	}{
		{"use chain", "", `<defs>` + uses(50000) + `</defs><use href="#u0"/>`, errLimit},
		{"use chain in a filter box", "", `<filter id="f"/><defs>` + uses(50000) + `</defs><g filter="url(#f)"><use href="#u0"/></g>`, errLimit},
		{"paint fallbacks", "", `<rect width="9" height="9" fill="` + rep("url(#a)", 300000) + `"/>`, nil},
		{"comments in a text", "", `<desc>` + rep("aaaaaaaaaa<!---->", 200000) + `</desc>`, nil},
		{"comments in a style", "", `<style>` + rep("/**/a", 500000) + `</style>`, nil},
		{"huge blur", "", `<filter id="f"><feGaussianBlur stdDeviation="1e15"/></filter><rect width="9" height="9" filter="url(#f)"/>`, nil},
		{"selector", "", `<style>` + rep("g ", 30) + `rect.no{fill:red}` + rep("g ", 30) + `x>rect{fill:red}</style>` + rep("<g>", 200) + `<rect width="9" height="9"/>` + rep("</g>", 200), nil},
		{"factors that cancel out", "", `<filter id="f"><feComposite in2="SourceGraphic" operator="arithmetic" k1="1e300" k2="-1e300"/><feColorMatrix values="1e300 -1e300 1e300 0 0 1e300 -1e300 1e300 0 0 1e300 -1e300 1e300 0 0 0 0 0 1 0"/></filter><rect width="50" height="50" fill="#fff" filter="url(#f)"/>`, nil},
		{"filter results", big, `<filter id="f" x="0" y="0" width="1" height="1">` + results.String() + `<feMerge>` + merge.String() + `</feMerge></filter><rect width="4000" height="4000" filter="url(#f)"/>`, errLimit},
		{"unused filter results", `width="900" height="900"`, `<filter id="f">` + results.String() + `</filter><rect width="99" height="99" filter="url(#f)"/>`, nil},
		{"round dashes", "", `<path stroke="red" stroke-width="99999" stroke-linecap="round" stroke-dasharray="1" d="M0 0H900000"/>`, errLimit},
		{"dashes in many lines", "", `<path stroke="red" stroke-dasharray=".01" d="` + rep("M0 0H9000", 9) + `"/>`, errLimit},
		{"long text", "", `<text>` + rep("a", maxChars+1) + `</text>`, errLimit},
		{"curves", "", `<path d="M0 0q9e9 0 1 1` + rep("t1 1 2 2", 100000) + `"/>`, errLimit},
		{"text on one long path", "", `<path id="p" fill="none" d="M0 0` + rep("h1v1", 25000) + `"/><text>` + rep(`<textPath href="#p">a</textPath>`, 20000) + `</text>`, nil},
		{"text on curves", "", `<defs>` + curves.String() + `</defs><text>` + onCurves.String() + `</text>`, errLimit},
		{"text of many points", "", `<text>` + rep("@", 900000) + `</text>`, errLimit},
		{"clip to huge text", "", `<clipPath id="c"><text font-size="1e9">` + rep("8", 200000) + `</text></clipPath><rect width="9" height="9" clip-path="url(#c)"/>`, errLimit},
		{"huge size", `width="1e300" height="1"`, ``, errLimit},
		{"size over 64 bits", `width="4294967296" height="4294967296"`, ``, errLimit},
	} {
		t.Run(c.name, func(t *testing.T) {
			if raceSlowdown > 1 && (c.name == "filter results" || c.name == "text of many points") {
				t.Skip("needs 1 GB, and several times that with the race detector")
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			data := `<svg xmlns="http://www.w3.org/2000/svg" ` + c.attrs + `>` + c.body + `</svg>`
			start := time.Now()
			_, _, err := Render(ctx, []byte(data), Options{})
			if !errors.Is(err, c.want) {
				t.Errorf("after %s: error %v, want %v", time.Since(start), err, c.want)
			}
		})
	}
	t.Run("entities", func(t *testing.T) {
		data := `<!DOCTYPE svg [<!ENTITY a "` + rep("a", 10000) + `">]><svg xmlns="http://www.w3.org/2000/svg"><desc>` + rep("&a;", 100000) + `</desc></svg>`
		if _, _, err := Render(context.Background(), []byte(data), Options{}); !errors.Is(err, errLimit) {
			t.Errorf("error %v, want a limit", err)
		}
	})
}

// Loops over what a file holds stop at the deadline.
func TestDeadline(t *testing.T) {
	rep := strings.Repeat
	var points strings.Builder
	for i := range 300000 {
		fmt.Fprintf(&points, "%d %d ", i%7*500, i%2*4000)
	}
	for name, body := range map[string]string{
		"rules":   `<style>` + rep("a b{x:y}", 100000) + `</style>` + rep("<g/>", 100000),
		"merge":   `<filter id="f" x="0" y="0" width="1" height="1"><feMerge>` + rep(`<feMergeNode in="SourceGraphic"/>`, 5000) + `</feMerge></filter><rect width="4000" height="4000" filter="url(#f)"/>`,
		"points":  `<polygon points="` + points.String() + `"/>`,
		"classes": `<style>` + rep(".a{x:y}", 50000) + rep("[class~=a]{x:y}", 50000) + `</style><g class="` + rep("b ", 1000000) + `"/>` + rep("<g/>", 100000),
		"spans":   `<text>` + rep(`<tspan textLength="5">ab</tspan>`, 100000) + `</text>`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, _, err := Render(ctx, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4000" height="4000">`+body+`</svg>`), Options{})
			if took := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || took > 10*time.Second {
				t.Errorf("after %s: error %v", took, err)
			}
		})
	}
}

// matches agrees with trying every ancestor in turn.
func TestSelectorMatches(t *testing.T) {
	var try func(r *rule, k int, n *node) bool
	try = func(r *rule, k int, n *node) bool {
		if !r.sel[k].matches(n) || k == 0 {
			return r.sel[k].matches(n)
		}
		for p := n.parent; p != nil; p = p.parent {
			if try(r, k-1, p) {
				return true
			}
			if r.comb[k] == '>' {
				break
			}
		}
		return false
	}
	rng := rand.New(rand.NewPCG(1, 2))
	matched := 0
	for i := range 20000 {
		var n *node
		for range 1 + rng.IntN(7) {
			n = &node{name: string(rune('a' + rng.IntN(3))), parent: n}
		}
		var s strings.Builder
		s.WriteByte(byte('a' + rng.IntN(3)))
		for range rng.IntN(5) {
			s.WriteString([]string{" ", " > "}[rng.IntN(2)])
			s.WriteByte("abc*"[rng.IntN(4)])
		}
		r, ok := parseSelector(s.String())
		if !ok {
			t.Fatalf("round %d: %q is no selector", i, s.String())
		}
		want := try(&r, len(r.sel)-1, n)
		if got := r.matches(n); got != want {
			t.Fatalf("round %d: %q gives %v, want %v", i, s.String(), got, want)
		}
		if want {
			matched++
		}
	}
	if matched < 1000 {
		t.Errorf("only %d of the selectors matched", matched)
	}
}
