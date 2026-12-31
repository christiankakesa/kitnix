// SPDX-License-Identifier: Apache-2.0

// Package edit implements `kx edit`: exact, unique text replacement with an
// atomic write. It fails, without touching the file, when the old text is
// missing or not unique.
package edit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns the `kx edit` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "edit",
		Summary: "exact text replacement; fails if --old is missing or not unique",
		Args:    []core.Arg{{Name: "file", Usage: "file to change or create; not with @@@ file lines"}},
		Flags: []core.Flag{
			{Name: "old", Kind: core.String, Usage: "exact text to replace"},
			{Name: "new", Kind: core.String, Usage: "replacement, may be empty"},
			{Name: "all", Kind: core.Bool, Usage: "every occurrence"},
			{Name: "old-file", Kind: core.String, Usage: "read --old from a file"},
			{Name: "new-file", Kind: core.String, Usage: "read --new from a file"},
			{Name: "edits", Kind: core.String, Usage: `JSON [{"old":…,"new":…,"all":false}], or @@@ text`},
			{Name: "stdin", Kind: core.Bool, Usage: "read --edits from stdin", CLIOnly: true},
			{Name: "create", Kind: core.Bool, Usage: "new file from --new"},
			{Name: "dry-run", Kind: core.Bool, Usage: "check, do not write"},
			{Name: "show", Kind: core.Bool, Usage: "print changed lines"},
		},
		Notes: []string{
			"many files, all or nothing: --edits/--stdin, whole lines, markers: @@@ file PATH, @@@ old (old all|old part), @@@ new; @@@ create PATH (@@@@ if text has @@@)",
		},
		Examples: []string{"kx edit main.go --old 'x := 1' --new 'x := 2'"},
		NoPaging: true,
		Access:   access,
		Run:      run,
	}
}

// access lists the files that change or are made, and those that --old-file and
// --new-file name. A dry run only reads them all.
func access(in *core.Input) []gate.Access {
	raw, err := rawEdits(in)
	if err != nil {
		return nil // Run fails for the same reason
	}
	kind := gate.Write
	if in.Bool("dry-run") {
		kind = gate.Read
	}
	if isPatch(raw) {
		sections, err := parsePatch(raw, in.Arg(0))
		if err != nil {
			return nil
		}
		list := make([]gate.Access, len(sections))
		for i, s := range sections {
			p, _ := s.osPath(in) //nolint:errcheck // the path is then as given: the gate finds out the same, and so does open
			list[i] = gate.Access{Kind: kind, Given: s.path, Path: p}
		}
		return list
	}
	list := in.Access(kind, false, in.Args...)
	for _, f := range []string{"old-file", "new-file"} {
		if in.IsSet(f) {
			list = append(list, in.Access(gate.Read, false, in.String(f))...)
		}
	}
	return list
}

// Edit is one replacement.
type Edit struct {
	Old string `json:"old"`
	New string `json:"new"`
	All bool   `json:"all,omitempty"`
}

// Change reports what one Edit did.
type Change struct {
	Count    int   `json:"count"`     // occurrences replaced
	Lines    []int `json:"lines"`     // 1-based line of each replacement, in the new content
	OldLines int   `json:"old_lines"` // lines spanned by the old text
	NewLines int   `json:"new_lines"` // lines spanned by the new text
}

// errManyMatches is the cause when the text is there more than once: the file
// is surely the one meant.
var errManyMatches = errors.New("not unique")

// allCRLF reports whether every line of s ends as on Windows.
func allCRLF(s string) bool {
	n := strings.Count(s, "\n")
	return n > 0 && n == strings.Count(s, "\r\n")
}

