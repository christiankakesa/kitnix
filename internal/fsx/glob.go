// SPDX-License-Identifier: Apache-2.0

package fsx

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// GlobHelp is the next step after a bad glob.
const GlobHelp = "use shell-style globs: *.go, src/**/*.ts, !vendor/**"

// maxNear is how many similar names Hint shows.
const maxNear = 3

// Globs selects files by path, as --glob does: at least one of the plain
// globs must match, when there are any, and none of the !globs.
type Globs struct {
	given    []string
	inc, exc []string
	leftOut  map[string]int // files Match refused, by extension
	stems    [][]string     // of each plain glob, see stemPairs
	near     []nearFile     // refused files with the most similar names, best first
	selected bool           // Match accepted a file, so Hint is not needed
}

type nearFile struct {
	shown string
	score float64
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
			continue
		}
		g.inc = append(g.inc, p)
		if pairs := stemPairs(p); len(pairs) > 1 { // one pair says too little
			g.stems = append(g.stems, pairs)
		}
	}
	return g, ""
}

// Match reports whether a file is selected, and remembers it for Hint when it
// is not. rel is its slash path below the searched folder, and shown the path
// printed for it (see Display): a glob with a "/" may be written for either.
func (g *Globs) Match(rel, shown string) bool {
	excluded := g.excluded(rel, shown)
	if !excluded && g.included(rel, shown) {
		g.selected = true
		return true
	}
	g.leftOut[extension(rel)]++
	if !excluded && !g.selected {
		g.keepNear(shown)
	}
	return false
}

// Leave reports whether Match can be true for the path, or for one below it if it is a
// directory, whose content is not known here: in doubt it can. Hint does not count it.
func (g *Globs) Leave(rel, shown string, dir bool) bool {
	if !dir {
		return !g.excluded(rel, shown) && g.included(rel, shown)
	}
	// Only a glob that is sure to leave out all below counts. No example of a file can show that.
	if slices.ContainsFunc(g.exc, func(p string) bool {
		if strings.Contains(p, "/") {
			return strings.HasSuffix(p, "/**") && globMatch(p, rel, shown)
		}
		return slices.ContainsFunc(strings.Split(rel, "/"), func(name string) bool {
			ok, _ := doublestar.Match(p, name)
			return ok
		})
	}) {
		return false
	}
	return len(g.inc) == 0 || slices.ContainsFunc(g.inc, func(p string) bool {
		start, _ := doublestar.SplitPattern(p) // the directories before the first special character
		return start == "." || start == "/" || strings.Contains(p, `\`) || onOnePath(start, rel) || onOnePath(start, shown)
	})
}

// onOnePath reports whether one of the two is the other or a directory above it.
func onOnePath(a, b string) bool {
	return strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/")
}

// excluded also covers everything below a directory whose name matches a glob
// without "/". That is a directory below the searched folder: the folder
// itself was asked for.
func (g *Globs) excluded(rel, shown string) bool {
	for _, p := range g.exc {
		if globMatch(p, rel, shown) {
			return true
		}
		if strings.Contains(p, "/") {
			// "vendor/**" style excludes are handled by globMatch; also treat
			// "vendor" as a directory prefix.
			continue
		}
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if ok, _ := doublestar.Match(p, path.Base(dir)); ok {
				return true
			}
		}
	}
	return false
}

func (g *Globs) included(rel, shown string) bool {
	if len(g.inc) == 0 {
		return true
	}
	for _, p := range g.inc {
		if globMatch(p, rel, shown) {
			return true
		}
	}
	return false
}

// globMatch matches a glob without "/" against the base name, and others
// against the whole of either path. In the printed one, ** does not reach the
// folders above the searched one: **/build/** is about a build folder in it, not
// about the place where the project is stored.
func globMatch(p, rel, shown string) bool {
	if !strings.Contains(p, "/") {
		ok, _ := doublestar.Match(p, path.Base(rel))
		return ok
	}
	if ok, _ := doublestar.Match(p, rel); ok {
		return true
	}
	start, deep, found := cutDeep(p)
	if found && start == "" && deep == p {
		return false // the same below any folder, so rel has settled it
	}
	if above := strings.TrimSuffix(shown, rel); found {
		reached := false // start fits a folder at or above the searched one
		for i := range len(above) {
			if above[i] != '/' {
				continue
			}
			if ok, _ := doublestar.Match(start, above[:i]); !ok {
				continue
			}
			if ok, _ := doublestar.Match(deep, rel); ok {
				return true
			}
			reached = true
		}
		if reached {
			return false
		}
	}
	ok, _ := doublestar.Match(p, shown)
	return ok
}

// cutDeep cuts a glob before the first part that has a **: src/**/x is src and
// **/x. A slash in braces does not end a part.
func cutDeep(p string) (start, deep string, found bool) {
	slash, depth := -1, 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
		case '/':
			if depth == 0 {
				slash = i
			}
		case '*':
			if strings.HasPrefix(p[i:], "**") {
				return p[:max(slash, 0)], p[slash+1:], true
			}
		}
	}
	return p, "", false
}

// stemPairs returns the pairs of neighbouring letters in the literal parts of
// the file name a glob asks for, without its extension: li, ib, b_ and so on
// for src/lib_*.go, none for *.go.
func stemPairs(glob string) []string {
	base := strings.ToLower(path.Base(glob))
	base = strings.TrimSuffix(base, path.Ext(base))
	var pairs []string
	for _, part := range strings.FieldsFunc(base, func(r rune) bool { return strings.ContainsRune(`*?[]{},\`, r) }) {
		letters := []rune(part)
		for i := 1; i < len(letters); i++ {
			pairs = append(pairs, string(letters[i-1:i+1]))
		}
	}
	return pairs
}

// keepNear keeps the file for Hint if its name has more than half of the
// letter pairs of a glob. Only the best few stay: a walk can visit very many
// files.
func (g *Globs) keepNear(shown string) {
	name, best := strings.ToLower(path.Base(shown)), 0.0
	for _, pairs := range g.stems {
		n := 0
		for _, p := range pairs {
			if strings.Contains(name, p) {
				n++
			}
		}
		best = max(best, float64(n)/float64(len(pairs)))
	}
	if best <= 0.5 || slices.ContainsFunc(g.near, func(n nearFile) bool { return n.shown == shown }) {
		return
	}
	g.near = append(g.near, nearFile{shown, best})
	sort.SliceStable(g.near, func(i, j int) bool {
		a, b := g.near[i], g.near[j]
		if a.score != b.score {
			return a.score > b.score
		}
		return len(path.Base(a.shown)) < len(path.Base(b.shown))
	})
	g.near = g.near[:min(len(g.near), maxNear)]
}

// Hint explains an empty selection with the extensions of the files that were
// left out, the most frequent first, and on a second line the names most like
// the one asked for, if any. It is "" when there were no files.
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
	hint := "no file passes --glob " + strings.Join(g.given, " ") + "; files there: " + list
	for i, n := range g.near {
		if i == 0 {
			hint += "\nsimilar: " + n.shown
		} else {
			hint += ", " + n.shown
		}
	}
	return hint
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
