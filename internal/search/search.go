// SPDX-License-Identifier: Apache-2.0

// Package search implements `kx search`: a capped, .gitignore-aware regex search.
package search

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/christiankakesa/kx/internal/core"
	"github.com/christiankakesa/kx/internal/fsx"
)

// Command returns the `kx search` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "search",
		Summary: "regex search in files; respects .gitignore, capped output",
		Args: []core.Arg{
			{Name: "pattern", Usage: "RE2 regular expression", Required: true},
			{Name: "path", Usage: "files or directories (default .)", Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "glob", Short: "g", Kind: core.Strings, Usage: "only paths matching; !glob excludes; repeatable"},
			{Name: "ignore-case", Short: "i", Kind: core.Bool, Usage: "case-insensitive"},
			{Name: "fixed", Short: "F", Kind: core.Bool, Usage: "pattern is literal text, not a regex"},
			{Name: "word", Short: "w", Kind: core.Bool, Usage: "match whole words only"},
			{Name: "context", Short: "C", Kind: core.Int, Usage: "lines of context around matches (-A N after, -B N before)"},
			{Name: "after", Short: "A", Kind: core.Int, Usage: "lines of context after matches", Hidden: true},
			{Name: "before", Short: "B", Kind: core.Int, Usage: "lines of context before matches", Hidden: true},
			// grep habit: kx always prints line numbers.
			{Name: "line-number", Short: "n", Kind: core.Bool, Usage: "no effect: line numbers are always shown", Hidden: true, NoOp: true},
			{Name: "files", Short: "l", Kind: core.Bool, Usage: "list matching files only"},
			{Name: "count", Short: "c", Kind: core.Bool, Usage: "match count per file"},
			{Name: "max-per-file", Kind: core.Int, Default: "50", Usage: "matches shown per file"},
			{Name: "hidden", Kind: core.Bool, Usage: "include dot files"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "do not read .gitignore/.ignore"},
		},
		Examples: []string{`kx search 'func \w+Handler' internal -g '*.go'`, "kx search TODO -l -g '!vendor/**'"},
		Run:      run,
	}
}

// MaxFileSize: larger files are skipped and counted.
const MaxFileSize = 50 << 20

// MaxStored bounds the matches kept per file; --max-per-file bounds those shown.
const MaxStored = 10_000

// Options for Search.
type Options struct {
	Pattern    *regexp.Regexp
	Paths      []string // display paths given by the user
	Dir        string   // working directory used to resolve Paths
	Globs      []string
	Before     int // context lines before each match
	After      int // context lines after each match
	MaxPerFile int
	Walk       fsx.WalkOptions
}

// Match is one matching line.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"` // 1-based byte column of the match start
	Text string `json:"text"`
}

// FileResult holds the matches in one file.
type FileResult struct {
	Path    string
	Count   int            // all matches (lines) in the file
	Matches []Match        // at most Options.MaxPerFile
	Context map[int]string // context lines by line number
}

// Summary of a search.
type Summary struct {
	Files         []*FileResult
	Scanned       int
	SkippedBinary int
	SkippedLarge  int
	Total         int      // matching lines, all files
	Missing       []string // paths that could not be read, when others could
	Names         []string // without any match: files whose path matches the pattern
	GlobbedOut    []string // when the globs left no file to search: the extensions there are, most frequent first
}

type job struct {
	display, osPath string
	idx             int
}

