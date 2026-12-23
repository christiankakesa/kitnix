// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"context"
	"strings"
)

// decl is one cascaded declaration; prio orders them:
// presentation attribute < stylesheet < style attribute < !important.
type decl struct {
	value string
	prio  [3]int // level, specificity, source order
}

// rule is a stylesheet rule with one selector (lists are split).
type rule struct {
	sel   []compound // rightmost last
	comb  []byte     // combinator before sel[i] (i>0): ' ' or '>'
	spec  int
	decls []cssDecl
	order int
}

type cssDecl struct {
	name, value string
	important   bool
}

// compound is "type#id.class[attr=v]:first-child".
type compound struct {
	tag     string // "" or "*" for any
	id      string
	classes []string
	attrs   [][2]string // name, value ("" value with op "has")
	attrOp  []byte      // 0 exists, '=' equals, '~' word
	pseudo  []string
}

// presentation lists the properties that are also attributes.
var presentation = map[string]bool{
	"fill": true, "fill-opacity": true, "fill-rule": true, "stroke": true, "stroke-width": true,
	"stroke-opacity": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true,
	"stroke-dasharray": true, "stroke-dashoffset": true, "opacity": true, "display": true,
	"visibility": true, "color": true, "font-family": true, "font-size": true, "font-weight": true,
	"font-style": true, "text-anchor": true, "dominant-baseline": true, "alignment-baseline": true,
	"baseline-shift": true, "letter-spacing": true, "word-spacing": true, "text-decoration": true,
	"clip-path": true, "clip-rule": true, "mask": true, "filter": true, "marker-start": true,
	"marker-mid": true, "marker-end": true, "stop-color": true, "stop-opacity": true, "overflow": true,
	"paint-order": true, "vector-effect": true, "mask-type": true, "font-variant": true,
	"white-space": true, "text-transform": true, "flood-color": true, "flood-opacity": true,
	"color-interpolation-filters": true, "image-rendering": true,
}

func (doc *document) collectStyles(root *node) {
	order := 0
	var walk func(n *node)
	walk = func(n *node) {
		if n.name == "style" && !n.foreign {
			t := strings.ToLower(strings.TrimSpace(n.attr("type")))
			if t == "" || t == "text/css" {
				for _, r := range parseSheet(textContent(n)) {
					r.order = order
					order++
					doc.sheet = append(doc.sheet, r)
				}
			}
			return
		}
		for _, c := range n.children {
			if c.name != "" {
				walk(c)
			}
		}
	}
	walk(root)
}

