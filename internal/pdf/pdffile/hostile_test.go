// SPDX-License-Identifier: Apache-2.0

package pdffile_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
)

// Small files that ask for work without end.
func TestHostile(t *testing.T) {
	t.Parallel()
	// Each level of the page tree has the next one twice, in a list that both
	// share, so that no node is a reference.
	doubling := &pdftest.Builder{}
	doubling.Add("<< /Type /Catalog /Pages << /Kids 2 0 R >> >>")
	for i := range 50 {
		doubling.Add(fmt.Sprintf("[<< /Kids %d 0 R >> << /Kids %d 0 R >>]", i+3, i+3))
	}
	doubling.Add("[]")
	// The length of each stream is in the next one.
	var chain bytes.Buffer
	chain.WriteString("%PDF-1.4\n0 0 obj\n<< /Type /Catalog /Pages 1 0 R >>\nendobj\n")
	for i := 1; i < 200_000; i++ {
		fmt.Fprintf(&chain, "%d 0 obj<</Length %d 0 R>>stream\nendstream ", i, i+1)
	}
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"tree_that_doubles", doubling.Classic("/Root 1 0 R")},
		{"chain_of_lengths", chain.Bytes()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := pdffile.Open(t.Context(), tt.data); !errors.Is(err, pdffile.ErrLimit) {
				t.Errorf("no limit: %v", err)
			}
		})
	}
	t.Run("time_ends_in_the_tree", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := pdffile.Open(ctx, doubling.Classic("/Root 1 0 R"))
		if took := time.Since(start); took > 5*time.Second || err == nil {
			t.Errorf("%v after %v", err, took)
		}
	})
}

// stream is an object with data.
func stream(dict, content string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(content), content)
}

// What cannot be read is unknown, never "no text".
func TestNothingWrongInSilence(t *testing.T) {
	t.Parallel()
	const hello = "BT (Hello) Tj ET"
	form := func(content string) string { return stream("/Subtype /Form", content) }
	// Damaged in the middle, before the text.
	flate := pdftest.Deflate(strings.Repeat("0 0 1 1 re f 5 5 7 9 re S\n", 40) + hello)
	broken := flate[:len(flate)/2] + "\xff\xff\xff\xff" + flate[len(flate)/2+4:]
	for _, tt := range []struct {
		name string
		page string   // more for its dictionary
		more []string // objects from number 4
		want string
	}{
		{"operator_in_the_next_part", "/Contents [4 0 R 5 0 R]", []string{stream("", "BT (Hello)"), stream("", "Tj ET")}, "text"},
		{"list_over_two_parts", "/Contents [4 0 R 5 0 R]", []string{stream("", "BT [(Hello)"), stream("", "(World)] TJ ET")}, "text"},
		{"damaged_before_the_text", "/Contents 4 0 R", []string{stream("/Filter /FlateDecode", broken)}, "?"},
		{"damaged_after_the_text", "/Contents [4 0 R 5 0 R]", []string{stream("", hello), stream("/Filter /FlateDecode", broken)}, "text"},
		{"image_after_ascii_data", "/Contents 4 0 R", []string{stream("", "BI /W 1 ID ff>EI Q "+hello)}, "text"},
		{"image_after_binary_data", "/Contents 4 0 R", []string{stream("", "BI /W 1 ID \x01\x02EI Q "+hello)}, "text"},
		{"line_of_image_letters_ends_with_EI", "/Contents 4 0 R", []string{stream("", "BI /W 1 ID abEI\ncd(e~>\nEI Q "+hello)}, "text"},
		{"image_without_an_end", "/Contents 4 0 R", []string{stream("", "BI /W 1 ID \x01\x02\x03 "+hello)}, "?"},
		{"text_between_two_images", "/Contents 4 0 R", []string{stream("", "BI /W 1 ID \x80\nEI Q BT (\xe9t\xe9 Hello) Tj ET BI /W 1 ID \x81\nEI Q")}, "?"},
		{"hexadecimal_cut_off", "/Contents 4 0 R", []string{stream("/Filter /ASCIIHexDecode", "30 20 67")}, "?"},
		{"string_without_an_end", "/Contents 4 0 R", []string{stream("", "BT (Hello Tj ET")}, "?"},
		{"nested_too_deep", "/Contents 4 0 R", []string{stream("", strings.Repeat("[", 200)+hello)}, "?"},
		{"drawing_not_there", "/Contents 4 0 R /Resources << /XObject << /X 9 0 R >> >>", []string{stream("", "/X Do")}, "?"},
		{"drawing_without_a_name", "/Contents 4 0 R", []string{stream("", "/X Do")}, "?"},
		{"form_field", "/Annots [<< /AP << /N 4 0 R >> >>]", []string{form(hello)}, "text"},
		{"form_field_with_states", "/Annots [<< /AS /On /AP << /N << /Off 5 0 R /On 4 0 R >> >> >>]", []string{form(hello), form("")}, "text"},
		{"link", "/Annots [<< /Subtype /Link >>]", nil, "none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := &pdftest.Builder{}
			b.Add("<< /Type /Catalog /Pages 2 0 R >>")
			b.Add("<< /Type /Pages /Count 1 /Kids [3 0 R] /MediaBox [0 0 10 20] >>")
			b.Add("<< /Type /Page " + tt.page + " >>")
			for _, o := range tt.more {
				b.Add(o)
			}
			if got, want := describe(t, b.Classic("/Root 1 0 R")), `1.4 "" | 10x20 `+tt.want; got != want {
				t.Errorf("got %s\nwant %s", got, want)
			}
		})
	}
}

