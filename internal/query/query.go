// SPDX-License-Identifier: Apache-2.0

// Package query implements `kx json`, `kx yaml` and `kx csv`: a structure
// outline of a data file, or the results of a jq query on it (gojq).
//
// Every format becomes the same jq values, so one query language covers all
// three: a CSV file is an array of objects keyed by its header.
package query

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itchyny/gojq"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Limits.
const (
	MaxInput   = 256 << 20 // bytes read from one file or stdin
	MaxResults = 100_000   // jq results counted before giving up
)

func commonFlags() []core.Flag {
	return []core.Flag{
		{Name: "raw", Short: "r", Kind: core.Bool, Usage: "print strings without quotes"},
		{Name: "csv", Kind: core.Bool, Usage: "print object results as CSV rows with a header"},
		{Name: "arg", Kind: core.Strings, Usage: "name=value: bind $name to a string; repeatable"},
		{Name: "with", Kind: core.Strings, Usage: "name=file: bind $name to a JSON or YAML value, or to CSV rows; repeatable"},
		{Name: "width", Kind: core.Int, Default: "300", Usage: "characters shown per line; longer results take several lines"},
		{Name: "timeout", Short: "t", Kind: core.Duration, Default: "30s", Usage: "stop the query after this long"},
	}
}

// JSONCommand returns `kx json`.
func JSONCommand() *core.Command {
	return &core.Command{
		Name:    "json",
		Summary: "outline a JSON file, or run a jq query on it",
		Args: []core.Arg{
			{Name: "file", Usage: "JSON or JSON-lines file, - for stdin", Required: true},
			{Name: "query", Usage: "jq expression; omit for a structure outline"},
		},
		Flags: append([]core.Flag{
			{Name: "slurp", Short: "s", Kind: core.Bool, Usage: "read all values into one array"},
		}, commonFlags()...),
		Examples: []string{"kx json package.json", "kx json data.json '.items[] | select(.size > 10) | .name' -r",
			"kx json cart.json --with p=prices.csv '($p | map({(.sku): .price}) | add) as $price | .items[] | $price[.sku]'"},
		Access: access,
		Run:    func(ctx context.Context, in *core.Input) (*core.Result, error) { return run(ctx, in, decodeJSON) },
	}
}

// YAMLCommand returns `kx yaml`.
func YAMLCommand() *core.Command {
	return &core.Command{
		Name:    "yaml",
		Summary: "outline a YAML file, or run a jq query on it",
		Args: []core.Arg{
			{Name: "file", Usage: "YAML file (several documents allowed), - for stdin", Required: true},
			{Name: "query", Usage: "jq expression; omit for a structure outline"},
		},
		Flags: append([]core.Flag{
			{Name: "slurp", Short: "s", Kind: core.Bool, Usage: "read all documents into one array"},
		}, commonFlags()...),
		Examples: []string{"kx yaml .github/workflows/ci.yml", "kx yaml ci.yml '.jobs | keys'", "kx yaml k8s.yaml 'select(.kind == \"Service\") | .metadata.name' -r"},
		Access:   access,
		Run:      func(ctx context.Context, in *core.Input) (*core.Result, error) { return run(ctx, in, decodeYAML) },
	}
}

// CSVCommand returns `kx csv`.
func CSVCommand() *core.Command {
	return &core.Command{
		Name:    "csv",
		Summary: "summarize a CSV/TSV file, or run a jq query on its rows",
		Args: []core.Arg{
			{Name: "file", Usage: "CSV or TSV file, - for stdin", Required: true},
			{Name: "query", Usage: "jq expression on the array of row objects; omit for a summary"},
		},
		Flags: append([]core.Flag{
			{Name: "sep", Kind: core.String, Usage: "field separator (default: detected among , ; tab |)"},
			{Name: "no-header", Kind: core.Bool, Usage: "first row is data; columns are named c1, c2, …"},
		}, commonFlags()...),
		Examples: []string{"kx csv sales.csv", "kx csv sales.csv 'map(select(.amount > 100)) | length'", "kx csv sales.csv 'group_by(.region) | map({region: .[0].region, n: length})' --csv"},
		Access:   access,
		Run:      func(ctx context.Context, in *core.Input) (*core.Result, error) { return run(ctx, in, decodeCSV) },
	}
}

// doc is a decoded input: the values a query runs on, and what the outline shows.
type doc struct {
	values  []any // one per JSON value / YAML document; one array for CSV
	columns []string
	csv     *csvInfo
	format  string
	size    int64
}

type decoder func(in *core.Input, data []byte, name string) (*doc, error)

// maxInput is MaxInput; tests lower it.
var maxInput int64 = MaxInput

