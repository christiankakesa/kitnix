// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/gate"
)

// The whole-file prefilter only saves time: with and without it, the same
// lines match.
func TestPrefilterChangesNothing(t *testing.T) {
	patterns := []string{`foo$`, `^bar`, `^$`, `\Abar`, `foo\z`, `(?-m)^bar$`, `a|foo$`, `\bfoo\b$`, `o\B`, `[^a]$`, `(?i)FOO$`, `\s$`, `x*$`}
	pieces := []string{"foo", "bar", "a", " ", "\r", "\n", "\r\n", "\r\n", "x"}
	rng := rand.New(rand.NewSource(1))
	p := filepath.Join(t.TempDir(), "f.txt")
	for i := range 3000 {
		var b strings.Builder
		for range rng.Intn(8) {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		o := Options{Pattern: regexp.MustCompile(patterns[i%len(patterns)]), MaxPerFile: 100, Gate: gate.Free(false)}
		pre := prefilter(o.Pattern)
		with := scanFile(t.Context(), job{osPath: p}, o, pre)
		without := scanFile(t.Context(), job{osPath: p}, o, nil)
		if without.err != nil {
			t.Fatal(without.err)
		}
		if !reflect.DeepEqual(with, without) {
			t.Fatalf("round %d: %s on %q: %+v with the prefilter, %+v without", i, o.Pattern, b.String(), with.file, without.file)
		}
		for size := range 6 {
			if pre != nil && without.file != nil && !anyMatch(t.Context(), pre, withoutCR([]byte(b.String())), size) {
				t.Fatalf("round %d: %s on %q: nothing in parts of %d bytes", i, o.Pattern, b.String(), size)
			}
		}
	}
}

// endsAfter is a context that ends when it was asked n times.
type endsAfter struct {
	context.Context
	n int
}

func (c *endsAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

// A search stops inside a file, too: one can take seconds.
func TestStopsInAFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("foo\n", 10_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, only := range []bool{false, true} {
		o := Options{Pattern: regexp.MustCompile("foo"), MaxPerFile: 1, Only: only, Gate: gate.Free(false)}
		if r := scanFile(&endsAfter{t.Context(), 3}, job{osPath: p}, o, nil); r.file == nil || r.file.Count != 3*256 {
			t.Errorf("only the matches: %v: %+v, want what is in the first 768 lines", only, r.file)
		}
	}
	// The part without a match is asked about once, and the one with it is not read any more.
	text := []byte(strings.Repeat("x\n", 50) + "foo\n")
	pre := regexp.MustCompile("(?m)foo")
	if !anyMatch(t.Context(), pre, text, 9) || anyMatch(&endsAfter{t.Context(), 3}, pre, text, 9) {
		t.Error("the prefilter does not stop, or finds nothing")
	}
}
