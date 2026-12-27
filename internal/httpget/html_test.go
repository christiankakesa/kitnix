// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"fmt"
	"net/http"
	"net/url"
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
			if got := strings.Join(HTMLText("<p><math>"+tt.math+"</math></p>", nil), "|"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// Characters that cannot be seen are left out, and never the space beside them.
func TestHTMLTextSpaces(t *testing.T) {
	for _, tt := range []struct{ name, html, want string }{
		{"HTMLText_space_before_an_invisible_character_is_kept", "price &#8203;<b>list</b>", "price list"},
		{"HTMLText_space_after_an_invisible_character_is_kept", "foo<b>&#8203; bar</b>", "foo bar"},
		{"HTMLText_only_a_space_and_an_invisible_character_is_a_space", "a<b> &#8203;</b>b", "a b"},
		{"HTMLText_only_an_invisible_character_is_nothing", "a<b>&#8203;</b>b", "ab"},
		{"HTMLText_soft_hyphen_in_a_word_is_left_out", "war&shy;ranty", "warranty"},
		{"HTMLText_no_break_space_at_the_edge_of_an_element_is_kept", "one&nbsp;<b>two</b><i>&nbsp;three</i>", "one two three"},
		{"HTMLText_only_a_no_break_space_is_a_space", "one<b>&nbsp;</b>two", "one two"},
		{"HTMLText_words_without_a_space_stay_joined", "one<b>two</b>", "onetwo"},
		{"HTMLText_alt_text_is_cleaned", `<img alt="war&shy;ranty&nbsp;pic">`, "[image: warranty pic]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(HTMLText("<p>"+tt.html+"</p>", nil), "|"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	if got := strings.Join(HTMLText("<title>No war&shy;ranty</title>", nil), "|"); got != "title: No warranty" {
		t.Errorf("title: %q", got)
	}
}

// A page is up to 10 MB by default: its fractions must not each look at all others.
func TestHTMLTextManyFractions(t *testing.T) {
	start := time.Now()
	HTMLText("<math>"+strings.Repeat("<mfrac><mi>a</mi><mi>b</mi></mfrac>", 100_000)+"</math>", nil)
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

// The notes are for the pages they describe, and for no other.
func TestTextNote(t *testing.T) {
	t.Parallel()
	pre := func(n int, line string) string { return "<pre>" + strings.Repeat(line+"\n", n) + "</pre>" }
	var counting, padded, years strings.Builder
	for i := range 60 {
		fmt.Fprintf(&counting, "%d\n", i+1)
		fmt.Fprintf(&padded, "%3d\n", i+1)
		fmt.Fprintf(&years, "<li><a href=/%d>%d</a></li>", 1960+i, 1960+i)
	}
	numbers := func(n, others int) string {
		return strings.Repeat("<div>12.0/8.0</div>", n) + strings.Repeat("<p>text 1</p>", others)
	}
	for _, c := range []struct {
		name   string
		status int
		header string
		html   string
		want   string // its start
	}{
		{"page", 200, "", "<p>text</p>", ""},
		{"blank", 403, "", " \n", ""},
		{"aws", 202, "X-Amzn-Waf-Action", "<script></script>", "bot check instead"},
		{"aws_without_a_body", 202, "X-Amzn-Waf-Action", "", "bot check instead"},
		{"captcha_on_a_missing_page", 404, "", "<h1>Page not found</h1><script src=recaptcha/api.js></script>", ""},
		{"captcha_on_a_broken_page", 500, "", "<h1>Error</h1><script>captchaKey=1</script>", ""},
		{"numbers_of_code_lines", 200, "", pre(60, "x := 1") + "<pre>" + counting.String() + "</pre>", ""},
		{"padded_numbers_of_code_lines", 200, "", pre(60, "x := 1") + "<pre>" + padded.String() + "</pre>", ""},
		{"list_of_years", 200, "", "<ul>" + years.String() + "</ul>", ""},
		{"same_number_again", 200, "", pre(60, "7"), "many lines are a number alone"},
		{"captcha_by_address", 403, "", "<title>a</title><script src=https://x.example/CAPTCHA.js></script>", "probably a bot check"},
		{"captcha_in_a_normal_page", 200, "", "<h1>Sign in</h1><script src=captcha.js></script>", ""},
		{"captcha_in_a_long_error_page", 403, "", strings.Repeat("<p>text</p>", 5) + "<script src=captcha.js></script>", ""},
		{"error_without_a_check", 404, "", "<h1>Not found</h1><script src=a.js></script>", ""},
		{"numbers", 200, "", numbers(40, 120), "many lines are a number alone"},
		{"few_numbers", 200, "", numbers(39, 0), ""},
		{"numbers_among_text", 200, "", numbers(40, 130), ""},
		{"table", 200, "", "<table>" + strings.Repeat("<tr><td>1<td>2</tr>", 60) + "</table>", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := &response{status: c.status, header: http.Header{}}
			if c.header != "" {
				r.header.Set(c.header, "challenge")
			}
			got := textNote(r, c.html, HTMLText(c.html, nil))
			if !strings.HasPrefix(got, c.want) || (got == "") != (c.want == "") {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Addresses are relative to the page, or to what it names as its base.
func TestLinksBase(t *testing.T) {
	t.Parallel()
	page, err := url.Parse("https://example.com/a/b.html")
	if err != nil {
		t.Fatal(err)
	}
	for base, want := range map[string]string{
		"":                                "x <https://example.com/a/c>",
		"<base target=_top>":              "x <https://example.com/a/c>",
		"<base href='/docs/'>":            "x <https://example.com/docs/c>",
		"<base href='https://other.org'>": "x <https://other.org/c>",

		"<base target=_top><base href='/docs/'><base href='/b/'>": "x <https://example.com/docs/c>",
		"<base href='javascript:x'>":                              "x <https://example.com/a/c>",
	} {
		if got := strings.Join(HTMLText(base+"<a href=c>x</a>", page), "|"); got != want {
			t.Errorf("%s: got %q, want %q", base, got, want)
		}
	}
}

// Addresses are read as browsers read them, and written so that kx can use them.
func TestLinkAddresses(t *testing.T) {
	t.Parallel()
	page := &url.URL{Scheme: "https", Host: "a.example", Path: "/d/e", User: url.UserPassword("bob", "secret")}
	for href, want := range map[string]string{
		"/a?q=a b":          "https://a.example/a?q=a%20b",
		"/a?x=<b>&amp;y=1":  "https://a.example/a?x=%3Cb%3E&y=1",
		"/100%":             "https://a.example/100%25",
		"/%%%zz%41":         "https://a.example/%25%25%25zz%41",
		"1:2":               "https://a.example/d/1:2",
		" /a\n\t/b ":        "https://a.example/a/b",
		"?p=2":              "https://a.example/d/e?p=2",
		"?p=2#100%":         "https://a.example/d/e?p=2#100%25",
		"1:100%":            "https://a.example/d/1:100%25",
		"//b.example/é":     "https://b.example/%C3%A9",
		"tel:+331":          "tel:+331",
		"JavaScript:go()":   "",
		"java\nscript:go()": "",
		" #top":             "",
		"http://[bad":       "",
	} {
		if want != "" {
			want = " <" + want + ">"
		}
		if got := strings.Join(HTMLText(`<a href="`+href+`">x</a>`, page), "|"); got != "x"+want {
			t.Errorf("%q: got %q, want %q", href, got, "x"+want)
		}
	}
}

// A link with blocks in it has its address after the last of its text.
func TestLinksWithBlocks(t *testing.T) {
	t.Parallel()
	page := &url.URL{Scheme: "https", Host: "a.example"}
	for src, want := range map[string]string{
		"<pre><a href=x>b\n </a>\n<a href=y>c</a></pre>":                 "b <https://a.example/x>||c <https://a.example/y>",
		"long text before <a href=x><p>block</p>c</a> after":             "long text before|block|c <https://a.example/x> after",
		"before <a href=x><p>block</p></a> after":                        "before|block <https://a.example/x>|after",
		"before <a href=x><p></p></a> after":                             "before|after",
		"before <a href=x> <svg></svg></a> after":                        "before after",
		"<pre>a <a href=x> b\n</a> c</pre>":                              "a  b <https://a.example/x>| c",
		"<a href=x><math><mfrac>1 2</mfrac></math></a>":                  "1 2 <https://a.example/x>",
		"<a href=x><math><mfrac><mn>1</mn><mn>2</mn></mfrac></math></a>": "1/2 <https://a.example/x>",
		"<pre><a href=x>b\n  </a>c</pre>":                                "b <https://a.example/x>|  c",
		"<a href=x><img alt=logo></a>":                                   "[image: logo] <https://a.example/x>",
	} {
		if got := strings.Join(HTMLText(src, page), "|"); got != want {
			t.Errorf("%s:\n got %q\nwant %q", src, got, want)
		}
	}
}

// Many links on one line do not take long.
func TestManyLinks(t *testing.T) {
	t.Parallel()
	start := time.Now()
	page := &url.URL{Scheme: "https", Host: "example.com"}
	for _, link := range []string{"<a href=c>x</a>", "<a href=c>x </a>", "<a href=c><p>x</p></a>"} {
		HTMLText(strings.Repeat(link, 50_000), page)
	}
	HTMLText("<pre>"+strings.Repeat(" ", 2_000_000)+strings.Repeat("<a href=c>x</a>", 100_000), page)
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %v", d)
	}
}

// Whatever the page is, the addresses change no line but by what they add.
func FuzzLinks(f *testing.F) {
	f.Add("<p>a <a href=/x>b</a> c<pre><a href=y>d\ne</a></pre><a href=z><div>f</div></a>")
	f.Add("<li><a href=x> <b>b </b></a>c<a href=#y>d</a><table><a href=e>f<tr><td>g")
	f.Fuzz(func(t *testing.T, src string) {
		plain := HTMLText(src, nil)
		links := HTMLText(src, &url.URL{Scheme: "https", Host: "example.com"})
		if len(plain) != len(links) {
			t.Fatalf("%q: %d lines, %d with links", src, len(plain), len(links))
		}
		for i := range plain {
			if len(links[i]) < len(plain[i]) || !strings.HasPrefix(links[i], plain[i]) && !strings.Contains(links[i], "<") {
				t.Errorf("%q: %q became %q", src, plain[i], links[i])
			}
		}
	})
}