// Search runs the search. It returns files with at least one match, in walk order.
func Search(ctx context.Context, o Options) (*Summary, error) {
	inc, exc, err := splitGlobs(o.Globs)
	if err != nil {
		return nil, err
	}
	var jobs []job
	var missing []string
	globbed := map[string]int{} // files the globs left out, by extension
	for _, p := range o.Paths {
		osPath := p
		if !filepath.IsAbs(p) && o.Dir != "" {
			osPath = filepath.Join(o.Dir, p)
		}
		st, err := os.Stat(osPath)
		if err != nil {
			// One bad path among several should not hide the others.
			if len(o.Paths) == 1 {
				return nil, core.PathErr(p, err)
			}
			if len(missing) == len(o.Paths)-1 && len(jobs) == 0 && p == o.Paths[len(o.Paths)-1] {
				return nil, core.PathErr(p, err) // every path is missing
			}
			missing = append(missing, core.AsError(core.PathErr(p, err)).Msg)
			continue
		}
		if !st.IsDir() {
			jobs = append(jobs, job{display: filepath.ToSlash(p), osPath: osPath, idx: len(jobs)})
			continue
		}
		err = fsx.Walk(osPath, o.Walk, func(e fsx.Entry) error {
			if e.Dir || !e.D.Type().IsRegular() && e.D.Type()&os.ModeSymlink == 0 {
				return nil
			}
			if !globOK(e.Rel, inc, exc) {
				globbed[extension(e.Rel)]++
				return nil
			}
			disp := e.Rel
			if p != "." && p != "./" {
				disp = path.Join(filepath.ToSlash(p), e.Rel)
			}
			jobs = append(jobs, job{display: disp, osPath: e.Path, idx: len(jobs)})
			return nil
		})
		if err != nil {
			return nil, core.PathErr(p, err)
		}
	}

	// The whole-file prefilter needs multi-line mode so ^ and $ match at line
	// boundaries; it accepts a superset of what the per-line scan accepts.
	pre, err := regexp.Compile("(?m)" + o.Pattern.String())
	if err != nil {
		pre = nil
	}
	results := make([]*FileResult, len(jobs))
	var mu sync.Mutex
	sum := &Summary{Missing: missing}
	if len(jobs) == 0 {
		sum.GlobbedOut = byCount(globbed)
	}
	work := make(chan job)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				r, status := scanFile(j, o, pre)
				mu.Lock()
				switch status {
				case scanBinary:
					sum.SkippedBinary++
				case scanLarge:
					sum.SkippedLarge++
				case scanOK:
					sum.Scanned++
				}
				mu.Unlock()
				results[j.idx] = r
			}
		}()
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		work <- j
	}
	close(work)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, core.Errf(core.ExitTimeout, "narrow the search with a path or --glob", "search interrupted: %v", err)
	}
	for _, r := range results {
		if r != nil {
			sum.Files = append(sum.Files, r)
			sum.Total += r.Count
		}
	}
	if sum.Total == 0 {
		for _, j := range jobs {
			if o.Pattern.MatchString(j.display) {
				sum.Names = append(sum.Names, j.display)
			}
		}
	}
	return sum, nil
}

type scanStatus int

const (
	scanOK scanStatus = iota
	scanBinary
	scanLarge
	scanError
)

func scanFile(j job, o Options, pre *regexp.Regexp) (*FileResult, scanStatus) {
	st, err := os.Stat(j.osPath)
	if err != nil || st.IsDir() {
		return nil, scanError
	}
	if st.Size() > MaxFileSize {
		return nil, scanLarge
	}
	data, err := os.ReadFile(j.osPath)
	if err != nil {
		return nil, scanError
	}
	if fsx.IsBinary(data) {
		return nil, scanBinary
	}
	if pre != nil && !pre.Match(data) {
		return nil, scanOK
	}
	lines := bytes.Split(data, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	r := &FileResult{Path: j.display}
	for i, l := range lines {
		l = bytes.TrimSuffix(l, []byte("\r"))
		loc := o.Pattern.FindIndex(l)
		if loc == nil {
			continue
		}
		r.Count++
		if len(r.Matches) >= o.MaxPerFile {
			continue
		}
		r.Matches = append(r.Matches, Match{Path: j.display, Line: i + 1, Col: loc[0] + 1,
			Text: core.ClipAround(string(l), loc[0], loc[1], 240)})
		if o.Before > 0 || o.After > 0 {
			if r.Context == nil {
				r.Context = map[int]string{}
			}
			for k := max(0, i-o.Before); k <= min(len(lines)-1, i+o.After); k++ {
				if k != i {
					r.Context[k+1] = core.ClipLine(string(bytes.TrimSuffix(lines[k], []byte("\r"))), 240)
				}
			}
		}
	}
	if r.Count == 0 {
		return nil, scanOK
	}
	return r, scanOK
}

// extension is the part of a file name a glob like *.go selects: ".go", or
// the whole name when there is none (Makefile, .gitignore).
func extension(rel string) string {
	base := path.Base(rel)
	if ext := path.Ext(base); ext != "" && ext != base {
		return ext
	}
	return base
}

// byCount lists the keys as ".cpp (24)", the most frequent first.
func byCount(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%s (%d)", k, m[k])
	}
	return keys
}

