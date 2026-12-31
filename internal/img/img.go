// SPDX-License-Identifier: Apache-2.0

// Package img implements `kx img` for PNG, JPEG, GIF and WebP: info, resize,
// crop, convert, stack, compare and sample.
// Decoding and encoding are pure Go: still WebP is written by
// go-webp (lossy or lossless), animated WebP by nativewebp (lossless).
package img

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/pdf/pdffile"
)

// Command returns `kx img`.
func Command() *core.Command {
	return &core.Command{
		Name:    "img",
		Summary: "image info, resize, crop, convert, stack, compare, sample (PNG, JPEG, GIF, WebP)",
		Args: []core.Arg{
			{Name: "action", Usage: "info, resize, crop, convert, stack, compare (two images) or sample (measure colours)", Required: true, Values: actions},
			{Name: "path", Usage: "image file (compare: two; stack: several; info: files or directories)", Required: true, Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "out", Short: "o", Kind: core.String, Usage: "output file; its extension picks the format"},
			{Name: "max", Kind: core.Int, Usage: "resize, stack: fit within NxN, never enlarge"},
			{Name: "width", Kind: core.Int, Usage: "resize: width; or --height N (both: fit inside the box), or --scale 0.5"},
			{Name: "height", Kind: core.Int, Usage: "resize: height", Hidden: true},
			{Name: "scale", Kind: core.String, Usage: "resize: factor, e.g. 0.5", Hidden: true},
			{Name: "rect", Kind: core.Strings, Usage: "crop, compare, sample: x,y,width,height in displayed pixels; sample: repeatable, =#RRGGBB after it gives the % of that colour"},
			{Name: "at", Kind: core.Strings, Usage: "sample: the colour at a point, e.g. 30,3, repeatable; compare: where the second image is in the first"},
			{Name: "outside", Kind: core.String, Usage: "compare: leave out this x,y,width,height"},
			{Name: "ignore", Kind: core.String, Usage: "compare: skip pixels that are #RRGGBB in the second image"},
			{Name: "tolerance", Kind: core.Int, Usage: "compare: 0-255, the most a channel may differ"},
			{Name: "cols", Kind: core.Int, Default: "1", Usage: "stack: images per row"},
			{Name: "quality", Short: "q", Kind: core.Int, Usage: "JPEG and lossy WebP quality 1-100 (default 85, WebP 80); --lossless for WebP"},
			{Name: "lossless", Kind: core.Bool, Usage: "WebP: lossless (animated WebP always is)", Hidden: true},
			{Name: "force", Kind: core.Bool, Usage: "allow --out to be the input file", Hidden: true},
		},
		Examples: []string{"kx img resize photo.jpg --max 1024 -o small.webp", "kx img compare a.png b.png -o diff.png  (exit 1: they differ)"},
		Access:   access,
		Run:      run,
	}
}

// access is the images, or the folders of info, and the file that is written.
func access(in *core.Input) []gate.Access {
	action, paths := in.Arg(0), in.Args[1:]
	list := in.Access(gate.Read, action == "info", paths...)
	if out := in.String("out"); out != "" && action != "info" && action != "sample" {
		list = append(list, in.Access(gate.Write, false, out)...)
	}
	return list
}

var actions = []string{"info", "resize", "crop", "convert", "stack", "compare", "sample"}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action := in.Arg(0)
	paths := in.Args[1:]
	if action != "compare" && action != "sample" {
		for _, f := range []string{"at", "outside", "ignore", "tolerance"} {
			if in.IsSet(f) {
				return nil, core.UsageErr("kx help img says which action takes it", "%s does not take --%s", action, f)
			}
		}
	}
	switch action {
	case "info":
		return info(ctx, in, paths)
	case "sample":
		if len(paths) != 1 {
			return nil, core.UsageErr("one image per call: kx img sample <file> --at x,y", "sample takes one image, got %d", len(paths))
		}
		return sample(ctx, in, paths[0])
	case "compare":
		return compare(ctx, in, paths)
	case "resize", "crop", "convert":
		if len(paths) != 1 {
			return nil, core.UsageErr("one input file per call: kx img "+action+" <file> -o <out>", "%s takes one input, got %d", action, len(paths))
		}
		return transform(ctx, in, action, paths[0])
	case "stack":
		return stack(ctx, in, paths)
	}
	return nil, core.UsageErr("actions: "+strings.Join(actions, ", "), "unknown action %q", action)
}

