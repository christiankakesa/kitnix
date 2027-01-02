// SPDX-License-Identifier: Apache-2.0

// Package search implements `kx search`: a capped, .gitignore-aware regex search.
package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns the `kx search` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "search",
		Summary: "regex search in files; respects .gitignore",
		Args: []core.Arg{
			{Name: "pattern", Usage: "RE2 regex", Required: true},
			{Name: "path", Usage: "files or directories (default .)", Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "glob", Short: "g", Kind: core.Strings, Usage: "only paths matching; !glob excludes"},
			{Name: "ignore-case", Short: "i", Kind: core.Bool, Usage: "case-insensitive"},
			{Name: "fixed", Short: "F", Kind: core.Bool, Usage: "literal text"},
			{Name: "word", Short: "w", Kind: core.Bool, Usage: "whole words"},
			{Name: "context", Short: "C", Kind: core.Int, Usage: "lines around (-A after, -B before)"},
			{Name: "after", Short: "A", Kind: core.Int, Usage: "lines after", Hidden: true},
			{Name: "before", Short: "B", Kind: core.Int, Usage: "lines before", Hidden: true},
			// grep habit: kx always prints line numbers.
			{Name: "line-number", Short: "n", Kind: core.Bool, Usage: "no effect: line numbers are always shown", Hidden: true, NoOp: true},
			{Name: "files", Short: "l", Kind: core.Bool, Usage: "list files only"},
			{Name: "count", Short: "c", Kind: core.Bool, Usage: "match count per file"},
			{Name: "only-matching", Short: "o", Kind: core.Bool, Usage: "only the matches"},
			{Name: "max-per-file", Kind: core.Int, Default: "50", Usage: "matches per file"},
			{Name: "hidden", Kind: core.Bool, Usage: "include dot files"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "include ignored files"},
			// Not in the help: the hint under a cut line names it.
			{Name: "width", Kind: core.Int, Default: "240", Usage: "characters per line", Hidden: true},
		},
		Examples: []string{`kx search 'func \w+Handler' internal -g '*.go'`},
		Access:   access,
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
	Gate       *gate.Gate
	Globs      []string
	Before     int // context lines before each match
	After      int // context lines after each match
	MaxPerFile int
	Only       bool      // each match alone, not the lines with a match
	Width      int       // characters kept of a line
	Stdin      io.Reader // what the path - stands for; nil: a file of that name
	Walk       fsx.WalkOptions
}

// Match is one matching line, or with Options.Only one match in it.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"` // 1-based byte column of the match start
	Text string `json:"text"`
	// The length of the line if Text is only a part of it.
	chars, bytes int
}

// FileResult holds the matches in one file.
type FileResult struct {
	Path    string
	Count   int            // all matches in the file, see Summary.Total
	Matches []Match        // at most Options.MaxPerFile
	Context map[int]string // context lines by line number
}

// Summary of a search.
type Summary struct {
	Files         []*FileResult
	Scanned       int
	SkippedBinary int
	SkippedLarge  int
	Total         int           // matching lines, or with Options.Only matches, all files
	Missing       []string      // given paths that could not be read, when others could
	Unreadable    []string      // files and directories found below them that could not be read
	Hidden        []string      // dot files and, with a / at the end, dot directories found below them; the likely ones first
	Links         *fsx.LinksOut // links found below them that lead out and were not followed
	Names         []string      // without any match: files whose path matches the pattern
	GlobHint      string        // when the globs left no file to search: which files there are
}

type job struct {
	display, osPath string
	idx             int
	named           bool      // given by the user, not found by walking
	noFile          bool      // a link to a folder or to nothing: only its name counts
	stdin           io.Reader // to read instead of a file
}