// Apply applies edits in order to content. It returns the new content and one
// Change per edit, or an *core.Error naming the first edit that failed.
func Apply(path, content string, edits []Edit) (string, []Change, error) {
	original, work := content, newEffort()
	changes := make([]Change, 0, len(edits))
	for i, e := range edits {
		prefix := ""
		if len(edits) > 1 {
			prefix = fmt.Sprintf("edit %d of %d: ", i+1, len(edits))
		}
		out, ch, err := applyOne(path, content, e, flagWords(prefix), work)
		if err != nil {
			if content != original {
				_, ch, unedited := applyOne(path, original, e, flagWords(prefix), work)
				err = afterOthers(err, unedited, ch, prefix+"--old", path)
			}
			return "", nil, err
		}
		content = out
		changes = append(changes, ch)
	}
	return content, changes, nil
}

// afterOthers is the error of an edit that failed with err after others changed
// the text. Nothing is written then, so what it says must be true for the file
// as it is. unedited and ch are what the same edit gives on that file. what is
// the name of the old text.
func afterOthers(err, unedited error, ch Change, what, path string) error {
	many, manyBefore := errors.Is(err, errManyMatches), errors.Is(unedited, errManyMatches)
	if many == manyBefore && unedited != nil {
		return unedited
	}
	if !many {
		where := ""
		if len(ch.Lines) > 0 { // the other lines are those after the change
			where = fmt.Sprintf(" at L%d", ch.Lines[0])
			if n := len(ch.Lines) - 1; n > 0 {
				where += " and " + plural(n, "more place")
			}
		}
		return core.Errf(core.ExitPrecondition, "put both changes in one edit",
			"%s is in %s%s, but an edit before it in this call changes it", what, path, where)
	}
	e := *core.AsError(err)
	e.Msg += " as the edits before it in this call leave it"
	return &e
}

// words are what the errors of an edit call things.
type words struct {
	prefix   string // starts the message
	old, new string // the names of the texts
	unique   string // what to do when the old text is there %d times
	whole    bool   // the old text is whole lines
}

func flagWords(prefix string) words {
	return words{prefix: prefix, old: "--old", new: "--new", unique: "add surrounding lines to --old so it is unique, or pass --all to replace all %d"}
}

// applyOne applies one edit.
func applyOne(path, content string, e Edit, say words, work *effort) (string, Change, error) {
	if e.Old == "" {
		return "", Change{}, core.UsageErr("give the exact text to replace with --old", "%s%s is empty", say.prefix, say.old)
	}
	old, nw := e.Old, e.New
	n := strings.Count(content, old)
	if (n == 0 && strings.Contains(content, "\r\n") || allCRLF(content)) && strings.Contains(old, "\n") && !strings.Contains(old, "\r\n") {
		// The file uses CRLF but the agent sent LF: match in the file's
		// convention. "\nb" would match inside "\r\nb" and leave the "\r".
		old = strings.ReplaceAll(old, "\n", "\r\n")
		nw = strings.ReplaceAll(strings.ReplaceAll(nw, "\r\n", "\n"), "\n", "\r\n")
		n = strings.Count(content, old)
	}
	if !strings.Contains(old, "\n") && strings.Contains(nw, "\n") && !strings.Contains(nw, "\r\n") && allCRLF(content) {
		nw = strings.ReplaceAll(nw, "\n", "\r\n")
	}
	if n == 0 {
		return "", Change{}, notFound(path, content, e, say, work)
	}
	if n > 1 && !e.All {
		lines := occurrenceLines(content, old, 10)
		e := core.Errf(core.ExitPrecondition,
			strings.ReplaceAll(say.unique, "%d", strconv.Itoa(n)),
			"%s%s found %d times in %s (%s)", say.prefix, say.old, n, path, fmtLines(lines, n))
		e.Err = errManyMatches
		return "", Change{}, e
	}
	if first := strings.Index(content, old); !e.All && strings.Contains(content[first+1:], old) {
		// As "| |" in "| | |": which one is meant?
		return "", Change{}, overlap(say.prefix+say.old, path, occurrenceLines(content, old, 1)[0])
	}
	ch := Change{Count: n, OldLines: strings.Count(old, "\n") + 1, NewLines: strings.Count(nw, "\n") + 1}
	if nw == "" {
		ch.NewLines = 0
	}
	var b strings.Builder
	rest := content
	line := 1
	for {
		k := strings.Index(rest, old)
		if k < 0 {
			break
		}
		before := rest[:k]
		if old[0] == '\n' && !strings.HasPrefix(nw, "\n") {
			before = strings.TrimSuffix(before, "\r") // the other half of the line break
		}
		b.WriteString(before)
		line += strings.Count(before, "\n")
		ch.Lines = append(ch.Lines, line)
		b.WriteString(nw)
		line += strings.Count(nw, "\n")
		rest = rest[k+len(old):]
		if !e.All {
			break
		}
	}
	b.WriteString(rest)
	return b.String(), ch, nil
}