func splitGlobs(globs []string) (inc, exc []string, err error) {
	for _, g := range globs {
		neg := strings.HasPrefix(g, "!")
		g = strings.TrimPrefix(g, "!")
		g = strings.TrimPrefix(g, "./")
		if !doublestar.ValidatePattern(g) {
			return nil, nil, core.UsageErr("use shell-style globs: *.go, src/**/*.ts, !vendor/**", "bad --glob %q", g)
		}
		if neg {
			exc = append(exc, g)
		} else {
			inc = append(inc, g)
		}
	}
	return inc, exc, nil
}

// globOK applies include/exclude globs to a slash path. A glob without "/"
// matches the base name; others match the whole relative path. An exclude
// glob also excludes everything below a matching directory.
func globOK(rel string, inc, exc []string) bool {
	for _, g := range exc {
		if globMatch(g, rel) {
			return false
		}
		if strings.Contains(g, "/") {
			// "vendor/**" style excludes are handled by globMatch; also treat
			// "vendor" as a directory prefix.
			continue
		}
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if ok, _ := doublestar.Match(g, path.Base(dir)); ok {
				return false
			}
		}
	}
	if len(inc) == 0 {
		return true
	}
	for _, g := range inc {
		if globMatch(g, rel) {
			return true
		}
	}
	return false
}

func globMatch(g, rel string) bool {
	if !strings.Contains(g, "/") {
		ok, _ := doublestar.Match(g, path.Base(rel))
		return ok
	}
	ok, _ := doublestar.Match(g, rel)
	return ok
}

// Compile builds the regexp from the user's pattern and flags.
func Compile(pattern string, fixed, icase, word bool) (*regexp.Regexp, error) {
	p := pattern
	if fixed {
		p = regexp.QuoteMeta(p)
	}
	if word {
		p = `\b(?:` + p + `)\b`
	}
	if icase {
		p = "(?i)" + p
	}
	re, err := regexp.Compile(p)
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), "error parsing regexp: ")
		return nil, core.UsageErr("RE2 syntax has no lookaround or backreferences; use -F for literal text",
			"bad pattern: %s", msg)
	}
	return re, nil
}

