// SPDX-License-Identifier: Apache-2.0

// Package read implements `kx read`: numbered, bounded reading of text files.
package read

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Command returns the `kx read` command.
func Command() *core.Command {
	return &core.Command{
		Name:    "read",
		Summary: "numbered, bounded file reading",
		Args:    []core.Arg{{Name: "file", Usage: "files to read", Required: true, Variadic: true}},
		Flags: []core.Flag{
			{Name: "lines", Short: "n", Kind: core.String, Usage: "a:b, a:+N (N lines), a:, :b, -N: (last N), or one line"},
			{Name: "section", Kind: core.String, Usage: "Markdown: the part under a heading"},
			{Name: "width", Kind: core.Int, Default: "300", Usage: "characters per line"},
		},
		Examples: []string{"kx read main.go --lines 40:80", "kx read a.go b.go", "kx read GUIDE.md --section 'Step 3'"},
		NoPaging: true,
		Run:      run,
	}
}

// Range is a 1-based inclusive line range. End 0 means "to the end".
// Last > 0 means "the last Last lines".
type Range struct {
	Start, End, Last int
}

// ParseRange parses the --lines syntax.
func ParseRange(s string) (Range, error) {
	bad := func() (Range, error) {
		return Range{}, core.UsageErr("use a:b, a:, :b, -N: or N, e.g. --lines 40:80", "bad --lines %q", s)
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "-") {
		n, err := strconv.Atoi(strings.TrimSuffix(s[1:], ":"))
		if err != nil || n <= 0 {
			return bad()
		}
		return Range{Last: n}, nil
	}
	a, b, found := strings.Cut(s, ":")
	if !found {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return bad()
		}
		return Range{Start: n, End: n}, nil
	}
	r := Range{Start: 1}
	var err error
	if a != "" {
		if r.Start, err = strconv.Atoi(a); err != nil || r.Start <= 0 {
			return bad()
		}
	}
	if count, ok := strings.CutPrefix(b, "+"); ok && a != "" {
		n, err := strconv.Atoi(count)
		if err != nil || n <= 0 {
			return bad()
		}
		r.End = r.Start + n - 1
		return r, nil
	}
	if b != "" {
		if r.End, err = strconv.Atoi(b); err != nil || r.End <= 0 {
			return bad()
		}
		if r.End < r.Start {
			return Range{}, core.UsageErr(fmt.Sprintf("use --lines %d:%d", r.End, r.Start), "bad --lines %q: end is before start", s)
		}
	}
	return r, nil
}

// File is the result of reading one file.
type File struct {
	Path  string   `json:"path"`
	Start int      `json:"start"` // first line shown, 1-based (0 if none)
	End   int      `json:"end"`   // last line shown
	Total int      `json:"total"` // lines in the file
	Lines []string `json:"lines"`
}