// overlap is the error for a text that is there twice, the second time starting
// inside the first.
func overlap(what, path string, line int) error {
	e := core.Errf(core.ExitPrecondition, "add the text around it so it is unique",
		"%s found 2 times in %s, one over the other (L%d)", what, path, line)
	e.Err = errManyMatches
	return e
}

func occurrenceLines(content, old string, max int) []int {
	var out []int
	off := 0
	line := 1
	for len(out) < max {
		k := strings.Index(content[off:], old)
		if k < 0 {
			break
		}
		line += strings.Count(content[off:off+k], "\n")
		out = append(out, line)
		line += strings.Count(old, "\n")
		off += k + len(old)
	}
	return out
}

func fmtLines(lines []int, total int) string {
	var parts []string
	for i, l := range lines {
		if i == 0 || l != lines[i-1] { // several in one line
			parts = append(parts, "L"+strconv.Itoa(l))
		}
	}
	s := strings.Join(parts, ", ")
	if total > len(lines) {
		s += ", …"
	}
	return s
}

// notFound explains why the old text was not found and what to do next.
func notFound(path, content string, e Edit, say words, work *effort) error {
	q := core.Quote(path)
	prefix, oldName, newName := say.prefix, say.old, say.new
	if l, ok := fuzzyLine(content, e.Old); ok {
		return core.Errf(core.ExitPrecondition,
			fmt.Sprintf("kx read %s --lines %d:%d and copy the text exactly", q, max(1, l-2), l+strings.Count(e.Old, "\n")+2),
			"%s%s not found in %s; L%d matches except for whitespace (indentation, tabs or line endings)", prefix, oldName, path, l)
	}
	// A short --new (like "x") appears by chance; only trust a substantial one.
	if len(strings.TrimSpace(e.New)) >= 6 && strings.Contains(content, e.New) {
		l := occurrenceLines(content, e.New, 1)[0]
		return core.Errf(core.ExitPrecondition,
			fmt.Sprintf("the edit may already be applied; check with kx read %s --lines %d:%d", q, max(1, l-2), l+strings.Count(e.New, "\n")+2),
			"%s%s not found in %s, but %s is already present at L%d", prefix, oldName, path, newName, l)
	}
	if c, ok := findClosest(content, e.Old, say.whole, work); ok {
		return core.Errf(core.ExitPrecondition,
			fmt.Sprintf("kx read %s --lines %d:%d and copy the text exactly", q, max(1, c.from-2), c.to+2),
			"%s%s not found in %s; %s", prefix, oldName, path, c.describe(oldName))
	}
	if !say.whole {
		if c, ok := closestPart(content, e.Old); ok {
			return core.Errf(core.ExitPrecondition,
				fmt.Sprintf("kx read %s --lines %d:%d and copy the text exactly", q, c.at, c.at),
				"%s%s not found in %s; %s", prefix, oldName, path, c.describe(oldName))
		}
	}
	first := firstLine(e.Old)
	if first != "" {
		for i, line := range strings.Split(content, "\n") {
			if strings.TrimSpace(line) == first {
				return core.Errf(core.ExitPrecondition,
					fmt.Sprintf("kx read %s --lines %d:%d and copy the text exactly", q, i+1, i+1+strings.Count(e.Old, "\n")+2),
					"%s%s not found in %s; its first line matches L%d but later lines differ", prefix, oldName, path, i+1)
			}
		}
	}
	next := "kx read " + q + " to see the current text"
	if r := []rune(first); len(r) > 60 {
		first = string(r[:60])
	}
	if first != "" {
		search := "kx search -F "
		if strings.HasPrefix(first, "-") { // a list item, not a flag
			search += "-- "
		}
		search += core.Quote(first)
		// In this file it finds only what is there.
		if strings.Contains(content, first) {
			next = search + " " + q + " to locate it, or kx read " + q
		} else {
			next += "; if it is in another file, " + search
		}
	}
	return core.Errf(core.ExitPrecondition, next, "%s%s not found in %s", prefix, oldName, path)
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

// fuzzyLine finds old in content ignoring all differences in whitespace and
// returns the 1-based line where the match starts.
func fuzzyLine(content, old string) (int, bool) {
	nc, idx := squash(content)
	no, _ := squash(old)
	if no == "" {
		return 0, false
	}
	k := strings.Index(nc, no)
	if k < 0 {
		return 0, false
	}
	return strings.Count(content[:idx[k]], "\n") + 1, true
}

// squash removes all whitespace. idx maps each kept byte to its offset in s.
func squash(s string) (string, []int) {
	var b strings.Builder
	idx := make([]int, 0, len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsSpace(r) {
			b.WriteString(s[i : i+size]) // a byte that is not UTF-8 stays as it is
			for range size {
				idx = append(idx, i)
			}
		}
		i += size
	}
	return b.String(), idx
}

// create makes a new file from --new or --new-file, and the folders it needs.
// O_EXCL makes the check and the creation one step: of two agents that make
// the same file at once, one gets the error.
func create(in *core.Input) (*core.Result, error) {
	for _, f := range []string{"old", "old-file", "edits", "stdin", "all"} {
		if in.IsSet(f) {
			return nil, core.UsageErr("kx edit FILE --create --new TEXT", "--create and --%s cannot be combined", f)
		}
	}
	if !in.IsSet("new") && !in.IsSet("new-file") {
		return nil, core.UsageErr("kx edit FILE --create --new TEXT (or --new-file F)", "missing --new")
	}
	text, err := textFlag(in, "new")
	if err != nil {
		return nil, err
	}
	name, dry := in.Arg(0), in.Bool("dry-run")
	p := in.Path(name)
	exists := core.Errf(core.ExitPrecondition, "choose another name, or change the file with --old and --new", "%s already exists", name)
	if _, err := in.Gate.Lstat(p); err == nil {
		return nil, exists
	} else if name != "" && os.IsPathSeparator(name[len(name)-1]) { // named as a folder
		if errors.Is(err, fs.ErrNotExist) {
			err = syscall.EISDIR
		}
		return nil, core.PathErr(name, err)
	}
	if !dry {
		dir, base := fsx.Split(p)
		if base != "." && base != ".." { // these can be no file, and Create says so
			if err := in.Gate.MkdirAll(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, core.PathErr(name, err)
			}
		}
		f, err := in.Gate.Create(p)
		if errors.Is(err, fs.ErrExist) {
			return nil, exists
		}
		if err != nil {
			return nil, core.PathErr(name, err)
		}
		_, err = f.WriteString(text)
		if err = errors.Join(err, f.Close()); err != nil {
			_ = in.Gate.Remove(p)
			return nil, core.PathErr(name, err)
		}
	}
	return createReport(in, name, text, dry), nil
}

func createReport(in *core.Input, name, text string, dry bool) *core.Result {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	verb := "ok"
	if dry {
		verb = "ok (dry run, not written)"
	}
	res := &core.Result{Lines: []string{verb + " " + name + ": new file, " + plural(lines, "line")},
		Data: map[string]any{"path": name, "created": !dry, "lines": lines}}
	if in.Bool("show") && lines > 0 {
		res.Lines = append(res.Lines, showLines(text, []Change{{Lines: []int{1}, NewLines: lines}})...)
	}
	return res
}

// maxFile is the largest file edit changes: it holds the text several times.
const maxFile = 1 << 30

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	raw, err := rawEdits(in)
	if err != nil {
		return nil, err
	}
	res, err := change(ctx, in, raw)
	where := folder(in, raw)
	if err != nil {
		e := core.AsError(err)
		if where == "" || e.Code != core.ExitNotFound && e.Code != core.ExitPrecondition || errors.Is(err, errManyMatches) {
			return nil, err
		}
		named := *e
		first, rest, more := strings.Cut(e.Msg, "\n")
		if named.Msg = first + " (" + where + ")"; more {
			named.Msg += "\n" + rest
		}
		return nil, &named
	}
	if where != "" {
		res.Notes = append(res.Notes, where)
	}
	return res, nil
}

