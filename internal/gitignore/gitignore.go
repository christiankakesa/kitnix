// SPDX-License-Identifier: Apache-2.0

// Package gitignore matches paths against .gitignore patterns, following the
// rules of gitignore(5): last match wins, "!" negates, a trailing "/" matches
// directories only, a pattern with an inner "/" is anchored to its file's
// directory, and "**" matches any number of directories.
//
// Not supported: core.excludesFile (global ignores) and gitattributes.
package gitignore

import (
	"bufio"
	"io"
	"os"
	"path"
	"strings"
)

// Pattern is one parsed line of an ignore file.
type Pattern struct {
	base    string   // directory of the ignore file, slash-separated, relative to the walk root; "" = root
	segs    []string // pattern split on "/"
	negate  bool
	dirOnly bool
}

// Matcher is an ordered list of patterns. The zero value matches nothing.
type Matcher struct {
	patterns []Pattern
}

// Parse reads ignore-file content from r. base is the directory holding the
// file, relative to the walk root, with forward slashes ("" for the root).
func Parse(r io.Reader, base string) []Pattern {
	var out []Pattern
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if p, ok := parseLine(sc.Text(), base); ok {
			out = append(out, p)
		}
	}
	return out
}

// maxFile is how much of an ignore file is read.
const maxFile = 16 << 20

// ParseFile reads one ignore file. A missing file yields no patterns.
func ParseFile(file, base string) []Pattern {
	// A named pipe would wait for a writer, and a device may never end.
	if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	return Parse(io.LimitReader(f, maxFile), base)
}

func parseLine(line, base string) (Pattern, bool) {
	line = strings.TrimSuffix(line, "\r")
	// Trailing spaces are ignored unless escaped with a backslash.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
		line = line[:len(line)-1]
	}
	if line == "" || strings.HasPrefix(line, "#") {
		return Pattern{}, false
	}
	p := Pattern{base: base}
	if strings.HasPrefix(line, "!") {
		p.negate = true
		line = line[1:]
	} else if strings.HasPrefix(line, `\!`) || strings.HasPrefix(line, `\#`) {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	if line == "" {
		return Pattern{}, false
	}
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")
	segs := strings.Split(line, "/")
	if !anchored {
		segs = append([]string{"**"}, segs...)
	}
	for i, s := range segs {
		segs[i] = fnmatchToPath(s)
	}
	p.segs = segs
	return p, true
}

// fnmatchToPath converts the fnmatch "[!...]" class syntax to path.Match "[^...]".
func fnmatchToPath(s string) string {
	if !strings.Contains(s, "[!") {
		return s
	}
	return strings.ReplaceAll(s, "[!", "[^")
}

// Add appends patterns; later patterns take precedence.
func (m *Matcher) Add(ps ...Pattern) { m.patterns = append(m.patterns, ps...) }

// With returns a matcher with ps added, leaving m unchanged.
func (m *Matcher) With(ps []Pattern) *Matcher {
	if len(ps) == 0 {
		return m
	}
	n := &Matcher{patterns: make([]Pattern, 0, len(m.patterns)+len(ps))}
	n.patterns = append(n.patterns, m.patterns...)
	n.patterns = append(n.patterns, ps...)
	return n
}

// Len is the number of patterns.
func (m *Matcher) Len() int { return len(m.patterns) }

// Ignored reports whether rel (slash-separated, relative to the walk root)
// is ignored.
func (m *Matcher) Ignored(rel string, isDir bool) bool {
	ignored := false
	var parts []string
	for i := len(m.patterns) - 1; i >= 0; i-- {
		p := &m.patterns[i]
		if p.dirOnly && !isDir {
			continue
		}
		sub, ok := under(rel, p.base)
		if !ok {
			continue
		}
		if parts == nil || p.base != "" {
			parts = strings.Split(sub, "/")
		}
		if matchSegs(p.segs, parts) {
			ignored = !p.negate
			return ignored
		}
		if p.base != "" {
			parts = nil
		}
	}
	return ignored
}

// under returns rel relative to base, and whether rel is inside base.
func under(rel, base string) (string, bool) {
	if base == "" {
		return rel, true
	}
	if strings.HasPrefix(rel, base+"/") {
		return rel[len(base)+1:], true
	}
	return "", false
}

// matchSegs matches names against segments, where "**" is any number of names.
// Only the last "**" is ever tried with more names: what an earlier one could
// take instead, the last one can take, too. So the work stays small whatever
// the pattern.
func matchSegs(pat, parts []string) bool {
	i, j := 0, 0
	star, from := -1, 0 // the last "**", and where the names after it begin
	for j < len(parts) {
		if i < len(pat) {
			if pat[i] == "**" {
				if i == len(pat)-1 {
					// A trailing "/**" matches everything inside, but not the
					// directory itself; a lone "**" matches anything.
					return true
				}
				star, from = i, j
				i++
				continue
			}
			if ok, err := path.Match(pat[i], parts[j]); err == nil && ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		from++
		i, j = star+1, from
	}
	return i == len(pat)
}
