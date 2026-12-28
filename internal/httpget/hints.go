// SPDX-License-Identifier: Apache-2.0

package httpget

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// textNote is what an agent has to know about the text of a page that it cannot
// see there, or "": that it is not the page it asked for, that there is none, or
// that something is left out.
func textNote(r *response, src string, lines []string) string {
	if note := botCheck(r, src, lines); note != "" { // also with an empty body
		return note
	}
	if strings.TrimSpace(src) == "" {
		return ""
	}
	if note := noText(src, lines); note != "" {
		return note
	}
	return bareNumbers(lines)
}

// botCheck is the note for a page that stands in for the one asked for until a
// browser has solved a task.
func botCheck(r *response, src string, lines []string) string {
	const next = "; kx cannot pass it, so try another source"
	// Cloudflare and AWS WAF say so in a header.
	if r.header.Get("Cf-Mitigated") == "challenge" || r.header.Get("X-Amzn-Waf-Action") != "" {
		return "bot check instead of the page" + next
	}
	// Others are known by their status, next to no text, and a script that deals
	// with a challenge. An error page may have such a script for its search form.
	const mostLines = 4 // with the title
	switch r.status {
	case http.StatusAccepted, http.StatusNonAuthoritativeInfo, http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
	default:
		return ""
	}
	if len(lines) > mostLines {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil || !hasScript(doc, "challenge", "captcha") {
		return ""
	}
	return "probably a bot check instead of the page" + next + " (--html shows the source)"
}

// hasScript says whether a script of n has one of the words in it or in its
// address.
func hasScript(n *html.Node, words ...string) bool {
	if n.Type == html.ElementNode && n.DataAtom == atom.Script {
		s := attr(n, "src")
		if n.FirstChild != nil {
			s += " " + n.FirstChild.Data
		}
		s = strings.ToLower(s)
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasScript(c, words...) {
			return true
		}
	}
	return false
}

// noText is the note for a page that has no text but its title, or "".
func noText(src string, lines []string) string {
	if len(lines) > 1 || len(lines) == 1 && !strings.HasPrefix(lines[0], "title: ") {
		return ""
	}
	why := ""
	if doc, err := html.Parse(strings.NewReader(src)); err == nil && findNode(doc, atom.Script) != nil {
		why = "; a script probably draws the page, so try another source"
	}
	return "no readable text in the page" + why + " (--html shows the source)"
}

var bareNumber = regexp.MustCompile(`^[-+−–—0-9.,/()%~ ]*[0-9][-+−–—0-9.,/()%~ ]*$`)

// bareNumbers is the note for a page whose style sheet draws the labels of its
// numbers, or "". On such a page a quarter of the lines or more are nothing but a
// number; on others hardly one in 50, as the cells of a table are on one line.
// Lists do not count, nor do numbers that count up, as those of the lines of code.
func bareNumbers(lines []string) string {
	n, last := 0, -1
	for _, l := range lines {
		v, err := strconv.Atoi(strings.TrimSpace(l)) // line numbers may be padded
		if err != nil {
			v = -1
		}
		if !strings.HasPrefix(l, "- ") && bareNumber.MatchString(l) && (v <= 0 || last < 0 || v != last+1) {
			n++
		}
		last = v
	}
	if n < 40 || n < len(lines)/4 {
		return ""
	}
	return "many lines are a number alone: the style sheet may draw their labels; --html shows the class names"
}