// folder names the folder that relative names start from; "" if there is none.
// An MCP server can run in another checkout of the project than the agent
// works in, where the same names are other files, or none.
func folder(in *core.Input, raw string) string {
	names := in.Args
	if isPatch(raw) {
		sections, err := parsePatch(raw, in.Arg(0))
		if err != nil {
			return ""
		}
		names = nil
		for _, s := range sections {
			names = append(names, s.path)
		}
	}
	if !slices.ContainsFunc(names, func(n string) bool { return !filepath.IsAbs(n) }) {
		return ""
	}
	dir, err := filepath.Abs(in.Path("."))
	if err != nil {
		return ""
	}
	return "in " + filepath.ToSlash(dir)
}

func change(ctx context.Context, in *core.Input, raw string) (*core.Result, error) {
	if isPatch(raw) {
		return runPatch(ctx, in, raw)
	}
	if len(in.Args) == 0 {
		return nil, core.UsageErr("kx edit FILE --old TEXT --new TEXT; see kx help edit", "missing argument <file>")
	}
	if in.Bool("create") {
		return create(in)
	}
	edits, err := gatherEdits(in, raw)
	if err != nil {
		return nil, err
	}
	name := in.Arg(0)
	p := in.Path(name)
	unlock, err := lock(ctx, in, name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	data, err := in.Gate.ReadFile(p, maxFile)
	if err != nil {
		e := core.PathErr(name, err)
		if e.Code == core.ExitNotFound {
			e.Next = "check the path with kx tree; to make a new file: kx edit FILE --create --new TEXT"
		}
		return nil, e
	}
	if fsx.IsBinary(data) {
		return nil, core.Errf(core.ExitPrecondition, "kx edit changes text files only", "%s is binary", name)
	}
	out, changes, err := Apply(name, string(data), edits)
	if err != nil {
		return nil, err
	}
	changed := out != string(data)
	if changed && !in.Bool("dry-run") {
		if same, err := has(in.Gate, p, data); err != nil {
			return nil, core.PathErr(name, err)
		} else if !same {
			return nil, changedMeanwhile(name, "the edit")
		}
		notes := fileNotes(in.Gate, name, p)
		if err := in.Gate.WriteFile(p, []byte(out), 0o644); err != nil {
			return nil, core.PathErr(name, err)
		}
		res := report(in, name, out, changes, changed)
		res.Notes = notes
		return res, nil
	}
	res := report(in, name, out, changes, changed)
	if changed {
		res.Notes = fileNotes(in.Gate, name, p)
	}
	return res, nil
}

// has reports whether a file has this content.
func has(g *gate.Gate, path string, content []byte) (bool, error) {
	now, err := g.ReadFile(path, int64(len(content)))
	var longer *fsx.SizeError
	if errors.As(err, &longer) {
		return false, nil
	}
	return bytes.Equal(now, content), err
}

// fileNotes says what is special about a file before it is replaced.
func fileNotes(g *gate.Gate, name, path string) (notes []string) {
	if g.ReadOnly(path) {
		notes = append(notes, name+" is read-only; kx edit replaces it all the same")
	}
	if n := g.Links(path); n > 1 {
		notes = append(notes, fmt.Sprintf("%s is one of %d hard links to the same file; the others keep the old text", name, n))
	}
	if st, err := g.Stat(path); err == nil && st.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		notes = append(notes, name+" loses its setuid or setgid bit, as with any write")
	}
	return notes
}

