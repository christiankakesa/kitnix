// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Result is what a command returns. Commands bound their own output using
// Input.Window and describe the window in Page; the renderer adds the
// truncation notice and enforces the line-length and byte caps.
type Result struct {
	Lines  []string // body
	Footer []string // summary lines, always shown after the body
	Notes  []string // what to know about the result, after the footer; with --json, too
	Data   any      // any-ok: payload for --json, of any shape; if nil, Lines are used
	Exit   int      // ExitOK, ExitNoMatch, or a failure code when there is still output to show
	Page   *Page    // nil when the output is complete by nature
	Width  int      // characters shown per line; 0 = MaxLineRunes
	// Truncated says that what the caller gets leaves out a part, where neither
	// Page nor Partial tells: Lines, or Data with --json. That can differ. It ends
	// up in Outcome.Cut, and --json starts with it.
	Truncated bool
	// Partial says why Data is not all there is, when nothing in Data does.
	// kx.Data in kx eval returns it as an error, with the data.
	Partial string
}

// Page describes which part of a larger output is shown.
type Page struct {
	Unit  string            // "lines", "matches", "entries", …
	Start int               // 0-based, inclusive
	End   int               // 0-based, exclusive
	Total int               // total items available
	Next  map[string]string // flag overrides that fetch the next part
	// PerLine marks a body of Header lines followed by exactly one line per
	// item, paged by --offset. When the byte cap cuts such a body, the page
	// ends at the last line shown, so following next: skips nothing.
	PerLine bool
	Header  int
	// Items names the array in Data holding one element per item. When the
	// JSON byte cap shortens it, the page ends at the last element kept. A
	// dot goes one level down: "results.lines".
	Items string
	// LineEnds gives, for a body with several lines per item, how many of its
	// lines are shown when an item is complete. It does for such a body what
	// PerLine does.
	LineEnds []int
}

// upTo is the page if only that many lines of the body are shown, or nil if it
// cannot be told, or if not even one item is complete.
func (p *Page) upTo(lines int) *Page {
	if p == nil || p.Next["offset"] == "" {
		return nil
	}
	n := 0
	switch {
	case p.PerLine:
		n = lines - p.Header
	default:
		n = sort.SearchInts(p.LineEnds, lines+1)
	}
	if n <= 0 {
		return nil
	}
	return p.endAt(p.Start + n)
}

// endAt is the page with another end, and the next: for it.
func (p *Page) endAt(end int) *Page {
	shown := *p
	shown.End = end
	shown.Next = maps.Clone(p.Next)
	shown.Next["offset"] = strconv.Itoa(end)
	return &shown
}

// OffsetPage is a one-line-per-item page continued with --offset.
func OffsetPage(unit string, start, end, total, header int) *Page {
	return &Page{Unit: unit, Start: start, End: end, Total: total, PerLine: true, Header: header,
		Next: map[string]string{"offset": strconv.Itoa(end)}}
}

// More reports whether items remain after this page.
func (p *Page) More() bool { return p != nil && p.End < p.Total }