// A drawing without resources of its own uses those of the page.
func TestFormWithThePagesResources(t *testing.T) {
	t.Parallel()
	b := &pdftest.Builder{}
	b.Add("<< /Type /Catalog /Pages 2 0 R >>")
	b.Add("<< /Type /Pages /Count 3 /Kids [3 0 R 4 0 R 3 0 R] /MediaBox [0 0 10 20] >>")
	b.Add("<< /Type /Page /Contents 5 0 R /Resources << /XObject << /A 6 0 R /B 7 0 R >> >> >>")
	b.Add("<< /Type /Page /Contents 5 0 R /Resources << /XObject << /A 6 0 R /B 8 0 R >> >> /UserUnit 2 >>")
	b.Add(stream("", "/A Do"))
	b.Add(stream("/Subtype /Form", "/B Do"))
	b.Add(stream("/Subtype /Form", "0 0 1 1 re f"))
	b.Add(stream("/Subtype /Form", "(Hello) Tj"))
	if got, want := describe(t, b.Classic("/Root 1 0 R")), `1.4 "" | 10x20 none | 20x40 text | 10x20 none`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// An object stream with an error in its data is damaged, not shorter.
func TestDamagedObjectStream(t *testing.T) {
	t.Parallel()
	b, trailer := sample()
	data := b.Packed(trailer)
	at := bytes.Index(data, []byte("/ObjStm"))
	from := at + bytes.Index(data[at:], []byte("stream\n")) + len("stream\n")
	end := from + bytes.Index(data[from:], []byte("\nendstream"))
	damaged := 0
	for i := from; i < end; i++ {
		c := bytes.Clone(data)
		c[i] ^= 0x55
		f, err := pdffile.Open(t.Context(), c)
		if err != nil {
			continue
		}
		if !f.Damaged {
			t.Errorf("byte %d of the stream: no word about it", i-from)
		}
		damaged++
	}
	if damaged == 0 {
		t.Error("no such file could be opened")
	}
}

// Older tables that cannot be reached, and the second table of a hybrid file.
func TestTables(t *testing.T) {
	t.Parallel()
	b, trailer := sample()
	classic := b.Classic(trailer)
	title := bytes.Count(classic, []byte("endobj")) // the last object
	var old int
	if _, err := fmt.Sscan(string(classic[bytes.LastIndex(classic, []byte("startxref\n"))+10:]), &old); err != nil {
		t.Fatal(err)
	}
	after := func(prev string) []byte {
		return fmt.Appendf(bytes.Clone(classic), "xref\n0 0\ntrailer\n<< %s /Prev %s >>\nstartxref\n%d\n%%%%EOF\n", trailer, prev, len(classic))
	}
	// The table calls the title free, and the second table has it.
	const later = "/XRefStm 0000000000"
	hybrid := b.Classic(trailer + " " + later)
	place := bytes.Index(hybrid, fmt.Appendf(nil, "\n%d 0 obj", title)) + 1
	hybrid = bytes.Replace(hybrid, fmt.Appendf(nil, "%010d 00000 n \n", place), []byte("0000000000 00000 f \n"), 1)
	hybrid = bytes.Replace(hybrid, []byte(later), fmt.Appendf(nil, "/XRefStm %010d", len(hybrid)), 1)
	hybrid = fmt.Appendf(hybrid, "%d 0 obj\n%s\nendobj\n", title+1, stream(fmt.Sprintf("/Type /XRef /W [1 4 1] /Index [%d 1] /Size %d", title, title+2),
		string([]byte{1, byte(place >> 24), byte(place >> 16), byte(place >> 8), byte(place), 0})))

	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"older_table", after(fmt.Sprint(old)), "1.4 " + described},
		{"older_table_as_a_fraction", after(fmt.Sprintf("%d.0", old)), "1.4 " + described},
		{"older_table_outside_of_the_file", after("99999999"), `1.4 "Sample" rebuilt | 595x842 text | 842x300 none`},
		{"older_table_without_a_place", after("/No"), `1.4 "Sample" rebuilt | 595x842 text | 842x300 none`},
		{"older_table_at_0_is_none", b.Classic(trailer + " /Prev 0"), "1.4 " + described},
		{"hybrid", hybrid, "1.4 " + described},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := describe(t, tt.data); got != tt.want {
				t.Errorf("got %s\nwant %s", got, tt.want)
			}
		})
	}
}
