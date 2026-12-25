// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"fmt"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
)

// A patch changes several files, all or nothing, with text that needs no
// escaping. Lines that start with the marker give it its structure:
//
//	@@@ file src/a.go
//	@@@ old
//	whole lines to replace, found exactly once
//	@@@ new
//	their replacement; nothing deletes them
//	@@@ create src/b.go
//	the whole new file
//
// "@@@ old all" replaces every match. "@@@ old part" replaces text that may
// start and end inside a line. The first marker sets the number of @, so a
// patch whose text has such lines itself starts with a longer marker.

// block is one replacement of a patch. Its texts are whole lines, each ending
// in "\n"; for a part, the last "\n" of both does not count.
type block struct {
	line     int // of its "old" marker in the patch
	old, new string
	all      bool
	part     bool
}

// section is one "file" or "create" part of a patch.
type section struct {
	line   int
	path   string
	create bool
	text   string // create: the content
	blocks []block
}

func isPatch(raw string) bool {
	return strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(raw, "\ufeff"), " \t\r\n"), "@@@")
}

// parsePatch reads a patch. file, if not empty, is the one file it changes:
// its text then starts at the first "old" and names no file.
func parsePatch(raw, file string) ([]section, error) {
	raw = strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	var (
		out    []section
		marker string
		state  string // the last marker: file, old, new or create
		text   strings.Builder
	)
	if file != "" {
		out, state = []section{{line: 1, path: file}}, "file"
	}
	bad := func(i int, format string, args ...any) error {
		return core.UsageErr("the order is @@@ file PATH, @@@ old, lines, @@@ new, lines; or @@@ create PATH, lines",
			"line %d of the edits: %s", i+1, fmt.Sprintf(format, args...))
	}
	// flush ends the text under the last marker.
	flush := func() {
		if len(out) == 0 {
			return
		}
		s := &out[len(out)-1]
		switch state {
		case "old":
			s.blocks[len(s.blocks)-1].old = text.String()
		case "new":
			s.blocks[len(s.blocks)-1].new = text.String()
		case "create":
			s.text = text.String()
		}
		text.Reset()
	}
	for i, l := range lines {
		if marker == "" {
			if strings.TrimSpace(l) == "" {
				continue
			}
			l = strings.TrimLeft(l, " \t")
			marker = l[:len(l)-len(strings.TrimLeft(l, "@"))]
		}
		rest, ok := strings.CutPrefix(l, marker)
		if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
			switch {
			case state == "file" && strings.TrimSpace(l) == "":
			case state == "file":
				return nil, bad(i, "expected %s old after %s file, got %q", marker, marker, core.ClipLine(l, 60))
			case state == "":
				return nil, bad(i, "expected %s file PATH, got %q", marker, core.ClipLine(l, 60))
			default:
				text.WriteString(l + "\n")
			}
			continue
		}
		word, arg, _ := strings.Cut(strings.TrimSpace(rest), " ")
		arg = strings.TrimSpace(arg)
		flush()
		switch {
		case file != "" && (word == "file" || word == "create"):
			return nil, core.UsageErr("leave out "+core.Quote(file)+", or the "+marker+" file and "+marker+" create lines",
				"line %d of the edits: %s %s and a file argument cannot be combined", i+1, marker, word)
		case word == "file" || word == "create":
			if arg == "" {
				return nil, bad(i, "%s %s needs a path", marker, word)
			}
			if state == "old" {
				return nil, bad(i, "the %s old before it has no %s new", marker, marker)
			}
			if state == "file" {
				return nil, bad(i, "the %s file before it has no %s old", marker, marker)
			}
			out = append(out, section{line: i + 1, path: arg, create: word == "create"})
		case word == "old" && (arg == "" || arg == "all" || arg == "part"):
			if state != "file" && state != "new" {
				return nil, bad(i, "%s old must follow %s file or %s new", marker, marker, marker)
			}
			s := &out[len(out)-1]
			s.blocks = append(s.blocks, block{line: i + 1, all: arg == "all", part: arg == "part"})
		case word == "new" && arg == "":
			if state != "old" {
				return nil, bad(i, "%s new must follow %s old", marker, marker)
			}
			blocks := out[len(out)-1].blocks
			if b := blocks[len(blocks)-1]; b.old == "" || b.part && b.old == "\n" {
				return nil, bad(i, "the %s old before it is empty", marker)
			}
		default:
			return nil, core.UsageErr(fmt.Sprintf("if it is text, start every marker of the edits with one more @: %s@ file PATH", marker),
				"line %d of the edits: %q is not a marker (file, old, old all, old part, new, create)", i+1, core.ClipLine(l, 60))
		}
		state = word
	}
	flush()
	switch state {
	case "file":
		return nil, bad(len(lines)-1, "the last %s file has no %s old", marker, marker)
	case "old":
		return nil, bad(len(lines)-1, "the last %s old has no %s new", marker, marker)
	}
	return out, nil
}