// Render formats a successful result for the given input.
func Render(in *Input, r *Result) Outcome {
	if in.JSON {
		return renderJSON(in, r)
	}
	o := Outcome{Code: r.Exit, Cut: r.incomplete()}
	width := r.width()
	var b strings.Builder
	cut := 0
	for i, l := range r.Lines {
		l = ClipLine(l, width)
		first := 1 // there may be a header
		if r.Page != nil && (r.Page.PerLine || r.Page.Header > 1) {
			first = r.Page.Header
		}
		if b.Len()+len(l)+1 > MaxBytes && i <= first {
			// The first line, after a header, is too long alone: show its
			// start, or a next: call would show nothing again.
			l = clipBytes(r.Lines[i], MaxBytes-b.Len()-1)
			o.Cut = true
		}
		if b.Len()+len(l)+1 > MaxBytes {
			cut = len(r.Lines) - i
			break
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	page := r.Page
	if shown := page.upTo(len(r.Lines) - cut); cut > 0 && shown != nil {
		page, cut, o.Cut = shown, 0, true
		fmt.Fprintf(&b, "… output cut at %d KiB\n", MaxBytes/1024)
	}
	if cut > 0 {
		o.Cut = true
		total := ""
		if page != nil {
			// Where the cut falls in items is unknown, and a next: computed
			// from the uncut page would skip some: give the total instead.
			total = fmt.Sprintf("; %d %s in all", page.Total, page.Unit)
			page = nil
		}
		fmt.Fprintf(&b, "… output cut at %d KiB, %d more lines%s. next: lower --limit or narrow the request\n", MaxBytes/1024, cut, total)
	}
	for _, l := range slices.Concat(r.Footer, r.Notes, pastEnd(in, r.Page)) {
		b.WriteString(ClipLine(l, max(width, MaxLineRunes))) // a narrow --width must not cut a hint
		b.WriteByte('\n')
	}
	if page.More() {
		b.WriteString(truncationLine(in, page))
		b.WriteByte('\n')
		o.Cut, o.Next = true, in.nextPage(page)
	}
	o.Stdout = b.String()
	return o
}

// incomplete reports whether the command left something out, before the
// renderer shortens anything.
func (r *Result) incomplete() bool {
	return r.Truncated || r.Partial != "" || r.Page.More()
}

// pastEnd is the note for a page that starts after the last item, which else
// reads as an empty result. Total may be less than the command found, as with
// --max-per-file in search: it is what the pages show. Not for a script: it can
// read pages until one is empty. Without any item the command says so itself.
func pastEnd(in *Input, p *Page) []string {
	if p == nil || in.Offset <= 0 || p.Total == 0 || p.Start < p.Total || in.Mode == ModeScript {
		return nil
	}
	return []string{fmt.Sprintf("--offset %d is past the end; %s to show: %d", in.Offset, p.Unit, p.Total)}
}

// nextCall is the call for the next page. Without the same text in its standard
// input, it would find nothing there and say so, which reads as the end.
func (in *Input) nextCall(p *Page) string {
	call := in.Invocation(p.Next)
	if in.Piped {
		return "pipe the same text again to " + call
	}
	return call
}

// nextPage is nextCall as data. It is nil if there is no such call, or if it
// needs the same standard input again.
func (in *Input) nextPage(p *Page) *Call {
	if p.Next == nil || in.Piped {
		return nil
	}
	c := in.call(p.Next)
	return &c
}

func (r *Result) width() int {
	if r.Width > 0 {
		return r.Width
	}
	return MaxLineRunes
}

func truncationLine(in *Input, p *Page) string {
	s := fmt.Sprintf("… truncated: %s %d-%d of %d shown.", p.Unit, p.Start+1, p.End, p.Total)
	if p.Next != nil {
		s += " next: " + in.nextCall(p)
	}
	return s
}

type jsonPage struct {
	Unit  string `json:"unit"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Total int    `json:"total"`
	Next  string `json:"next,omitempty"`
}

type jsonOK struct {
	OK bool `json:"ok"`
	// Truncated comes before the data: a reader who takes only a part of Data
	// may never see Page and Notes, which are after it.
	Truncated bool      `json:"truncated,omitempty"`
	Exit      int       `json:"exit,omitempty"` // non-zero: no result (1) or a result with a failure (HTTP >= 400, partial query)
	Data      any       `json:"data"`
	Page      *jsonPage `json:"page,omitempty"`
	Notes     []string  `json:"notes,omitempty"`
	// Partial is for kx.Data only: Notes says it in other modes.
	Partial string `json:"partial,omitempty"`
}

func renderJSON(in *Input, r *Result) Outcome {
	// The 64 KiB bound protects an agent's context. A script (kx.Data in
	// kx eval) gets the whole payload: what it prints is capped anyway.
	data, cut := r.Data, ""
	if _, err := json.Marshal(data); err != nil {
		data = finite(data)
	}
	if in.Mode != ModeScript {
		data, cut = boundJSON(data, r.width())
	}
	out := jsonOK{OK: true, Truncated: r.incomplete() || cut != "", Exit: r.Exit, Data: data}
	var next *Call
	if in.Whole {
		out.Partial = r.Partial
	}
	if cut != "" {
		out.Notes = append(out.Notes, fmt.Sprintf("output cut at %d KiB: %s shortened. next: lower --limit or narrow the request", MaxJSONBytes/1024, cut))
	}
	if out.Data == nil {
		out.Data = map[string]any{"lines": nonNil(r.Lines)}
		out.Notes = append(out.Notes, r.Footer...)
	} else if r.Exit > ExitNoMatch {
		// The footer explains the failure (e.g. a query error after N results).
		out.Notes = append(out.Notes, r.Footer...)
	}
	if r.Partial != "" && !in.Whole && r.Exit <= ExitNoMatch { // else the footer has it
		out.Notes = append(out.Notes, r.Partial)
	}
	out.Notes = append(out.Notes, r.Notes...)
	out.Notes = append(out.Notes, pastEnd(in, r.Page)...)
	if r.Page != nil {
		page := r.Page
		if cut != "" {
			if n, ok := itemsKept(data, page.Items); ok && page.Next["offset"] != "" {
				page = page.endAt(page.Start + n)
			} else {
				shown := *page
				shown.Next = nil
				page = &shown
			}
		}
		jp := &jsonPage{Unit: page.Unit, Start: page.Start, End: page.End, Total: page.Total}
		if page.More() && page.Next != nil {
			jp.Next = in.nextCall(page)
			next = in.nextPage(page)
		}
		out.Page = jp
	}
	return Outcome{Stdout: marshal(out), Code: r.Exit, Cut: out.Truncated, Next: next}
}

// itemsKept returns the length of the array key in the (bounded) data.
func itemsKept(data any, key string) (int, bool) {
	if key == "" {
		return 0, false
	}
	for _, k := range strings.Split(key, ".") {
		m, ok := data.(map[string]any)
		if !ok {
			return 0, false
		}
		data = m[k]
	}
	l, ok := data.([]any)
	return len(l), ok
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func marshal(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return `{"ok":false,"error":{"code":10,"kind":"internal","message":"cannot encode JSON output"}}` + "\n"
	}
	return buf.String()
}

// RenderError formats an error. In JSON mode it is a JSON object (meant for
// stdout); otherwise two lines "error: …" and "next: …" (meant for stderr).
func RenderError(jsonOut bool, err error) string {
	e := AsError(err)
	if jsonOut {
		type jerr struct {
			Code    int    `json:"code"`
			Kind    string `json:"kind"`
			Message string `json:"message"`
			Next    string `json:"next,omitempty"`
		}
		return marshal(struct {
			OK    bool `json:"ok"`
			Error jerr `json:"error"`
		}{false, jerr{e.Code, e.Kind(), e.Msg, e.Next}})
	}
	s := "error: " + e.Msg + "\n"
	if e.Next != "" {
		s += "next: " + e.Next + "\n"
	}
	return s
}

// finite replaces the numbers that JSON does not have as jq does: infinity by
// the largest number, NaN by null.
func finite(v any) any {
	switch t := v.(type) {
	case float64:
		switch {
		case math.IsNaN(t):
			return nil
		case math.IsInf(t, 0):
			return math.Copysign(math.MaxFloat64, t)
		}
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = finite(t[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k := range t {
			out[k] = finite(t[k])
		}
		return out
	}
	return v
}

// clipBytes shortens s to at most n bytes, the note about it included.
func clipBytes(s string, n int) string {
	const note = 40 // bytes, at most
	cut := max(0, min(n-note, len(s)))
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("…(+%d chars)", utf8.RuneCountInString(s[cut:]))
}

// Clipped reports whether a line is long enough to be shortened to width
// runes. A line up to a tenth longer is shown whole: cutting a few characters
// saves nothing, as the marker is about as long, and loses the end.
func Clipped(s string, width int) bool {
	most := width + width/10
	return len(s) > most && utf8.RuneCountInString(s) > most
}

// ClipLine shortens a line that is too long (see Clipped) to width runes,
// saying how much was cut.
func ClipLine(s string, width int) string {
	if !Clipped(s, width) {
		return s
	}
	n := 0
	for i := range s {
		if n == width {
			return s[:i] + fmt.Sprintf("…(+%d chars)", utf8.RuneCountInString(s[i:]))
		}
		n++
	}
	return s
}

// ClipAround shortens a long line to about max runes, keeping the byte range
// [from,to) visible (used to keep a search match in view).
func ClipAround(s string, from, to, width int) string {
	if !Clipped(s, width) {
		return s
	}
	runes := []rune(s)
	rf := utf8.RuneCountInString(s[:min(from, len(s))])
	rt := utf8.RuneCountInString(s[:min(to, len(s))])
	span := rt - rf
	start := rf - (width-span)/3
	if start < 0 {
		start = 0
	}
	end := start + width
	if end > len(runes) {
		end = len(runes)
		start = max(0, end-width)
	}
	var b strings.Builder
	if start > 0 {
		fmt.Fprintf(&b, "(%d chars)…", start)
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		fmt.Fprintf(&b, "…(+%d chars)", len(runes)-end)
	}
	return b.String()
}

// MaxJSONBytes caps one --json output. It is larger than MaxBytes because JSON
// spends bytes on quotes, keys and escapes.
const MaxJSONBytes = 64 * 1024

// minObject is the size up to which the keys of an object are taken for its
// structure, not for data that can be shortened.
const minObject = 16

// boundJSON applies the output rules to a JSON payload: strings too long for
// width are clipped, and if the encoding still exceeds MaxJSONBytes the
// largest arrays are shortened, and objects with many keys. It says what was
// shortened. Object keys come out sorted.
func boundJSON(v any, width int) (any, string) {
	if v == nil {
		return nil, ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return v, ""
	}
	var g any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&g); err != nil {
		return v, ""
	}
	g = clipStrings(g, width)
	cut := ""
	note := func(object bool) {
		if object || cut == "arrays and objects" {
			cut = "arrays and objects"
		} else {
			cut = "arrays"
		}
	}
	for range 20 {
		size := len(marshal(g))
		if size <= MaxJSONBytes {
			return g, cut
		}
		n, object := longest(g)
		if n <= 1 {
			break
		}
		keep := min(max(1, n*MaxJSONBytes*9/(size*10)), n-1)
		if object {
			keep = max(keep, minObject)
		}
		done := false
		g = truncateFirst(g, n, keep, object, &done)
		note(object)
	}
	// Many small ones: shorten them all, more and more.
	for most := 64; most > 0 && len(marshal(g)) > MaxJSONBytes; most /= 2 {
		m, isObject := g.(map[string]any)
		if !isObject {
			g = shorten(g, most, max(most, minObject), note)
			continue
		}
		for k := range m { // the keys of the payload itself stay
			m[k] = shorten(m[k], most, max(most, minObject), note)
		}
	}
	// Deep trees of small objects: cut the objects, too.
	for most := minObject / 2; most > 0 && len(marshal(g)) > MaxJSONBytes; most /= 2 {
		g = shorten(g, most, most, note)
	}
	if b := marshal(g); len(b) > MaxJSONBytes { // such as a key without an end
		return clipBytes(b, MaxJSONBytes/4), "the data, given as text,"
	}
	return g, cut
}

// shorten cuts every array to most items and every object to keep keys.
func shorten(v any, most, keep int, note func(object bool)) any {
	switch t := v.(type) {
	case []any:
		if len(t) > most {
			t = t[:most]
			note(false)
		}
		for i := range t {
			t[i] = shorten(t[i], most, keep, note)
		}
		return t
	case map[string]any:
		if len(t) > keep {
			t = firstKeys(t, keep)
			note(true)
		}
		for k := range t {
			t[k] = shorten(t[k], most, keep, note)
		}
		return t
	}
	return v
}

func firstKeys(m map[string]any, n int) map[string]any {
	out := make(map[string]any, n)
	for _, k := range slices.Sorted(maps.Keys(m))[:n] {
		out[k] = m[k]
	}
	return out
}

func clipStrings(v any, width int) any {
	switch t := v.(type) {
	case string:
		return ClipLine(t, width)
	case []any:
		for i := range t {
			t[i] = clipStrings(t[i], width)
		}
	case map[string]any:
		for k := range t {
			t[k] = clipStrings(t[k], width)
		}
	}
	return v
}

// longest is the length of the longest array in v, or of the longest object
// with data for keys if that is longer.
func longest(v any) (n int, object bool) {
	more := func(e any) {
		if m, o := longest(e); m > n {
			n, object = m, o
		}
	}
	switch t := v.(type) {
	case []any:
		n = len(t)
		for _, e := range t {
			more(e)
		}
	case map[string]any:
		if len(t) > minObject {
			n, object = len(t), true
		}
		for _, k := range slices.Sorted(maps.Keys(t)) {
			more(t[k])
		}
	}
	return n, object
}

// truncateFirst shortens to keep elements the first array, or object, of
// length n (in key order).
func truncateFirst(v any, n, keep int, object bool, done *bool) any {
	switch t := v.(type) {
	case []any:
		if !*done && !object && len(t) == n {
			*done = true
			t = t[:keep]
		}
		for i := range t {
			t[i] = truncateFirst(t[i], n, keep, object, done)
		}
		return t
	case map[string]any:
		if !*done && object && len(t) == n {
			*done = true
			t = firstKeys(t, keep)
		}
		for _, k := range slices.Sorted(maps.Keys(t)) {
			t[k] = truncateFirst(t[k], n, keep, object, done)
		}
		return t
	}
	return v
}
