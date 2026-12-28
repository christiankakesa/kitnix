// SPDX-License-Identifier: Apache-2.0

// Package pdftest builds small PDF files for tests. It shares no code with the
// reader, so that both would have to be wrong in the same way.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"strings"
)

// Builder collects the objects of a file, numbered from 1.
type Builder struct {
	objects []string // each as it is in the file
	streams map[int]bool
}

// Add adds an object and returns its number.
func (b *Builder) Add(object string) int {
	b.objects = append(b.objects, object)
	return len(b.objects)
}

// Reserve returns the number of an object that Set gives later.
func (b *Builder) Reserve() int { return b.Add("null") }

// Set replaces an object.
func (b *Builder) Set(num int, object string) { b.objects[num-1] = object }

// Get returns an object as it was added.
func (b *Builder) Get(num int) string { return b.objects[num-1] }

// Stream adds a stream. dict is what its dictionary has beside the length.
func (b *Builder) Stream(dict, data string) int {
	n := b.Add(fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data))
	if b.streams == nil {
		b.streams = map[int]bool{}
	}
	b.streams[n] = true
	return n
}

// Deflate compresses data for a stream with /Filter /FlateDecode.
func Deflate(data string) string {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	if _, err := w.Write([]byte(data)); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return out.String()
}

// Classic writes the file with a table in plain text. trailer is what its
// dictionary has beside the size, such as "/Root 1 0 R".
func (b *Builder) Classic(trailer string) []byte {
	out := []byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	places := make([]int, len(b.objects))
	for i, o := range b.objects {
		places[i] = len(out)
		out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	at := len(out)
	out = fmt.Appendf(out, "xref\n0 %d\n0000000000 65535 f \n", len(places)+1)
	for _, p := range places {
		out = fmt.Appendf(out, "%010d 00000 n \n", p)
	}
	return fmt.Appendf(out, "trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(places)+1, trailer, at)
}

// Packed writes the file as PDF 1.5 does: all objects but the streams in an
// object stream, and the table in a stream with a PNG predictor.
func (b *Builder) Packed(trailer string) []byte {
	out := []byte("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")
	total := len(b.objects) + 3 // object 0, the pack and the table
	pack, table := total-2, total-1
	rows := make([][6]byte, total)
	row := func(num, kind, a, c int) {
		rows[num][0] = byte(kind)
		binary.BigEndian.PutUint32(rows[num][1:], uint32(a))
		rows[num][5] = byte(c)
	}
	var head, body strings.Builder
	n := 0
	for i, o := range b.objects {
		if b.streams[i+1] {
			row(i+1, 1, len(out), 0)
			out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", i+1, o)
			continue
		}
		fmt.Fprintf(&head, "%d %d ", i+1, body.Len())
		body.WriteString(o + "\n")
		row(i+1, 2, pack, n)
		n++
	}
	write := func(num int, dict, data string) {
		row(num, 1, len(out), 0)
		out = fmt.Appendf(out, "%d 0 obj\n<< %s /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream\nendobj\n", num, dict, len(data), data)
	}
	write(pack, fmt.Sprintf("/Type /ObjStm /N %d /First %d", n, head.Len()), Deflate(head.String()+body.String()))
	at := len(out)
	row(table, 1, at, 0)
	var data []byte
	above := [6]byte{}
	for _, r := range rows {
		data = append(data, 2) // the difference to the row above
		for i := range r {
			data = append(data, r[i]-above[i])
		}
		above = r
	}
	write(table, fmt.Sprintf("/Type /XRef /Size %d /W [1 4 1] /DecodeParms << /Predictor 12 /Columns 6 >> %s", total, trailer), Deflate(string(data)))
	return fmt.Appendf(out, "startxref\n%d\n%%%%EOF\n", at)
}

// Page is a page of a document.
type Page struct {
	Content string // what it draws
	Extra   string // more for its dictionary
}

// Document is a file of A4 pages with one font, F1, and the catalog in object
// 1. info is the dictionary with the title, or "". Its trailer is for Classic
// and Packed.
func Document(pages []Page, info string) (b *Builder, trailer string) {
	b = &Builder{}
	catalog, tree := b.Reserve(), b.Reserve()
	font := b.Add("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	var kids []string
	for _, p := range pages {
		c := b.Stream("/Filter /FlateDecode", Deflate(p.Content))
		n := b.Add(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /Contents %d 0 R %s >>", tree, c, p.Extra))
		kids = append(kids, fmt.Sprintf("%d 0 R", n))
	}
	b.Set(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", tree))
	b.Set(tree, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> >>", len(pages), strings.Join(kids, " "), font))
	trailer = fmt.Sprintf("/Root %d 0 R", catalog)
	if info != "" {
		trailer += fmt.Sprintf(" /Info %d 0 R", b.Add(info))
	}
	return b, trailer
}

// Text is content that shows a line of text.
func Text(s string) string { return "BT /F1 12 Tf 72 720 Td (" + s + ") Tj ET" }