// imageExts are the files `img info` picks up when walking a directory.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func info(ctx context.Context, in *core.Input, paths []string) (*core.Result, error) {
	type item struct{ osPath, display, short string }
	var items []item
	var problems []string
	links := in.LinksOut(paths)
	// One directory argument: print its path once and list files under it.
	root := ""
	for _, p := range paths {
		osPath := in.Path(p)
		st, err := in.Gate.Stat(osPath)
		if err != nil {
			if len(paths) == 1 {
				return nil, core.PathErr(p, err)
			}
			problems = append(problems, core.AsError(core.PathErr(p, err)).Msg)
			continue
		}
		if !st.IsDir() {
			d := filepath.ToSlash(p)
			items = append(items, item{osPath, d, d})
			continue
		}
		if len(paths) == 1 && p != "." {
			root = strings.TrimSuffix(filepath.ToSlash(p), "/")
		}
		err = in.Gate.Walk(ctx, osPath, fsx.WalkOptions{}, func(e fsx.Entry) error {
			if !e.Dir && imageExts[strings.ToLower(path.Ext(e.Rel))] {
				disp := e.Rel
				if p != "." {
					disp = fsx.Display(p, e.Rel)
				}
				if !links.LeadOut(e, disp) {
					items = append(items, item{e.Path, disp, e.Rel})
				}
			}
			return nil
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if len(paths) == 1 {
				return nil, core.PathErr(p, err)
			}
			problems = append(problems, core.AsError(core.PathErr(p, err)).Msg)
		}
	}
	start, end := in.Window(len(items))
	res := &core.Result{}
	entries := []any{}
	alone := len(items) == 1 && len(links.Found) == 0 // then what is wrong with it is the error
	for _, it := range items[start:end] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		shown := it.display
		if root != "" {
			shown = it.short
		}
		data, err := in.Gate.ReadFile(it.osPath, maxInput)
		if err == nil {
			var inf *Info
			if inf, err = Probe(data, it.display); err == nil {
				entries = append(entries, inf)
				res.Lines = append(res.Lines, shown+": "+inf.Line())
				continue
			}
			if alone {
				return nil, unreadable(it.display, data, err)
			}
		} else {
			e := core.PathErr(it.display, err)
			if alone {
				return nil, e
			}
			// The line starts with the path already.
			err = errors.New(strings.TrimLeft(strings.TrimPrefix(e.Msg, it.display), ": "))
		}
		entries = append(entries, map[string]string{"path": it.display, "error": err.Error()})
		res.Lines = append(res.Lines, shown+": "+err.Error())
	}
	if root != "" && len(items) > 0 {
		res.Footer = append(res.Footer, "paths are under "+root+"/")
	}
	for _, p := range problems {
		res.Footer = append(res.Footer, "skipped: "+p)
	}
	if note := links.Note(); note != "" {
		res.Footer = append(res.Footer, "skipped: "+note)
	}
	if len(items) == 0 {
		res.Lines = append(res.Lines, "no images (PNG, JPEG, GIF, WebP) found")
		res.Exit = core.ExitNoMatch
	}
	res.Data = map[string]any{"images": entries, "skipped": nonNil(append(problems, links.List(in.WholeData())...))}
	res.Page = core.OffsetPage("images", start, end, len(items), 0)
	res.Page.Items = "images"
	return res, nil
}

// unreadable reports a file that Probe refuses, and says what can read it.
func unreadable(display string, data []byte, err error) error {
	next := ""
	switch {
	case bytes.HasPrefix(data, []byte("8BPS")):
		q := core.Quote(display)
		return core.Errf(core.ExitPrecondition, "kx psd info "+q+" lists its layers; kx psd export "+q+" -o <file>.png makes a picture",
			"%s is a PSD, with layers", display)
	case pdffile.IsPDF(data):
		return core.Errf(core.ExitPrecondition, "kx pdf info "+core.Quote(display), "%s is a PDF, not an image", display)
	case Sniff(data) == "":
		next = "kx read " + core.Quote(display) + " shows what it is"
	}
	return core.Errf(core.ExitPrecondition, next, "%s: %v", display, err)
}

