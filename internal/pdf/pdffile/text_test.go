// SPDX-License-Identifier: Apache-2.0

package pdffile

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/christiankakesa/kitnix/internal/pdf/pdftest"
)

// pageOf makes a page of 600x800 with fonts and the like. objects are added
// first, from number 1 on.
func pageOf(resources, content, more string, objects ...string) []byte {
	b := &pdftest.Builder{}
	for _, o := range objects {
		if dict, data, ok := strings.Cut(o, "\nstream\n"); ok {
			b.Stream(dict, data)
		} else {
			b.Add(o)
		}
	}
	page, tree := b.Reserve(), b.Reserve()
	c := b.Stream("", content)
	b.Set(page, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 600 800] /Contents %d 0 R /Resources << %s >> %s >>", tree, c, resources, more))
	b.Set(tree, fmt.Sprintf("<< /Type /Pages /Count 1 /Kids [%d 0 R] >>", page))
	root := b.Add(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R /OCProperties << /OCGs [1 0 R 2 0 R] /D << /OFF [1 0 R] >> >> >>", tree))
	return b.Classic(fmt.Sprintf("/Root %d 0 R", root))
}

func textOf(t *testing.T, data []byte) PageText {
	t.Helper()
	f, err := Open(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pages) != 1 {
		t.Fatalf("%d pages", len(f.Pages))
	}
	p, err := f.PageText(t.Context(), f.Pages[0])
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	plainFonts = `/Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>
		/T << /Type /Font /Subtype /Type1 /BaseFont /Times-Roman >>
		/A << /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding << /Differences [1 /ffi /caron /acute /ogonek /dotlessi /g36 /a233 /uni0416 /T_h /e.alt] >> >>
		/D << /Type /Font /Subtype /Type3 /FontMatrix [0.01 0 0 0.01 0 0] /FontBBox [0 0 100 100] /FirstChar 65 /Widths [60 60 60] /CharProcs << >> /Encoding << /Differences [65 /A /B /g7] >> >> >>`
	at = "BT /F 10 Tf 100 700 Td "
)

// Each letter of Courier is 0.6 of the size wide: 6 at size 10.
func TestPageText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, content, want string }{
		{"one_string", at + "(Hello world) Tj ET", "Hello world"},
		{"escapes_and_hex", at + `(a\(b\)\101) Tj <43 4> Tj ET`, "a(b)AC@"},
		{"kerning_is_no_space", at + "[(A) 80 (V) -50 (E)] TJ ET", "AVE"},
		{"gap_is_a_space", at + "[(one) -300 (two)] TJ ET", "one two"},
		{"gap_beside_a_space_is_one_space", at + "[(one ) -300 (two)] TJ ET", "one two"},
		{"space_taken_back_is_none", at + "[(ex ) 590 (act)] TJ ET", "exact"},
		{"words_placed_alone", at + "(one) Tj 24 0 Td (two) Tj ET", "one two"},
		{"columns", at + "(one) Tj 100 0 Td (two) Tj ET", "one  two"},
		{"lines", at + "12 TL (one) Tj T* (two) Tj (three) ' ET", "one\ntwo\nthree"},
		{"paragraphs", at + "12 TL (a1) Tj T* (a2) Tj T* (a3) Tj 0 -24 Td (b1) Tj T* (b2) Tj ET", "a1\na2\na3\n\nb1\nb2"},
		{"leading_of_TD", at + "(one) Tj 0 -12 TD (two) Tj T* (three) Tj ET", "one\ntwo\nthree"},
		{"set_wide", at + "3 Tc (wide) Tj 9 0 Td [(words)] TJ ET", "wide\nwords"},
		{"wide_letters_and_words", at + "2 Tc [(LETTERS) -400 (APART)] TJ ET", "LETTERS APART"},
		{"very_wide_title", "BT /F 10 Tf 5 Tc 100 700 Td [(TITLE) -600 (OF)] TJ ET", "TITLE OF"},
		{"word_spacing", at + "9 Tw (a b) Tj ET", "a b"},
		{"both_spacings", at + "12 TL 9 1 (a b) \" ET", "a b"},
		{"stretched", at + "200 Tz (ab) Tj 100 Tz 24 0 Td (cd) Tj ET", "abcd"},
		{"raised", at + "(x) Tj 4 Ts (2) Tj 0 Ts (y) Tj ET", "x2y"},
		{"footnote", at + "/F 6 Tf 4 Ts (1) Tj 0 Ts /F 10 Tf (See) Tj ET", "1 See"},
		{"drawn_twice", at + "(Bold) Tj 0.2 0 Td (Bold) Tj ET", "Bold"},
		{"drawn_again_later", at + "(same) Tj 0 -12 Td (other) Tj ET " + at + "(same) Tj ET", "same\nother"},
		{"turned", "BT /F 10 Tf 0 1 -1 0 100 300 Tm [(up) -300 (wards)] TJ ET", "up wards"},
		{"matrix_of_the_page", "2 0 0 2 0 0 cm BT /F 5 Tf 50 350 Td (one) Tj 12 0 Td (two) Tj ET", "one two"},
		{"saved_state", "q /F 10 Tf Q " + at + "q 0 0 0 0 0 0 cm Q (a) Tj ET", "a"},
		{"not_on_the_page", at + "(in) Tj 900 0 Td (out) Tj ET", "in"},
		{"other_text_given", at + "/Span << /ActualText (whole) >> BDC (wh) Tj [(ol)] TJ EMC ( end) Tj ET", "whole end"},
		{"other_text_in_utf16", at + "/Span << /ActualText <FEFF00E9> >> BDC (e) Tj (') Tj EMC ET", "é"},
		{"ligature", "BT /A 10 Tf 100 700 Td (o\\001ce) Tj ET", "office"},
		{"accent_before", "BT /A 10 Tf 100 700 Td [(\\002) 600 (c)] TJ (h) Tj ET", "čh"},
		{"accent_after", "BT /A 10 Tf 100 700 Td [(a) 600 (\\004)] TJ (h) Tj ET", "ąh"},
		{"accent_on_a_letter_without_a_dot", "BT /A 10 Tf 100 700 Td [(\\003) 600 (\\005)] TJ ET", "í"},
		{"accent_without_a_letter_of_its_own", "BT /A 10 Tf 100 700 Td [(\\002) 600 (x)] TJ ET", "x\u030c"},
		{"names_with_codes", "BT /A 10 Tf 100 700 Td (\\007\\010\\011\\012) Tj ET", "\ufffdЖThe"},
		{"double_letters_of_a_narrow_font", "BT /F 1 Tf 4 0 0 10 100 700 Tm (all still filled) Tj ET", "all still filled"},
		{"text_for_a_picture", "/Figure << /ActualText (Total: 42) >> BDC 100 100 10 10 re f EMC", "Total: 42"},
		{"other_text_that_begins_off_the_page", "/Span << /ActualText (whole) >> BDC BT /F 10 Tf -100 700 Td (a) Tj 200 0 Td (b) Tj ET EMC", "whole"},
		{"name_that_says_nothing", "BT /A 10 Tf 100 700 Td (a\\006\\006b) Tj ET", "a\ufffdb"},
		{"drawn_font", "BT /D 10 Tf 100 700 Td (AB) Tj 15 0 Td (A) Tj ET", "AB A"},
		{"drawn_font_without_a_name", "BT /D 10 Tf 100 700 Td (AC) Tj ET", "A\ufffd"},
		{"font_without_widths", "BT /T 10 Tf 100 700 Td (will) Tj 17.5 0 Td (it) Tj ET", "will it"},
		{"windows_letters", at + `(\223q\224 \226 \200 \351) Tj ET`, "“q” – € é"},
		{"picture_between", at + "(a) Tj ET BI /W 1 /H 1 /BPC 8 /CS /G ID x EI " + "BT /F 10 Tf 106 700 Td (b) Tj ET", "ab"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := textOf(t, pageOf(plainFonts, tt.content, "", "null", "null"))
			if got := strings.Join(p.Lines, "\n"); got != tt.want {
				t.Errorf("%s\n got %q\nwant %q", tt.content, got, tt.want)
			}
			if p.Broken {
				t.Error("says that a part cannot be read")
			}
			if out := strings.Contains(tt.name, "not_on"); (p.Beyond == 3) != out || p.Guessed != 0 || p.Comments != 0 {
				t.Errorf("%d letters outside", p.Beyond)
			}
			if odd := strings.Count(tt.want, "\ufffd"); (p.Unknown > 0) != (odd > 0) {
				t.Errorf("%d unknown letters", p.Unknown)
			}
		})
	}
}

