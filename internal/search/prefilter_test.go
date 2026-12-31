// SPDX-License-Identifier: Apache-2.0

package search

import (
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
		with := scanFile(job{osPath: p}, o, prefilter(o.Pattern))
		without := scanFile(job{osPath: p}, o, nil)
		if without.err != nil {
			t.Fatal(without.err)
		}
		if !reflect.DeepEqual(with, without) {
			t.Fatalf("round %d: %s on %q: %+v with the prefilter, %+v without", i, o.Pattern, b.String(), with.file, without.file)
		}
	}
}
