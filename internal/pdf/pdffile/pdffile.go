// SPDX-License-Identifier: Apache-2.0

// Package pdffile reads the structure of PDF files: the objects, the pages,
// what the file says about itself, and whether a page has text. It imports the
// standard library only.
//
// It is written from the PDF specification, ISO 32000. It reads classic and
// compressed cross-reference tables and object streams. If a table is wrong,
// it looks for the objects themselves.
//
// A file is never trusted: every place is checked against the bytes that are
// there, references may form loops, nothing is allocated from a number in the
// file alone, and nothing in a file is run or fetched.
package pdffile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
)

// The kinds of errors, for errors.Is.
var (
	// ErrNotPDF is a file of another format.
	ErrNotPDF = errors.New("not a PDF file")
	// ErrUnsupported is something in a PDF that this package does not read.
	ErrUnsupported = errors.New("not supported")
	// ErrDamaged is a file in which the pages cannot be found.
	ErrDamaged = errors.New("damaged PDF")
	// ErrLimit is a file that is too large, or too much work to read.
	ErrLimit = errors.New("too large")
)

const (
	maxObjects = 20_000_000 // that are read, those within others included
	maxPlaces  = 4_000_000  // in the cross-reference table
	maxNumber  = 1<<31 - 1
	maxHeld    = 512 << 20 // bytes of all object streams, which are kept
	headerIn   = 1024      // the header may come after other bytes
)

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDamaged, fmt.Sprintf(format, args...))
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), ErrUnsupported)
}

// IsPDF reports whether data starts like a PDF file.
func IsPDF(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(data[:min(len(data), headerIn)], "\xef\xbb\xbf \r\n\t\x00"), []byte("%PDF-"))
}

// File is a PDF file.
type File struct {
	// Version is that of the format, such as "1.7".
	Version string
	// Encrypted says that the file is encrypted. Many such files open without a
	// password.
	Encrypted bool
	// Locked says why the texts and the pictures of an encrypted file cannot be
	// read: ErrPassword, ErrUnsupported or ErrDamaged. It is nil if they can.
	Locked error
	// Rebuilt says that the table of the objects was missing or wrong, so that
	// they were looked for.
	Rebuilt bool
	// Damaged says that an object could not be read, so that something may be
	// missing.
	Damaged bool
	// Pages are the pages in their order.
	Pages []*Page
	// Declared is the number of pages that the file says it has.
	Declared int

	data      []byte
	places    map[int]place
	trailer   dict
	objects   map[int]object // those that were read
	loading   map[int]bool   // to notice loops
	packs     map[int]*pack
	held      int         // bytes of the packs
	left      int         // objects that may still be read
	stop      error       // of the context or of a limit: nothing more is read
	hidden    bool        // an object cannot be decrypted, so that something is missing
	keys      *keys       // of an encrypted file that is not locked
	found     map[int]int // places of objects that were looked for
	freed     []int       // objects that the table being read calls free
	nodes     int         // of the page tree, visited so far
	forms     map[drawing]shown
	fonts     map[int]*font
	layers    map[int]bool   // the layers that are off; nil: not read yet
	steps     int            // to draw pages, so far
	formDatas map[int][]byte // the data of drawings
}

// Open reads the structure of a file. The File keeps data, which must not
// change.
func Open(ctx context.Context, data []byte) (*File, error) {
	head := bytes.Index(data[:min(len(data), headerIn)], []byte("%PDF-"))
	if head < 0 {
		return nil, ErrNotPDF
	}
	f := &File{data: data, left: maxObjects}
	version := &lexer{ctx: ctx, b: data, pos: head + len("%PDF-")}
	if v := version.run(); len(v) <= 8 {
		f.Version = string(bytes.ToValidUTF8(v, []byte("?")))
	}
	// Places count from the header, or from the start if bytes before it were
	// put there later.
	for _, from := range slices.Compact([]int{head, 0}) {
		f.data = data[from:]
		f.forget()
		if f.table(ctx) && f.readPages(ctx) || f.stop != nil || f.hidden {
			return f, f.stop
		}
	}
	f.rebuild(ctx)
	if !f.readPages(ctx) && !f.hidden && f.stop == nil {
		return nil, damaged("no pages found")
	}
	return f, f.stop
}

// forget drops what was read, before the first attempt and the next.
func (f *File) forget() {
	f.places, f.trailer, f.objects = map[int]place{}, dict{}, map[int]object{}
	f.loading, f.packs, f.held = map[int]bool{}, map[int]*pack{}, 0
	f.hidden, f.Pages, f.Rebuilt, f.Damaged = false, nil, false, false
	f.Encrypted, f.Locked, f.keys = false, nil, nil
	f.found, f.freed, f.nodes, f.forms, f.fonts = nil, nil, 0, map[drawing]shown{}, map[int]*font{}
	f.layers = nil
	f.steps, f.formDatas = 0, map[int][]byte{}
}

func (f *File) locked() bool { return f.Locked != nil }

// PagesKnown is false if the pages of a locked file could not be counted.
func (f *File) PagesKnown() bool { return !f.hidden }

// MayCopy is false if the author of an encrypted file does not allow to copy
// its text. This is a wish: it does not keep anybody from reading it.
func (f *File) MayCopy() bool { return f.keys == nil || f.keys.mayCopy }

// halt remembers an error that ends all reading, and reports whether it is
// one.
func (f *File) halt(err error) bool {
	if errors.Is(err, ErrLimit) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if f.stop == nil {
			f.stop = err
		}
		return true
	}
	return false
}