// Drawings, notes and layers.
func TestPageTextParts(t *testing.T) {
	t.Parallel()
	const form = "/Type /XObject /Subtype /Form /BBox [0 0 100 100]"
	half := pdftest.Deflate("Ada")
	half = half[:len(half)-4] // without the sum at its end
	for _, tt := range []struct {
		name, resources, content, more string
		objects                        []string // from number 3 on
		want                           string
		hidden                         int
		broken                         bool
	}{
		{name: "drawing", resources: "/XObject << /X 3 0 R >>", content: "q 1 0 0 1 100 600 cm /X Do Q " + at + "(page) Tj ET",
			objects: []string{form + " /Matrix [1 0 0 1 10 10]\nstream\nBT /F 10 Tf (form) Tj ET"}, want: "form\n\npage"},
		{name: "drawing_in_itself", resources: "/XObject << /X 3 0 R >>", content: "/X Do",
			objects: []string{form + "\nstream\n1 0 0 1 0 10 cm BT /F 10 Tf (x) Tj ET /X Do"}, want: strings.TrimSuffix(strings.Repeat("x\n", maxForms), "\n"), broken: true},
		{name: "drawing_that_is_not_there", resources: "/XObject << /X 99 0 R >>", content: at + "(a) Tj ET /X Do", want: "a", broken: true},
		{name: "layer_that_is_off", resources: "/Properties << /L 1 0 R /M 2 0 R >>",
			content: at + "/OC /L BDC (hidden) Tj EMC /OC /M BDC (shown) Tj EMC ET", want: "shown", hidden: 6},
		{name: "drawing_in_a_layer_that_is_off", resources: "/XObject << /X 3 0 R >>", content: "/X Do " + at + "(page) Tj ET",
			objects: []string{form + " /OC << /Type /OCMD /OCGs [1 0 R] >>\nstream\nBT /F 10 Tf (form) Tj ET"}, want: "page", hidden: 4},
		{name: "layers_of_which_one_is_on", resources: "/Properties << /L << /OCGs [1 0 R 2 0 R] >> /M << /OCGs [1 0 R 2 0 R] /P /AllOn >> >>",
			content: at + "/OC /L BDC (shown) Tj EMC /OC /M BDC (hidden) Tj EMC ET", want: "shown", hidden: 6},
		{name: "field_of_a_form", content: at + "(Name:) Tj ET", more: "/Annots [<< /Subtype /Widget /Rect [100 650 300 670] /AP << /N 3 0 R >> >> << /F 2 /Rect [0 0 9 9] /AP << /N 3 0 R >> >>]",
			objects: []string{form + "\nstream\nBT /F 10 Tf 2 5 Td (Ada) Tj ET"}, want: "Name:\n\nAda", hidden: 3},
		{name: "field_without_a_drawing", content: at + "(Name:) Tj ET", more: "/Annots [<< /Subtype /Widget /Parent 3 0 R /Rect [100 650 300 670] >>]",
			objects: []string{"<< /FT /Tx /V (Ada) >>"}, want: "Name:\n\nAda"},
		{name: "choices_without_a_drawing", more: "/Annots [<< /Subtype /Widget /FT /Ch /V [(one) (two)] /Rect [100 650 300 670] >>]", want: "one\ntwo"},
		{name: "comment_on_the_page", more: "/Annots [<< /Subtype /FreeText /Contents (Fix\rthis) /Rect [100 650 300 670] >>]", want: "Fix\nthis"},
		{name: "field_with_an_empty_drawing", more: "/Annots [<< /Subtype /Widget /FT /Tx /V (Ada) /Rect [100 650 300 670] /AP << /N 3 0 R >> >>]",
			objects: []string{form + "\nstream\n/Tx BMC EMC"}, want: "Ada"},
		{name: "field_that_repeats_the_page", content: at + "(Ada) Tj ET", more: "/Annots [<< /Subtype /Widget /FT /Tx /V (Ada) /Rect [100 700 200 800] /AP << /N 3 0 R >> >>]",
			objects: []string{form + "\nstream\nBT /F 10 Tf (Ada) Tj ET"}, want: "Ada"},
		{name: "field_with_a_long_value", content: at + "(a) Tj ET", more: "/Annots [<< /Subtype /Widget /FT /Tx /V (1\r2\r3\r4) /Rect [100 9 300 20] >>]", want: "a\n\n1\n2\n3\n4"},
		{name: "field_without_a_place", more: "/Annots [<< /Subtype /Widget /FT /Tx /V (1\n2) >>]", want: "1\n2"},
		{name: "field_with_a_stream", more: "/Annots [<< /Subtype /Widget /FT /Tx /V 3 0 R /Rect [100 9 300 20] >>]", objects: []string{"\nstream\nAda"}, want: "Ada"},
		{name: "field_with_a_password", more: "/Annots [<< /Subtype /Widget /FT /Tx /Ff 8192 /V (secret) /Rect [100 9 300 20] >>]", want: "********"},
		{name: "text_for_a_picture_in_an_inner_mark", content: "/Figure << /ActualText (Total) >> BDC /P BMC 1 1 9 9 re f EMC EMC", want: "Total"},
		{name: "text_for_a_picture_without_an_end", content: "/Figure << /ActualText (Total) >> BDC 1 1 9 9 re f", want: "Total"},
		{name: "text_for_a_shading", content: "/Figure << /ActualText (Total) >> BDC /S sh EMC", want: "Total"},
		{name: "text_for_a_picture_over_the_edge", content: "/Figure << /ActualText (Total) >> BDC -20 -20 640 840 re f EMC", want: "Total"},
		{name: "text_for_a_picture_in_a_layer_that_is_off", resources: "/Properties << /L 1 0 R >>",
			content: "/OC /L BDC /Figure << /ActualText (Total) >> BDC 1 1 9 9 re f EMC EMC " + at + "(a) Tj ET", want: "a", hidden: 5},
		{name: "field_with_half_a_stream", more: "/Annots [<< /Subtype /Widget /FT /Tx /V 3 0 R /Rect [100 9 300 20] >>]",
			objects: []string{"/Filter /FlateDecode\nstream\n" + half}, want: "Ada", broken: true},
		{name: "field_with_an_unreadable_stream", more: "/Annots [<< /Subtype /Widget /FT /Tx /V 3 0 R /Rect [100 9 300 20] >>]",
			objects: []string{"/Filter /Nope\nstream\nAda"}, want: "", broken: true},
		{name: "field_that_is_hidden", more: "/Annots [<< /Subtype /Widget /F 2 /FT /Tx /V (secret) /Rect [100 9 300 20] >>]", want: "", hidden: 6},
		{name: "choice_with_another_text", more: "/Annots [<< /Subtype /Widget /Parent 3 0 R /Rect [100 9 300 20] >>]",
			objects: []string{"<< /FT /Ch /V (17) /Opt [[(16) (Blue)] [(17) (Red)] (Green)] >>"}, want: "Red"},
		{name: "choices_with_other_texts", more: "/Annots [<< /Subtype /Widget /FT /Ch /V [(17) (Green)] /Opt [[(17) (Red)] (Green)] /Rect [100 9 300 20] >>]", want: "Red\nGreen"},
		{name: "area_filled_with_something_unreadable", resources: "/Pattern << /P 3 0 R >>", content: at + "(a) Tj ET /P scn 0 0 9 9 re f",
			objects: []string{"/PatternType 1 /Filter /Nope\nstream\n"}, want: "a", broken: true},
		{name: "drawing_with_the_font_of_the_page", resources: "/XObject << /X 3 0 R >>", content: "BT /F 10 Tf ET /X Do",
			objects: []string{form + "\nstream\nBT 9 9 Td (form) Tj ET"}, want: "form"},
		{name: "layer_in_many_marks", resources: "/Properties << /L 1 0 R >>",
			content: strings.Repeat("/P BMC ", 1100) + "/OC /L BDC " + at + "(secret) Tj ET EMC " + at + "(open) Tj ET", want: "open", hidden: 6, broken: true},
		{name: "many_saved_states_and_back", content: at + strings.Repeat("q ", 1100) + strings.Repeat("Q ", 1100) + "(a) Tj ET", want: "a", broken: true},
		{name: "area_filled_with_text", resources: "/Pattern << /P 3 0 R >>", content: at + "(a) Tj ET /Pattern cs /P scn 0 0 9 9 re f",
			objects: []string{"/PatternType 1 /Resources << " + plainFonts + " >>\nstream\n" + at + "(tile) Tj ET"}, want: "a", broken: true},
		{name: "area_filled_with_lines", resources: "/Pattern << /P 3 0 R >>", content: at + "(a) Tj ET /Pattern cs /P scn 0 0 9 9 re f",
			objects: []string{"/PatternType 1 /Resources << " + plainFonts + " >>\nstream\n0 0 m 9 9 l S"}, want: "a"},
		{name: "note_moved_by_its_matrix", content: "", more: "/Annots [<< /Subtype /Stamp /Rect [100 100 200 200] /AP << /N 3 0 R >> >>]",
			objects: []string{"/Subtype /Form /BBox [900 900 1000 1000] /Matrix [1 0 0 1 -900 -900]\nstream\nBT /F 10 Tf 905 905 Td (seen) Tj ET"}, want: "seen"},
		{name: "text_without_a_font", content: "BT 9 9 Td (a) Tj ET", want: "", broken: true},
		{name: "letters_twice_the_size", resources: "/ExtGState << /G << /Font [4 0 R 5] >> >>",
			objects: []string{"null", "<< /Type /Font /Subtype /TrueType /BaseFont /X /Encoding /WinAnsiEncoding /FirstChar 32 /Widths [" + strings.Repeat("1200 ", 95) + "] >>"},
			content: "BT /G gs 14 TL 50 700 Td (first line of it) Tj T* (second line of it) Tj ET", want: "first line of it\nsecond line of it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := textOf(t, pageOf(plainFonts+tt.resources, tt.content, tt.more, append([]string{"<< /Type /OCG >>", "<< /Type /OCG >>"}, tt.objects...)...))
			if got := strings.Join(p.Lines, "\n"); got != tt.want || p.Hidden != tt.hidden || p.Broken != tt.broken {
				t.Errorf("got %q, %d hidden, broken %v\nwant %q, %d hidden, broken %v", got, p.Hidden, p.Broken, tt.want, tt.hidden, tt.broken)
			}
		})
	}
}

