// SPDX-License-Identifier: Apache-2.0

package gitignore

import (
	"math/rand"
	"path"
	"strings"
	"testing"
	"time"
)

// slowMatch is the definition: "**" tries every number of names.
func slowMatch(pat, parts []string) bool {
	switch {
	case len(pat) == 0:
		return len(parts) == 0
	case pat[0] == "**" && len(pat) == 1:
		return len(parts) >= 1
	case pat[0] == "**":
		for i := 0; i <= len(parts); i++ {
			if slowMatch(pat[1:], parts[i:]) {
				return true
			}
		}
		return false
	case len(parts) == 0:
		return false
	}
	ok, err := path.Match(pat[0], parts[0])
	return err == nil && ok && slowMatch(pat[1:], parts[1:])
}

func TestMatchSegs(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pick := func(from []string, most int) []string {
		out := make([]string, 1+rng.Intn(most))
		for i := range out {
			out[i] = from[rng.Intn(len(from))]
		}
		return out
	}
	matched := 0
	for i := range 200_000 {
		pat, parts := pick([]string{"**", "**", "a", "b", "*", "a*", "["}, 7), pick([]string{"a", "b", "ab"}, 8)
		want := slowMatch(pat, parts)
		if want {
			matched++
		}
		if got := matchSegs(pat, parts); got != want {
			t.Fatalf("turn %d: %s on %s: %v, want %v", i, strings.Join(pat, "/"), strings.Join(parts, "/"), got, want)
		}
	}
	if matched < 10_000 {
		t.Errorf("only %d matches: the test says little", matched)
	}
}

func TestManyStars(t *testing.T) {
	var m Matcher
	m.Add(Parse(strings.NewReader(strings.Repeat("**/a/", 30)+"x"), "")...)
	start := time.Now()
	if m.Ignored(strings.Repeat("a/", 60)+"b", false) {
		t.Error("ignored")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %s", d)
	}
}

func FuzzIgnored(f *testing.F) {
	f.Add("*.log\n!keep.log\n", "a/keep.log", false)
	f.Add("a/**/b\n[!x]/\n\\ \n", "a/x/b", true)
	f.Fuzz(func(t *testing.T, lines, rel string, isDir bool) {
		var m Matcher
		m.Add(Parse(strings.NewReader(lines), "")...)
		m.Ignored(rel, isDir)
	})
}
