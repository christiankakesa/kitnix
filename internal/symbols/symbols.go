// SPDX-License-Identifier: Apache-2.0

// Package symbols implements `kx symbols`: the functions, types and classes
// of source files, with their line ranges, so an agent can read just the part
// it needs.
//
// Go is parsed exactly with go/parser. The other languages use tree-sitter
// grammars (pure Go, see treesitter.go): tree-sitter is the default for any
// language added later, line heuristics are not used.
package symbols

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns the `kx symbols` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "symbols",
		Summary: "functions, types and classes of source files, with line ranges",
		Args:    []core.Arg{{Name: "path", Usage: "files or directories (default .)", Variadic: true}},
		Flags: []core.Flag{
			{Name: "kind", Short: "k", Kind: core.Strings, Usage: "function, method (+constructors), constructor, class, struct, interface, enum, trait, impl, module, service, layer, bundle; type = all type kinds"},
			{Name: "name", Kind: core.String, Usage: "only names matching this regex"},
			{Name: "all", Short: "a", Kind: core.Bool, Usage: "include constants and variables"},
			{Name: "hidden", Kind: core.Bool, Usage: "include dot files (directories)"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "do not read .gitignore/.ignore (directories)"},
		},
		Examples: []string{"kx symbols main.go", "kx symbols internal -k function -k method --name '^Run'"},
		Access:   func(in *core.Input) []gate.Access { return in.Access(gate.Read, true, given(in)...) },
		Run:      run,
	}
}

// Symbol is one definition.
type Symbol struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Start     int    `json:"start"` // first line, 1-based
	End       int    `json:"end"`   // last line
	Signature string `json:"signature"`
	Depth     int    `json:"depth,omitempty"` // nesting level, 0 = top level
}

// File is the outline of one file.
type File struct {
	Path     string   `json:"path"`
	Language string   `json:"language"`
	Lines    int      `json:"lines"`
	Method   string   `json:"method"` // "exact" (go/parser) or "tree-sitter"
	Symbols  []Symbol `json:"symbols"`
	Error    string   `json:"error,omitempty"`
	Omitted  int      `json:"omitted,omitempty"` // definitions dropped as ambiguous
}

// extractor parses src and returns its symbols in source order.
type extractor struct {
	lang   string
	method string
	fn     func(ctx context.Context, src []byte) ([]Symbol, error)
}

var byExt = map[string]extractor{
	".go":   {"go", "exact", goSymbols},
	".py":   {"python", "tree-sitter", tsFor("python")},
	".pyi":  {"python", "tree-sitter", tsFor("python")},
	".rb":   {"ruby", "tree-sitter", tsFor("ruby")},
	".rs":   {"rust", "tree-sitter", tsFor("rust")},
	".ts":   {"typescript", "tree-sitter", tsFor("typescript")},
	".mts":  {"typescript", "tree-sitter", tsFor("typescript")},
	".cts":  {"typescript", "tree-sitter", tsFor("typescript")},
	".tsx":  {"tsx", "tree-sitter", tsFor("tsx")},
	".js":   {"javascript", "tree-sitter", tsFor("javascript")},
	".mjs":  {"javascript", "tree-sitter", tsFor("javascript")},
	".cjs":  {"javascript", "tree-sitter", tsFor("javascript")},
	".jsx":  {"javascript", "tree-sitter", tsFor("javascript")},
	".java": {"java", "tree-sitter", tsFor("java")},
	".cs":   {"csharp", "tree-sitter", tsFor("csharp")},
	".php":  {"php", "tree-sitter", tsFor("php")},
	".c":    {"c", "tree-sitter", tsFor("c")},
	".h":    {"cpp", "tree-sitter", tsFor("cpp")},
	".cc":   {"cpp", "tree-sitter", tsFor("cpp")},
	".cpp":  {"cpp", "tree-sitter", tsFor("cpp")},
	".cxx":  {"cpp", "tree-sitter", tsFor("cpp")},
	".hh":   {"cpp", "tree-sitter", tsFor("cpp")},
	".hpp":  {"cpp", "tree-sitter", tsFor("cpp")},
	".hxx":  {"cpp", "tree-sitter", tsFor("cpp")},
	".zig":  {"zig", "tree-sitter", tsFor("zig")},

	".blood": {"blood", "tree-sitter", tsFor("blood")},
	".rt":    {"rattle", "tree-sitter", tsFor("rattle")},
}

