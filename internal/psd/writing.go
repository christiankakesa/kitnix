// SPDX-License-Identifier: Apache-2.0

package psd

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/psd/psdfile"
)

// order is the hint for what write takes.
const order = "the new file comes first, then the pictures, back first: kx psd write new.psd back.png front.png"

// maxNotes bounds what is said about the pictures.
const maxNotes = 10

// writePSD makes a PSD with one layer for each picture.
func writePSD(ctx context.Context, in *core.Input, out string, pictures []string) (*core.Result, error) {
	switch {
	case !strings.EqualFold(filepath.Ext(out), ".psd"):
		return nil, core.UsageErr(order, "%s is not the name of a .psd file", filepath.ToSlash(out))
	case len(pictures) == 0:
		return nil, core.UsageErr(order, "write needs a picture for each layer")
	}
	if err := free(in, out); err != nil {
		return nil, err
	}
	if err := notInput(in, out, pictures); err != nil {
		return nil, err
	}

	var w *psdfile.Writer
	var size image.Point
	var notes []string
	seen := map[string]string{}
	for _, p := range pictures {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := in.Gate.ReadFile(in.Path(p), maxInput)
		if err != nil {
			return nil, core.PathErr(p, err)
		}
		m, said, err := img.Decode(data, p)
		if err != nil {
			return nil, err
		}
		if w == nil {
			size = m.Rect.Size()
			if w, err = psdfile.NewWriter(size.X, size.Y); err != nil {
				return nil, fileErr(p, err)
			}
		}
		if m.Rect.Size() != size {
			return nil, core.Errf(core.ExitPrecondition, "each picture must have the size of the canvas, as kx psd cut writes them, and export without --crop",
				"%s is %dx%d, but %s is %dx%d", filepath.ToSlash(p), m.Rect.Dx(), m.Rect.Dy(), filepath.ToSlash(pictures[0]), size.X, size.Y)
		}
		layer := layerName(p)
		if err := w.Add(ctx, layer, m); err != nil {
			return nil, fileErr(p, err)
		}
		notes = append(notes, said...)
		if old, ok := seen[layer]; ok {
			notes = append(notes, fmt.Sprintf("two layers are named %s: from %s and %s", name(layer), old, filepath.ToSlash(p)))
		}
		seen[layer] = filepath.ToSlash(p)
	}
	b, err := w.Finish(ctx)
	if err != nil {
		return nil, fileErr(out, err)
	}
	f, err := psdfile.Parse(b)
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "reading the new file: %v", err)
	}
	if err := in.Gate.WriteFile(in.Path(out), b, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}

	lines := []string{fmt.Sprintf("ok %s: %dx%d, %s, back first, %s", filepath.ToSlash(out), size.X, size.Y, count(len(f.Layers), "layer"), fsx.HumanSize(int64(len(b))))}
	shown := min(in.MaxItems(), len(f.Layers))
	items := make([]any, 0, shown)
	for _, l := range f.Layers[:shown] {
		lines = append(lines, line(l, 0, digits(len(f.Layers))))
		items = append(items, data(l, 0, true))
	}
	if n := len(notes) - maxNotes; n > 0 {
		notes = append(notes[:maxNotes], fmt.Sprintf("and %d more like these", n))
	}
	res := &core.Result{Lines: lines, Data: map[string]any{
		"path": filepath.ToSlash(out), "width": size.X, "height": size.Y, "bytes": len(b), "count": len(f.Layers), "layers": items, "notes": nonNil(notes),
	}}
	for _, s := range notes { // a long list of layers must not hide them
		res.Footer = append(res.Footer, "note: "+s)
	}
	if shown < len(f.Layers) { // the next page is not another write
		res.Truncated = true
		res.Notes = []string{fmt.Sprintf("… %d of %d layers shown. next: kx psd info %s --offset %d", shown, len(f.Layers), core.Quote(out), shown)}
	}
	return res, nil
}

// layerName is the name of a file without its extension.
func layerName(path string) string {
	base := filepath.Base(path)
	if s := strings.TrimSuffix(base, filepath.Ext(base)); s != "" {
		return s
	}
	return base
}
