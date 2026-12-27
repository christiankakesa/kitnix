// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// HTMLText renders an HTML page as compact readable text: the title, then
// the visible text with one line per block, headings marked with #, list
// items with -, and preformatted blocks kept as they are. Scripts, styles,
// buttons and navigation chrome are dropped. A form is not: some sites put the
// whole page in one.
func HTMLText(src string) []string {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return splitLines(src)
	}
	w := &textWriter{}
	if t := findTitle(doc); t != "" {
		w.lines = append(w.lines, "title: "+t)
	}
	body := find(doc, atom.Body)
	if body == nil {
		body = doc
	}
	w.walk(body)
	w.flush()
	return w.lines
}

// invisible drops the characters that only say where a line may be broken. In the
// middle of a word, they keep a search from finding it.
var invisible = strings.NewReplacer("\u00ad", "", "\u200b", "", "\u2060", "", "\ufeff", "")

type textWriter struct {
	lines []string
	cur   strings.Builder
	pre   int
}

var skip = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true,
	atom.Iframe: true, atom.Head: true, atom.Button: true, atom.Select: true,
	atom.Nav: true, atom.Canvas: true, atom.Object: true,
}

var block = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Main: true, atom.Header: true,
	atom.Footer: true, atom.Aside: true, atom.Ul: true, atom.Ol: true, atom.Li: true, atom.Table: true,
	atom.Tr: true, atom.Blockquote: true, atom.Pre: true, atom.H1: true, atom.H2: true, atom.H3: true,
	atom.H4: true, atom.H5: true, atom.H6: true, atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.Figure: true,
	atom.Figcaption: true, atom.Hr: true, atom.Br: true, atom.Details: true, atom.Summary: true,
}

func (w *textWriter) flush() {
	s := strings.TrimSpace(w.cur.String())
	w.cur.Reset()
	if s != "" {
		w.lines = append(w.lines, s)
	}
}

func (w *textWriter) walk(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		if w.pre > 0 {
			parts := strings.Split(n.Data, "\n")
			for i, p := range parts {
				if i > 0 {
					w.lines = append(w.lines, strings.TrimRight(w.cur.String(), " \t"))
					w.cur.Reset()
				}
				w.cur.WriteString(p)
			}
			return
		}
		data := invisible.Replace(n.Data)
		if startsWithSpace(data) {
			w.space()
		}
		if t := words(data); t != "" {
			w.cur.WriteString(t)
			if endsWithSpace(data) {
				w.space()
			}
		}
		return
	case html.ElementNode:
		if skip[n.DataAtom] {
			return
		}
		if hidden(n) {
			return
		}
		if n.Data == "mfrac" && w.fraction(n) {
			return
		}
	case html.CommentNode, html.DoctypeNode:
		return
	}
	isBlock := n.Type == html.ElementNode && block[n.DataAtom]
	if isBlock {
		w.flush()
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		w.cur.WriteString(strings.Repeat("#", int(n.Data[1]-'0')) + " ")
	case atom.Li:
		w.cur.WriteString("- ")
	case atom.Pre:
		w.pre++
	case atom.Td, atom.Th:
		if w.cur.Len() > 0 {
			w.cur.WriteString(" | ")
		}
	case atom.Img:
		if alt := words(invisible.Replace(attr(n, "alt"))); alt != "" {
			w.space()
			w.cur.WriteString("[image: " + alt + "]")
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c)
	}
	if n.DataAtom == atom.Pre {
		w.pre--
		w.lines = append(w.lines, strings.TrimRight(w.cur.String(), " \t"))
		w.cur.Reset()
		return
	}
	if isBlock {
		w.flush()
	}
}

// noText is the note for a page that has no text but its title, or "".
func noText(src string, lines []string) string {
	if strings.TrimSpace(src) == "" || len(lines) > 1 || len(lines) == 1 && !strings.HasPrefix(lines[0], "title: ") {
		return ""
	}
	why := ""
	if doc, err := html.Parse(strings.NewReader(src)); err == nil && find(doc, atom.Script) != nil {
		why = "; a script probably draws the page, so try another source"
	}
	return "no readable text in the page" + why + " (--html shows the source)"
}

func (w *textWriter) space() {
	s := w.cur.String()
	if s != "" && !strings.HasSuffix(s, " ") {
		w.cur.WriteByte(' ')
	}
}

// words joins the words of s with one space. What is a space here is one for
// startsWithSpace and endsWithSpace, or two words would be joined.
func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func startsWithSpace(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func endsWithSpace(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsSpace(r)
}

func hidden(n *html.Node) bool {
	if _, ok := attrOK(n, "hidden"); ok {
		return true
	}
	if attr(n, "aria-hidden") == "true" {
		return true
	}
	st := strings.ReplaceAll(strings.ToLower(attr(n, "style")), " ", "")
	return strings.Contains(st, "display:none")
}

func attr(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func find(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, a); f != nil {
			return f
		}
	}
	return nil
}

func findTitle(doc *html.Node) string {
	t := find(doc, atom.Title)
	if t == nil || t.FirstChild == nil {
		return ""
	}
	return words(invisible.Replace(t.FirstChild.Data))
}
