// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"strings"

	"golang.org/x/net/html"
)

// fraction writes a MathML fraction on one line, as d/3 or (a+b)/2. It reports
// false, and writes nothing, for an mfrac that does not have its two parts.
func (w *textWriter) fraction(n *html.Node) bool {
	parts := elements(n)
	if len(parts) != 2 {
		return false
	}
	over, under := partText(parts[0]), partText(parts[1])
	switch {
	case strings.HasPrefix(attr(n, "linethickness"), "0"): // no line: a binomial
		w.cur.WriteString("(" + over + " choose " + under + ")")
	case joined(n):
		w.cur.WriteString("(" + over + "/" + under + ")")
	default:
		w.cur.WriteString(over + "/" + under)
	}
	return true
}

// partText is the text of a numerator or denominator, in parentheses if it has
// more than one symbol.
func partText(n *html.Node) string {
	sub := &textWriter{}
	sub.walk(n)
	sub.flush()
	s := strings.Join(sub.lines, " ")
	if symbols(n) > 1 {
		s = "(" + s + ")"
	}
	return s
}

// symbols counts the numbers, names and operators in n.
func symbols(n *html.Node) int {
	switch n.Data {
	case "mi", "mn", "mo", "mtext":
		return 1
	}
	c := 0
	for _, e := range elements(n) {
		c += symbols(e)
	}
	return c
}

// joined reports whether what stands next to a fraction would be read as a part
// of it: 1/2 before x is not 1/2x, and 2 before 1/3 is not 21/3.
func joined(n *html.Node) bool {
	prev, next := neighbours(n)
	for prev == nil && next == nil && (n.Parent.Data == "mrow" || n.Parent.Data == "mstyle" || n.Parent.Data == "mpadded") {
		n = n.Parent
		prev, next = neighbours(n)
	}
	if n.Parent.Data == "mfrac" || n.Parent.Data == "semantics" {
		return false // has its parentheses; or next to another form of the formula
	}
	return touches(prev, ")]}⌋⌉") || touches(next, "([{⌊⌈")
}

// neighbours are the elements next to n, or nil.
func neighbours(n *html.Node) (prev, next *html.Node) {
	prev, next = n.PrevSibling, n.NextSibling
	for prev != nil && prev.Type != html.ElementNode {
		prev = prev.PrevSibling
	}
	for next != nil && next.Type != html.ElementNode {
		next = next.NextSibling
	}
	return prev, next
}

// touches reports whether a neighbour is not kept apart by an operator. The
// brackets given are operators that do not keep it apart, nor do those that
// are not visible, such as an implied multiplication.
func touches(n *html.Node, brackets string) bool {
	if n == nil {
		return false
	}
	if n.Data != "mo" {
		return true
	}
	t := partText(n)
	return t == "" || strings.ContainsAny(t, brackets+"\u2061\u2062\u2063\u2064")
}

// elements are the child elements of n.
func elements(n *html.Node) []*html.Node {
	var es []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			es = append(es, c)
		}
	}
	return es
}