// Search runs the search. It returns files with at least one match, in walk order.
func Search(ctx context.Context, o Options) (*Summary, error) {
	globs, bad := fsx.ParseGlobs(o.Globs)
	if globs == nil {
		return nil, core.UsageErr(fsx.GlobHelp, "bad --glob %q", bad)
	}
	var jobs []job
	resolve := func(p string) string {
		if filepath.IsAbs(p) || o.Dir == "" {
			return p
		}
		return filepath.Join(o.Dir, p)
	}
	whole := func(p string) string { // the same for . and for its whole path
		p = resolve(p)
		if plain, err := fsx.PlainPath(p); err == nil { // link/.. is not here
			p = plain
		}
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return filepath.Clean(p)
	}
	var named []string
	isNamed := map[string]bool{}
	for _, p := range o.Paths {
		if !piped(p, o.Stdin) {
			named = append(named, resolve(p))
			isNamed[whole(p)] = true
		}
	}
	// A glob with a "/" can fit other files of a directory if the search starts there. So one that the
	// call names is not sure to be searched for all that --hidden would find. But **/x is the same from
	// anywhere.
	fromHere := slices.ContainsFunc(o.Globs, func(g string) bool {
		g = strings.TrimPrefix(strings.TrimPrefix(g, "!"), "./")
		return strings.Contains(strings.TrimPrefix(g, "**/"), "/")
	})
	links := fsx.NewLinksOut(o.Dir, named)
	var missing, unreadable, hiddenFiles, hiddenDirs []string
	// One bad path among several should not hide the others: it is only an
	// error when all are bad.
	var failed error // of the last bad path
	giveUp := func(p string, err error) {
		failed = core.PathErr(p, err)
		missing = append(missing, core.AsError(failed).Msg)
	}
	read := false // the piped text, which can be read once
	for _, p := range o.Paths {
		if piped(p, o.Stdin) {
			if !read {
				jobs = append(jobs, job{display: p, idx: len(jobs), named: true, stdin: o.Stdin})
			}
			read = true
			continue
		}
		osPath := resolve(p)
		st, err := o.Gate.Stat(osPath)
		if err != nil {
			giveUp(p, err)
			continue
		}
		if !st.IsDir() {
			jobs = append(jobs, job{display: filepath.ToSlash(p), osPath: osPath, idx: len(jobs), named: true})
			continue
		}
		display := func(rel string) string {
			if p == "." || p == "./" {
				return rel
			}
			return fsx.Display(p, rel)
		}
		walk, root := o.Walk, whole(p)
		walk.OnUnreadable = func(rel string, _ error) { unreadable = append(unreadable, display(rel)+"/") }
		walk.OnHidden = func(e fsx.Entry) {
			name := display(e.Rel)
			searched := isNamed[filepath.Join(root, filepath.FromSlash(e.Rel))] && (!e.Dir || !fromHere)
			switch {
			case searched || !globs.Leave(e.Rel, name, e.Dir):
			case e.Dir:
				hiddenDirs = append(hiddenDirs, name+"/")
			case e.D.Type().IsRegular(), e.D.Type()&os.ModeSymlink != 0 && !links.ToNoFile(e):
				hiddenFiles = append(hiddenFiles, name)
			}
		}
		err = o.Gate.Walk(ctx, osPath, walk, func(e fsx.Entry) error {
			if e.Dir || !e.D.Type().IsRegular() && e.D.Type()&os.ModeSymlink == 0 {
				return nil
			}
			if !globs.Match(e.Rel, display(e.Rel)) || links.LeadOut(e, display(e.Rel)) {
				return nil
			}
			jobs = append(jobs, job{display: display(e.Rel), osPath: e.Path, idx: len(jobs), noFile: links.ToNoFile(e)})
			return nil
		})
		if err != nil {
			giveUp(p, err)
		}
	}

	pre := prefilter(o.Pattern)
	results := make([]scanResult, len(jobs)) // each written by one worker
	sum := &Summary{Unreadable: unreadable, Hidden: slices.Concat(hiddenDirs, hiddenFiles), Links: links}
	if slices.ContainsFunc(o.Globs, func(g string) bool { return !strings.HasPrefix(g, "!") }) {
		sum.Hidden = slices.Concat(hiddenFiles, hiddenDirs) // these match, and of the directories it is not known
	}
	if len(jobs) == 0 && len(links.Found) == 0 {
		sum.GlobHint = globs.Hint()
	}
	work := make(chan job)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				if err := core.Guard("kx search", func() { results[j.idx] = scanFile(ctx, j, o, pre) }); err != nil {
					results[j.idx] = scanResult{status: scanError, err: err}
				}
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
	for i, r := range results {
		switch r.status {
		case scanOK:
			sum.Scanned++
		case scanBinary:
			sum.SkippedBinary++
		case scanLarge:
			sum.SkippedLarge++
		case scanNothing:
		case scanError:
			if j := jobs[i]; j.named {
				giveUp(j.display, r.err)
			} else {
				sum.Unreadable = append(sum.Unreadable, j.display)
			}
		}
		if r.file != nil {
			sum.Files = append(sum.Files, r.file)
			sum.Total += r.file.Count
		}
	}
	if failed != nil && len(missing) == len(o.Paths) {
		return nil, failed
	}
	sum.Missing = missing
	if sum.Total == 0 {
		for _, j := range jobs {
			if j.stdin == nil && o.matches(j.display) {
				sum.Names = append(sum.Names, j.display)
			}
		}
	}
	return sum, nil
}

