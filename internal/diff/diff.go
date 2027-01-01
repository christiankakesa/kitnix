// SPDX-License-Identifier: Apache-2.0

// Package diff compares two files or two folders (`kx diff`).
package diff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Files over one of these are compared by their bytes only.
const (
	maxText  = 10 << 20
	maxLines = 500_000
)

// Command returns the `kx diff` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "diff",
		Summary: "compare two files or folders; exit code 1: they differ",
		Args: []core.Arg{
			{Name: "a", Usage: "file or folder", Required: true},
			{Name: "b", Usage: "the other one", Required: true},
		},
		Flags: []core.Flag{
			{Name: "context", Short: "C", Kind: core.Int, Default: "2", Usage: "unchanged lines around a change"},
			{Name: "brief", Short: "q", Kind: core.Bool, Usage: "the first line only: same or not"},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "characters per line"},
			{Name: "hidden", Kind: core.Bool, Usage: "folders: include dot files"},
			{Name: "no-ignore", Kind: core.Bool, Usage: "folders: include ignored files"},
			{Name: "unified", Short: "u", Kind: core.Bool, Usage: "no effect: always so", Hidden: true, NoOp: true},
			{Name: "recursive", Short: "r", Kind: core.Bool, Usage: "no effect: always so", Hidden: true, NoOp: true},
			{Name: "new-file", Short: "N", Kind: core.Bool, Usage: "no effect: files that one folder lacks are listed", Hidden: true, NoOp: true},
		},
		Examples: []string{"kx diff old.txt new.txt", "kx diff build-1 build-2", "git show HEAD:a.go | kx diff - a.go"},
		Access:   access,
		Run:      run,
	}
}

// piped reports whether an argument stands for the standard input.
func piped(in *core.Input, i int) bool { return in.Arg(i) == "-" && in.Stdin != nil }

func access(in *core.Input) (list []gate.Access) {
	for i, name := range in.Args {
		if !piped(in, i) {
			list = append(list, in.Access(gate.Read, true, name)...)
		}
	}
	return list
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	width, err := in.Width()
	if err != nil {
		return nil, err
	}
	around := in.Int("context")
	if around < 0 {
		return nil, core.UsageErr("use --context 0 or more", "bad --context %d", around)
	}
	names := [2]string{in.Arg(0), in.Arg(1)}
	if piped(in, 0) && piped(in, 1) {
		return nil, core.UsageErr("name a file for one of the two", "stdin cannot be both sides")
	}
	in.Piped = piped(in, 0) || piped(in, 1)
	var infos [2]fs.FileInfo
	for i, name := range names {
		if piped(in, i) {
			continue
		}
		if infos[i], err = in.Gate.Stat(in.Path(name)); err != nil {
			return nil, core.PathErr(name, err)
		}
	}
	folder := func(i int) bool { return infos[i] != nil && infos[i].IsDir() }
	switch {
	case folder(0) && folder(1):
		return folders(ctx, in, names)
	case folder(0) || folder(1):
		dir, file := names[0], names[1]
		if folder(1) {
			dir, file = file, dir
		}
		next := "compare two files or two folders"
		if inside := fsx.Display(dir, filepath.Base(file)); file != "-" {
			if st, err := in.Gate.StatFound(in.Path(inside)); err == nil && !st.IsDir() {
				next = "kx diff " + arg(file) + " " + arg(inside)
			}
		}
		return nil, core.UsageErr(next, "%s is a folder and %s is not", dir, file)
	}

	var sides [2]*side
	for i, name := range names {
		r := in.Stdin
		if piped(in, i) {
			name = "stdin"
		} else {
			f, err := in.Gate.Open(in.Path(name))
			if err != nil {
				return nil, core.PathErr(name, err)
			}
			defer f.Close()
			r = f
		}
		if sides[i], err = load(name, r); err != nil {
			return nil, err
		}
	}
	c, err := compare(ctx, sides[0], sides[1])
	if err != nil {
		return nil, err
	}
	if in.WholeData() && !in.IsSet("width") {
		width = maxText
	}
	return c.result(in, around, width), nil
}

// side is one of the two files.
type side struct {
	name string
	size int64
	head []byte    // the content, or if rest is not nil the start of it
	rest io.Reader // what comes after head
	text *text     // nil for a file that is not compared by line
}

func load(name string, r io.Reader) (*side, error) {
	head, err := io.ReadAll(io.LimitReader(r, maxText+1))
	if err != nil {
		return nil, core.PathErr(name, err)
	}
	s := &side{name: name, size: int64(len(head)), head: head}
	if len(head) > maxText {
		s.rest = r
	}
	return s, nil
}