// access is the file, and those of --with.
func access(in *core.Input) []gate.Access {
	files := []string{in.Arg(0)}
	for _, arg := range in.Strings("with") {
		if _, file := bound(arg); file != "" { // else the call is refused for it
			files = append(files, file)
		}
	}
	files = slices.DeleteFunc(files, func(f string) bool { return f == "-" })
	return in.Access(gate.Read, false, files...)
}

func readInput(in *core.Input, name string) ([]byte, error) {
	var r io.Reader
	if name == "-" {
		if in.Stdin == nil {
			return nil, core.UsageErr("pass a file path instead", "no stdin available")
		}
		r, in.Piped = in.Stdin, true
	} else {
		f, err := in.Gate.Open(in.Path(name))
		if err != nil {
			return nil, core.PathErr(name, err)
		}
		defer f.Close()
		if st, err := f.Stat(); err == nil && st.IsDir() {
			return nil, core.Errf(core.ExitUsage, "kx tree "+core.Quote(name)+" lists its files", "%s is a directory", name)
		}
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if err != nil {
		return nil, core.PathErr(name, err)
	}
	if int64(len(data)) > maxInput {
		return nil, core.Errf(core.ExitLimit, "extract the part you need first, e.g. with kx read --lines",
			"%s is larger than %s", name, fsx.HumanSize(maxInput))
	}
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), nil
}

func run(ctx context.Context, in *core.Input, dec decoder) (*core.Result, error) {
	name := in.Arg(0)
	width, err := in.Width()
	if err != nil {
		return nil, err
	}
	data, err := readInput(in, name)
	if err != nil {
		return nil, err
	}
	d, err := dec(in, data, name)
	if err != nil {
		return nil, err
	}
	d.size = int64(len(data))
	if d.csv == nil && in.Bool("slurp") {
		d.values = []any{d.values}
	}
	var res *core.Result
	switch {
	case len(in.Args) < 2 && len(in.Strings("with")) > 0:
		return nil, core.UsageErr("add a query that uses the name", "--with needs a query")
	case len(in.Args) > 1:
		if res, err = runQuery(ctx, in, d, width); err != nil {
			return nil, err
		}
	case d.csv != nil:
		res = csvSummary(in, name, d)
	default:
		res = outline(in, name, d)
	}
	if res.Width == 0 {
		res.Width = width
	}
	return res, nil
}

// Options configures one jq run.
type Options struct {
	Query   string
	Args    []string // name=value pairs bound to $name
	With    []Binding
	Raw     bool // strings without quotes
	CSV     bool // object results as CSV rows
	Timeout time.Duration
	Columns []string // preferred CSV column order
	Width   int      // lay out longer results over several lines; 0 = one line each
	All     bool     // do not stop at MaxResults; time and memory still have limits
}

// Output is everything a jq run produced.
type Output struct {
	Lines  []string
	Count  int
	Capped bool  // stopped at MaxResults
	Err    error // runtime error after Count results
	em     *emitter
}

func compile(src string, args []string, with []Binding) (*gojq.Code, []any, error) {
	q, err := gojq.Parse(src)
	if err != nil {
		return nil, nil, core.UsageErr("check the jq syntax; quote the query in single quotes", "bad query: %v", err)
	}
	var names []string
	var vals []any
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok || k == "" {
			return nil, nil, core.UsageErr("use --arg name=value, then $name in the query", "bad --arg %q", a)
		}
		names = append(names, "$"+strings.TrimPrefix(k, "$"))
		vals = append(vals, v)
	}
	for _, b := range with {
		names = append(names, "$"+b.Name)
		vals = append(vals, b.Value)
	}
	code, err := gojq.Compile(q, gojq.WithVariables(names))
	if err != nil {
		next := "queries see only the input: no env, files, modules or input/inputs"
		if strings.Contains(err.Error(), "variable not defined") {
			next = "bind variables with --arg name=value or --with name=file"
		}
		return nil, nil, core.UsageErr(next, "bad query: %v", err)
	}
	return code, vals, nil
}

// Matcher compiles a jq condition. The function it returns reports whether
// the first result on v is neither false nor null; a query error is no match.
func Matcher(src string) (func(ctx context.Context, v any) bool, error) { // any-ok: decoded JSON
	code, _, err := compile(src, nil, nil)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, v any) bool {
		r, ok := code.RunWithContext(ctx, v).Next()
		if _, failed := r.(error); !ok || failed {
			return false
		}
		return r != nil && r != false
	}, nil
}

// maxMemory bounds what a query may take on top of its input.
var maxMemory uint64 = 3 << 30