// matches reports whether the pattern matches s, with Only not just as an empty
// text.
func (o Options) matches(s string) bool {
	if !o.Only {
		return o.Pattern.MatchString(s)
	}
	return slices.ContainsFunc(o.Pattern.FindAllStringIndex(s, -1), func(loc []int) bool { return loc[0] < loc[1] })
}

// prefilter returns the pattern in a form that is matched against a whole
// file first, to skip the line scan of files without a match. It must accept
// every file that has a matching line, so it is nil for a pattern where that
// is not certain.
func prefilter(p *regexp.Regexp) *regexp.Regexp {
	// Multi-line mode makes ^ and $ match at every line.
	s := "(?m)" + p.String()
	tree, err := syntax.Parse(s, syntax.Perl)
	if err != nil || anchorsText(tree) {
		return nil
	}
	pre, err := regexp.Compile(s)
	if err != nil {
		return nil
	}
	return pre
}

// anchorsText reports whether a pattern has an anchor to the start or end of
// the text, which is each line in the scan but the file in the prefilter:
// \A, \z, or ^ and $ after (?-m).
func anchorsText(re *syntax.Regexp) bool {
	return re.Op == syntax.OpBeginText || re.Op == syntax.OpEndText || slices.ContainsFunc(re.Sub, anchorsText)
}

// withoutCR drops the carriage returns the line scan drops too, so that $
// matches at the end of a Windows line.
func withoutCR(data []byte) []byte {
	if bytes.Contains(data, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	return bytes.TrimSuffix(data, []byte("\r"))
}

type scanStatus int

const (
	scanOK scanStatus = iota
	scanBinary
	scanLarge
	scanNothing // no file: a link to a directory or to nothing, a device
	scanError   // see scanResult.err
)

type scanResult struct {
	status scanStatus
	file   *FileResult // nil without a match
	err    error
}

// content reads what to search. Without any, status says why.
func (j job) content(g *gate.Gate) (data []byte, status scanStatus, err error) {
	if j.stdin != nil {
		data, err = io.ReadAll(io.LimitReader(j.stdin, MaxFileSize+1))
		switch {
		case err != nil:
			return nil, scanError, err
		case len(data) > MaxFileSize:
			return nil, scanLarge, nil
		}
		return data, scanOK, nil
	}
	if j.noFile {
		return nil, scanNothing, nil
	}
	f, err := g.Open(j.osPath)
	switch {
	case !j.named && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fsx.ErrSpecial)):
		return nil, scanNothing, nil
	case err != nil:
		return nil, scanError, err
	}
	defer f.Close()
	st, err := f.Stat()
	switch {
	case err != nil:
		return nil, scanError, err
	case st.IsDir(), !j.named && fsx.IsSpecial(st):
		return nil, scanNothing, nil
	}
	data, err = fsx.ReadAll(f, MaxFileSize)
	var size *fsx.SizeError
	if errors.As(err, &size) {
		return nil, scanLarge, nil
	}
	if err != nil {
		return nil, scanError, err
	}
	return data, scanOK, nil
}