// splitLines cuts s into lines that keep their line ending.
func splitLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// eol returns the line ending of l: "\r\n", "\n" or "" (the end of the file).
func eol(l string) string {
	switch {
	case strings.HasSuffix(l, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(l, "\n"):
		return "\n"
	}
	return ""
}

// applyBlock replaces whole lines of content, or a part of them. Line endings
// do not count when it compares, and the file's own are kept.
func applyBlock(path, content string, b block, work *effort) (string, Change, error) {
	if b.part {
		return applyOne(path, content, b.edit(), words{old: "old text", new: "new text", unique: "add the text around it so it is unique"}, work)
	}
	lines, old, nw := splitLines(content), splitLines(b.old), splitLines(b.new)
	var at []int
	for i := 0; i+len(old) <= len(lines) && len(old) > 0; {
		k := 0
		for k < len(old) && strings.TrimSuffix(lines[i+k], eol(lines[i+k])) == strings.TrimSuffix(old[k], "\n") {
			k++
		}
		if k == len(old) {
			if n := len(at); n == 1 && !b.all && i < at[0]+k {
				return "", Change{}, overlap("old text", path, at[0]+1)
			}
			at = append(at, i)
			if b.all {
				i += k
			} else {
				i++
			}
		} else {
			i++
		}
	}
	if len(at) == 0 {
		return "", Change{}, blockNotFound(path, content, b, work)
	}
	if len(at) > 1 && !b.all {
		var nums []int
		for _, i := range at[:min(len(at), 10)] {
			nums = append(nums, i+1)
		}
		e := core.Errf(core.ExitPrecondition,
			fmt.Sprintf("add surrounding lines so it is unique, or write old all to replace all %d", len(at)),
			"old text found %d times in %s (%s)", len(at), path, fmtLines(nums, len(at)))
		e.Err = errManyMatches
		return "", Change{}, e
	}
	ch := Change{Count: len(at), OldLines: len(old), NewLines: len(nw)}
	var out strings.Builder
	next, line := 0, 1
	for _, i := range at {
		for _, l := range lines[next:i] {
			out.WriteString(l)
		}
		line += i - next
		ch.Lines = append(ch.Lines, line)
		end := eol(lines[i])
		if end == "" {
			if end = eol(lines[0]); end == "" {
				end = "\n"
			}
		}
		last := eol(lines[i+len(old)-1])
		for k, l := range nw {
			out.WriteString(strings.TrimSuffix(l, "\n"))
			if k == len(nw)-1 {
				end = last
			}
			out.WriteString(end)
		}
		line += len(nw)
		next = i + len(old)
	}
	for _, l := range lines[next:] {
		out.WriteString(l)
	}
	return out.String(), ch, nil
}

// edit is the block without the end of its last lines.
func (b block) edit() Edit {
	return Edit{Old: strings.TrimSuffix(b.old, "\n"), New: strings.TrimSuffix(b.new, "\n"), All: b.all}
}

func blockNotFound(path, content string, b block, work *effort) error {
	old := b.edit().Old
	if lf := strings.ReplaceAll(content, "\r\n", "\n"); strings.TrimSpace(old) != "" && strings.Contains(lf, old) {
		l := occurrenceLines(lf, old, 1)[0]
		next := fmt.Sprintf("kx read %s --lines %d:%d and copy the lines whole, indentation included", core.Quote(path), l, l+strings.Count(old, "\n"))
		if b.all {
			next = fmt.Sprintf("kx edit %s --old … --new … --all replaces text inside lines, or ", core.Quote(path)) + next
		} else {
			next = "write old part to replace only that text, or " + next
		}
		return core.Errf(core.ExitPrecondition, next, "old text is only part of the lines at L%d in %s", l, path)
	}
	return notFound(path, content, b.edit(), words{old: "old text", new: "new text", whole: true}, work)
}