// Run evaluates a jq query on each value in turn.
func Run(ctx context.Context, values []any, o Options) (*Output, error) { // any-ok: decoded JSON
	code, vars, err := compile(o.Query, o.Args, o.With)
	if err != nil {
		return nil, err
	}
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	most, err := memoryLimit(ctx)
	if err != nil {
		return nil, err
	}
	ctx, stop := core.LimitMemory(ctx, most)
	defer stop()

	em := &emitter{raw: o.Raw, asCSV: o.CSV, columns: o.Columns, width: o.Width, seen: map[string]bool{}}
	out := &Output{em: em}
loop:
	for _, v := range values {
		iter := code.RunWithContext(ctx, v, vars...)
		for {
			r, ok := iter.Next()
			if !ok {
				break
			}
			if e, isErr := r.(error); isErr {
				var halt *gojq.HaltError
				if errors.As(e, &halt) && halt.Value() == nil {
					break loop
				}
				out.Err = e
				break loop
			}
			if out.Count >= MaxResults && !o.All {
				out.Capped = true // there is one more
				break loop
			}
			out.Count++
			em.add(r)
		}
	}
	if errors.Is(context.Cause(ctx), core.ErrMemory) {
		return nil, memoryErr(ctx, most)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, core.Errf(core.ExitTimeout, "narrow the query, or raise --timeout",
			"query timed out after %s (%s so far)", o.Timeout, plural(out.Count, "result"))
	}
	out.Lines = em.finish()
	return out, nil
}

// memoryLimit is how many bytes a query may use.
func memoryLimit(ctx context.Context) (uint64, error) {
	if n := core.MaxMemory(ctx); n > 0 {
		return n, nil
	}
	s := os.Getenv("KX_MAX_MEMORY")
	if s == "" {
		return maxMemory, nil
	}
	gb, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.ToUpper(s), "GB")), 64)
	if err != nil || !(gb > 0 && gb <= 1<<20) {
		return 0, core.UsageErr("set it to a number of GB, e.g. 8, or unset it", "bad KX_MAX_MEMORY %q", s)
	}
	return uint64(gb * (1 << 30)), nil
}

func memoryErr(ctx context.Context, most uint64) error {
	next := "narrow the query: let it print results one by one instead of collecting them in an array"
	if core.MaxMemory(ctx) == 0 {
		next += "; or set KX_MAX_MEMORY to more GB"
	}
	return core.Errf(core.ExitLimit, next, "the query needs more than %s of memory", fsx.HumanSize(int64(most)))
}

// Result pages a query output. hint is a command that shows the input shape.
// Call Fit when the lines of the result are complete.
func (out *Output) Result(in *core.Input, hint string) (*core.Result, error) {
	if out.Err != nil && out.Count == 0 {
		return nil, core.Errf(core.ExitFailed, "check the shape with: "+hint, "query error: %v", out.Err)
	}
	if out.Count == 0 {
		return &core.Result{Exit: core.ExitNoMatch, Lines: []string{"no results"}, Data: map[string]any{"results": []any{}}}, nil
	}
	res := &core.Result{}
	start, end := in.Window(len(out.Lines))
	res.Lines = out.Lines[start:end]
	if out.Capped {
		res.Truncated = true
		res.Notes = append(res.Notes, CappedNote())
	}
	if out.Err != nil {
		res.Partial = fmt.Sprintf("query error after %s: %v", plural(out.Count, "result"), out.Err)
		res.Footer = append(res.Footer, res.Partial)
		res.Exit = core.ExitFailed
	}
	data, items := out.em.data(out.Lines, start, end)
	res.Data = data
	res.Page = core.OffsetPage("lines", start, end, len(out.Lines), 0)
	res.Page.Items = items
	return res, nil
}

// CappedNote says that there may be more results than MaxResults.
func CappedNote() string { return fmt.Sprintf("stopped after %d results", MaxResults) }

// Fit sets the characters to show per line of res, a page of out, and, if that
// clips some, adds a hint on how to see them.
func (out *Output) Fit(in *core.Input, res *core.Result) {
	width, longest, clipped := core.FitWidth(in, res.Lines)
	res.Width = width
	switch {
	case !clipped:
		return
	case longest == 0:
		res.Footer = append(res.Footer, "hint: long lines are clipped; pick a smaller part with the query")
		return
	}
	hint := core.WidthHint(longest)
	if out.em.laidOut && res.Page != nil && res.Page.Start > 0 {
		// A wider layout has fewer lines: this offset could be past its end.
		hint += "; start again without --offset, as the lines change with it"
	}
	res.Footer = append(res.Footer, hint)
}

// LayoutWidth is the Options.Width for a call showing width characters per
// line: --json keeps one element per result, so it lays nothing out.
func LayoutWidth(in *core.Input, width int) int {
	if in.JSON {
		return 0
	}
	return width
}