// lock keeps other kx calls away from the files, from before they are read
// until the new content is in place. Without it, parallel edits of one file
// would each write the text they read plus their own change, and the last one
// would undo the others.
func lock(ctx context.Context, in *core.Input, names ...string) (func(), error) {
	if in.Bool("dry-run") {
		return func() {}, nil
	}
	paths := make([]string, len(names))
	for i, n := range names {
		paths[i] = in.Path(n)
	}
	unlock, err := in.Gate.Lock(ctx, paths...)
	var pe *fs.PathError
	switch {
	case err == nil:
		return unlock, nil
	case errors.Is(err, gate.ErrRefused):
		return nil, core.PathErr(strings.Join(names, ", "), err)
	case errors.As(err, &pe):
		return nil, core.Errf(core.ExitTimeout, "send the edit again", "%s: %v; nothing was written", filepath.ToSlash(pe.Path), pe.Err)
	}
	return nil, core.Errf(core.ExitTimeout, "", "edit interrupted: %v; nothing was written", err)
}

// changedMeanwhile is for changes by programs that do not know kx's locks.
func changedMeanwhile(name, again string) error {
	return core.Errf(core.ExitPrecondition, "read it again, then send "+again+" again", "%s was changed by another program meanwhile", name)
}

func report(in *core.Input, name, out string, changes []Change, changed bool) *core.Result {
	verb := "ok"
	if in.Bool("dry-run") {
		verb = "ok (dry run, not written)"
	}
	res := &core.Result{Data: map[string]any{"path": name, "changed": changed, "written": changed && !in.Bool("dry-run"), "edits": changes}}
	describe := func(c Change) string {
		s := plural(c.Count, "replacement") + " at " + fmtLines(c.Lines, len(c.Lines))
		if c.OldLines > 1 || c.NewLines > 1 {
			s += fmt.Sprintf(" (%s -> %s)", plural(c.OldLines, "line"), plural(c.NewLines, "line"))
		}
		return s
	}
	switch {
	case !changed:
		res.Lines = []string{verb + " " + name + ": no change (new text equals old)"}
	case len(changes) == 1:
		res.Lines = []string{verb + " " + name + ": " + describe(changes[0])}
	default:
		res.Lines = []string{fmt.Sprintf("%s %s: %d edits applied", verb, name, len(changes))}
		for i, c := range changes {
			res.Lines = append(res.Lines, fmt.Sprintf("  %d: %s", i+1, describe(c)))
		}
	}
	if in.Bool("show") && changed {
		res.Lines = append(res.Lines, showLines(out, changes)...)
	}
	return res
}

