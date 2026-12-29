// SPDX-License-Identifier: Apache-2.0

package query

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// shape merges every value seen at one path.
type shape struct {
	count  int
	types  map[string]int
	fields map[string]*shape
	elem   *shape
	minLen int
	maxLen int
	nums   int
	minF   float64
	maxF   float64
	sample string
	texts  few
}

func newShape() *shape { return &shape{types: map[string]int{}, minLen: -1} }

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case string:
		return "string"
	case json.Number, int, float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

func (s *shape) add(v any) {
	s.count++
	s.types[typeName(v)]++
	switch x := v.(type) {
	case map[string]any:
		if s.fields == nil {
			s.fields = map[string]*shape{}
		}
		for k, it := range x {
			f := s.fields[k]
			if f == nil {
				f = newShape()
				s.fields[k] = f
			}
			f.add(it)
		}
	case []any:
		if s.minLen < 0 || len(x) < s.minLen {
			s.minLen = len(x)
		}
		s.maxLen = max(s.maxLen, len(x))
		if s.elem == nil {
			s.elem = newShape()
		}
		for _, it := range x {
			s.elem.add(it)
		}
	case string:
		s.texts.add(x)
		if s.sample == "" && x != "" {
			s.sample = strconv.Quote(core.ClipLine(x, 40))
		}
	case bool:
		if s.sample == "" {
			s.sample = strconv.FormatBool(x)
		}
	case json.Number, int, float64:
		f, _ := strconv.ParseFloat(fmt.Sprint(x), 64)
		if s.nums == 0 || f < s.minF {
			s.minF = f
		}
		if s.nums == 0 || f > s.maxF {
			s.maxF = f
		}
		s.nums++
	}
}

func (s *shape) typeList() string {
	names := make([]string, 0, len(s.types))
	for t := range s.types {
		names = append(names, t)
	}
	// Most frequent first; null last so "string|null" reads naturally.
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if (a == "null") != (b == "null") {
			return b == "null"
		}
		if s.types[a] != s.types[b] {
			return s.types[a] > s.types[b]
		}
		return a < b
	})
	return strings.Join(names, "|")
}

// describe renders the type of one path, e.g. `array[12] of object`.
func (s *shape) describe() string {
	t := s.typeList()
	var b strings.Builder
	b.WriteString(t)
	if s.types["array"] > 0 && s.elem != nil {
		b.Reset()
		lens := strconv.Itoa(s.maxLen)
		if s.minLen != s.maxLen {
			lens = strconv.Itoa(s.minLen) + ".." + lens
		}
		b.WriteString(strings.Replace(t, "array", "array["+lens+"]", 1))
		if s.elem.count > 0 {
			b.WriteString(" of " + s.elem.typeList())
		}
	}
	if s.types["object"] > 0 && len(s.types) == 1 {
		b.WriteString(", " + plural(len(s.fields), "key"))
	}
	switch {
	case s.nums > 0 && s.minF == s.maxF:
		b.WriteString(" " + fmtNum(s.minF))
	case s.nums > 0:
		b.WriteString(" " + fmtNum(s.minF) + ".." + fmtNum(s.maxF))
	case s.onlyTexts() && s.texts.all() != nil:
		vals := s.texts.all()
		if len(vals) == 1 && s.types["null"] == 0 {
			b.WriteString(", always ")
		} else {
			b.WriteString(", one of ")
		}
		for i, v := range vals {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Quote(v))
		}
	case s.sample != "":
		b.WriteString(" " + s.sample)
	}
	return b.String()
}

// onlyTexts reports whether every value is a string or null.
func (s *shape) onlyTexts() bool {
	return s.types["string"] > 0 && s.types["string"]+s.types["null"] == s.count
}

var identKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func childPath(parent, key string) string {
	seg := key
	if !identKey.MatchString(key) {
		seg = strconv.Quote(key)
	}
	if parent == "." {
		return "." + seg
	}
	return parent + "." + seg
}

func elemPath(parent string) string {
	if parent == "." {
		return ".[]"
	}
	return parent + "[]"
}