func runQuery(ctx context.Context, in *core.Input, d *doc, width int) (*core.Result, error) {
	with, err := loadWith(in, d.size)
	if err != nil {
		return nil, err
	}
	out, err := Run(ctx, d.values, Options{Width: LayoutWidth(in, width), All: in.Whole, Query: in.Arg(1), Args: in.Strings("arg"), With: with.vars, Raw: in.Bool("raw"),
		CSV: in.Bool("csv"), Timeout: in.Duration("timeout"), Columns: append(d.columns, with.columns...)})
	if err != nil {
		return nil, err
	}
	res, err := out.Result(in, strings.Join(append([]string{"kx " + in.Cmd.Name + " " + core.Quote(in.Arg(0))}, with.shapes...), "; "))
	if err != nil {
		return nil, err
	}
	out.Fit(in, res)
	return res, nil
}

// emitter turns jq results into output lines.
type emitter struct {
	raw, asCSV bool
	laidOut    bool // a result takes several lines, which depend on width
	columns    []string
	lines      []string
	results    []any // for --json: one per line, when neither raw, CSV nor laid out
	width      int   // 0: one line per result

	rows    [][]string       // --csv
	pending []map[string]any // object rows, laid out once the header is known
	header  []string
	seen    map[string]bool
}

func (e *emitter) add(v any) {
	if e.perResult() {
		e.results = append(e.results, v)
	}
	if e.asCSV {
		e.addCSV(v)
		return
	}
	if s, ok := v.(string); ok && e.raw {
		e.lines = append(e.lines, strings.Split(s, "\n")...)
		return
	}
	if e.width > 0 {
		lines := layout(v, e.width)
		e.laidOut = e.laidOut || len(lines) > 1
		e.lines = append(e.lines, lines...)
		return
	}
	e.lines = append(e.lines, compact(v))
}

// addCSV: an object is a row; an array of objects is several rows; an array
// of scalars is one row; a scalar is a one-field row.
func (e *emitter) addCSV(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			if !e.seen[k] {
				e.seen[k] = true
				e.header = append(e.header, k)
			}
		}
		e.rows = append(e.rows, nil) // placeholder, filled in finish
		e.pending = append(e.pending, x)
	case []any:
		allObj := len(x) > 0
		for _, it := range x {
			if _, ok := it.(map[string]any); !ok {
				allObj = false
				break
			}
		}
		if allObj {
			for _, it := range x {
				e.addCSV(it)
			}
			return
		}
		row := make([]string, len(x))
		for i, it := range x {
			row[i] = cell(it)
		}
		e.rows = append(e.rows, row)
		e.pending = append(e.pending, nil)
	default:
		e.rows = append(e.rows, []string{cell(x)})
		e.pending = append(e.pending, nil)
	}
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return compact(v)
}

func (e *emitter) finish() []string {
	if !e.asCSV {
		return e.lines
	}
	header := orderHeader(e.header, e.columns)
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	hasObj := false
	for _, p := range e.pending {
		if p != nil {
			hasObj = true
			break
		}
	}
	if hasObj {
		_ = w.Write(header)
	}
	for i, row := range e.rows {
		if obj := e.pending[i]; obj != nil {
			row = make([]string, len(header))
			for j, k := range header {
				row[j] = cell(obj[k])
			}
		}
		_ = w.Write(row)
	}
	w.Flush()
	return strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
}

// orderHeader puts known columns first in file order, then the others sorted.
func orderHeader(keys, columns []string) []string {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	var out []string
	for _, c := range columns {
		if set[c] {
			out = append(out, c)
			delete(set, c)
		}
	}
	var rest []string
	for k := range set {
		rest = append(rest, k)
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// perResult reports whether every result is exactly one line of the output.
func (e *emitter) perResult() bool { return !e.asCSV && !e.raw && e.width <= 0 }

// data returns the --json payload of the lines from start to end, and the
// name of the array in it.
func (e *emitter) data(lines []string, start, end int) (map[string]any, string) {
	if e.perResult() {
		return map[string]any{"results": e.results[start:end]}, "results"
	}
	return map[string]any{"lines": lines[start:end]}, "lines"
}

// normalize turns decoded YAML values into the value types gojq accepts.
func normalize(v any) any {
	switch x := v.(type) {
	case nil, bool, string, float64, json.Number:
		return x
	case int:
		return x
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case uint:
		return json.Number(strconv.FormatUint(uint64(x), 10))
	case int32:
		return int(x)
	case float32:
		return float64(x)
	case time.Time:
		// A plain YAML date stays a date.
		if x.Location() == time.UTC && x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format(time.DateOnly)
		}
		return x.Format(time.RFC3339Nano)
	case []byte:
		return string(x)
	case []any:
		out := make([]any, len(x))
		for i, it := range x {
			out[i] = normalize(it)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, it := range x {
			out[k] = normalize(it)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, it := range x {
			out[fmt.Sprint(k)] = normalize(it)
		}
		return out
	}
	return fmt.Sprint(v)
}