// showLines prints the new text of each change with one line of context.
// Line numbers are only exact for the last edit when several edits overlap.
func showLines(out string, changes []Change) []string {
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	seen := map[int]bool{}
	var res []string
	for _, c := range changes {
		for _, l := range c.Lines {
			from, to := max(1, l-1), min(len(lines), l+max(c.NewLines, 1))
			for n := from; n <= to; n++ {
				if !seen[n] {
					seen[n] = true
					res = append(res, strconv.Itoa(n)+"\t"+lines[n-1])
				}
			}
		}
	}
	return res
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

// rawEdits returns the text of --edits or stdin; "" if neither is used.
func rawEdits(in *core.Input) (string, error) {
	if !in.Bool("stdin") || in.Bool("create") {
		return in.String("edits"), nil
	}
	if in.IsSet("edits") {
		return "", core.UsageErr("use one of them", "--edits and --stdin cannot be combined")
	}
	if in.Stdin == nil {
		return "", core.UsageErr("pass the text with --edits instead", "no stdin available")
	}
	const most = 16 << 20
	b, err := io.ReadAll(io.LimitReader(in.Stdin, most+1))
	// Both access and run need it. The one after gets the same, an error included.
	in.Stdin = io.MultiReader(bytes.NewReader(b), rest{in.Stdin, err})
	if err != nil {
		return "", core.UsageErr("pipe the edits to stdin", "cannot read stdin: %v", err)
	}
	if len(b) > most {
		return "", core.Errf(core.ExitLimit, "split the edits over several calls", "the edits are over 16 MB")
	}
	return string(b), nil
}

// rest is what follows the part of a reader that was read until err.
type rest struct {
	io.Reader
	err error
}

func (r rest) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	return r.Reader.Read(p)
}