func (s *side) lines() string {
	if s.text == nil {
		return fsx.HumanSize(s.size)
	}
	return plural(len(s.text.lines), "line")
}

// comparison is what is known about two files.
type comparison struct {
	a, b           *side
	same           bool
	byteAt, lineAt int64 // where the first difference is, from 1
	binary         bool
	hunks          []hunk // if both have text
	removed, added int
	notes          []string
}

// compare looks at the bytes first: only they say whether two files are the same.
func compare(ctx context.Context, a, b *side) (*comparison, error) {
	c := &comparison{a: a, b: b}
	if err := c.bytes(ctx); err != nil {
		return nil, err
	}
	c.binary = fsx.IsBinary(a.head) || fsx.IsBinary(b.head)
	if c.binary || !a.short() || !b.short() {
		return c, nil
	}
	a.text, b.text = parse(a.head), parse(b.head)
	if c.same {
		return c, nil
	}
	var err error
	if c.hunks, err = compareLines(ctx, a.text.lines, b.text.lines); err != nil {
		return nil, err
	}
	for _, h := range c.hunks {
		c.removed += h.a1 - h.a0
		c.added += h.b1 - h.b0
	}
	c.unseen()
	return c, nil
}

func (s *side) short() bool {
	lines := bytes.Count(s.head, []byte("\n"))
	if !bytes.HasSuffix(s.head, []byte("\n")) {
		lines++
	}
	return s.rest == nil && lines <= maxLines
}

// bytes finds the first difference, and the size of what was not read yet.
func (c *comparison) bytes(ctx context.Context) error {
	c.same = true
	c.byteAt, c.lineAt = 1, 1
	readers := [2]io.Reader{}
	for i, s := range []*side{c.a, c.b} {
		readers[i] = bytes.NewReader(s.head)
		if s.rest != nil {
			readers[i] = io.MultiReader(readers[i], s.rest)
			s.size = 0
		}
	}
	var bufs [2][]byte
	bufs[0], bufs[1] = make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var got [2][]byte
		for i, s := range []*side{c.a, c.b} {
			n, err := io.ReadFull(readers[i], bufs[i])
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return core.PathErr(s.name, err)
			}
			got[i] = bufs[i][:n]
			if s.rest != nil {
				s.size += int64(n)
			}
		}
		if len(got[0]) == 0 && len(got[1]) == 0 {
			return nil
		}
		if c.same {
			n := commonStart(got[0], got[1])
			c.byteAt += int64(n)
			c.lineAt += int64(bytes.Count(got[0][:n], []byte("\n")))
			c.same = n == len(got[0]) && n == len(got[1])
		}
		if !c.same && c.a.rest == nil && c.b.rest == nil {
			return nil // both sizes are known
		}
	}
}

func commonStart[T string | []byte](a, b T) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// text is a file as lines, without what kx read does not show either.
type text struct {
	mark  bool // it starts with a byte order mark
	lines []string
	ends  []string // of each line: "\n", "\r\n", or "" for a last line without
}

func parse(data []byte) *text {
	rest, mark := strings.CutPrefix(string(data), "\ufeff")
	t := &text{mark: mark}
	for rest != "" {
		line, after, ended := strings.Cut(rest, "\n")
		end := ""
		if ended {
			end = "\n"
			if l, ok := strings.CutSuffix(line, "\r"); ok {
				line, end = l, "\r\n"
			}
		}
		t.lines, t.ends = append(t.lines, line), append(t.ends, end)
		rest = after
	}
	return t
}

func (t *text) unended() bool { return len(t.ends) > 0 && t.ends[len(t.ends)-1] == "" }

