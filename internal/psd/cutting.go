// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/cut"
	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// maxCut bounds the painting that is cut. A cut takes up to 90 bytes a pixel.
const maxCut = 1 << 24

func cutParts(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	out, look := in.String("out"), in.String("preview")
	switch {
	case out == "" && look == "":
		return nil, core.UsageErr("add -o <folder>, or --preview <file>.png to look first", "cut needs --out or --preview")
	case look != "" && (!img.IsOutExt(filepath.Ext(look)) || strings.EqualFold(filepath.Ext(look), ".gif")):
		return nil, core.UsageErr("use .png, .webp or .jpg", "cannot write %q", look)
	case look == "" && in.IsSet("rect"):
		return nil, core.UsageErr("add --preview <file>.png", "--rect is the region that the preview shows")
	}
	if look != "" {
		if err := free(in, look); err != nil {
			return nil, err
		}
	}
	if out != "" {
		if st, err := in.Gate.Stat(in.Path(out)); err == nil && !st.IsDir() {
			return nil, core.UsageErr("-o is a folder, for one PNG per part", "%s is a file", filepath.ToSlash(out))
		}
	}
	f, err := open(in, src)
	if err != nil {
		return nil, err
	}
	if f.Width > maxCut/f.Height {
		return nil, core.Errf(core.ExitLimit, "", "a canvas of %dx%d is too large to cut: the limit is %d megapixels", f.Width, f.Height, maxCut/1_000_000)
	}
	var region image.Rectangle
	if in.IsSet("rect") {
		if region, err = img.ParseRect(in.String("rect"), "cut", "rect", f.Width, f.Height); err != nil {
			return nil, err
		}
	}
	p, err := paint(ctx, in, src, f)
	if err != nil {
		return nil, err
	}
	g, err := readGuide(ctx, in, p.m)
	if err != nil {
		return nil, err
	}
	var files []string // the parts, then the preview
	if out != "" {
		for _, q := range g.parts {
			files = append(files, filepath.Join(out, q.name+".png"))
		}
	}
	if look != "" {
		files = append(files, look)
	}
	inputs := []string{src, in.String("guide")}
	for _, q := range g.parts {
		inputs = append(inputs, q.mask)
	}
	for _, o := range files {
		if err := free(in, o); err != nil {
			return nil, err
		}
		if err := notInput(in, o, inputs); err != nil {
			return nil, err
		}
	}
	groups, err := groupMap(ctx, f, p.draw)
	if err != nil {
		return nil, fileErr(src, err)
	}
	owner, far, err := cut.Cut(ctx, cut.Painting{Image: p.m, Group: groups}, g.marks)
	if err != nil {
		return nil, err
	}
	alone, err := islands(ctx, far, owner, g.parts, f.Width)
	if err != nil {
		return nil, err
	}
	said := slices.Concat(p.said, g.notes, alone)

	var lines []string
	var encoded [][]byte
	if out != "" {
		if encoded, err = encodeParts(ctx, p.m, owner, len(g.parts)); err != nil {
			return nil, err
		}
		lines = append(lines, fmt.Sprintf("ok %s: %s of %dx%d, back first; together they are the merged picture", filepath.ToSlash(out), count(len(encoded), "part"), f.Width, f.Height))
	}
	if look != "" {
		m, err := preview(ctx, p.m, owner, g, region)
		if err != nil {
			return nil, err
		}
		b, err := encodeStill(ctx, m, look)
		if err != nil {
			return nil, err
		}
		encoded = append(encoded, b)
		lines = append(lines, fmt.Sprintf("ok %s: %dx%d, the preview", filepath.ToSlash(look), m.Rect.Dx(), m.Rect.Dy()))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := writeAll(in, files, encoded); err != nil {
		return nil, err
	}
	if out != "" {
		said = append(said, strangers(in, out, files)...)
	}
	table, items := parts(owner, g.parts, f.Width, look != "")
	lines = append(append(lines, table...), p.merged(src)...)
	for _, s := range said {
		lines = append(lines, "note: "+s)
	}
	lines = append(lines, missingNote(p.missing)...)
	return &core.Result{Lines: lines, Data: map[string]any{
		"path": filepath.ToSlash(out), "preview": filepath.ToSlash(look), "width": f.Width, "height": f.Height, "parts": items,
		"layers": nonNil(p.numbers), "hidden": nonNil(p.hidden), "not_drawn": p.missing, "notes": nonNil(said),
	}}, nil
}

// free refuses a file that is there already, unless --force is set.
func free(in *core.Input, path string) error {
	if _, err := in.Gate.Lstat(in.Path(path)); err == nil && !in.Bool("force") {
		return core.UsageErr("pass --force to replace it, or choose another place", "%s already exists", filepath.ToSlash(path))
	}
	return nil
}

// notInput refuses to write over a file that is read, also with --force.
func notInput(in *core.Input, output string, inputs []string) error {
	st, err := in.Gate.Stat(in.Path(output))
	if errors.Is(err, gate.ErrRefused) { // a link in the folder: say so before the work
		return core.PathErr(output, err)
	}
	if err != nil {
		return nil //nolint:nilerr // it is new
	}
	for _, p := range inputs {
		if p == "" {
			continue
		}
		if other, err := in.Gate.Stat(in.Path(p)); err == nil && os.SameFile(st, other) {
			return core.UsageErr("choose another place for the output", "%s is read here: it would be lost", filepath.ToSlash(output))
		}
	}
	return nil
}

// writeAll writes all files or none.
func writeAll(in *core.Input, paths []string, data [][]byte) error {
	files := make([]fsx.File, len(paths))
	for i, p := range paths {
		files[i] = fsx.File{Path: in.Path(p), Data: data[i]}
	}
	err := in.Gate.WriteTogether(files, 0o644)
	if err == nil {
		return nil
	}
	path := ""
	var pe *fs.PathError
	if errors.As(err, &pe) {
		for i, f := range files {
			if f.Path == pe.Path {
				path = paths[i]
			}
		}
	}
	if errors.Is(err, fsx.ErrNotUndone) {
		return core.Errf(core.ExitPrecondition, "put the old content back by hand", "%s: %v", filepath.ToSlash(path), pe.Err)
	}
	if errors.Is(err, fs.ErrExist) {
		return core.UsageErr("nothing was written; choose another name, or another --preview", "%s would be written twice: two names here are one file", filepath.ToSlash(path))
	}
	return core.PathErr(filepath.ToSlash(path), err)
}

// groupMap says for each pixel which of the painter's groups is there: the
// innermost one with paint there. Paint above a group does not hide it: most of
// that is shading, and the cut gets worse without the group.
func groupMap(ctx context.Context, f *psdfile.File, draw map[*psdfile.Layer]bool) ([]uint16, error) {
	var owner []uint16
	id := uint16(0)
	canvas := image.Rect(0, 0, f.Width, f.Height)
	var walk func(ls []*psdfile.Layer) error
	walk = func(ls []*psdfile.Layer) error {
		for _, l := range ls {
			if l.Kind != psdfile.Group || id == 1<<16-1 {
				continue
			}
			inside := map[*psdfile.Layer]bool{}
			var add func(ls []*psdfile.Layer)
			add = func(ls []*psdfile.Layer) {
				for _, c := range ls {
					if draw[c] && c.Kind == psdfile.Pixels && c.Rect.Overlaps(canvas) {
						inside[c] = true
					}
					add(c.Layers)
				}
			}
			add(l.Layers)
			if len(inside) == 0 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			m, err := f.Merge(ctx, inside)
			if err != nil {
				return err
			}
			if owner == nil {
				owner = make([]uint16, f.Width*f.Height)
			}
			id++
			for i := range owner {
				if m.Pix[i*4+3] >= 128 {
					owner[i] = id
				}
			}
			if err := walk(l.Layers); err != nil {
				return err
			}
		}
		return nil
	}
	return owner, walk(f.Layers)
}

// onePart is the painting where a part owns it, and transparent elsewhere.
func onePart(m *image.NRGBA, owner []cut.Part, n cut.Part) *image.NRGBA {
	p := image.NewNRGBA(m.Rect)
	for i, o := range owner {
		if o == n {
			copy(p.Pix[i*4:i*4+4], m.Pix[i*4:i*4+4])
		}
	}
	return p
}

// encodeParts makes one PNG for each of n parts, reads them back, and lays them
// together to the painting again.
func encodeParts(ctx context.Context, m *image.NRGBA, owner []cut.Part, n int) ([][]byte, error) {
	encoded := make([][]byte, n)
	errs := make([]error, n)
	workers := min(8, runtime.GOMAXPROCS(0), n)
	if len(owner) > 4_000_000 {
		workers = min(workers, 2) // each holds two pictures
	}
	var covered atomic.Int64
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range next {
				func() {
					defer func() {
						if r := recover(); r != nil { // it would end the program
							errs[i] = core.Errf(core.ExitInternal, "", "writing a part failed: %v", r)
						}
					}()
					encoded[i], errs[i] = encodePart(ctx, m, owner, cut.Part(i+1), &covered)
				}()
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	painted := int64(0)
	for i := range owner {
		if m.Pix[i*4+3] > 0 {
			painted++
		}
	}
	if painted != covered.Load() {
		return nil, core.Errf(core.ExitInternal, "", "the parts have %d of %d painted pixels", covered.Load(), painted)
	}
	return encoded, nil
}

// encodePart makes the PNG of a part, reads it back and compares it with the
// painting. It adds the painted pixels in it to covered.
func encodePart(ctx context.Context, m *image.NRGBA, owner []cut.Part, n cut.Part, covered *atomic.Int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := onePart(m, owner, n)
	b, err := img.EncodeStill(ctx, p, ".png", 0)
	if err != nil {
		return nil, err
	}
	back, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("reading a part back: %w", err)
	}
	got := int64(0)
	for i, o := range owner {
		r, g, bl, a := back.At(i%m.Rect.Dx(), i/m.Rect.Dx()).RGBA()
		wr, wg, wb, wa := p.NRGBAAt(i%m.Rect.Dx(), i/m.Rect.Dx()).RGBA()
		if r != wr || g != wg || bl != wb || a != wa {
			return nil, core.Errf(core.ExitInternal, "", "part %d is not the same after writing it", n)
		}
		if o == n && a > 0 {
			got++
		}
	}
	covered.Add(got)
	return b, nil
}

// parts is a line for each part: how many pixels it has, and where.
func parts(owner []cut.Part, ps []part, width int, colours bool) (lines []string, items []any) {
	px := make([]int, len(ps)+1)
	at := make([]image.Rectangle, len(ps)+1)
	for i, o := range owner {
		if o != 0 {
			px[o]++
			x, y := i%width, i/width
			r := &at[o]
			if r.Empty() {
				*r = image.Rect(x, y, x+1, y+1)
				continue
			}
			r.Min.X, r.Max.X, r.Max.Y = min(r.Min.X, x), max(r.Max.X, x+1), y+1
		}
	}
	long := 0
	for _, p := range ps {
		long = max(long, len(p.name))
	}
	for i, p := range ps {
		n, r := px[i+1], at[i+1]
		line := fmt.Sprintf("  %-*s  %7d px  %dx%d at %d,%d", long, p.name, n, r.Dx(), r.Dy(), r.Min.X, r.Min.Y)
		item := map[string]any{"name": p.name, "pixels": n, "rect": []int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()}}
		if colours {
			c := fmt.Sprintf("#%02X%02X%02X", p.colour.R, p.colour.G, p.colour.B)
			line += "  " + c
			item["colour"] = c
		}
		lines = append(lines, line)
		items = append(items, item)
	}
	return lines, items
}