// cascade fills n.decls for every SVG element.
func (doc *document) cascade(ctx context.Context, n *node) error {
	if n.name == "" {
		return nil
	}
	d := map[string]decl{}
	set := func(name, value string, prio [3]int) {
		if old, ok := d[name]; ok && less(prio, old.prio) {
			return
		}
		d[name] = decl{value, prio}
	}
	for k, v := range n.attrs {
		if presentation[k] {
			set(k, v, [3]int{0, 0, 0})
		}
	}
	if t, ok := n.attrs["transform"]; ok {
		set("transform", t, [3]int{0, 0, 0})
	}
	for i := range doc.sheet {
		if i&1023 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		r := &doc.sheet[i]
		if !r.matches(n) {
			continue
		}
		for _, c := range r.decls {
			level := 1
			if c.important {
				level = 3
			}
			for _, e := range expand(c.name, c.value) {
				set(e.name, e.value, [3]int{level, r.spec, r.order})
			}
		}
	}
	if st, ok := n.attrs["style"]; ok {
		for i, c := range parseDecls(st) {
			level := 2
			if c.important {
				level = 4
			}
			for _, e := range expand(c.name, c.value) {
				set(e.name, e.value, [3]int{level, 0, i})
			}
		}
	}
	n.decls = d
	for _, c := range n.children {
		if err := doc.cascade(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// expand splits shorthands (font, marker) into longhands.
func expand(name, value string) []cssDecl {
	switch name {
	case "marker":
		return []cssDecl{{name: "marker-start", value: value}, {name: "marker-mid", value: value}, {name: "marker-end", value: value}}
	case "font":
		return expandFont(value)
	}
	return []cssDecl{{name: name, value: value}}
}

// expandFont reads "[style] [variant] [weight] size[/line-height] family".
func expandFont(v string) []cssDecl {
	f := strings.Fields(v)
	var out []cssDecl
	for i, w := range f {
		lw := strings.ToLower(w)
		switch {
		case lw == "italic" || lw == "oblique":
			out = append(out, cssDecl{name: "font-style", value: lw})
		case lw == "bold" || lw == "bolder" || lw == "lighter" || len(lw) == 3 && lw[0] >= '1' && lw[0] <= '9' && strings.HasSuffix(lw, "00"):
			out = append(out, cssDecl{name: "font-weight", value: lw})
		case lw == "normal" || lw == "small-caps":
		default:
			size := lw
			if j := strings.IndexByte(size, '/'); j >= 0 {
				size = size[:j]
			}
			out = append(out, cssDecl{name: "font-size", value: size})
			if i+1 < len(f) {
				out = append(out, cssDecl{name: "font-family", value: strings.Join(f[i+1:], " ")})
			}
			return out
		}
	}
	return out
}

// parseSheet reads rules; @-rules and unsupported selectors are skipped.
func parseSheet(css string) []rule {
	css = stripComments(css)
	var out []rule
	i := 0
	for i < len(css) {
		open := strings.IndexByte(css[i:], '{')
		if open < 0 {
			break
		}
		prelude := strings.TrimSpace(css[i : i+open])
		// Find the matching brace (nested blocks in @media).
		depth, j := 0, i+open
		for ; j < len(css); j++ {
			if css[j] == '{' {
				depth++
			} else if css[j] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		body := css[i+open+1 : min(j, len(css))]
		i = j + 1
		// Statements like @import ...; can precede a rule.
		if k := strings.LastIndexByte(prelude, ';'); k >= 0 {
			prelude = strings.TrimSpace(prelude[k+1:])
		}
		if strings.HasPrefix(prelude, "@") {
			continue
		}
		decls := parseDecls(body)
		for _, s := range strings.Split(prelude, ",") {
			if r, ok := parseSelector(strings.TrimSpace(s)); ok {
				r.decls = decls
				out = append(out, r)
			}
		}
	}
	return out
}

func stripComments(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			if b.Len() == 0 {
				return s
			}
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return b.String()
		}
		b.WriteByte(' ')
		s = s[i+2+j+2:]
	}
}

func parseDecls(s string) []cssDecl {
	var out []cssDecl
	for _, part := range strings.Split(stripComments(s), ";") {
		k := strings.IndexByte(part, ':')
		if k < 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(part[:k]))
		val := strings.TrimSpace(part[k+1:])
		imp := false
		if j := strings.Index(strings.ToLower(val), "!important"); j >= 0 {
			imp = true
			val = strings.TrimSpace(val[:j])
		}
		if name != "" && val != "" {
			out = append(out, cssDecl{name: name, value: val, important: imp})
		}
	}
	return out
}

// parseSelector supports type, *, #id, .class, [attr], [attr=v],
// [attr~=v], :first-child, :last-child, :root and the descendant and
// child combinators. Anything else drops the selector.
func parseSelector(s string) (rule, bool) {
	var r rule
	if s == "" {
		return r, false
	}
	i := 0
	comb := byte(' ')
	for i < len(s) {
		// Combinator.
		sawSpace := false
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			i++
			sawSpace = true
		}
		if i >= len(s) {
			break
		}
		switch {
		case s[i] == '>':
			comb = '>'
			i++
			for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
				i++
			}
		case s[i] == '+' || s[i] == '~':
			return r, false
		case sawSpace || len(r.sel) == 0:
			comb = ' '
		}
		var c compound
		start := i
		for i < len(s) && !strings.ContainsRune(" \t\n>+~", rune(s[i])) {
			switch s[i] {
			case '*':
				c.tag = "*"
				i++
			case '#', '.':
				k := s[i]
				i++
				j := i
				for j < len(s) && isIdent(s[j]) {
					j++
				}
				if j == i {
					return r, false
				}
				if k == '#' {
					c.id = s[i:j]
					r.spec += 10000
				} else {
					c.classes = append(c.classes, s[i:j])
					r.spec += 100
				}
				i = j
			case '[':
				j := strings.IndexByte(s[i:], ']')
				if j < 0 {
					return r, false
				}
				body := s[i+1 : i+j]
				i += j + 1
				op := byte(0)
				name, val := body, ""
				if k := strings.Index(body, "~="); k >= 0 {
					op, name, val = '~', body[:k], body[k+2:]
				} else if k := strings.IndexByte(body, '='); k >= 0 {
					if k > 0 && strings.ContainsRune("|^$*", rune(body[k-1])) {
						return r, false
					}
					op, name, val = '=', body[:k], body[k+1:]
				}
				c.attrs = append(c.attrs, [2]string{strings.TrimSpace(name), strings.Trim(strings.TrimSpace(val), `"'`)})
				c.attrOp = append(c.attrOp, op)
				r.spec += 100
			case ':':
				i++
				if i < len(s) && s[i] == ':' {
					return r, false // pseudo-elements never match SVG
				}
				j := i
				for j < len(s) && (isIdent(s[j])) {
					j++
				}
				p := strings.ToLower(s[i:j])
				i = j
				if i < len(s) && s[i] == '(' {
					return r, false
				}
				switch p {
				case "first-child", "last-child", "root":
					c.pseudo = append(c.pseudo, p)
					r.spec += 100
				default:
					return r, false // :hover and friends never match a still image
				}
			default:
				j := i
				for j < len(s) && isIdent(s[j]) {
					j++
				}
				if j == i {
					return r, false
				}
				c.tag = s[i:j]
				r.spec++
				i = j
			}
		}
		if i == start {
			return r, false
		}
		if len(r.sel) > 0 {
			r.comb = append(r.comb, comb)
		} else {
			r.comb = append(r.comb, 0)
		}
		r.sel = append(r.sel, c)
		comb = ' '
	}
	return r, len(r.sel) > 0
}