// trimLineBreak removes line breaks from the end of a pattern: real ones, and
// in a regular expression the escape \n too.
func trimLineBreak(p string, fixed bool) string {
	for {
		q := strings.TrimRight(p, "\r\n")
		if !fixed && strings.HasSuffix(q, `\n`) {
			slashes := len(q[:len(q)-1]) - len(strings.TrimRight(q[:len(q)-1], `\`))
			if slashes%2 == 1 { // not an escaped backslash followed by n
				q = q[:len(q)-2]
			}
		}
		if q == p {
			return p
		}
		p = q
	}
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	re, err := Compile(in.Arg(0), in.Bool("fixed"), in.Bool("ignore-case"), in.Bool("word"))
	if err != nil {
		return nil, err
	}
	// Lines are matched without their line break, so a pattern that ends with
	// one never matches, and "no matches" would be wrong. Drop it, unless what
	// is left matches everything ("a|\n").
	if p := trimLineBreak(in.Arg(0), in.Bool("fixed")); p != in.Arg(0) {
		if r, err := Compile(p, in.Bool("fixed"), in.Bool("ignore-case"), in.Bool("word")); err == nil && !r.MatchString("") {
			re = r
		}
	}
	paths := in.Args[1:]
	if len(paths) == 0 {
		paths = []string{"."}
	}
	maxPer := in.Int("max-per-file")
	if maxPer <= 0 {
		return nil, core.UsageErr("use --max-per-file 1 or more", "--max-per-file must be positive")
	}
	before, after := contextLines(in)
	if before < 0 || after < 0 {
		return nil, core.UsageErr("use -C, -A or -B with 0 or more", "context lines must not be negative")
	}
	sum, err := Search(ctx, Options{
		Pattern: re, Paths: paths, Dir: in.Dir, Globs: in.Strings("glob"),
		Before: before, After: after, MaxPerFile: MaxStored,
		Walk: fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore")},
	})
	if err != nil {
		return nil, err
	}
	if sum.Total == 0 {
		res := &core.Result{Exit: core.ExitNoMatch, Lines: []string{"no matches (" + scanned(sum) + ")"}}
		data := map[string]any{"matches": []Match{}, "total": 0, "files": 0, "scanned": sum.Scanned}
		hint := nameHint(in.Arg(0), sum.Names)
		if n := len(sum.GlobbedOut); n > 0 {
			hint = "no file passes --glob " + strings.Join(in.Strings("glob"), " ") + "; files there: " + strings.Join(sum.GlobbedOut[:min(n, 8)], ", ")
			if n > 8 {
				hint += ", …"
			}
		}
		if hint != "" {
			res.Lines = append(res.Lines, hint)
			data["hint"] = hint
		}
		res.Data = data
		return res, nil
	}
	if in.Bool("files") || in.Bool("count") {
		return fileList(in, sum), nil
	}
	return matchList(in, sum), nil
}

// pathLike matches a pattern made only of what paths and simple path patterns
// are made of: src/.*\.go, but not #include [<"](X11|sys/).
var pathLike = regexp.MustCompile(`^\^?[\w.*\\/-]+\$?$`)

// nameHint is the second line of an empty search that was probably meant for
// file names: "no matches" alone reads as "there is no such file".
func nameHint(pattern string, names []string) string {
	if n := len(names); n > 0 {
		list := strings.Join(names[:min(n, 3)], ", ")
		if n > 3 {
			list += ", …"
		}
		return fmt.Sprintf("kx search looks inside files; the pattern does match %s: %s", plural(n, "file name"), list)
	}
	if p := trimLineBreak(pattern, false); strings.Contains(p, "\n") || strings.Contains(p, `\n`) {
		return "kx search matches one line at a time; a pattern cannot span a line break"
	}
	if strings.Contains(pattern, "/") && !strings.Contains(pattern, "//") && pathLike.MatchString(pattern) {
		return "kx search looks inside files, not at file or directory names; for those use kx tree --depth 5 --hidden"
	}
	return ""
}

func scanned(s *Summary) string {
	parts := []string{plural(s.Scanned, "file") + " scanned"}
	if s.SkippedBinary > 0 {
		parts = append(parts, fmt.Sprintf("%d binary skipped", s.SkippedBinary))
	}
	if s.SkippedLarge > 0 {
		parts = append(parts, fmt.Sprintf("%d over %d MB skipped", s.SkippedLarge, MaxFileSize>>20))
	}
	for _, m := range s.Missing {
		parts = append(parts, "skipped "+m)
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "ch") {
		return strconv.Itoa(n) + " " + word + "es"
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func fileList(in *core.Input, sum *Summary) *core.Result {
	start, end := in.Window(len(sum.Files))
	res := &core.Result{}
	type fc struct {
		Path  string `json:"path"`
		Count int    `json:"count"`
	}
	data := []fc{}
	for _, f := range sum.Files[start:end] {
		if in.Bool("count") {
			res.Lines = append(res.Lines, f.Path+" "+strconv.Itoa(f.Count))
		} else {
			res.Lines = append(res.Lines, f.Path)
		}
		data = append(data, fc{f.Path, f.Count})
	}
	res.Footer = []string{fmt.Sprintf("%s in %s (%s)", plural(sum.Total, "match"), plural(len(sum.Files), "file"), scanned(sum))}
	res.Data = map[string]any{"files": data, "total": sum.Total, "file_count": len(sum.Files), "scanned": sum.Scanned}
	res.Page = &core.Page{Unit: "files", Start: start, End: end, Total: len(sum.Files),
		Next: map[string]string{"offset": strconv.Itoa(end)}}
	return res
}

// matchList prints matches grouped by file. --offset and --limit count
// matches; the line budget (--limit) also bounds headers and context.
func matchList(in *core.Input, sum *Summary) *core.Result {
	// The per-file cap spreads results over files; with a single file it only
	// applies when asked for, so paging can walk the whole file.
	capPer := MaxStored
	if len(sum.Files) > 1 || in.IsSet("max-per-file") {
		capPer = in.Int("max-per-file")
	}
	var all []Match
	shownPer := map[string]int{}
	for _, f := range sum.Files {
		m := f.Matches[:min(len(f.Matches), capPer)]
		shownPer[f.Path] = len(m)
		all = append(all, m...)
	}
	byPath := map[string]*FileResult{}
	for _, f := range sum.Files {
		byPath[f.Path] = f
	}
	start := min(in.Offset, len(all))
	res := &core.Result{}
	budget := in.Limit
	shown := start
	curPath := ""
	lastLine := 0
	isMatch := map[int]bool{}
	for i := start; i < len(all); i++ {
		m := all[i]
		f := byPath[m.Path]
		var block []string
		if m.Path != curPath {
			block = append(block, m.Path)
			lastLine = 0
			clear(isMatch)
			for _, mm := range f.Matches {
				isMatch[mm.Line] = true
			}
		}
		before, after := contextLines(in)
		lo, hi := max(1, m.Line-before, lastLine+1), m.Line+after
		if before+after > 0 && lastLine > 0 && lo > lastLine+1 {
			block = append(block, "--")
		}
		printed := lastLine
		for n := lo; n <= hi; n++ {
			if n == m.Line {
				block = append(block, strconv.Itoa(n)+": "+m.Text)
			} else if isMatch[n] && n > m.Line {
				break // the next match prints itself and its context
			} else if t, ok := f.Context[n]; ok {
				block = append(block, strconv.Itoa(n)+"- "+t)
			} else {
				continue
			}
			printed = n
		}
		if len(block) > budget && shown > start {
			break
		}
		lastLine = printed
		budget -= len(block)
		res.Lines = append(res.Lines, block...)
		curPath = m.Path
		shown = i + 1
		if (i+1 == len(all) || all[i+1].Path != m.Path) && f.Count > shownPer[f.Path] {
			res.Lines = append(res.Lines, fmt.Sprintf("… %d more matches in this file (raise --max-per-file)", f.Count-shownPer[f.Path]))
		}
		if budget <= 0 {
			break
		}
	}
	res.Footer = []string{fmt.Sprintf("%s in %s (%s)", plural(sum.Total, "match"), plural(len(sum.Files), "file"), scanned(sum))}
	window := all[start:shown]
	res.Data = map[string]any{"matches": nonNil(window), "total": sum.Total, "files": len(sum.Files), "scanned": sum.Scanned}
	res.Page = &core.Page{Unit: "matches", Start: start, End: shown, Total: len(all),
		Next: map[string]string{"offset": strconv.Itoa(shown)}}
	return res
}

func nonNil(m []Match) []Match {
	if m == nil {
		return []Match{}
	}
	return m
}

// contextLines reads -C, overridden per side by -A and -B, as in grep.
func contextLines(in *core.Input) (before, after int) {
	before, after = in.Int("context"), in.Int("context")
	if in.IsSet("before") {
		before = in.Int("before")
	}
	if in.IsSet("after") {
		after = in.Int("after")
	}
	return before, after
}