// Supported lists the file extensions kx symbols understands.
func Supported() []string {
	out := make([]string, 0, len(byExt))
	for e := range byExt {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// languages lists the languages kx symbols understands.
func languages() []string {
	var out []string
	for _, e := range byExt {
		out = append(out, e.lang)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// hiddenByDefault are kinds shown only with --all.
var hiddenByDefault = map[string]bool{"constant": true, "variable": true}

// MaxFileSize: larger source files are skipped (generated code, bundles).
const MaxFileSize = 4 << 20

// Extract returns the outline of one file, which it opens with g.
func Extract(ctx context.Context, g *gate.Gate, osPath, display string) (*File, error) {
	ext, ok := byExt[strings.ToLower(filepath.Ext(osPath))]
	if !ok {
		return nil, core.Errf(core.ExitUsage, "supported: "+strings.Join(Supported(), " "),
			"%s: no symbol support for this file type", display)
	}
	st, err := g.Stat(osPath)
	if err != nil {
		return nil, core.PathErr(display, err)
	}
	if st.Size() > MaxFileSize {
		return nil, core.Errf(core.ExitLimit, "kx search is better suited to very large files",
			"%s is %s; kx symbols reads files up to %s", display, fsx.HumanSize(st.Size()), fsx.HumanSize(MaxFileSize))
	}
	src, err := g.ReadFile(osPath, MaxFileSize)
	if err != nil {
		return nil, core.PathErr(display, err)
	}
	f := &File{Path: display, Language: ext.lang, Method: ext.method, Lines: countLines(src)}
	syms, err := ext.fn(ctx, src)
	var om *omitted
	switch {
	case errors.As(err, &om):
		f.Omitted = om.n
	case err != nil:
		f.Error = err.Error()
	}
	f.Symbols = syms
	if f.Symbols == nil {
		f.Symbols = []Symbol{}
	}
	return f, nil
}

func countLines(src []byte) int {
	n := strings.Count(string(src), "\n")
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}

// source is the text of a file by lines.
type source struct {
	lines      []string
	signatures map[int]string // by line, those asked for so far
}

func newSource(src []byte) *source {
	return &source{strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n"), map[int]string{}}
}

// signature returns the first line of a definition, trimmed of its body opener.
// It is made once for each line: a line can hold all the definitions of a file,
// and shortening it takes time by its length.
func (s *source) signature(start int) string {
	if start < 1 || start > len(s.lines) {
		return ""
	}
	if sig, ok := s.signatures[start]; ok {
		return sig
	}
	l := strings.TrimSpace(s.lines[start-1])
	for _, suffix := range []string{"{", ":", " do"} {
		l = strings.TrimSpace(strings.TrimSuffix(l, suffix))
	}
	sig := core.ClipLine(l, 160)
	s.signatures[start] = sig
	return sig
}

type job struct {
	osPath, display string
	explicit        bool // named on the command line, not found by walking
	file            *File
	err             error
}

// extractAll parses files in parallel and returns them in input order.
func extractAll(ctx context.Context, g *gate.Gate, jobs []job) []job {
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), max(len(jobs), 1)) {
		wg.Go(func() {
			for i := range next {
				if err := core.Guard("kx symbols", func() {
					jobs[i].file, jobs[i].err = Extract(ctx, g, jobs[i].osPath, jobs[i].display)
				}); err != nil {
					jobs[i].file, jobs[i].err = nil, err
				}
			}
		})
	}
feed:
	for i := range jobs {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	return jobs
}

// given are the files and folders that the call names.
func given(in *core.Input) []string {
	if len(in.Args) == 0 {
		return []string{"."}
	}
	return in.Args
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	paths := given(in)
	filter, err := newFilter(in)
	if err != nil {
		return nil, err
	}
	var jobs []job
	var problems []string
	links := in.LinksOut(paths)
	var firstErr error // of a path given on the command line
	walked := false
	others := 0 // files found by walking, in no supported language
	for _, p := range paths {
		osPath := in.Path(p)
		st, err := in.Gate.Stat(osPath)
		if err != nil {
			err = core.PathErr(p, err)
			firstErr = cmp.Or(firstErr, err)
			problems = append(problems, core.AsError(err).Msg)
			continue
		}
		if !st.IsDir() {
			jobs = append(jobs, job{osPath: osPath, display: filepath.ToSlash(p), explicit: true})
			continue
		}
		opt := fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore"), OnUnreadable: func(rel string, err error) {
			problems = append(problems, core.AsError(core.PathErr(fsx.Display(p, rel), err)).Msg)
		}}
		err = in.Gate.Walk(ctx, osPath, opt, func(e fsx.Entry) error {
			if e.Dir {
				return nil
			}
			if _, ok := byExt[strings.ToLower(path.Ext(e.Rel))]; !ok {
				others++
				return nil
			}
			disp := e.Rel
			if p != "." && p != "./" {
				disp = fsx.Display(p, e.Rel)
			}
			if !links.LeadOut(e, disp) {
				jobs = append(jobs, job{osPath: e.Path, display: disp})
			}
			return nil
		})
		if err != nil {
			err = core.PathErr(p, err)
			firstErr = cmp.Or(firstErr, err)
			problems = append(problems, core.AsError(err).Msg)
			continue
		}
		walked = true
	}
	var files []*File
	for _, r := range extractAll(ctx, in.Gate, jobs) {
		if r.err != nil {
			if r.explicit {
				firstErr = cmp.Or(firstErr, r.err)
			}
			problems = append(problems, core.AsError(r.err).Msg)
			continue
		}
		files = append(files, r.file)
	}
	if err := ctx.Err(); err != nil {
		return nil, core.Errf(core.ExitTimeout, "", "symbols interrupted: %v", err)
	}
	// Nothing to show and only bad command-line paths: report the first one
	// as the error (missing: exit 3, unsupported: exit 2).
	if len(files) == 0 && !walked && firstErr != nil {
		return nil, firstErr
	}
	for _, f := range files {
		f.Symbols = filter.apply(f.Symbols)
	}
	res := render(in, files, problems, links, filter.active())
	// "0 symbols" alone would read as "no code here".
	if len(jobs) == 0 && others > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("note: %s, none in a supported language (%s); kx search reads any text file",
			plural(others, "file"), strings.Join(languages(), ", ")))
	}
	return res, nil
}

