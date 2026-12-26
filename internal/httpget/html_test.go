// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"strings"
	"testing"
	"time"
)

func TestHTMLTextFraction(t *testing.T) {
	const half = "<mfrac><mn>1</mn><mn>2</mn></mfrac>"
	for _, tt := range []struct{ name, math, want string }{
		{"HTMLText_fraction_before_operator_has_no_parentheses",
			"<mo>⌊</mo><mrow><mfrac><mrow><mi>d</mi></mrow><mrow><mn>3</mn></mrow></mfrac></mrow><mo>+</mo><mn>4</mn><mo>⌋</mo>", "⌊d/3+4⌋"},
		{"HTMLText_fraction_of_a_sum_has_parentheses",
			"<mfrac><mrow><mi>H</mi><mo>−</mo><mn>10</mn></mrow><mn>20</mn></mfrac>", "(H−10)/20"},
		{"HTMLText_fraction_under_a_product_has_parentheses",
			"<mfrac><mi>a</mi><mrow><mn>2</mn><mi>b</mi></mrow></mfrac>", "a/(2b)"},
		{"HTMLText_fraction_before_a_name_is_kept_apart", half + "<mi>x</mi>", "(1/2)x"},
		{"HTMLText_fraction_after_a_number_is_kept_apart", "<mn>2</mn>" + half, "2(1/2)"},
		{"HTMLText_fraction_in_rows_before_a_name_is_kept_apart",
			"<mstyle><mrow>" + half + "</mrow></mstyle><mi>x</mi>", "(1/2)x"},
		{"HTMLText_fraction_before_a_bracket_is_kept_apart", half + "<mo>(</mo><mi>x</mi><mo>)</mo>", "(1/2)(x)"},
		{"HTMLText_fraction_after_a_bracket_is_kept_apart", "<mo>(</mo><mi>x</mi><mo>)</mo>" + half, "(x)(1/2)"},
		{"HTMLText_fraction_before_a_hidden_product_is_kept_apart", half + "<mo>\u2062</mo><mi>x</mi>", "(1/2)\u2062x"},
		{"HTMLText_fraction_in_a_fraction_has_parentheses", "<mfrac>" + half + "<mi>x</mi></mfrac>", "(1/2)/x"},
		{"HTMLText_fraction_beside_its_annotation_has_no_parentheses",
			"<semantics>" + half + "<annotation>\\frac12</annotation></semantics>", "1/2\\frac12"},
		{"HTMLText_fraction_without_a_line_is_a_binomial",
			`<mfrac linethickness="0"><mi>n</mi><mi>k</mi></mfrac>`, "(n choose k)"},
		{"HTMLText_fraction_over_several_lines_has_no_spaces",
			"<mfrac>\n <mrow>\n  <mi>d</mi>\n </mrow>\n <mn>3</mn>\n</mfrac>", "d/3"},
		{"HTMLText_fraction_with_one_part_keeps_its_text", "<mfrac><mi>d</mi></mfrac>", "d"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(HTMLText("<p><math>"+tt.math+"</math></p>"), "|"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A page is up to 10 MB by default: its fractions must not each look at all others.
func TestHTMLTextManyFractions(t *testing.T) {
	start := time.Now()
	HTMLText("<math>" + strings.Repeat("<mfrac><mi>a</mi><mi>b</mi></mfrac>", 100_000) + "</math>")
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestParseType(t *testing.T) {
	for _, tt := range []struct{ name, in, want, charset string }{
		{"parseType_one_type_returns_it", "text/html; charset=utf-8", "text/html", "utf-8"},
		{"parseType_type_twice_returns_the_last", "text/html,text/html; charset=utf-8", "text/html", "utf-8"},
		{"parseType_two_types_returns_the_last", "text/plain, application/json", "application/json", ""},
		{"parseType_broken_last_returns_the_one_before", "text/html; charset=latin1, ;", "text/html", "latin1"},
		{"parseType_comma_in_quotes_is_no_separator", `text/html; charset="a,b"`, "text/html", "a,b"},
		{"parseType_broken_parameter_keeps_the_type", "text/html; charset", "text/html", ""},
		{"parseType_none_returns_nothing", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, params := parseType(tt.in)
			if got != tt.want || params["charset"] != tt.charset {
				t.Errorf("parseType(%q) = %q, %v; want %q, charset %q", tt.in, got, params, tt.want, tt.charset)
			}
		})
	}
}
