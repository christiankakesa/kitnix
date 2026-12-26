// SPDX-License-Identifier: Apache-2.0

package query

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/christiankakesa/kitnix/internal/core"
)

// decodeJSON reads one JSON value, or a stream of them (JSON lines).
func decodeJSON(_ *core.Input, data []byte, name string) (*doc, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	d := &doc{format: "JSON"}
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			off := dec.InputOffset()
			var se *json.SyntaxError
			if errors.As(err, &se) {
				off = se.Offset
			}
			return nil, invalid(name, "JSON", data, off, err)
		}
		d.values = append(d.values, v)
	}
	if len(d.values) == 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s holds no JSON value", name)
	}
	return d, nil
}

func invalid(name, format string, data []byte, off int64, err error) error {
	off = min(max(off, 0), int64(len(data)))
	line := bytes.Count(data[:off], []byte("\n")) + 1
	col := int(off) - (bytes.LastIndexByte(data[:off], '\n') + 1) + 1
	next := ""
	if name != "-" {
		next = fmt.Sprintf("see the spot: kx read %s --lines %d:%d", core.Quote(name), max(line-2, 1), line+2)
	}
	return core.Errf(core.ExitPrecondition, next, "%s is not valid %s at line %d, column %d: %v", name, format, line, col, err)
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// decodeYAML reads every document of a YAML stream.
func decodeYAML(_ *core.Input, data []byte, name string) (*doc, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	d := &doc{format: "YAML"}
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			next := ""
			if m := yamlLine.FindStringSubmatch(err.Error()); m != nil && name != "-" {
				n, _ := strconv.Atoi(m[1])
				next = fmt.Sprintf("see the spot: kx read %s --lines %d:%d", core.Quote(name), max(n-2, 1), n+2)
			}
			msg := strings.TrimPrefix(err.Error(), "yaml: ")
			return nil, core.Errf(core.ExitPrecondition, next, "%s is not valid YAML: %s", name, msg)
		}
		d.values = append(d.values, normalize(v))
	}
	if len(d.values) == 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s holds no YAML document", name)
	}
	return d, nil
}

// csvInfo is what the CSV summary shows.
type csvInfo struct {
	sep    rune
	rows   int
	ragged int
	cols   []*column
	head   [][]string // first rows, for the preview
}

type column struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // int, float, bool, string, empty
	Empty    int      `json:"empty"`
	Distinct int      `json:"distinct"` // capped at maxDistinct+1
	Min      string   `json:"min,omitempty"`
	Max      string   `json:"max,omitempty"`
	Samples  []string `json:"samples,omitempty"`

	isInt, isFloat, isBool bool
	minF, maxF             float64
	nums                   int
	seen                   map[string]bool
	texts                  few
}

const maxDistinct = 10_000