// unseen notes the differences that the lines do not show.
func (c *comparison) unseen() {
	a, b := c.a.text, c.b.text
	if a.mark != b.mark {
		c.notes = append(c.notes, "only "+c.pick(a.mark)+" starts with a byte order mark")
	}
	toLF, toCRLF := 0, 0
	i, j := 0, 0
	for _, h := range append(slices.Clone(c.hunks), hunk{a0: len(a.lines), b0: len(b.lines)}) {
		for ; i < h.a0; i, j = i+1, j+1 {
			switch x, y := a.ends[i], b.ends[j]; {
			case x == "\r\n" && y == "\n":
				toLF++
			case x == "\n" && y == "\r\n":
				toCRLF++
			}
		}
		i, j = h.a1, h.b1
	}
	ends := func(n int, crlf bool) {
		if n > 0 {
			c.notes = append(c.notes, fmt.Sprintf("line endings: %s with the same text, CRLF in %s and LF in %s", plural(n, "line"), c.pick(crlf), c.pick(!crlf)))
		}
	}
	ends(toLF, true)
	ends(toCRLF, false)
	if a.unended() != b.unended() && len(a.lines) > 0 && len(b.lines) > 0 {
		c.notes = append(c.notes, "only "+c.pick(b.unended())+" ends with a newline")
	}
	blank, invalid := 0, 0
	for _, h := range c.hunks {
		for k := 0; k < h.a1-h.a0 && h.a1-h.a0 == h.b1-h.b0; k++ {
			// Where the search for the best answer was given up, two lines beside
			// each other can be the same.
			if x, y := a.lines[h.a0+k], b.lines[h.b0+k]; x != y && visible(x) == visible(y) {
				blank++
			}
		}
		for _, l := range slices.Concat(a.lines[h.a0:h.a1], b.lines[h.b0:h.b1]) {
			if !utf8.ValidString(l) {
				invalid++
			}
		}
	}
	if blank > 0 {
		verb := "differ"
		if blank == 1 {
			verb = "differs"
		}
		c.notes = append(c.notes, fmt.Sprintf("%s %s only in spaces, tabs or invisible characters", plural(blank, "changed line"), verb))
	}
	if invalid > 0 {
		c.notes = append(c.notes, "not UTF-8: "+plural(invalid, "changed line")+"; different bytes can look the same here")
	}
}

func (c *comparison) pick(first bool) string {
	if first {
		return c.a.name
	}
	return c.b.name
}

// visible is s without spaces and characters that take no room. Bytes that are
// not UTF-8 stay as they are.
func visible(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) {
			b.WriteString(s[:n])
		}
		s = s[n:]
	}
	return b.String()
}

// arg is a file name for a command line.
func arg(name string) string {
	if strings.HasPrefix(name, "-") {
		name = "./" + name
	}
	return core.Quote(name)
}

// Line is one line of the comparison. A and B are its numbers in the two files,
// from 1. Op is "-" for a line only in a, "+" for one only in b, " " for one in
// both, and "@@" for the head of a part, with the numbers it starts at.
type Line struct {
	Op   string `json:"op"`
	A    int    `json:"a,omitempty"`
	B    int    `json:"b,omitempty"`
	Text string `json:"text"`
	pair int    // the line of the other file that this one is shown beside, from 1
}

// lines puts the changes and the lines around them in order.
func (c *comparison) lines(around int) []Line {
	var out []Line
	total := len(c.a.text.lines)
	around = min(around, maxLines)
	for i := 0; i < len(c.hunks); {
		last := i
		for last+1 < len(c.hunks) && c.hunks[last+1].a0-c.hunks[last].a1 <= 2*around {
			last++
		}
		first, end := c.hunks[i], c.hunks[last]
		before, after := min(around, first.a0), min(around, total-end.a1)
		a0, a1, b0, b1 := first.a0-before, end.a1+after, first.b0-before, end.b1+after
		start := func(from, to int) int { // of no lines: the line before, as diff has it
			if from == to {
				return from
			}
			return from + 1
		}
		out = append(out, Line{Op: "@@", A: start(a0, a1), B: start(b0, b1),
			Text: fmt.Sprintf("-%d,%d +%d,%d", start(a0, a1), a1-a0, start(b0, b1), b1-b0)})
		x, y := a0, b0
		both := func(to int) {
			for ; x < to; x, y = x+1, y+1 {
				out = append(out, Line{Op: " ", A: x + 1, B: y + 1})
			}
		}
		for _, h := range c.hunks[i : last+1] {
			both(h.a0)
			for k := h.a0; k < h.a1; k++ {
				l := Line{Op: "-", A: k + 1}
				if o := h.b0 + k - h.a0; o < h.b1 {
					l.pair = o + 1
				}
				out = append(out, l)
			}
			for k := h.b0; k < h.b1; k++ {
				l := Line{Op: "+", B: k + 1}
				if o := h.a0 + k - h.b0; o < h.a1 {
					l.pair = o + 1
				}
				out = append(out, l)
			}
			x, y = h.a1, h.b1
		}
		both(a1)
		i = last + 1
	}
	return out
}