// output checks --out against the inputs and returns it with its format.
func output(in *core.Input, action string, srcs ...string) (out, format string, err error) {
	if out = in.String("out"); out == "" {
		return "", "", core.UsageErr("add -o <file>; its extension (.png .jpg .gif .webp) picks the format", "%s needs --out", action)
	}
	format, ok := outFormats[strings.ToLower(filepath.Ext(out))]
	if !ok {
		return "", "", core.UsageErr("use .png, .jpg, .jpeg, .gif or .webp", "cannot write %q: unknown image extension", out)
	}
	for _, src := range srcs {
		if same(in.Gate, in.Path(src), in.Path(out)) && !in.Bool("force") {
			return "", "", core.UsageErr("write to another file, or pass --force to replace the input", "--out is the input file %s", src)
		}
	}
	return out, format, nil
}

// outQuality is --quality, or the default for the format.
func outQuality(in *core.Input, format string) (int, error) {
	if !in.IsSet("quality") {
		if format == "WebP" {
			return 80, nil
		}
		return 85, nil
	}
	q := in.Int("quality")
	if q < 1 || q > 100 {
		return 0, core.UsageErr("use 1 to 100", "bad --quality %d", q)
	}
	return q, nil
}

func transform(ctx context.Context, in *core.Input, action, src string) (*core.Result, error) {
	out, format, err := output(in, action, src)
	if err != nil {
		return nil, err
	}
	data, err := in.Gate.ReadFile(in.Path(src), maxInput)
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	srcInfo, err := Probe(data, src)
	if err != nil {
		return nil, unreadable(src, data, err)
	}
	quality, err := outQuality(in, format)
	if err != nil {
		return nil, err
	}

	// Validate the request before the (possibly slow) decode.
	w, h := srcInfo.Width, srcInfo.Height
	if swapsAxes(srcInfo.Orientation) {
		w, h = h, w
	}
	var op func(image.Image) image.Image
	var opW, opH int
	var what, sizeNote string
	switch action {
	case "resize":
		nw, nh, err := targetSize(in, w, h)
		if err != nil {
			return nil, err
		}
		what = "resized"
		if nw != w || nh != h {
			op, opW, opH = resizeTo(nw, nh), nw, nh
		} else {
			what = "kept size"
			sizeNote = fmt.Sprintf("already %dx%d; --max never enlarges", w, h)
			if !in.IsSet("max") {
				sizeNote = fmt.Sprintf("already %dx%d", w, h)
			}
		}
	case "crop":
		rects := in.Strings("rect")
		if len(rects) > 1 {
			return nil, core.UsageErr("one call for each", "crop takes one --rect, got %d", len(rects))
		}
		r, err := ParseRect(strings.Join(rects, ""), "crop", "rect", w, h)
		if err != nil {
			return nil, err
		}
		op, opW, opH = cropTo(r), r.Dx(), r.Dy()
		what = "cropped"
	case "convert":
		what = "converted"
	}

	pic, err := load(data, srcInfo)
	if err != nil {
		return nil, err
	}
	if op != nil {
		pic.setOp(op, opW, opH)
	}
	encoded, detail, notes, err := encode(ctx, pic, format, encodeOptions{quality: quality, lossless: in.Bool("lossless")})
	if err != nil {
		var ke *core.Error
		if errors.As(err, &ke) {
			return nil, err
		}
		return nil, core.Errf(core.ExitInternal, "", "encoding %s: %v", format, err)
	}
	if err := in.Gate.WriteFile(in.Path(out), encoded, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}
	ow, oh := pic.size()
	desc := fmt.Sprintf("%s %dx%d", format, ow, oh)
	frames := 1
	if format != "PNG" && format != "JPEG" {
		frames = pic.count()
		if pic.written > 0 {
			frames = pic.written
		}
	}
	if frames > 1 {
		desc += fmt.Sprintf(", %d frames", frames)
	}
	if detail != "" {
		desc += ", " + detail
	}
	desc += ", " + fsx.HumanSize(int64(len(encoded)))
	lines := []string{fmt.Sprintf("ok %s: %s", filepath.ToSlash(out), desc),
		fmt.Sprintf("%s from %s: %s", what, filepath.ToSlash(src), srcInfo.Line())}
	allNotes := append(append([]string{}, pic.notes...), notes...)
	if sizeNote != "" {
		allNotes = append(allNotes, sizeNote)
	}
	if len(allNotes) > 0 {
		lines = append(lines, "note: "+strings.Join(allNotes, "; "))
	}
	return &core.Result{Lines: lines, Data: map[string]any{
		"out": map[string]any{"path": filepath.ToSlash(out), "format": format, "width": ow, "height": oh,
			"frames": frames, "bytes": len(encoded), "detail": detail},
		"in": srcInfo, "notes": nonNil(allNotes),
	}}, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// same reports whether two paths lead to one name of a file.
func same(g *gate.Gate, a, b string) bool {
	leads := func(p string) string {
		if !filepath.IsAbs(p) { // Abs also takes link/.. for nothing, so an absolute path stays as it is
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
		}
		if to, err := g.EvalSymlinks(p); err == nil {
			return to
		}
		return p
	}
	return leads(a) == leads(b)
}

// targetSize computes the output size from --max, --width/--height or --scale.
func targetSize(in *core.Input, w, h int) (int, int, error) {
	modes := 0
	for _, f := range []string{"max", "scale"} {
		if in.IsSet(f) {
			modes++
		}
	}
	if in.IsSet("width") || in.IsSet("height") {
		modes++
	}
	if modes != 1 {
		return 0, 0, core.UsageErr("e.g. --max 1024, --width 800, or --scale 0.5", "resize needs exactly one of --max, --width/--height, --scale")
	}
	fw, fh := float64(w), float64(h)
	var nw, nh float64
	switch {
	case in.IsSet("max"):
		m := float64(in.Int("max"))
		if m < 1 {
			return 0, 0, core.UsageErr("", "--max must be at least 1")
		}
		s := math.Min(1, math.Min(m/fw, m/fh))
		nw, nh = fw*s, fh*s
	case in.IsSet("scale"):
		s, err := strconv.ParseFloat(in.String("scale"), 64)
		if err != nil || s <= 0 || s > 16 {
			return 0, 0, core.UsageErr("use a factor such as 0.5 or 2", "bad --scale %q", in.String("scale"))
		}
		nw, nh = fw*s, fh*s
	default:
		bw, bh := float64(in.Int("width")), float64(in.Int("height"))
		if (in.IsSet("width") && bw < 1) || (in.IsSet("height") && bh < 1) {
			return 0, 0, core.UsageErr("", "--width and --height must be at least 1")
		}
		switch {
		case bw > 0 && bh > 0:
			s := math.Min(bw/fw, bh/fh)
			nw, nh = fw*s, fh*s
		case bw > 0:
			nw, nh = bw, fh*bw/fw
		default:
			nw, nh = fw*bh/fh, bh
		}
	}
	// Compared as floats: a large --width does not fit an int once multiplied.
	nw, nh = math.Max(1, math.Round(nw)), math.Max(1, math.Round(nh))
	if nw*nh > MaxPixels {
		return 0, 0, core.Errf(core.ExitLimit, "", "output %.0fx%.0f is over 100 megapixels", nw, nh)
	}
	return int(nw), int(nh), nil
}

// ParseRect reads the region that a flag of an action gives.
func ParseRect(s, action, flag string, w, h int) (image.Rectangle, error) {
	if s == "" {
		return image.Rectangle{}, core.UsageErr(fmt.Sprintf("e.g. --%s 0,0,%d,%d (x,y,width,height; image is %dx%d)", flag, w/2, h/2, w, h), "%s needs --%s", action, flag)
	}
	parts := strings.Split(s, ",")
	var v [4]int
	if len(parts) != 4 {
		return image.Rectangle{}, core.UsageErr("x,y,width,height, e.g. 10,20,300,200", "bad --%s %q", flag, s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return image.Rectangle{}, core.UsageErr("x,y,width,height as whole non-negative numbers", "bad --%s %q", flag, s)
		}
		v[i] = n
	}
	r := image.Rect(v[0], v[1], v[0]+v[2], v[1]+v[3])
	if r.Empty() || !r.In(image.Rect(0, 0, w, h)) {
		return image.Rectangle{}, core.UsageErr(fmt.Sprintf("the image is %dx%d (as displayed)", w, h), "--%s %s is outside the image", flag, s)
	}
	return r, nil
}