// What nobody knows for sure must be counted.
func TestUnsureLetters(t *testing.T) {
	t.Parallel()
	const spaces = "1 begincodespacerange <00> <ff> endcodespacerange "
	toUnicode := func(dict, s string) string { return dict + "\nstream\n" + spaces + s }
	const mapped = "<< /Type /Font /Subtype /Type1 /BaseFont /Courier /ToUnicode 3 0 R >>"
	for _, tt := range []struct {
		name, font, object, show string
		want                     string
		unknown, guessed         int
	}{
		{name: "numbers_as_names", font: "<< /Subtype /Type1 /Encoding << /Differences [65 /a50] >> >>", show: "(A)", want: "\ufffd", unknown: 1},
		{name: "numbers_as_names_of_drawings", font: "<< /Subtype /Type3 /FontMatrix [0.01 0 0 0.01 0 0] /FirstChar 65 /Widths [60] /Encoding << /Differences [65 /a50] >> >>",
			show: "(A)", want: "2", guessed: 1},
		{name: "numbers_as_names_of_dingbats", font: "<< /Subtype /Type1 /BaseFont /ABCDEF+Dingbats /Encoding << /Differences [65 /a73 /a20] >> >>", show: "(AB)", want: "■✔"},
		{name: "symbols_of_windows", font: "<< /Subtype /TrueType /BaseFont /SymbolMT /Encoding /WinAnsiEncoding >>", show: "<61>", want: "a"},
		{name: "symbols_of_windows_without_an_encoding", font: "<< /Subtype /TrueType /BaseFont /SymbolMT >>", show: "(ab)", want: "αβ"},
		{name: "pictures_of_windows", font: "<< /Subtype /TrueType /BaseFont /Wingdings-Regular /Encoding /WinAnsiEncoding >>", show: "(ab)", want: "\ufffd", unknown: 2},
		{name: "font_of_symbols_that_is_not_there", font: "<< /Subtype /Type1 /BaseFont /Odd /FontDescriptor << /Flags 4 >> >>", show: "(ab)", want: "ab", guessed: 2},
		{name: "font_without_the_letter", font: "<< /Subtype /TrueType /BaseFont /X /FontDescriptor << /FontFile2 3 0 R >> >>", show: "(AB)", want: "AB", guessed: 1,
			object: "\nstream\n" + trueType("cmap", codes(3, 1, be(2, 4, 32, 0, 4, 0, 0, 0)+be(2, 0x41, 0xffff, 0, 0x41, 0xffff, 1, 1, 0, 0)))},
		{name: "font_that_is_not_there", font: "99 0 R", show: "(ab)", want: "\ufffd", unknown: 2},
		{name: "map_that_cannot_be_read", font: mapped, object: toUnicode("/Filter /Nope", ""), show: "(ab)", want: "ab", guessed: 2},
		{name: "map_to_control_characters", font: mapped, object: toUnicode("", "1 beginbfchar <61> <0003> endbfchar"), show: "(ab)", want: "\ufffdb", unknown: 1},
		{name: "map_to_two_private_letters", font: mapped, object: toUnicode("", "1 beginbfchar <61> <E000E001> endbfchar"), show: "(a)", want: "\ufffd\ufffd", unknown: 1},
		{name: "map_to_half_a_letter", font: mapped, object: toUnicode("", "1 beginbfchar <61> <D8000041> endbfchar"), show: "(a)", want: "\ufffdA", unknown: 1},
		{name: "map_to_a_private_letter_of_two_halves", font: mapped, object: toUnicode("", "1 beginbfchar <61> <DB80DC00> endbfchar"), show: "(a)", want: "\ufffd", unknown: 1},
		{name: "ranges_in_a_wide_one", font: mapped, show: "(oa)", want: "Oz",
			object: toUnicode("", "11 beginbfrange <20> <7e> <0000> <61> <61> <007A> <62> <62> <0042> <63> <63> <0043> <64> <64> <0044> <65> <65> <0045> "+
				"<66> <66> <0046> <67> <67> <0047> <68> <68> <0048> <69> <69> <0049> <6a> <6a> <004A> <6b> <6b> <004B> endbfrange")},
		{name: "glyph_numbers_that_cannot_be_read", object: "/Filter /Nope\nstream\n", show: "<0001>", want: "\ufffd", unknown: 1,
			font: "<< /Subtype /Type0 /Encoding /Identity-H /DescendantFonts [<< /Subtype /CIDFontType2 /CIDToGIDMap 3 0 R >>] >>"},
		{name: "letters_of_one_or_two_bytes", object: "\nstream\n2 begincodespacerange <00> <80> <8140> <9ffc> endcodespacerange 2 beginbfchar <61> <0061> <8145> <0062> endbfchar",
			show: "<618145>", want: "ab", font: "<< /Subtype /Type0 /Encoding /90ms-RKSJ-H /ToUnicode 3 0 R /DescendantFonts [<< /Subtype /CIDFontType0 >>] >>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.object == "" {
				tt.object = "null"
			}
			p := textOf(t, pageOf("/Font << /F "+tt.font+" >>", at+tt.show+" Tj ET", "", "null", "null", tt.object))
			if got := strings.Join(p.Lines, "\n"); got != tt.want || p.Unknown != tt.unknown || p.Guessed != tt.guessed {
				t.Errorf("got %q, %d unknown, %d guessed\nwant %q, %d unknown, %d guessed", got, p.Unknown, p.Guessed, tt.want, tt.unknown, tt.guessed)
			}
		})
	}
}

