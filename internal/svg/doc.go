// SPDX-License-Identifier: Apache-2.0

package svg

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	nsSVG   = "http://www.w3.org/2000/svg"
	nsXLink = "http://www.w3.org/1999/xlink"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
	nsXHTML = "http://www.w3.org/1999/xhtml"
)

// Limits on input: beyond them rendering stops with errLimit.
const (
	maxElements = 1_000_000
	maxDepth    = 512
	maxExpanded = 64 << 20 // bytes of entity values
)

// node is an element, or a text node when name is "".
type node struct {
	name     string // local name; "" for text
	foreign  bool   // not SVG (Inkscape metadata, XHTML inside foreignObject)
	attrs    map[string]string
	children []*node
	parent   *node
	text     string
	decls    map[string]decl // cascaded style declarations
	index    int             // position among element siblings, for :first-child
	last     bool
	words    map[string]map[string]bool // see hasWord
}

func (n *node) attr(k string) string { return n.attrs[k] }

// hasWord reports whether attribute k, a list of words, holds w. The list is
// split once: a style sheet asks for every rule it has.
func (n *node) hasWord(k, w string) bool {
	if !n.has(k) {
		return false
	}
	words, ok := n.words[k]
	if !ok {
		words = map[string]bool{}
		for f := range strings.FieldsSeq(n.attrs[k]) {
			words[f] = true
		}
		if n.words == nil {
			n.words = map[string]map[string]bool{}
		}
		n.words[k] = words
	}
	return words[w]
}

func (n *node) has(k string) bool { _, ok := n.attrs[k]; return ok }

// href is the element's link: SVG 2 href wins over xlink:href.
func (n *node) href() string {
	if v, ok := n.attrs["href"]; ok {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(n.attrs["xlink:href"])
}

type document struct {
	root  *node
	ids   map[string]*node
	sheet []rule
	count int
	// imports: a style sheet asks for another one, from outside
	imports bool
	// outside: what references lead to, if not into this document
	outside map[string]bool
}

var errLimit = errors.New("limit")

// limitErr reports which limit was hit; it wraps errLimit.
type limitErr struct{ msg string }

func (e *limitErr) Error() string { return e.msg }
func (e *limitErr) Unwrap() error { return errLimit }

// ownSheet is an xml-stylesheet in the document itself.
var ownSheet = regexp.MustCompile(`href\s*=\s*["']#`)

var entityDecl = regexp.MustCompile(`<!ENTITY\s+([A-Za-z_][\w.-]*)\s+(?:"([^"]*)"|'([^']*)')`)

// parseDocument reads the XML into a tree. It never fetches external
// entities or DTDs: encoding/xml does not, and internal entity values
// are inserted as literal text, never expanded further.
//
// An entity is short and can be used often: maxExpanded bounds what a file may
// grow to, before anything is expanded.
func parseDocument(ctx context.Context, data []byte) (*document, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	ent := map[string]string{}
	for k, v := range xml.HTMLEntity {
		ent[k] = v
	}
	dec.Entity = ent
	doc := &document{ids: map[string]*node{}}
	var stack []*node
	longest := 0 // entity value
	// Comments and CDATA split a text into many tokens: they are put together
	// here, and become one node at the next tag.
	var text []byte
	flush := func() {
		if len(text) > 0 && len(stack) > 0 {
			p := stack[len(stack)-1]
			p.children = append(p.children, &node{text: string(text), parent: p})
		}
		text = text[:0]
	}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if doc.root != nil && len(stack) == 0 {
				break // trailing junk after the root element
			}
			var se *xml.SyntaxError
			if errors.As(err, &se) {
				return nil, fmt.Errorf("not valid XML (line %d): %s", se.Line, se.Msg)
			}
			return nil, fmt.Errorf("not valid XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			// Internal entities (Illustrator declares namespaces this way).
			for _, m := range entityDecl.FindAllSubmatch(t, -1) {
				v := string(m[2])
				if len(m[3]) > 0 {
					v = string(m[3])
				}
				ent[string(m[1])] = v
				longest = max(longest, len(v))
			}
			if longest > 0 && bytes.Count(data, []byte("&")) > maxExpanded/longest {
				return nil, &limitErr{fmt.Sprintf("entities could expand to more than %d MB", maxExpanded>>20)}
			}
		case xml.ProcInst:
			if t.Target == "xml-stylesheet" && !ownSheet.Match(t.Inst) {
				doc.imports = true
			}
		case xml.StartElement:
			flush()
			if doc.count&1023 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			doc.count++
			if doc.count > maxElements {
				return nil, &limitErr{fmt.Sprintf("more than %d elements", maxElements)}
			}
			if len(stack) >= maxDepth {
				return nil, &limitErr{fmt.Sprintf("elements nested deeper than %d", maxDepth)}
			}
			n := &node{name: t.Name.Local, attrs: map[string]string{}}
			switch t.Name.Space {
			case "", nsSVG:
			default:
				n.foreign = true
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				// Inside foreignObject everything is foreign content.
				if p.foreign || p.name == "foreignObject" {
					n.foreign = true
				}
			}
			for _, a := range t.Attr {
				switch a.Name.Space {
				case "":
					n.attrs[a.Name.Local] = a.Value
				case nsXLink, "xlink":
					n.attrs["xlink:"+a.Name.Local] = a.Value
				case nsXML, "xml":
					n.attrs["xml:"+a.Name.Local] = a.Value
				}
			}
			if len(stack) == 0 {
				if doc.root != nil {
					return nil, errors.New("not valid XML: more than one root element")
				}
				if n.name != "svg" {
					return nil, fmt.Errorf("the root element is <%s>, not <svg>", n.name)
				}
				doc.root = n
			} else {
				p := stack[len(stack)-1]
				n.parent = p
				p.children = append(p.children, n)
			}
			if id := n.attrs["id"]; id != "" && !n.foreign {
				if _, dup := doc.ids[id]; !dup {
					doc.ids[id] = n // the first element with an id wins
				}
			}
			stack = append(stack, n)
		case xml.EndElement:
			flush()
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				text = append(text, t...)
			}
		}
	}
	if doc.root == nil {
		return nil, errors.New("no <svg> element")
	}
	doc.indexSiblings(doc.root)
	doc.collectStyles(doc.root)
	if err := doc.cascade(ctx, doc.root); err != nil {
		return nil, err
	}
	return doc, nil
}

