// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"net/url"
	"regexp"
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
// whole page in one. With the address of the page, that of each link follows its
// text, as in "the terms <https://example.com/terms>".
func HTMLText(src string, page *url.URL) []string {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return splitLines(src)
	}
	w := &textWriter{}
	if page != nil {
		w.base = baseOf(doc, page)
	}
	if t := findTitle(doc); t != "" {
		w.lines = append(w.lines, "title: "+t)
	}
	body := findNode(doc, atom.Body)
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
	blank int      // leading blanks of cur that address has seen
	texts int      // written so far: a link without one is not shown
	base  *url.URL // of the links; nil leaves their addresses out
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
	if s := strings.TrimSpace(w.take()); s != "" {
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
					w.lines = append(w.lines, strings.TrimRight(w.take(), " \t"))
				}
				w.cur.WriteString(p)
			}
			if strings.TrimSpace(n.Data) != "" {
				w.texts++
			}
			return
		}
		data := invisible.Replace(n.Data)
		if startsWithSpace(data) {
			w.space()
		}
		if t := words(data); t != "" {
			w.texts++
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
			w.texts++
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
			w.texts++
			w.space()
			w.cur.WriteString("[image: " + alt + "]")
		}
	}
	texts := w.texts
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c)
	}
	if n.DataAtom == atom.A && w.base != nil && w.texts > texts {
		w.address(attr(n, "href"))
	}
	if n.DataAtom == atom.Pre {
		w.pre--
		w.lines = append(w.lines, strings.TrimRight(w.take(), " \t"))
		return
	}
	if isBlock {
		w.flush()
	}
}

// take ends the line that is being written, and returns it.
func (w *textWriter) take() string {
	s := w.cur.String()
	w.cur.Reset()
	w.blank = 0
	return s
}

// escapeURL is for what net/url leaves in a query as it is.
var escapeURL = strings.NewReplacer(" ", "%20", "<", "%3C", ">", "%3E", `"`, "%22")

var (
	inURL        = strings.NewReplacer("\t", "", "\n", "", "\r", "")
	loosePercent = regexp.MustCompile(`%([0-9A-Fa-f]?(?:[^0-9A-Fa-f]|$))`)
	scheme       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// resolve reads an address as browsers do, which take more than net/url.
func resolve(base *url.URL, href string) (*url.URL, error) {
	href = inURL.Replace(strings.TrimSpace(href))
	u, err := base.Parse(href)
	if err == nil {
		return u, nil
	}
	for loosePercent.MatchString(href) { // each pass may leave one next to another
		href = loosePercent.ReplaceAllString(href, "%25$1")
	}
	u, err = base.Parse(href)
	if err != nil && !scheme.MatchString(href) && !strings.HasPrefix(href, "/") {
		u, err = base.Parse("./" + href) // "1:2" is a path
	}
	return u, err
}

// baseOf returns what the addresses in a page are relative to: the first <base>
// with an address that can be one, or the page.
func baseOf(n *html.Node, page *url.URL) *url.URL {
	own := *page
	own.User = nil // a password is not repeated in each link
	var search func(n *html.Node) *url.URL
	search = func(n *html.Node) *url.URL {
		if n.Type == html.ElementNode && n.DataAtom == atom.Base {
			if href, ok := attrOK(n, "href"); ok {
				if u, err := resolve(&own, href); err == nil && u.Host != "" {
					return u
				}
				return &own
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if u := search(c); u != nil {
				return u
			}
		}
		return nil
	}
	if u := search(n); u != nil {
		return u
	}
	return &own
}

// address writes where a link leads, after its text: on the line that is being
// written, or on the last one if the text was in blocks. A place in the same page
// is no address, and a script neither.
func (w *textWriter) address(href string) {
	if strings.HasPrefix(strings.TrimSpace(href), "#") || strings.TrimSpace(href) == "" {
		return
	}
	u, err := resolve(w.base, href)
	if err != nil || u.Scheme == "javascript" || u.Scheme == "data" {
		return
	}
	to := "<" + escapeURL.Replace(u.String()) + ">"
	s := w.cur.String()
	for w.blank < len(s) && (s[w.blank] == ' ' || s[w.blank] == '\t') {
		w.blank++
	}
	switch {
	case w.blank == len(s) && len(w.lines) > 0:
		w.lines[len(w.lines)-1] += " " + to
	case strings.HasSuffix(s, " "):
		w.cur.WriteString(to + " ")
	default:
		w.cur.WriteString(" " + to)
	}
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

func findNode(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := findNode(c, a); f != nil {
			return f
		}
	}
	return nil
}

func findTitle(doc *html.Node) string {
	t := findNode(doc, atom.Title)
	if t == nil || t.FirstChild == nil {
		return ""
	}
	return words(invisible.Replace(t.FirstChild.Data))
}