// With NeedAppearances, the value counts and not the drawing.
func TestFieldsDrawnAnew(t *testing.T) {
	t.Parallel()
	b, trailer := pdftest.Document([]pdftest.Page{{Extra: "/Annots [<< /Subtype /Widget /FT /Tx /V (new) /Rect [9 9 99 99] /AP << /N 7 0 R >> >>]"}}, "")
	for b.Reserve() < 6 {
	}
	b.Stream("/Subtype /Form /BBox [0 0 90 90] /Resources << /Font << /F 3 0 R >> >>", "BT /F 9 Tf 9 9 Td (old) Tj ET")
	b.Set(1, strings.Replace(b.Get(1), "/Catalog", "/Catalog /AcroForm << /NeedAppearances true >>", 1))
	if p := textOf(t, b.Classic(trailer)); strings.Join(p.Lines, "\n") != "new" {
		t.Errorf("got %q, want new", p.Lines)
	}
}

// Of content that is too long, the start counts.
func TestTooLong(t *testing.T) {
	t.Parallel()
	for _, most := range []int{0, 3, 5} {
		out, whole, err := inflate(t.Context(), []byte(pdftest.Deflate("abcdefgh")), most)
		if string(out) != "abcdefgh"[:most] || whole || !errors.Is(err, ErrLimit) {
			t.Errorf("%d: %q, whole %v, error %v", most, out, whole, err)
		}
	}
}