type filter struct {
	kinds map[string]bool
	name  interface{ MatchString(string) bool }
	all   bool
}

func newFilter(in *core.Input) (*filter, error) {
	f := &filter{all: in.Bool("all")}
	if ks := in.Strings("kind"); len(ks) > 0 {
		f.kinds = map[string]bool{}
		for _, k := range ks {
			for _, part := range strings.Split(k, ",") {
				f.kinds[normalizeKind(strings.TrimSpace(part))] = true
			}
		}
	}
	if n := in.String("name"); n != "" {
		re, err := compileName(n)
		if err != nil {
			return nil, err
		}
		f.name = re
	}
	return f, nil
}

// normalizeKind accepts common aliases on the command line.
func normalizeKind(k string) string {
	switch strings.ToLower(k) {
	case "func", "fn", "def", "functions":
		return "function"
	case "methods":
		return "method"
	case "classes":
		return "class"
	case "types":
		return "type"
	case "const", "consts", "constants":
		return "constant"
	case "var", "vars", "variables":
		return "variable"
	}
	return strings.ToLower(k)
}

// apply keeps matching symbols. A kept symbol keeps its depth, so nesting
// still reads correctly when parents are filtered out.
func (f *filter) active() bool { return f.kinds != nil || f.name != nil }

// typeKinds are matched by --kind type.
var typeKinds = map[string]bool{"type": true, "struct": true, "interface": true, "enum": true,
	"trait": true, "class": true, "union": true, "record": true}

