// SPDX-License-Identifier: Apache-2.0

package diff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// check fails unless the lines between the places are the same in both texts, and
// no two places touch. It returns the number of changed lines.
func check(t *testing.T, a, b []string, hunks []hunk) int {
	t.Helper()
	i, j, changed := 0, 0, 0
	for n, h := range append(slices.Clone(hunks), hunk{len(a), len(a), len(b), len(b)}) {
		if h.a0 < i || h.a1 < h.a0 || h.b1 < h.b0 || !slices.Equal(a[i:h.a0], b[j:h.b0]) {
			t.Fatalf("%q\n%q\n%v: wrong before place %d", a, b, hunks, n)
		}
		if n > 0 && h.a0 == i && n < len(hunks) {
			t.Fatalf("%q\n%q\n%v: place %d touches the one before", a, b, hunks, n)
		}
		if n < len(hunks) && h.a1 < len(a) && h.b1 < len(b) && (h.a0 == h.a1 && b[h.b0] == b[h.b1] || h.b0 == h.b1 && a[h.a0] == a[h.a1]) {
			t.Fatalf("%q\n%q\n%v: place %d can go further down", a, b, hunks, n)
		}
		i, j = h.a1, h.b1
		changed += h.a1 - h.a0 + h.b1 - h.b0
	}
	return changed
}

// fewest is the number of changed lines of the best answer, computed in the
// simplest way.
func fewest(a, b []string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		diagonal := row[0]
		row[0]++
		for j := range b {
			best := min(row[j], row[j+1]) + 1
			if a[i] == b[j] {
				best = diagonal
			}
			diagonal, row[j+1] = row[j+1], best
		}
	}
	return row[len(b)]
}

// On random texts of all kinds, the answer is right and the shortest.
func TestCompareLines(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 60_000 {
		kinds := 1 + rng.Intn(8)
		text := func() []string {
			out := make([]string, rng.Intn(14))
			for i := range out {
				out[i] = string(rune('a' + rng.Intn(kinds)))
			}
			return out
		}
		a, b := text(), text()
		hunks, err := compareLines(context.Background(), a, b)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := check(t, a, b, hunks), fewest(a, b); got != want {
			t.Fatalf("%q\n%q\n%v: %d changed lines, want %d", a, b, hunks, got, want)
		}
	}
}

func FuzzCompareLines(f *testing.F) {
	f.Add("a\nb\nc", "a\nc")
	f.Add("", "x")
	f.Fuzz(func(t *testing.T, x, y string) {
		a, b := strings.Split(x, "\n"), strings.Split(y, "\n")
		hunks, err := compareLines(context.Background(), a, b)
		if err != nil {
			t.Fatal(err)
		}
		if got := check(t, a, b, hunks); len(a)*len(b) < 1e6 && got != fewest(a, b) {
			t.Errorf("%q\n%q: %v is not the shortest", a, b, hunks)
		}
	})
}

// Large texts with the same lines in another order are the worst case.
func TestCompareLinesLarge(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	a := make([]string, 40_000) // far more than maxCost
	for i := range a {
		a[i] = fmt.Sprint(i)
	}
	b := slices.Clone(a)
	rng.Shuffle(len(b), func(i, j int) { b[i], b[j] = b[j], b[i] })
	few := make([]string, len(a)) // many equal lines
	for i := range few {
		few[i] = fmt.Sprint(rng.Intn(3))
	}
	for name, other := range map[string][]string{"shuffled": b, "few_kinds": few, "reversed": reversed(a)} {
		t.Run(name, func(t *testing.T) {
			first := a
			if name == "few_kinds" {
				first = slices.Clone(few)
				rng.Shuffle(len(first), func(i, j int) { first[i], first[j] = first[j], first[i] })
			}
			start := time.Now()
			hunks, err := compareLines(context.Background(), first, other)
			if err != nil {
				t.Fatal(err)
			}
			check(t, first, other, hunks)
			if d := time.Since(start); d > 30*time.Second {
				t.Errorf("took %v", d)
			} else {
				t.Logf("%v, %d places", d, len(hunks))
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := compareLines(ctx, a, b); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func reversed(a []string) []string {
	b := slices.Clone(a)
	slices.Reverse(b)
	return b
}

func TestSlide(t *testing.T) {
	a := strings.Split("f {|}||h {|}", "|")
	b := strings.Split("f {|}||g {|}||h {|}", "|")
	hunks, err := compareLines(context.Background(), a, b)
	if err != nil {
		t.Fatal(err)
	}
	if want := []hunk{{3, 3, 3, 6}}; !slices.Equal(hunks, want) {
		t.Errorf("got %v, want %v: the new part starts with g", hunks, want)
	}
}

// checkCompare holds for any two files: only the same bytes are the same, what
// differs is said, and a with the changes shown is b.
func checkCompare(t *testing.T, x, y []byte, around int) {
	t.Helper()
	ctx := context.Background()
	a, errA := load("a", bytes.NewReader(x))
	b, errB := load("b", bytes.NewReader(y))
	c, err := compare(ctx, a, b)
	if err := errors.Join(errA, errB, err); err != nil {
		t.Fatal(err)
	}
	if c.same != bytes.Equal(x, y) {
		t.Fatalf("%q %q: same is %v", x, y, c.same)
	}
	if c.same || a.text == nil || b.text == nil {
		return
	}
	if len(c.hunks) == 0 && len(c.notes) == 0 {
		t.Fatalf("%q %q: they differ, and nothing says how", x, y)
	}
	var got []string
	at := 0 // lines of a that are done
	for _, l := range c.lines(around) {
		c.fill(&l, maxText)
		if l.Op != "+" && l.Op != "@@" {
			got = append(got, a.text.lines[at:l.A-1]...)
			at = l.A
			if a.text.lines[l.A-1] != l.Text {
				t.Fatalf("%q %q: line %d of a is not %q", x, y, l.A, l.Text)
			}
		}
		if l.Op == "+" && len(got) < l.B-1 {
			n := l.B - 1 - len(got)
			got = append(got, a.text.lines[at:at+n]...)
			at += n
		}
		if l.Op == "+" || l.Op == " " {
			got = append(got, l.Text)
			if len(got) != l.B {
				t.Fatalf("%q %q: %q is line %d of b, not %d", x, y, l.Text, len(got), l.B)
			}
		}
	}
	got = append(got, a.text.lines[at:]...)
	if !slices.Equal(got, b.text.lines) {
		t.Fatalf("%q %q around %d: a with the changes is %q", x, y, around, got)
	}
}

func TestCompareRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "b", "c", "\n", "\n", "\n", "\r\n", "\r", " ", "\ufeff", "é", "\xff"}
	for range 40_000 {
		file := func() []byte {
			var b []byte
			for range rng.Intn(25) {
				b = append(b, parts[rng.Intn(len(parts))]...)
			}
			return b
		}
		x := file()
		y := file()
		if rng.Intn(2) == 0 { // nearly the same
			y = slices.Clone(x)
			if len(y) > 0 {
				at := rng.Intn(len(y))
				y = append(append(slices.Clone(y[:at]), file()...), y[min(len(y), at+rng.Intn(3)):]...)
			}
		}
		checkCompare(t, x, y, rng.Intn(4))
	}
}

func FuzzCompare(f *testing.F) {
	f.Add([]byte("a\r\nb\n"), []byte("a\nb"), 1)
	f.Add([]byte("\ufeffa\n"), []byte("a\n\x00"), 0)
	f.Fuzz(func(t *testing.T, x, y []byte, around int) { checkCompare(t, x, y, max(0, around)) })
}