// Read reads the lines of osPath selected by r, showing at most limit lines.
// path is the name used in messages (as the user wrote it).
func Read(osPath, path string, r Range, limit int) (*File, error) {
	f, err := os.Open(osPath)
	if err != nil {
		return nil, core.PathErr(path, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, core.PathErr(path, err)
	}
	if st.IsDir() {
		return nil, core.Errf(core.ExitUsage, "kx tree "+core.Quote(path)+" lists a directory", "%s is a directory", path)
	}
	br := bufio.NewReaderSize(f, 64*1024)
	head, _ := br.Peek(fsx.SniffLen)
	if fsx.IsBinary(head) {
		return nil, binaryErr(path, head, st.Size())
	}

	out := &File{Path: path, Lines: []string{}}
	var ring []string // for Last
	n := 0
	for {
		line, err := readLine(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, core.PathErr(path, err)
		}
		n++
		switch {
		case r.Last > 0:
			if len(ring) == r.Last {
				ring = ring[1:]
			}
			ring = append(ring, line)
		case n >= r.Start && (r.End == 0 || n <= r.End) && len(out.Lines) < limit:
			out.Lines = append(out.Lines, line)
		}
	}
	out.Total = n
	if r.Last > 0 {
		if len(ring) > limit {
			ring = ring[len(ring)-limit:]
		}
		out.Lines = ring
		out.Start = n - len(ring) + 1
	} else {
		if n > 0 && r.Start > n {
			return nil, core.UsageErr(fmt.Sprintf("kx read %s --lines %d:%d", core.Quote(path), max(1, n-limit+1), n),
				"%s has %d lines; --lines starts at %d", path, n, r.Start)
		}
		out.Start = r.Start
	}
	if len(out.Lines) == 0 {
		out.Start = 0
	}
	out.End = out.Start + len(out.Lines) - 1
	if out.Start == 0 {
		out.End = 0
	}
	return out, nil
}

// readLine returns the next line without its line ending. Lines longer than
// 1 MiB are cut (the renderer clips them far earlier anyway).
func readLine(br *bufio.Reader) (string, error) {
	const maxLine = 1 << 20
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf) < maxLine {
			buf = append(buf, chunk[:min(len(chunk), maxLine-len(buf))]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == io.EOF && len(buf) > 0 {
			return trimEOL(buf), nil
		}
		if err != nil {
			return "", err
		}
		return trimEOL(buf), nil
	}
}

func trimEOL(b []byte) string {
	b = bytes.TrimSuffix(b, []byte("\n"))
	return string(bytes.TrimSuffix(b, []byte("\r")))
}

func binaryErr(path string, head []byte, size int64) error {
	ct := fsx.ContentType(head)
	return core.Errf(core.ExitPrecondition, BinaryHint(path, ct),
		"%s is binary (%s, %s); kx read shows text only", path, ct, fsx.HumanSize(size))
}

// BinaryHint suggests a command for a binary content type.
func BinaryHint(path, contentType string) string {
	switch {
	case strings.HasPrefix(contentType, "image/"):
		return "kx img info " + core.Quote(path)
	case strings.HasPrefix(contentType, "video/"):
		return "kx video probe " + core.Quote(path)
	case strings.HasPrefix(contentType, "audio/"):
		return "kx audio info " + core.Quote(path)
	default:
		return "use a tool that understands this format"
	}
}

func run(_ context.Context, in *core.Input) (*core.Result, error) {
	width := in.Int("width")
	if width < 1 {
		return nil, core.UsageErr("use --width 1 or more", "--width must be positive")
	}
	res, err := show(in)
	if res != nil {
		res.Width = width
	}
	return res, err
}

func show(in *core.Input) (*core.Result, error) {
	rng := Range{Start: 1}
	if in.IsSet("section") {
		return section(in)
	}
	if in.IsSet("lines") {
		var err error
		if rng, err = ParseRange(in.String("lines")); err != nil {
			return nil, err
		}
	} else if in.Offset > 0 {
		rng.Start = in.Offset + 1
	}
	if len(in.Args) == 1 {
		return single(in, rng)
	}
	return multi(in, rng)
}

func single(in *core.Input, rng Range) (*core.Result, error) {
	name := in.Args[0]
	f, err := Read(in.Path(name), name, rng, in.Limit)
	if err != nil {
		return nil, err
	}
	res := &core.Result{Data: f, Lines: block(f)}
	if f.Total == 0 {
		return res, nil
	}
	if rng.Last > 0 && f.Start > 1 && f.Start > f.Total-rng.Last+1 {
		first := max(1, f.Total-rng.Last+1)
		res.Footer = []string{fmt.Sprintf("… lines %d-%d of the requested range not shown (--limit %d). next: kx read %s --lines %d:%d",
			first, f.Start-1, in.Limit, core.Quote(name), max(first, f.Start-in.Limit), f.Start-1)}
	}
	want := f.Total // last line the request covers
	if rng.End > 0 {
		want = min(rng.End, f.Total)
	}
	if rng.Last == 0 && f.End < want {
		res.Page = &core.Page{Unit: "lines", Start: f.Start - 1, End: f.End, Total: want,
			Next: map[string]string{"lines": fmt.Sprintf("%d:%d", f.End+1, min(f.End+in.Limit, want)), "offset": "", "section": ""}}
	}
	return res, nil
}

func block(f *File) []string {
	if f.Total == 0 {
		return []string{f.Path + ": empty file"}
	}
	out := make([]string, 0, len(f.Lines)+1)
	out = append(out, fmt.Sprintf("%s L%d-%d of %d", f.Path, f.Start, f.End, f.Total))
	for i, l := range f.Lines {
		out = append(out, strconv.Itoa(f.Start+i)+"\t"+l)
	}
	return out
}

func multi(in *core.Input, rng Range) (*core.Result, error) {
	per := in.Limit
	if !in.IsSet("limit") {
		per = max(in.Limit/len(in.Args), 20)
	}
	res := &core.Result{}
	var files []*File
	var failed []string
	for _, name := range in.Args {
		f, err := Read(in.Path(name), name, rng, per)
		if err != nil {
			e := core.AsError(err)
			res.Lines = append(res.Lines, "error: "+e.Msg)
			failed = append(failed, name)
			if res.Exit == 0 {
				res.Exit = e.Code
			}
			continue
		}
		f.Path = name
		files = append(files, f)
		res.Lines = append(res.Lines, block(f)...)
		last := f.Total
		if rng.End > 0 {
			last = min(rng.End, f.Total)
		}
		if rng.Last == 0 && f.Total > 0 && f.End < last {
			res.Lines = append(res.Lines, fmt.Sprintf("… %d more lines. next: kx read %s --lines %d:%d",
				last-f.End, core.Quote(name), f.End+1, min(f.End+in.Limit, last)))
		}
	}
	res.Data = map[string]any{"files": files, "failed": failed}
	if len(files) == 0 {
		return nil, core.Errf(res.Exit, "check the paths; kx tree shows what exists", "%s", strings.Join(res.Lines, "; "))
	}
	return res, nil
}