func TestComments(t *testing.T) {
	t.Parallel()
	p := textOf(t, pageOf(plainFonts, at+"(a) Tj ET", "/Annots [<< /Subtype /Text /Contents (Why?) >> << /Subtype /Link /Contents (x) >> << /Subtype /Highlight >>]"))
	if p.Comments != 1 {
		t.Errorf("%d comments, want 1", p.Comments)
	}
}

func TestRightToLeft(t *testing.T) {
	t.Parallel()
	const toUnicode = "\nstream\n1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <61> <7a> <05D0> endbfrange"
	font := `/Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Courier /ToUnicode 3 0 R >> >>`
	for _, tt := range []struct{ name, content, want string }{
		{"in_reading_order", at + "(a) Tj -6 0 Td (b) Tj -6 0 Td (c) Tj ET", "אבג"},
		{"in_the_order_of_places", at + "(cba) Tj ET", "אבג"},
		{"with_a_number", at + "(cba 123) Tj ET", "123 אבג"},
		{"words", at + "(fe cba) Tj ET", "אבג הו"},
		{"with_brackets", at + "(d \\(cba\\)) Tj ET", "(אבג) ד"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := textOf(t, pageOf(font, tt.content, "", "null", "null", toUnicode))
			if got := strings.Join(p.Lines, "\n"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func be(size int, vs ...int) string {
	var b []byte
	for _, v := range vs {
		b = append(b, binary.BigEndian.AppendUint32(nil, uint32(v))[4-size:]...)
	}
	return string(b)
}

// trueType builds a font of tables.
func trueType(tables ...string) string { // tag, data, ...
	head, body := be(4, 0x10000)+be(2, len(tables)/2, 0, 0, 0), ""
	at := 12 + 8*len(tables)
	for i := 0; i < len(tables); i += 2 {
		head += tables[i] + be(4, 0, at+len(body), len(tables[i+1]))
		body += tables[i+1]
	}
	return head + body
}

func codes(platform, kind int, table string) string {
	return be(2, 0, 1, platform, kind) + be(4, 12) + table
}

// compact builds a CFF font with the glyphs .notdef, A, eacute, odd.name and a
// name of its own, u0416.
func compact(byNumber bool) string {
	index := func(items ...string) string {
		s, at := be(2, len(items))+be(1, 1), 1
		for _, it := range items {
			s += be(1, at)
			at += len(it)
		}
		s += be(1, at)
		return s + strings.Join(items, "")
	}
	number := func(v int) string { return "\x1d" + be(4, v) }
	head := "\x01\x00\x04\x01" + index("Font")
	strs := index("odd.name", "u0416") + be(2, 0) // and no subroutines
	size := len(number(0))*3 + 3
	if byNumber {
		size += 3*3 + 2
	}
	base := len(head) + 5 + size + len(strs)
	charset := "\x00" + be(2, 34, 207, 391, 392) // A, eacute, and the two names
	encoding := "\x80\x04\x10\x11\x12\x13" + "\x01\x41" + be(2, 34)
	shapes := index("\x0e", "\x0e", "\x0e", "\x0e", "\x0e")
	top := number(base) + "\x0f" + number(base+len(charset)) + "\x10" + number(base+len(charset)+len(encoding)) + "\x11"
	if byNumber {
		top = "\x1c\x01\x87\x1c\x01\x88\x1c\x00\x00\x0c\x1e" + top
	}
	return head + index(top) + strs + charset + encoding + shapes
}

func TestFontPrograms(t *testing.T) {
	t.Parallel()
	embedded := func(kind, key, encoding string) string {
		return fmt.Sprintf(`/Font << /F << /Type /Font /Subtype /%s /BaseFont /ABCDEF+X /FirstChar 0 /Widths [%s] %s /FontDescriptor << /%s 3 0 R >> >> >>`,
			kind, strings.Repeat("600 ", 256), encoding, key)
	}
	wide := func(key, encoding, more string) string {
		return fmt.Sprintf(`/Font << /F << /Type /Font /Subtype /Type0 /BaseFont /X /Encoding %s /DescendantFonts [<< /DW 600 /W [1 [600 600] 5 9 600] /FontDescriptor << /%s 3 0 R >> %s >>] >> >>`, encoding, key, more)
	}
	unicode4 := be(2, 4, 40, 0, 4, 0, 0, 0) + be(2, 0x42, 0xffff) + be(2, 0) + be(2, 0x41, 0xffff) + be(2, 0xffc4, 1) + be(2, 0, 0) // A is 5, B 6
	unicode12 := be(2, 12, 0) + be(4, 28, 0, 1) + be(4, 0x1f600, 0x1f601, 5)
	symbols := be(2, 6, 16, 0, 0xf021, 2) + be(2, 7, 8)
	oldCodes := be(2, 0, 262, 0) + strings.Repeat("\x00", 0x21) + "\x07\x08" + strings.Repeat("\x00", 256-0x23)
	post := be(4, 0x20000, 0, 0, 0, 0, 0, 0, 0) + be(2, 9) + be(2, 0, 0, 0, 0, 0, 0, 0, 36, 258) + "\x06eacute"
	for _, tt := range []struct{ name, font, program, show, want string }{
		{"type1", embedded("Type1", "FontFile", ""), "%!PS\n/Encoding 256 array 0 1 255 {1 index exch /.notdef put} for\ndup 33 /A put dup 34 /eacute put readonly def\ncurrentfile eexec xxxx", `!"!`, "AéA"},
		{"type1_with_numbers_to_the_base_of_8", embedded("Type1", "FontFile", ""), "%!PS\n/Encoding 256 array\ndup 8#101 /B put dup 16#42 /C put readonly def", `AB`, "BC"},
		{"type1_that_cannot_be_read", embedded("Type1", "FontFile", ""), "%!PS nothing", `ab`, "\ufffd"},
		{"type1_with_names_for_codes", embedded("Type1", "FontFile", "/Encoding << /Differences [97 /B] >>"), "%!PS nothing", `ab`, "B\ufffd"},
		{"compact", embedded("Type1", "FontFile3", ""), compact(false), `\020\021\023\101`, "AéЖA"},
		{"compact_name_that_says_nothing", embedded("Type1", "FontFile3", ""), compact(false), `\020\022`, "A\ufffd"},
		{"compact_by_glyph", wide("FontFile3", "/Identity-H", ""), compact(false), `\000\001\000\002`, "Aé"},
		{"compact_with_numbers", wide("FontFile3", "/Identity-H", ""), compact(true), `\000\001`, "\ufffd"},
		{"truetype_by_glyph", wide("FontFile2", "/Identity-H", "/CIDToGIDMap /Identity"), trueType("cmap", codes(3, 1, unicode4)), `\000\005\000\006`, "AB"},
		{"truetype_beyond_16_bits", wide("FontFile2", "/Identity-H", ""), trueType("cmap", codes(3, 10, unicode12)), `\000\005\000\006`, "😀😁"},
		{"truetype_in_a_table_kx_does_not_have", wide("FontFile2", "/GBK-EUC-H", ""), trueType("cmap", codes(3, 1, unicode4)), `\000\005`, "\ufffd"},
		{"truetype_symbols", embedded("TrueType", "FontFile2", ""), trueType("cmap", codes(3, 0, symbols), "post", post), `!"`, "Aé"},
		{"truetype_old_codes", embedded("TrueType", "FontFile2", ""), trueType("cmap", codes(1, 0, oldCodes), "post", post), `!"`, "Aé"},
		{"truetype_without_codes", embedded("TrueType", "FontFile2", ""), trueType("cmap", codes(3, 1, unicode4)), `\351`, "é"},
		{"unicode_codes", wide("FontFile2", "/UniJIS-UTF16-H", ""), "none", `\060\102\330\075\336\000`, "あ😀"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := textOf(t, pageOf(tt.font, at+"("+tt.show+") Tj ET", "", "null", "null", "\nstream\n"+tt.program))
			if got := strings.Join(p.Lines, "\n"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCharMap(t *testing.T) {
	t.Parallel()
	m, err := readCharMap(t.Context(), []byte(`/WMode 1 def
2 begincodespacerange <00> <7f> <8140> <9ffc> endcodespacerange
3 beginbfchar <01> <0066 0069> <02> <D83DDE00> <03> <0000> endbfchar
3 beginbfrange <10> <12> <0041> <20> <22> [<0061> <0062>] <8140> <9ffc> <4E00> endbfrange
1 begincidrange <30> <39> 100 endcidrange
1 beginbfrange <40> <ffffffff> <0100> endbfrange`))
	if err != nil {
		t.Fatal(err)
	}
	if !m.vertical {
		t.Error("not vertical")
	}
	for _, tt := range []struct {
		in, want string
		n        int
		known    bool
	}{
		{"\x01", "fi", 1, true}, {"\x02", "😀", 1, true}, {"\x03", "", 1, false}, {"\x12", "C", 1, true}, {"\x21", "b", 1, true}, {"\x22", "", 1, false},
		{"\x81\x41", "一", 2, true}, {"\x31", "", 1, false}, {"\x05", "", 1, false}, {"\xff", "ƿ", 1, true},
	} {
		code, n := m.next([]byte(tt.in))
		got, known := m.textOf(code)
		if tt.in == "\x81\x41" {
			tt.want = "丁" // the second one
		}
		if got != tt.want || n != tt.n || known != tt.known {
			t.Errorf("%q: %q, %d bytes, known %v; want %q, %d, %v", tt.in, got, n, known, tt.want, tt.n, tt.known)
		}
	}
	if r, ok := m.find(0x35); !ok || r.cid+int(0x35-r.lo) != 105 {
		t.Errorf("glyph of 0x35: %+v, %v", r, ok)
	}
}

func TestGlyphNames(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"A": "A", "eacute": "é", "f_i": "fi", "a.sc": "a", "uni00410042": "AB", "u1F600": "😀", "fi": "ﬁ", "nbspace": "\u00a0",
		"a65": "", "c255": "", "g65": "", "nosuchname": "", ".notdef": silent, "uniD800": "",
	} {
		if got := nameText(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	names := cffStrings()
	for i, want := range map[int]string{1: " ", 34: "A", 109: "ﬁ", 150: "¹", 228: "ž", 229: "", 239: "", 378: "Ÿ"} {
		if got := names[i]; want != "" && got != want {
			t.Errorf("name %d of CFF: %q, want %q", i, got, want)
		}
	}
	for _, tt := range []struct {
		name string
		e    *encoding
		code int
		want string
	}{
		{"standard", standardEncoding(), 0xe1, "Æ"}, {"windows", winEncoding(), 0x80, "€"}, {"windows", winEncoding(), 0xff, "ÿ"},
		{"mac", macEncoding(), 0x8e, "é"}, {"symbol", symbolEncoding(), 'a', "α"}, {"dingbats", dingbatEncoding(), 0x34, "✔"},
	} {
		if got := tt.e[tt.code]; got != tt.want {
			t.Errorf("%s 0x%x: %q, want %q", tt.name, tt.code, got, tt.want)
		}
	}
}

// Small files that would take long, or much memory.
func TestTextHostile(t *testing.T) {
	t.Parallel()
	// Each of 20 drawings draws the next one 10 times.
	var forms []string
	for i := range 20 {
		forms = append(forms, fmt.Sprintf("/Subtype /Form /Resources << /XObject << /X %d 0 R >> >>\nstream\n%s", i+4, strings.Repeat("/X Do ", 10)))
	}
	marks := strings.Repeat("/Span << /ActualText (a) >> BDC ", 5000)
	long := "<< /ActualText (" + strings.Repeat("a", 1<<20) + ") >>"
	layers := "<< /OCGs [" + strings.Repeat("9 0 R ", 1<<16) + "] >>"
	wide := "\nstream\n1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <61> <" + strings.Repeat("0061", 512) + "> endbfchar"
	controls := "<< /ActualText (" + strings.Repeat("\x01", 1<<22) + ") >>"
	fields := "/Annots [<< /Subtype /Widget /FT /Ch /V [" + strings.Repeat("3 0 R ", 20000) + "] >>]"
	for _, tt := range []struct {
		name, resources, content string
		objects                  []string
	}{
		{"control_characters_in_many_marks", "/Properties << /L 3 0 R >>", at + strings.Repeat("/Span /L BDC (a) Tj 0 -1 Td EMC ", 20000) + "ET", []string{controls}},
		{"many_notes_after_many_spaces", ">> /Annots [" + strings.Repeat("<< /Subtype /Widget /AP << /N 99 0 R >> >> ", 20000) + "] /Odd <<", at + "(" + strings.Repeat(" ", 1<<20) + ") Tj ET", nil},
		{"one_long_text_for_many_choices", ">> " + fields + " /Odd <<", "", []string{"(" + strings.Repeat("a", 1<<22) + ")"}},
		{"drawings_that_multiply", "/XObject << /X 3 0 R >>", "/X Do", forms},
		{"many_marks", "", marks + at + "(" + strings.Repeat("a", 1<<20) + ") Tj ET", nil},
		{"long_text_in_many_marks", "/Properties << /L 3 0 R >>", at + strings.Repeat("/Span /L BDC (a) Tj 0 -1 Td EMC ", 20000) + "ET", []string{long}},
		{"many_layers_in_many_marks", "/Properties << /L 3 0 R >>", strings.Repeat("/OC /L BDC EMC ", 20000), []string{layers}},
		{"long_text_for_a_letter", "/Font << /W << /Subtype /Type1 /ToUnicode 3 0 R >> >>", "BT /W 1 Tf 9 9 Td (" + strings.Repeat("a", 1<<20) + ") Tj ET", []string{wide}},
		{"many_saved_states", "", strings.Repeat("q ", 1<<20), nil},
		{"letters_in_one_place", "", at + "0 Tz (" + strings.Repeat("ab", 1<<20) + ") Tj ET", nil},
		{"too_many_letters", "", at + strings.Repeat("("+strings.Repeat("ab", 1<<10)+") Tj 0 -1 Td ", 1100) + "ET", nil},
		{"strange_numbers", "", "BT /F 1e300 Tf 1e300 0 0 1e300 1e300 1e300 Tm (ab) Tj 0 0 0 0 0 0 Tm (ab) Tj 1e300 Tc 1e300 Tz (ab) Tj ET", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute) // each takes about a second, but not with -race on a busy computer
			defer cancel()
			f, err := Open(ctx, pageOf(plainFonts+tt.resources, tt.content, "", append([]string{"null", "null"}, tt.objects...)...))
			if err != nil {
				t.Fatal(err)
			}
			f.steps = maxWork - 50_000_000 // so that the end is not far, also with -race
			if _, err = f.PageText(ctx, f.Pages[0]); err != nil && !errors.Is(err, ErrLimit) {
				t.Errorf("error %v", err)
			}
		})
	}
}

func FuzzPageText(f *testing.F) {
	for _, s := range []string{
		"(Hello) Tj", "[(a) -300 (b)] TJ T* (c) '", "/Span << /ActualText (x) >> BDC (y) Tj EMC", "1 0 0 1 9 9 Tm 200 Tz 3 Tc (ab) Tj",
		"ET q /X Do Q BT", "/OC /L BDC (h) Tj", "/A 9 Tf (\\001\\002c) Tj", "/D 9 Tf (AB) Tj", "ET BI /W 1 ID x EI BT",
	} {
		f.Add(at + s + " ET")
	}
	f.Fuzz(func(t *testing.T, content string) {
		data := pageOf(plainFonts+"/Properties << /L 1 0 R >> /XObject << /X 3 0 R >>", content, "/Annots [<< /Rect [9 9 99 99] /AP << /N 3 0 R >> >>]", "<< >>", "<< >>",
			"/Subtype /Form /BBox [0 0 9 9]\nstream\n"+content)
		file, err := Open(t.Context(), data)
		if err != nil || len(file.Pages) == 0 {
			return
		}
		p, err := file.PageText(t.Context(), file.Pages[0])
		if err != nil && !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
		for _, l := range p.Lines {
			if strings.ContainsAny(l, "\n\r\x00") {
				t.Errorf("line %q", l)
			}
		}
	})
}

func FuzzFonts(f *testing.F) {
	for _, s := range []string{
		"%!PS /Encoding 256 array dup 33 /A put def", compact(false), compact(true),
		trueType("cmap", codes(3, 1, be(2, 4, 32, 0, 4, 0, 0, 0)+be(2, 0x42, 0xffff, 0, 0x41, 0xffff, 1, 1, 0, 0))),
		trueType("cmap", codes(3, 0, be(2, 6, 16, 0, 0xf021, 1, 7)), "post", be(4, 0x20000, 0, 0, 0, 0, 0, 0, 0)+be(2, 1, 258)+"\x01A"),
		"1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <00> <ff> <0041> endbfrange",
	} {
		f.Add([]byte(s), []byte("\x00\x05A"))
	}
	f.Fuzz(func(t *testing.T, program, show []byte) {
		ctx := t.Context()
		programEncoding(ctx, program, nameText)
		if texts := compactTexts(program, nameText); texts != nil {
			for g := -1; g < 300; g++ {
				texts(g)
			}
		}
		readTrueTypeFont(ctx, program)
		m, err := readCharMap(ctx, program)
		if err != nil {
			t.Fatal(err)
		}
		for _, font := range []*font{{composite: true, codes: m, toText: m}, {composite: true, unicode: true}} {
			for rest := show; len(rest) > 0; {
				_, n := font.next(rest)
				if n < 1 || n > len(rest) {
					t.Fatalf("%d of %d bytes taken", n, len(rest))
				}
				rest = rest[n:]
			}
		}
	})
}