func (f *filter) apply(syms []Symbol) []Symbol {
	out := syms[:0]
	for _, s := range syms {
		if f.kinds != nil {
			family := (f.kinds["type"] && typeKinds[s.Kind]) || (f.kinds["method"] && s.Kind == "constructor")
			if !f.kinds[s.Kind] && !family {
				continue
			}
		} else if !f.all && hiddenByDefault[s.Kind] {
			continue
		}
		// Go methods are named Type.Method, and C++ ones Type::Method; the bare
		// method name matches too.
		bare := s.Name[strings.LastIndexByte(s.Name, '.')+1:]
		if i := strings.LastIndex(s.Name, "::"); i >= 0 {
			bare = s.Name[i+2:]
		}
		if f.name != nil && !f.name.MatchString(s.Name) && !f.name.MatchString(bare) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func render(in *core.Input, files []*File, problems []string, links *fsx.LinksOut, filtered bool) *core.Result {
	// Flatten to items: one header per file plus one line per symbol.
	type item struct {
		text   string
		header bool
		file   *File
		symbol *Symbol
	}
	var items []item
	total := 0
	for _, f := range files {
		if len(f.Symbols) == 0 && len(files) > 1 && (f.Error == "" || filtered) {
			continue
		}
		h := fmt.Sprintf("%s %s, %d lines", f.Path, f.Language, f.Lines)
		if f.Error != "" {
			h += ", " + f.Error
		}
		if f.Omitted > 0 {
			h += fmt.Sprintf(", %d definitions omitted (ambiguous)", f.Omitted)
		}
		items = append(items, item{text: h, header: true, file: f})
		// Several definitions on one line (const a = …, b = …) would print the
		// same text; their names tell them apart.
		shared := map[int]int{}
		for _, s := range f.Symbols {
			shared[s.Start]++
		}
		for k, s := range f.Symbols {
			total++
			text := strings.Repeat("  ", s.Depth) + lineRange(s) + " " + s.Signature
			if shared[s.Start] > 1 && s.End == s.Start {
				text += "  [" + s.Name + "]"
			}
			items = append(items, item{text: text, file: f, symbol: &f.Symbols[k]})
		}
	}
	start, end := in.Window(len(items))
	if in.JSON && in.WholeLists() {
		start, end = 0, len(items)
	}
	res := &core.Result{}
	if in.JSON && in.Mode != core.ModeScript { // a script gets it all
		// Symbols are lists inside a list of files: only a page that fits has
		// an end that can be told.
		size, limit := 4096, end
		for i, it := range items[start:end] {
			var v any = it.symbol
			if it.symbol == nil {
				v = it.text + strings.Repeat(" ", 100) // its file, about
			}
			b, _ := json.Marshal(v)
			if size += len(b) + 1; size > core.MaxJSONBytes && i > 0 {
				end = start + i
				break
			}
		}
		if end < limit {
			here := 0
			for _, it := range items[start:end] {
				if it.symbol != nil {
					here++
				}
			}
			res.Notes = append(res.Notes, fmt.Sprintf("output cut at %d KiB: it has %d of %s. next: the call in page.next, or kx.Data in kx eval, without --limit and --offset, which gets all",
				core.MaxJSONBytes/1024, here, plural(total, "symbol")))
		}
	}
	// Keep context: when a page starts inside a file, repeat its header.
	if start > 0 && start < len(items) && !items[start].header {
		for i := start - 1; i >= 0; i-- {
			if items[i].header {
				res.Lines = append(res.Lines, items[i].text+" (continued)")
				break
			}
		}
	}
	head := len(res.Lines)
	for _, it := range items[start:end] {
		res.Lines = append(res.Lines, it.text)
	}
	nFiles := 0
	for _, f := range files {
		if len(f.Symbols) > 0 {
			nFiles++
		}
	}
	res.Footer = append(res.Footer, fmt.Sprintf("%s in %s", plural(total, "symbol"), plural(nFiles, "file")))
	for _, p := range problems {
		res.Footer = append(res.Footer, "skipped: "+p)
	}
	if note := links.Note(); note != "" {
		res.Footer = append(res.Footer, "skipped: "+note)
	}
	if total == 0 {
		res.Exit = core.ExitNoMatch
	}
	if !in.WholeLists() {
		// The same page as in the text. A file that goes on is there again.
		var page []*File
		var last *File
		for _, it := range items[start:end] {
			if it.file != last {
				last = it.file
				f := *it.file
				f.Symbols = []Symbol{}
				page = append(page, &f)
			}
			if it.symbol != nil {
				f := page[len(page)-1]
				f.Symbols = append(f.Symbols, *it.symbol)
			}
		}
		files = page
	}
	if files == nil {
		files = []*File{}
	}
	res.Data = map[string]any{"files": files, "symbols": total, "skipped": nonNil(append(problems, links.List(in.WholeData())...))}
	res.Page = core.OffsetPage("lines", start, end, len(items), head)
	return res
}

func lineRange(s Symbol) string {
	if s.End <= s.Start {
		return strconv.Itoa(s.Start)
	}
	return strconv.Itoa(s.Start) + "-" + strconv.Itoa(s.End)
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
