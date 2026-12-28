// SPDX-License-Identifier: Apache-2.0

package pdffile_test

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
)

// The format package can move to a module of its own: it needs nothing else.
func TestImportsStandardLibraryOnly(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 6 {
		t.Fatalf("%d files: %v", len(files), err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if strings.Contains(strings.Split(i.Path.Value, "/")[0], ".") {
				t.Errorf("%s imports %s", name, i.Path.Value)
			}
		}
	}
}

// describe says all that is known of a file, in one line.
func describe(t *testing.T, data []byte) string {
	t.Helper()
	f, err := pdffile.Open(t.Context(), data)
	if err != nil {
		return err.Error()
	}
	a, err := f.About(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var pages string
	for _, p := range f.Pages { // first, as it may find the file damaged
		x, err := f.Text(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		pages += fmt.Sprintf(" | %gx%g %s", p.Width, p.Height, [...]string{"none", "text", "?"}[x])
	}
	s := fmt.Sprintf("%s %q", f.Version, a.Title)
	if f.Encrypted {
		s += " encrypted"
	}
	if f.Rebuilt {
		s += " rebuilt"
	}
	if !f.PagesKnown() {
		s += " unknown"
	}
	if f.PagesKnown() && f.Declared != len(f.Pages) {
		s += fmt.Sprintf(" declares %d", f.Declared)
	}
	if f.Damaged {
		s += " damaged"
	}
	return s + pages
}

func sample() (b *pdftest.Builder, trailer string) {
	return pdftest.Document([]pdftest.Page{
		{Content: pdftest.Text("Hello")},
		{Content: "0 0 100 100 re f", Extra: "/Rotate 90 /CropBox [0 0 300 9000]"},
	}, "<< /Title (Sample) >>")
}

const described = `"Sample" | 595x842 text | 842x300 none`

func TestOpen(t *testing.T) {
	t.Parallel()
	b, trailer := sample()
	classic, packed := b.Classic(trailer), b.Packed(trailer)
	table := bytes.Index(classic, []byte("xref\n"))
	change := func(data []byte, old, with string) []byte {
		if !bytes.Contains(data, []byte(old)) {
			t.Fatalf("no %q", old)
		}
		return bytes.Replace(bytes.Clone(data), []byte(old), []byte(with), 1)
	}
	// A new version of the information, as an editor adds it to the end.
	last := bytes.LastIndex(classic, []byte("startxref\n"))
	var old int
	if _, err := fmt.Sscan(string(classic[last+len("startxref\n"):]), &old); err != nil {
		t.Fatal(err)
	}
	info := bytes.Count(classic, []byte("endobj"))
	added := fmt.Sprintf("%d 0 obj\n<< /Title (Changed) >>\nendobj\n", info)
	updated := fmt.Appendf(bytes.Clone(classic), "%sxref\n%d 1\n%010d 00000 n \ntrailer\n<< %s /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", added, info, len(classic), trailer, old, len(classic)+len(added))
	loop := change(updated, fmt.Sprintf("/Prev %d", old), fmt.Sprintf("/Prev %d", len(classic)+len(added)))

	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"classic", classic, "1.4 " + described},
		{"packed", packed, "1.5 " + described},
		{"bytes_before_the_header", append([]byte("junk\n\n"), classic...), "1.4 " + described},
		{"bytes_after_the_end", append(bytes.Clone(packed), make([]byte, 3000)...), "1.5 " + described},
		{"updated", updated, `1.4 "Changed" | 595x842 text | 842x300 none`},
		{"tables_in_a_loop", loop, "1.4 \"Changed\" rebuilt | 595x842 text | 842x300 none"},
		{"wrong_startxref", change(classic, "startxref\n", "startxref\n9"), "1.4 \"Sample\" rebuilt | 595x842 text | 842x300 none"},
		// The catalog is found without a trailer, the title is not.
		{"no_table", classic[:table], "1.4 \"\" rebuilt | 595x842 text | 842x300 none"},
		{"packed_wrong_startxref", change(packed, "startxref\n", "startxref\n9"), "1.5 \"Sample\" rebuilt | 595x842 text | 842x300 none"},
		{"wrong_length", change(classic, "/Length ", "/Length 9"), "1.4 " + described},
		{"no_length", change(classic, "/Length ", "/Lxngth "), "1.4 " + described},
		{"wrong_place", change(classic, fmt.Sprintf("%010d 00000 n", bytes.Index(classic, []byte("1 0 obj"))), "0000000003 00000 n"), "1.4 \"Sample\" rebuilt | 595x842 text | 842x300 none"},
		{"encrypted", b.Classic(trailer + " /Encrypt << /Filter /Standard >>"), "1.4 \"\" encrypted | 595x842 ? | 842x300 ?"},
		{"encrypted_packed", b.Packed(trailer + " /Encrypt << /Filter /Standard >>"), "1.5 \"\" encrypted unknown"},
		{"later_version", change(classic, "/Type /Catalog", "/Type /Catalog /Version /1.7"), "1.7 \"Sample\" rebuilt | 595x842 text | 842x300 none"},
	} {
		got := describe(t, tt.data)
		if got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.name, got, tt.want)
		}
	}
	for name, tt := range map[string]struct {
		data []byte
		want error
	}{
		"empty": {nil, pdffile.ErrNotPDF}, "text": {[]byte("Dear reader"), pdffile.ErrNotPDF},
		"header_only": {[]byte("%PDF-1.4\n"), pdffile.ErrDamaged}, "cut_early": {classic[:60], pdffile.ErrDamaged},
	} {
		if _, err := pdffile.Open(t.Context(), tt.data); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A file that was cut off has fewer pages than it says.
func TestCutOff(t *testing.T) {
	t.Parallel()
	b, trailer := sample()
	data := b.Classic(trailer)
	at := bytes.Index(data, []byte("6 0 obj")) // the content of page 2, and the page after it
	if got, want := describe(t, data[:at]), `1.4 "" rebuilt declares 2 | 595x842 text`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// Every cut of a file gives an error or pages, and never a panic.
func TestEveryCut(t *testing.T) {
	t.Parallel()
	b, trailer := sample()
	for _, data := range [][]byte{b.Classic(trailer), b.Packed(trailer)} {
		for n := range data {
			if _, err := pdffile.Open(t.Context(), data[:n]); err != nil && !errors.Is(err, pdffile.ErrDamaged) && !errors.Is(err, pdffile.ErrNotPDF) {
				t.Fatalf("%d bytes: %v", n, err)
			}
		}
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	form := func(content string) string {
		return fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Length %d >>\nstream\n%s\nendstream", len(content), content)
	}
	for _, tt := range []struct{ name, content, form, want string }{
		{"Tj", "BT (a) Tj ET", "", "text"},
		{"quote", "BT (a) ' ET", "", "text"},
		{"double_quote", "BT 1 2 (a) \" ET", "", "text"},
		{"TJ", "BT [-5 (a) 3] TJ ET", "", "text"},
		{"hexadecimal", "BT <0048> Tj ET", "", "text"},
		{"spaces", "BT (  ) Tj [( ) 9] TJ ET", "", "none"},
		{"spaces_by_code", "BT <0003> Tj <00030003> Tj [<0003>] TJ ET", "", "none"},
		{"two_codes", "BT <0003> Tj <0011> Tj ET", "", "text"},
		{"a_string_not_shown", "/Span << /ActualText (Tj a) >> BDC EMC (a) pop", "", "none"},
		{"nothing", "", "", "none"},
		{"in_a_form", "/X1 Do", "BT (a) Tj ET", "text"},
		{"codes_here_and_in_a_form", "<0003> Tj /X1 Do", "BT <0011> Tj ET", "text"},
		{"form_that_draws_itself", "/X1 Do", "/X1 Do", "?"},
		{"form_not_used", "", "BT (a) Tj ET", "none"},
		{"form_with_a_bad_filter", "/X1 Do", "bad", "?"},
		{"image_in_the_content", "BI /W 2 /H 1 ID \x01 EIx (a) Tj \x9c EI Q", "", "none"},
		{"text_after_an_image", "BI /W 2 /H 1 ID ((((\x9c\nEI Q BT (a) Tj ET", "", "text"},
		{"nonsense_before", ") ] >> [ } (a) Tj", "", "text"},
	} {
		b, trailer := pdftest.Document([]pdftest.Page{{Content: tt.content, Extra: "/Resources << /XObject << /X1 6 0 R >> >>"}}, "")
		x := form(tt.form)
		if tt.form == "bad" {
			x = strings.Replace(x, "/Type", "/Filter /JBIG2Decode /Type", 1)
		}
		b.Add(x)
		if got := describe(t, b.Classic(trailer)); !strings.HasSuffix(got, " "+tt.want) {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestTextInParts(t *testing.T) {
	t.Parallel()
	b := &pdftest.Builder{}
	b.Add("<< /Type /Catalog /Pages 2 0 R >>")
	b.Add("<< /Type /Pages /Count 3 /Kids [3 0 R 4 0 R 5 0 R] /MediaBox [0 0 10 20] >>")
	b.Add("<< /Type /Page /Contents [6 0 R 7 0 R] >>")
	b.Add("<< /Type /Page /Contents [6 0 R 99 0 R] >>")
	b.Add("<< /Type /Page >>")
	b.Stream("", "q 1 0 0 1 0 0 cm")
	b.Stream("", "BT (a) Tj ET Q")
	if got, want := describe(t, b.Classic("/Root 1 0 R")), `1.4 "" | 10x20 text | 10x20 ? | 10x20 none`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// Hostile trees: loops, a node that is its own child, and great depth.
func TestPageTree(t *testing.T) {
	t.Parallel()
	b := &pdftest.Builder{}
	b.Add("<< /Type /Catalog /Pages 2 0 R >>")
	b.Add("<< /Type /Pages /Count 1000000000000 /Kids [2 0 R 3 0 R 4 0 R 3 0 R 99 0 R 7] /MediaBox [0 0 10 20] >>")
	b.Add("<< /Type /Pages /Kids [2 0 R] /Parent 2 0 R >>")
	b.Add("<< /Type /Page >>")
	if got, want := describe(t, b.Classic("/Root 1 0 R")), `1.4 "" declares 2147483647 | 10x20 none`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}

	deep := &pdftest.Builder{}
	deep.Add("<< /Type /Catalog /Pages 2 0 R >>")
	for i := range 3000 {
		deep.Add(fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] >>", i+3))
	}
	if _, err := pdffile.Open(t.Context(), deep.Classic("/Root 1 0 R")); !errors.Is(err, pdffile.ErrLimit) {
		t.Errorf("deep tree: %v", err)
	}
}

func TestIsPDF(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]bool{"%PDF-1.7": true, "\xef\xbb\xbf%PDF-1.4": true, "\r\n%PDF-2.0": true, "": false, "see %PDF-1.4": false, "%PDF": false} {
		if got := pdffile.IsPDF([]byte(in)); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}