// When ctx ends it stops with what it has: the caller looks, too.
func scanFile(ctx context.Context, j job, o Options, pre *regexp.Regexp) scanResult {
	data, status, err := j.content(o.Gate)
	if status != scanOK {
		return scanResult{status: status, err: err}
	}
	if fsx.IsBinary(data) {
		return scanResult{status: scanBinary}
	}
	if pre != nil && !anyMatch(ctx, pre, withoutCR(data), 1<<20) {
		return scanResult{}
	}
	lines := bytes.Split(data, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	r := &FileResult{Path: j.display}
	for i, l := range lines {
		if i%256 == 0 && ctx.Err() != nil { // not for each line: all workers ask the same one
			break
		}
		l = bytes.TrimSuffix(l, []byte("\r"))
		if o.Only {
			r.addEach(l, i+1, o)
			continue
		}
		loc := o.Pattern.FindIndex(l)
		if loc == nil {
			continue
		}
		r.Count++
		if len(r.Matches) >= o.MaxPerFile {
			continue
		}
		m := Match{Path: j.display, Line: i + 1, Col: loc[0] + 1, Text: core.ClipAround(string(l), loc[0], loc[1], o.Width)}
		if core.Clipped(string(l), o.Width) {
			m.chars, m.bytes = utf8.RuneCount(l), len(l)
		}
		r.Matches = append(r.Matches, m)
		if o.Before > 0 || o.After > 0 {
			if r.Context == nil {
				r.Context = map[int]string{}
			}
			for k := max(0, i-o.Before); k <= min(len(lines)-1, i+o.After); k++ {
				if k != i {
					r.Context[k+1] = core.ClipLine(string(bytes.TrimSuffix(lines[k], []byte("\r"))), o.Width)
				}
			}
		}
	}
	if r.Count == 0 {
		return scanResult{}
	}
	return scanResult{file: r}
}

// anyMatch is pre.Match in parts of whole lines with size bytes or more, since nothing can
// stop a match that has begun. A match of the pattern is in one line, and so in one part.
func anyMatch(ctx context.Context, pre *regexp.Regexp, data []byte, size int) bool {
	for len(data) > size && ctx.Err() == nil {
		end := bytes.IndexByte(data[size:], '\n')
		if end < 0 {
			break
		}
		if pre.Match(data[:size+end+1]) {
			return true
		}
		data = data[size+end+1:]
	}
	return ctx.Err() == nil && pre.Match(data)
}

// addEach adds each match in a line, without the empty ones that a pattern such
// as x* has everywhere.
func (r *FileResult) addEach(line []byte, n int, o Options) {
	for _, loc := range o.Pattern.FindAllIndex(line, -1) {
		if loc[0] == loc[1] {
			continue
		}
		r.Count++
		if len(r.Matches) >= o.MaxPerFile {
			continue
		}
		text := string(line[loc[0]:loc[1]])
		m := Match{Path: r.Path, Line: n, Col: loc[0] + 1, Text: core.ClipLine(text, o.Width)}
		if core.Clipped(text, o.Width) {
			m.chars, m.bytes = utf8.RuneCountInString(text), len(text)
		}
		r.Matches = append(r.Matches, m)
	}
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

// piped reports whether a path stands for the standard input.
func piped(p string, stdin io.Reader) bool { return p == "-" && stdin != nil }

// given are the paths of a call.
func given(in *core.Input) []string {
	if len(in.Args) < 2 {
		return []string{"."}
	}
	return in.Args[1:]
}

func access(in *core.Input) []gate.Access {
	files := slices.DeleteFunc(slices.Clone(given(in)), func(p string) bool { return piped(p, in.Stdin) })
	return in.Access(gate.Read, true, files...)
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
	paths := given(in)
	maxPer := in.Int("max-per-file")
	if maxPer <= 0 {
		return nil, core.UsageErr("use --max-per-file 1 or more", "--max-per-file must be positive")
	}
	before, after := contextLines(in)
	if before < 0 || after < 0 {
		return nil, core.UsageErr("use -C, -A or -B with 0 or more", "context lines must not be negative")
	}
	if in.Bool("only-matching") && before+after > 0 {
		return nil, core.UsageErr("leave out -o to see the lines around, or -C, -A and -B", "--only-matching shows no context lines")
	}
	width, err := in.Width()
	if err != nil {
		return nil, err
	}
	stored := MaxStored
	if in.WholeData() {
		stored = math.MaxInt
		if !in.IsSet("width") {
			width = MaxFileSize
		}
	}
	in.Piped = in.Stdin != nil && slices.Contains(paths, "-")
	sum, err := Search(ctx, Options{
		Pattern: re, Paths: paths, Dir: in.Dir, Globs: in.Strings("glob"),
		Gate: in.Gate, Before: before, After: after, MaxPerFile: stored, Only: in.Bool("only-matching"), Width: width, Stdin: in.Stdin,
		Walk: fsx.WalkOptions{Hidden: in.Bool("hidden"), NoIgnore: in.Bool("no-ignore")},
	})
	if err != nil {
		return nil, err
	}
	res := result(in, sum)
	if f, ok := in.Stdin.(*os.File); ok && len(in.Args) == 1 && givesText(f) {
		res.Notes = append(res.Notes, "note: this searched the folder, not the standard input; to search that, add - as the path")
	}
	return res, nil
}

func result(in *core.Input, sum *Summary) *core.Result {
	if sum.Total == 0 {
		res := &core.Result{Exit: core.ExitNoMatch, Lines: []string{"no matches (" + scanned(sum) + ")"}}
		data := withSkipped(in, map[string]any{"matches": []Match{}, "total": 0, "files": 0, "scanned": sum.Scanned}, sum)
		hint := nameHint(in.Arg(0), sum.Names)
		if sum.GlobHint != "" {
			hint = sum.GlobHint
		}
		if hint != "" {
			res.Lines = append(res.Lines, strings.Split(hint, "\n")...)
			data["hint"] = hint
		}
		res.Data = data
		return res
	}
	if in.Bool("files") || in.Bool("count") {
		return fileList(in, sum)
	}
	return matchList(in, sum)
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
		return "kx search looks inside files, not at file or directory names; to find files by name use kx tree --glob '*name*'"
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
	if n := len(s.Hidden); n > 0 {
		list := strings.Join(s.Hidden[:min(n, 3)], ", ")
		if n > 3 {
			list += ", …"
		}
		parts = append(parts, fmt.Sprintf("%d skipped without --hidden: %s", n, list))
	}
	for _, m := range s.Missing {
		parts = append(parts, "skipped "+m)
	}
	if n := len(s.Unreadable); n > 0 {
		names := strings.Join(s.Unreadable[:min(n, 3)], ", ")
		if n > 3 {
			names += ", …"
		}
		parts = append(parts, fmt.Sprintf("%d not readable: %s", n, names))
	}
	if note := s.Links.Note(); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, ", ")
}

// maxHidden bounds the list of dot files in the data, as they must not push out the matches.
const maxHidden = 100

// withSkipped adds what was not searched to a --json payload, if anything.
func withSkipped(in *core.Input, data map[string]any, s *Summary) map[string]any {
	skipped := map[string]any{}
	if s.SkippedBinary > 0 {
		skipped["binary"] = s.SkippedBinary
	}
	if s.SkippedLarge > 0 {
		skipped["large"] = s.SkippedLarge
	}
	if n := len(s.Hidden) - maxHidden; n > 0 && !in.WholeData() {
		skipped["hidden"] = append(slices.Clone(s.Hidden[:maxHidden]), fmt.Sprintf("… more: %d", n))
	} else if len(s.Hidden) > 0 {
		skipped["hidden"] = s.Hidden
	}
	if len(s.Missing) > 0 {
		skipped["missing"] = s.Missing
	}
	if len(s.Unreadable) > 0 {
		skipped["unreadable"] = s.Unreadable
	}
	if len(s.Links.Found) > 0 {
		skipped["links"] = s.Links.List(in.WholeData())
	}
	if len(skipped) > 0 {
		data["skipped"] = skipped
	}
	return data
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
	res.Data = withSkipped(in, map[string]any{"files": data, "total": sum.Total, "file_count": len(sum.Files), "scanned": sum.Scanned}, sum)
	res.Page = core.OffsetPage("files", start, end, len(sum.Files), 0)
	res.Page.Items = "files"
	return res
}

// matchList prints matches grouped by file. --offset and --limit count
// matches; the line budget (--limit) also bounds headers and context.
func matchList(in *core.Input, sum *Summary) *core.Result {
	// The per-file cap spreads results over files; with a single file it only
	// applies when asked for, so paging can walk the whole file.
	capPer := math.MaxInt // of those stored
	if len(sum.Files) > 1 && !in.WholeData() || in.IsSet("max-per-file") {
		capPer = in.Int("max-per-file")
	}
	var all []Match
	more, crowded := 0, 0
	shownPer := map[string]int{}
	for _, f := range sum.Files {
		m := f.Matches[:min(len(f.Matches), capPer)]
		if n := f.Count - len(m); n > 0 {
			more += n
			crowded++
		}
		shownPer[f.Path] = len(m)
		all = append(all, m...)
	}
	byPath := map[string]*FileResult{}
	for _, f := range sum.Files {
		byPath[f.Path] = f
	}
	start := min(in.Offset, len(all))
	res := &core.Result{Truncated: more > 0}
	if in.JSON && more > 0 { // the text says it below each of the files
		how := "raise --max-per-file"
		if capPer >= MaxStored {
			how = "narrow the pattern"
		}
		res.Notes = []string{fmt.Sprintf("%s in %s left out: at most %d per file (%s)", plural(more, "match"), plural(crowded, "file"), min(capPer, MaxStored), how)}
	}
	var ends []int
	budget := in.MaxItems()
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
		if in.Bool("only-matching") {
			lo = m.Line // also when the line had a match before
		}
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
			how := "raise --max-per-file"
			if shownPer[f.Path] >= MaxStored {
				how = fmt.Sprintf("at most %d per file are kept: narrow the pattern", MaxStored)
			}
			res.Lines = append(res.Lines, fmt.Sprintf("… %d more matches in this file (%s)", f.Count-shownPer[f.Path], how))
		}
		ends = append(ends, len(res.Lines))
		if budget <= 0 {
			break
		}
	}
	res.Footer = []string{fmt.Sprintf("%s in %s (%s)", plural(sum.Total, "match"), plural(len(sum.Files), "file"), scanned(sum))}
	window := all[start:shown]
	chars, size := 0, 0
	for _, m := range window {
		chars, size = max(chars, m.chars), max(size, m.bytes)
	}
	fits := size <= core.MaxBytes/2
	switch {
	case chars == 0:
	case in.Bool("only-matching") && fits:
		res.Footer = append(res.Footer, fmt.Sprintf("hint: long matches are cut; --width %d shows them whole", chars))
	case in.Bool("only-matching"):
	case fits:
		res.Footer = append(res.Footer, fmt.Sprintf("hint: long lines are cut around the match; --width %d shows them whole, -o the matches alone", chars))
	default:
		res.Footer = append(res.Footer, "hint: long lines are cut around the match; -o shows the matches alone")
	}
	// The lines are cut already: leave room for the line number and the marks.
	res.Width = max(core.MaxLineRunes, 2*min(in.Int("width"), MaxFileSize))
	res.Data = withSkipped(in, map[string]any{"matches": nonNil(window), "total": sum.Total, "files": len(sum.Files), "scanned": sum.Scanned}, sum)
	res.Page = &core.Page{Unit: "matches", Start: start, End: shown, Total: len(all), Items: "matches", LineEnds: ends,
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
	const most = 100_000 // more than any output shows
	return min(before, most), min(after, most)
}