func isIdent(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_' || b >= 0x80 || b == '\\'
}

// matches goes through the selector from its end, with all the ancestors that
// the part so far can end at. Trying them one after the other instead takes
// time exponential in the length of "g g g g ...".
func (r *rule) matches(n *node) bool {
	last := len(r.sel) - 1
	if !r.sel[last].matches(n) {
		return false
	}
	at := []*node{n} // the nearest first
	for k := last; k > 0; k-- {
		var up []*node
		if r.comb[k] == '>' {
			for _, m := range at {
				if m.parent != nil && r.sel[k-1].matches(m.parent) {
					up = append(up, m.parent)
				}
			}
		} else {
			for p := at[0].parent; p != nil; p = p.parent {
				if r.sel[k-1].matches(p) {
					up = append(up, p)
				}
			}
		}
		if len(up) == 0 {
			return false
		}
		at = up
	}
	return true
}

func (c *compound) matches(n *node) bool {
	if n.name == "" {
		return false
	}
	if c.tag != "" && c.tag != "*" && c.tag != n.name {
		return false
	}
	if c.id != "" && n.attrs["id"] != c.id {
		return false
	}
	if len(c.classes) > 0 {
		cls := strings.Fields(n.attrs["class"])
		for _, want := range c.classes {
			found := false
			for _, have := range cls {
				if have == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	for i, a := range c.attrs {
		v, ok := n.attrs[a[0]]
		if !ok {
			return false
		}
		switch c.attrOp[i] {
		case '=':
			if v != a[1] {
				return false
			}
		case '~':
			found := false
			for _, w := range strings.Fields(v) {
				if w == a[1] {
					found = true
				}
			}
			if !found {
				return false
			}
		}
	}
	for _, p := range c.pseudo {
		switch p {
		case "first-child":
			if n.parent == nil || n.index != 0 {
				return false
			}
		case "last-child":
			if n.parent == nil || !n.last {
				return false
			}
		case "root":
			if n.parent != nil {
				return false
			}
		}
	}
	return true
}