// fill sets the text of a line, cut to width around the first difference with the
// line beside it. It reports whether that left out its start.
func (c *comparison) fill(l *Line, width int) bool {
	var s, other string
	a, b := c.a.text.lines, c.b.text.lines
	switch l.Op {
	case "-":
		s = a[l.A-1]
		if l.pair > 0 {
			other = b[l.pair-1]
		}
	case "+":
		s = b[l.B-1]
		if l.pair > 0 {
			other = a[l.pair-1]
		}
	case " ":
		s = b[l.B-1]
	default:
		return false
	}
	if l.pair == 0 || !core.Clipped(s, width) {
		l.Text = core.ClipLine(s, width)
		return false
	}
	at := commonStart(s, other)
	for at > 0 && at < len(s) && !utf8.RuneStart(s[at]) {
		at--
	}
	l.Text = core.ClipAround(s, at, at, width)
	return !strings.HasPrefix(l.Text, s[:min(at, len(s))])
}

func (l *Line) String() string {
	switch l.Op {
	case "@@":
		return "@@ " + l.Text + " @@"
	case "-":
		return fmt.Sprintf("-%d\t%s", l.A, l.Text)
	default:
		return fmt.Sprintf("%s%d\t%s", l.Op, l.B, l.Text)
	}
}

func (c *comparison) result(in *core.Input, around, width int) *core.Result {
	a, b := c.a, c.b
	about := func(s *side) map[string]any {
		m := map[string]any{"path": s.name, "size": s.size}
		if s.text != nil {
			m["lines"] = len(s.text.lines)
		}
		return m
	}
	data := map[string]any{"same": c.same, "a": about(a), "b": about(b)}
	res := &core.Result{Data: data, Notes: c.notes}
	if c.same {
		size := fsx.HumanSize(a.size)
		if a.text != nil {
			size = a.lines() + ", " + size
		}
		res.Lines = []string{fmt.Sprintf("identical: %s and %s (%s)", a.name, b.name, size)}
		return res
	}
	res.Exit = core.ExitNoMatch
	if a.text == nil || b.text == nil {
		data["first_byte"] = c.byteAt
		if c.binary {
			res.Lines = []string{fmt.Sprintf("differ: %s (%s) and %s (%s), binary, first at byte %d", a.name, a.lines(), b.name, b.lines(), c.byteAt)}
			if isImage(a.head) && isImage(b.head) && !in.Piped {
				res.Notes = append(res.Notes, "to compare the pixels: kx img compare "+arg(a.name)+" "+arg(b.name))
			}
			return res
		}
		data["first_line"] = c.lineAt
		res.Lines = []string{fmt.Sprintf("differ: %s (%s) and %s (%s), first at line %d, byte %d", a.name, a.lines(), b.name, b.lines(), c.lineAt, c.byteAt)}
		note := fmt.Sprintf("not compared by line: over %s or %d lines", fsx.HumanSize(maxText), maxLines)
		if !in.Piped {
			from := max(1, c.lineAt-int64(around))
			note += fmt.Sprintf("; to see the place: kx read %s %s --lines %d:+%d", arg(a.name), arg(b.name), from, 2*min(around, maxLines)+1)
		}
		res.Notes = append(res.Notes, note)
		return res
	}
	data["removed"], data["added"], data["places"] = c.removed, c.added, len(c.hunks)
	if len(c.hunks) == 0 {
		res.Lines = []string{fmt.Sprintf("differ, but all lines have the same text: %s and %s (%s)", a.name, b.name, a.lines())}
		data["lines"] = []Line{}
		return res
	}
	res.Lines = []string{fmt.Sprintf("differ: -%d +%d lines in %s (- %s: %s, + %s: %s)", c.removed, c.added,
		plural(len(c.hunks), "place"), a.name, a.lines(), b.name, b.lines())}
	if in.Bool("brief") {
		return res
	}
	all := c.lines(around)
	start, end := in.Window(len(all))
	shown := all[start:end]
	cut := false
	for i := range shown {
		cut = c.fill(&shown[i], width) || cut
		res.Lines = append(res.Lines, shown[i].String())
	}
	if cut {
		res.Notes = append(res.Notes, "long lines are cut around their first difference; --width shows more")
	}
	data["lines"] = shown
	res.Width = max(core.MaxLineRunes, 2*min(width, maxText))
	res.Page = core.OffsetPage("lines", start, end, len(all), 1)
	res.Page.Items = "lines"
	return res
}

func isImage(head []byte) bool {
	t := fsx.ContentType(head)
	return strings.HasPrefix(t, "image/") && t != "image/vnd.adobe.photoshop"
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}