func (doc *document) indexSiblings(n *node) {
	i := 0
	var lastEl *node
	for _, c := range n.children {
		if c.name == "" {
			continue
		}
		c.index = i
		i++
		lastEl = c
		doc.indexSiblings(c)
	}
	if lastEl != nil {
		lastEl.last = true
	}
}

// textContent is the concatenated text of n's subtree.
func textContent(n *node) string {
	if n.name == "" {
		return n.text
	}
	var b strings.Builder
	for _, c := range n.children {
		b.WriteString(textContent(c))
	}
	return b.String()
}

// elements yields n's element children.
func elements(n *node) []*node {
	out := make([]*node, 0, len(n.children))
	for _, c := range n.children {
		if c.name != "" {
			out = append(out, c)
		}
	}
	return out
}

// target is what url(…) refers to, or a plain reference such as #id.
func target(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "url(") && strings.HasSuffix(ref, ")") {
		ref = strings.Trim(strings.TrimSpace(ref[4:len(ref)-1]), `"'`)
	}
	return ref
}

// noteOutside remembers a reference to another file.
func (doc *document) noteOutside(ref string) {
	if ref == "" || ref[0] == '#' {
		return
	}
	if doc.outside == nil {
		doc.outside = map[string]bool{}
	}
	doc.outside[ref] = true
}

// follow is lookup for an href.
func (doc *document) follow(href string) *node {
	doc.noteOutside(strings.TrimSpace(href))
	return doc.lookup(href)
}

// lookup resolves "#id" (or url(#id)) to an element.
func (doc *document) lookup(ref string) *node {
	isURL := strings.HasPrefix(strings.TrimSpace(ref), "url(")
	ref = target(ref)
	if isURL { // not a keyword or a function
		doc.noteOutside(ref)
	}
	if !strings.HasPrefix(ref, "#") {
		return nil
	}
	return doc.ids[ref[1:]]
}