// lines walks the merged shape depth-first.
func (s *shape) lines(path string, parentCount int, out *[]string) {
	l := path + ": " + s.describe()
	if parentCount > 0 && s.count < parentCount {
		l += fmt.Sprintf(" (in %d of %d)", s.count, parentCount)
	}
	*out = append(*out, l)
	if len(s.fields) > 0 {
		keys := make([]string, 0, len(s.fields))
		for k := range s.fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s.fields[k].lines(childPath(path, k), s.types["object"], out)
		}
	}
	if s.elem != nil && s.elem.count > 0 && (len(s.elem.fields) > 0 || s.elem.elem != nil) {
		s.elem.lines(elemPath(path), 0, out)
	}
}

func outline(in *core.Input, name string, d *doc) *core.Result {
	root := newShape()
	for _, v := range d.values {
		root.add(v)
	}
	head := fmt.Sprintf("%s: %s, %s", name, d.format, fsx.HumanSize(d.size))
	if n := len(d.values); n > 1 {
		unit := "values"
		if d.format == "YAML" {
			unit = "documents"
		}
		head += fmt.Sprintf(", %d %s (merged below)", n, unit)
	}
	var body []string
	root.lines(".", 0, &body)
	return paged(in, head, body, map[string]any{"format": d.format, "values": len(d.values), "outline": body})
}

func paged(in *core.Input, head string, body []string, data map[string]any) *core.Result {
	start, end := in.Window(len(body))
	_, cuts := data["outline"]
	cuts = cuts && !in.WholeLists()
	if in.JSON && !cuts { // the data is all there
		start, end = 0, len(body)
	}
	res := &core.Result{Lines: append([]string{head}, body[start:end]...), Data: data}
	res.Page = core.OffsetPage("lines", start, end, len(body), 1)
	if cuts {
		data["outline"] = body[start:end]
		res.Page.Items = "outline"
	}
	return res
}

func sepName(r rune) string {
	switch r {
	case '\t':
		return "tab"
	case ',':
		return `","`
	}
	return strconv.Quote(string(r))
}

func csvSummary(in *core.Input, name string, d *doc) *core.Result {
	info := d.csv
	head := fmt.Sprintf("%s: CSV, %s, %d rows, %d columns, sep %s", name, fsx.HumanSize(d.size), info.rows, len(info.cols), sepName(info.sep))
	if info.ragged > 0 {
		head += fmt.Sprintf(", %s with a different field count", plural(info.ragged, "row"))
	}
	table := [][]string{{"column", "type", "empty", "distinct", "values"}}
	for _, c := range info.cols {
		vals := ""
		switch {
		case c.Min != "" && c.Min == c.Max:
			vals = c.Min
		case c.Min != "":
			vals = c.Min + " .. " + c.Max
		default:
			q := make([]string, len(c.Samples))
			for i, s := range c.Samples {
				q[i] = strconv.Quote(core.ClipLine(s, 30))
				if c.Type == "bool" {
					q[i] = strings.ToLower(strings.TrimSpace(s))
				}
			}
			vals = strings.Join(q, ", ")
		}
		distinct := strconv.Itoa(c.Distinct)
		if c.Distinct > maxDistinct {
			distinct = ">" + strconv.Itoa(maxDistinct)
		}
		table = append(table, []string{c.Name, c.Type, strconv.Itoa(c.Empty), distinct, vals})
	}
	body := align(table)
	if len(info.head) > 0 {
		body = append(body, fmt.Sprintf("first %d rows:", len(info.head)))
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		w.Comma = info.sep
		_ = w.Write(d.columns)
		_ = w.WriteAll(info.head)
		body = append(body, strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")...)
	}
	return paged(in, head, body, map[string]any{"rows": info.rows, "columns": info.cols, "sep": string(info.sep), "ragged": info.ragged})
}

// align pads columns with two spaces; the last column is not padded.
func align(rows [][]string) []string {
	var width []int
	for _, r := range rows {
		for i, c := range r {
			if i >= len(width) {
				width = append(width, 0)
			}
			width[i] = max(width[i], len([]rune(c)))
		}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		var b strings.Builder
		for j, c := range r {
			if j == len(r)-1 {
				b.WriteString(c)
				break
			}
			b.WriteString(c)
			b.WriteString(strings.Repeat(" ", width[j]-len([]rune(c))+2))
		}
		out[i] = strings.TrimRight(b.String(), " ")
	}
	return out
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

// fmtNum prints a number without exponent unless it is huge or tiny.
func fmtNum(f float64) string {
	if a := math.Abs(f); a != 0 && (a >= 1e15 || a < 1e-6) {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