// islands says where paint lies that no way from a mark leads to.
func islands(ctx context.Context, far []int, owner []cut.Part, ps []part, width int) ([]string, error) {
	if len(far) == 0 {
		return nil, nil
	}
	left := make([]bool, len(owner))
	for _, i := range far {
		left[i] = true
	}
	var texts []string
	var stack []int
	count, px := 0, 0
	for i := range left {
		if !left[i] {
			continue
		}
		left[i] = false
		n := 0
		stack = append(stack, i)
		for len(stack) > 0 {
			if n%(1<<16) == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			k := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			n++
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					x, j := k%width+dx, k+dy*width+dx
					if x >= 0 && x < width && j >= 0 && j < len(left) && left[j] {
						left[j] = false
						stack = append(stack, j)
					}
				}
			}
		}
		count++
		px += n
		if count <= 5 {
			texts = append(texts, fmt.Sprintf("%d,%d (%d px, to %s)", i%width, i/width, n, ps[owner[i]-1].name))
		}
	}
	more := ""
	if count > len(texts) {
		more = ", …"
	}
	word := "islands"
	if count == 1 {
		word = "island"
	}
	return []string{fmt.Sprintf("%d %s of paint without a mark, %d px, went to the nearest part: %s%s", count, word, px, strings.Join(texts, ", "), more)}, nil
}

// strangers names the pictures in the folder that are not from this cut: a
// part that has got another name since the last round stays there.
func strangers(in *core.Input, out string, files []string) []string {
	entries, err := in.Gate.ReadDir(in.Path(out))
	if err != nil {
		return nil // it was just written to, so this is not worth an error
	}
	ours := map[string]bool{}
	for _, p := range files { // the preview may be there, too
		if filepath.Dir(in.Path(p)) == filepath.Clean(in.Path(out)) {
			ours[strings.ToLower(filepath.Base(p))] = true
		}
	}
	var names []string
	for _, e := range entries {
		if n := e.Name(); strings.EqualFold(filepath.Ext(n), ".png") && !ours[strings.ToLower(n)] {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	more := ""
	if len(names) > 5 {
		names, more = names[:5], ", …"
	}
	return []string{"also in " + filepath.ToSlash(out) + ", and not from this cut: " + strings.Join(names, ", ") + more}
}