func gatherEdits(in *core.Input, raw string) ([]Edit, error) {
	if in.IsSet("edits") || in.Bool("stdin") {
		if in.IsSet("old") || in.IsSet("old-file") {
			return nil, core.UsageErr("use either --old/--new or --edits/--stdin", "--edits and --old cannot be combined")
		}
		return parseEdits(raw)
	}
	e := Edit{All: in.Bool("all")}
	var err error
	if e.Old, err = textFlag(in, "old"); err != nil {
		return nil, err
	}
	if e.New, err = textFlag(in, "new"); err != nil {
		return nil, err
	}
	if !in.IsSet("old") && !in.IsSet("old-file") {
		return nil, core.UsageErr("kx edit FILE --old TEXT --new TEXT (or --edits JSON)", "missing --old")
	}
	if !in.IsSet("new") && !in.IsSet("new-file") {
		return nil, core.UsageErr("pass --new '' to delete the text", "missing --new")
	}
	return []Edit{e}, nil
}

func textFlag(in *core.Input, name string) (string, error) {
	if in.IsSet(name + "-file") {
		if in.IsSet(name) {
			return "", core.UsageErr("use one of them", "--%s and --%s-file cannot be combined", name, name)
		}
		f := in.String(name + "-file")
		b, err := in.Gate.ReadFile(in.Path(f), maxFile)
		if err != nil {
			return "", core.PathErr(f, err)
		}
		return string(b), nil
	}
	return in.String(name), nil
}

// parseEdits reads the JSON of --edits. Every key must be known and both texts
// given: a mistyped "new" would otherwise count as empty and delete the text.
func parseEdits(raw string) ([]Edit, error) {
	raw = strings.TrimSpace(raw)
	bad := func(format string, args ...any) error {
		return core.UsageErr(`give a JSON array like [{"old":"a","new":"b"}]`, "bad edits JSON: "+format, args...)
	}
	list := []byte(raw)
	if strings.HasPrefix(raw, "{") {
		var wrap map[string]json.RawMessage
		if err := json.Unmarshal(list, &wrap); err != nil {
			return nil, bad("%v", err)
		}
		if k := unknownKey(wrap, "edits"); k != "" {
			return nil, bad("unknown key %q", k)
		}
		list = wrap["edits"]
	}
	var objects []map[string]json.RawMessage
	if len(list) > 0 {
		if err := json.Unmarshal(list, &objects); err != nil {
			return nil, bad("%v", err)
		}
	}
	if len(objects) == 0 {
		return nil, bad("no edits")
	}
	edits := make([]Edit, len(objects))
	for i, o := range objects {
		if k := unknownKey(o, "old", "new", "all"); k != "" {
			return nil, bad("edit %d: unknown key %q; the keys are old, new and all", i+1, k)
		}
		for _, k := range []string{"old", "new"} {
			if v, ok := o[k]; !ok || string(v) == "null" {
				return nil, bad(`edit %d: no %q; to delete text give "new":""`, i+1, k)
			}
		}
		for k, dst := range map[string]any{"old": &edits[i].Old, "new": &edits[i].New, "all": &edits[i].All} {
			if v, ok := o[k]; ok {
				if err := json.Unmarshal(v, dst); err != nil {
					return nil, bad("edit %d: %q: %v", i+1, k, err)
				}
			}
		}
	}
	return edits, nil
}

// unknownKey returns the first key of o, in alphabetical order, that is not
// one of known; "" if there is none.
func unknownKey(o map[string]json.RawMessage, known ...string) string {
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if !slices.Contains(known, k) {
			return k
		}
	}
	return ""
}
