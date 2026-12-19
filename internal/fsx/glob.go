// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// GlobHelp is the next step after a bad glob.
const GlobHelp = "use shell-style globs: *.go, src/**/*.ts, !vendor/**"

// Globs selects files by path, as --glob does: at least one of the plain
// globs must match, when there are any, and none of the !globs.
type Globs struct {
	given    []string
	inc, exc []string
	leftOut  map[string]int // files Match refused, by extension
}

// ParseGlobs checks the globs. On failure it returns the bad one.
func ParseGlobs(globs []string) (g *Globs, bad string) {
	g = &Globs{given: globs, leftOut: map[string]int{}}
	for _, s := range globs {
		p := strings.TrimPrefix(s, "!")
		p = strings.TrimPrefix(p, "./")
		if !doublestar.ValidatePattern(p) {
			return nil, p
		}
		if strings.HasPrefix(s, "!") {
			g.exc = append(g.exc, p)
		} else {
			g.inc = append(g.inc, p)
		}
	}
	return g, ""
}

// Match reports whether the file at the slash path rel is selected, and
// counts it for Hint when it is not.
func (g *Globs) Match(rel string) bool {
	ok := g.match(rel)
	if !ok {
		g.leftOut[extension(rel)]++
	}
	return ok
}

// A glob without "/" matches the base name; others match the whole relative
// path. An exclude glob also excludes everything below a matching directory.
func (g *Globs) match(rel string) bool {
	for _, p := range g.exc {
		if globMatch(p, rel) {
			return false
		}
		if strings.Contains(p, "/") {
			// "vendor/**" style excludes are handled by globMatch; also treat
			// "vendor" as a directory prefix.
			continue
		}
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if ok, _ := doublestar.Match(p, path.Base(dir)); ok {
				return false
			}
		}
	}
	if len(g.inc) == 0 {
		return true
	}
	for _, p := range g.inc {
		if globMatch(p, rel) {
			return true
		}
	}
	return false
}

func globMatch(p, rel string) bool {
	if !strings.Contains(p, "/") {
		rel = path.Base(rel)
	}
	ok, _ := doublestar.Match(p, rel)
	return ok
}

// Hint explains an empty selection with the extensions of the files that
// were left out, the most frequent first. It is "" when there were none.
func (g *Globs) Hint() string {
	if len(g.leftOut) == 0 {
		return ""
	}
	keys := make([]string, 0, len(g.leftOut))
	for k := range g.leftOut {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if a, b := g.leftOut[keys[i]], g.leftOut[keys[j]]; a != b {
			return a > b
		}
		return keys[i] < keys[j]
	})
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%s (%d)", k, g.leftOut[k])
	}
	list := strings.Join(keys[:min(len(keys), 8)], ", ")
	if len(keys) > 8 {
		list += ", …"
	}
	return "no file passes --glob " + strings.Join(g.given, " ") + "; files there: " + list
}

// extension is the part of a file name a glob like *.go selects: ".go", or
// the whole name when there is none (Makefile, .gitignore).
func extension(rel string) string {
	base := path.Base(rel)
	if ext := path.Ext(base); ext != "" && ext != base {
		return ext
	}
	return base
}