var (
	jsonInt   = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
	jsonFloat = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

// isTSV reports whether a file is separated by tabs, by its name.
func isTSV(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".tsv" || ext == ".tab"
}

// hasTabs reports whether tabs separate the header and the first row, if any.
func hasTabs(data []byte) bool {
	header, rest, _ := bytes.Cut(data, []byte("\n"))
	if countSep(header, '\t') == 0 {
		return false
	}
	for row := range bytes.Lines(rest) {
		if len(bytes.TrimSpace(row)) > 0 {
			return countSep(row, '\t') > 0
		}
	}
	return true
}

func detectSep(data []byte) rune {
	first, _, _ := bytes.Cut(data, []byte("\n"))
	best, bestN := ',', 0
	for _, c := range []rune{',', '\t', ';', '|'} {
		if n := countSep(first, c); n > bestN {
			best, bestN = c, n
		}
	}
	return best
}

// countSep counts a separator in a line, outside quotes.
func countSep(line []byte, sep rune) int {
	n := 0
	inQuote := false
	for _, r := range string(line) {
		switch {
		case r == '"':
			inQuote = !inQuote
		case r == sep && !inQuote:
			n++
		}
	}
	return n
}

func parseSep(s string) (rune, error) {
	switch strings.ToLower(s) {
	case "tab", `\t`:
		return '\t', nil
	case "comma":
		return ',', nil
	case "semicolon":
		return ';', nil
	case "pipe":
		return '|', nil
	}
	r := []rune(s)
	if len(r) != 1 || r[0] == '"' || r[0] == '\n' || r[0] == '\r' {
		return 0, core.UsageErr(`use one character, e.g. --sep ';' or --sep tab`, "bad --sep %q", s)
	}
	return r[0], nil
}

// decodeCSV reads a table as the flags of kx csv say.
func decodeCSV(in *core.Input, data []byte, name string) (*doc, error) {
	var sep rune
	if s := in.String("sep"); s != "" {
		var err error
		if sep, err = parseSep(s); err != nil {
			return nil, err
		}
	}
	return readCSV(data, name, sep, in.Bool("no-header"))
}

// readCSV reads the whole table and types each column. Without a separator (0)
// it detects one.
func readCSV(data []byte, name string, sep rune, noHeader bool) (*doc, error) {
	if sep == 0 {
		sep = detectSep(data)
		if isTSV(name) && hasTabs(data) {
			sep = '\t' // whatever else its header holds
		}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = false
	records, err := r.ReadAll()
	if err != nil {
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			return nil, core.Errf(core.ExitPrecondition, fmt.Sprintf("see the spot: kx read %s --lines %d:%d", core.Quote(name), max(pe.Line-2, 1), pe.Line+2),
				"%s is not valid CSV at line %d: %v", name, pe.Line, pe.Err)
		}
		return nil, core.Errf(core.ExitPrecondition, "", "%s is not valid CSV: %v", name, err)
	}
	info := &csvInfo{sep: sep}
	var names []string
	if !noHeader && len(records) > 0 {
		names = records[0]
		records = records[1:]
	}
	declared := len(names)
	width := declared
	for _, rec := range records {
		width = max(width, len(rec))
	}
	// Columns past the header have no name yet. They get one together with the
	// others: a file can have a column that is called c3.
	header := uniqueNames(append(names, make([]string, width-declared)...))
	for _, h := range header {
		info.cols = append(info.cols, &column{Name: h, isInt: true, isFloat: true, isBool: true, seen: map[string]bool{}})
	}
	info.rows = len(records)
	for i, rec := range records {
		if declared > 0 && len(rec) != declared {
			info.ragged++
		}
		if i < 5 {
			info.head = append(info.head, rec)
		}
		for j, cellText := range rec {
			info.cols[j].observe(cellText)
		}
		for j := len(rec); j < width; j++ {
			info.cols[j].Empty++
		}
	}
	for _, c := range info.cols {
		c.settle()
	}
	rows := make([]any, len(records))
	for i, rec := range records {
		obj := make(map[string]any, width)
		for j, c := range info.cols {
			txt := ""
			if j < len(rec) {
				txt = rec[j]
			}
			obj[c.Name] = c.value(txt)
		}
		rows[i] = obj
	}
	return &doc{format: "CSV", values: []any{rows}, columns: header, csv: info}, nil
}

// uniqueNames gives every column a name of its own. The first of several equal
// names stays; the others, and columns without one, get a name no column has.
func uniqueNames(h []string) []string {
	out := make([]string, len(h))
	taken := map[string]bool{}
	for i, n := range h {
		out[i] = strings.TrimSpace(n)
		taken[out[i]] = true
	}
	unused := func(n string, k int) string {
		name := n + "_" + strconv.Itoa(k)
		for ; taken[name]; name = n + "_" + strconv.Itoa(k) {
			k++
		}
		taken[name] = true
		return name
	}
	count := map[string]int{}
	for i, n := range out {
		if n == "" {
			n = "c" + strconv.Itoa(i+1)
			if taken[n] {
				n = unused(n, 2)
			}
			taken[n] = true
			out[i] = n
			continue
		}
		if count[n]++; count[n] > 1 {
			out[i] = unused(n, count[n])
		}
	}
	return out
}

func (c *column) observe(s string) {
	t := strings.TrimSpace(s)
	if t == "" {
		c.Empty++
		return
	}
	c.texts.add(s)
	if len(c.seen) <= maxDistinct && !c.seen[s] {
		c.seen[s] = true
		if len(c.Samples) < 3 {
			c.Samples = append(c.Samples, s)
		}
	}
	if c.isInt && !jsonInt.MatchString(t) {
		c.isInt = false
	}
	if c.isFloat {
		if !jsonFloat.MatchString(t) {
			c.isFloat = false
		} else if f, err := strconv.ParseFloat(t, 64); err == nil {
			if c.nums == 0 || f < c.minF {
				c.minF = f
			}
			if c.nums == 0 || f > c.maxF {
				c.maxF = f
			}
			c.nums++
		}
	}
	if c.isBool {
		switch strings.ToLower(t) {
		case "true", "false":
		default:
			c.isBool = false
		}
	}
}

func (c *column) settle() {
	c.Distinct = len(c.seen)
	switch {
	case c.Distinct == 0:
		c.Type = "empty"
	case c.isInt:
		c.Type = "int"
	case c.isFloat:
		c.Type = "float"
	case c.isBool:
		c.Type = "bool"
	default:
		c.Type = "string"
		if all := c.texts.all(); all != nil {
			c.Samples = all
		}
	}
	if c.Type == "int" || c.Type == "float" {
		c.Min = fmtNum(c.minF)
		c.Max = fmtNum(c.maxF)
		c.Samples = nil
	}
	c.seen = nil
}

// value converts one cell to a jq value according to the column type.
func (c *column) value(s string) any {
	t := strings.TrimSpace(s)
	switch c.Type {
	case "int", "float":
		if t == "" {
			return nil
		}
		return json.Number(t)
	case "bool":
		if t == "" {
			return nil
		}
		return strings.EqualFold(t, "true")
	case "empty":
		return nil
	}
	return s
}
