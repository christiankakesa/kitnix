// SPDX-License-Identifier: Apache-2.0

package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
)

// MaxFrames bounds one frames or sheet call.
const MaxFrames = 200

// timestamps picks the times to grab from --at, or --every or --count within
// --from and --to.
func timestamps(in *core.Input, duration float64, defCount int) ([]float64, string, error) {
	modes := 0
	for _, f := range []string{"at", "every", "count"} {
		if in.IsSet(f) {
			modes++
		}
	}
	if modes > 1 {
		return nil, "", core.UsageErr("e.g. --every 2s, --count 12 or --at 0:05,1:30", "use one of --at, --every, --count")
	}
	if duration <= 0 {
		return nil, "", core.Errf(core.ExitPrecondition, "", "the video has no known duration")
	}
	if in.IsSet("at") && (in.IsSet("from") || in.IsSet("to")) {
		return nil, "", core.UsageErr("drop --at, or --from and --to", "--at gives exact times; --from and --to go with --every or --count")
	}
	from, to, err := span(in, duration)
	if err != nil {
		return nil, "", err
	}
	if to == 0 {
		to = duration
	}
	length, lasts, window := to-from, "the video lasts "+clock(duration), ""
	if length < duration {
		lasts = "the part lasts " + clock(length)
		window = fmt.Sprintf(", %s to %s", clock(from), clock(to))
	}
	var ts []float64
	var how string
	switch {
	case in.IsSet("at"):
		for _, s := range strings.Split(in.String("at"), ",") {
			t, err := ParseTime(s)
			if err != nil {
				return nil, "", core.UsageErr("", "--at: %v", err)
			}
			if t >= duration {
				return nil, "", core.UsageErr(fmt.Sprintf("the video lasts %s", clock(duration)), "--at %s is past the end", strings.TrimSpace(s))
			}
			ts = append(ts, t)
		}
		how = "at given times"
	case in.IsSet("every"):
		step, err := ParseTime(in.String("every"))
		if err != nil || step <= 0 {
			return nil, "", core.UsageErr("e.g. --every 2s or --every 0.5", "bad --every %q", in.String("every"))
		}
		if n := math.Ceil((length - 1e-6) / step); n > MaxFrames {
			return nil, "", core.Errf(core.ExitLimit, fmt.Sprintf("%s: use --every %s or more, or --count", lasts, secArg(math.Ceil(length/MaxFrames*1000)/1000)),
				"--every %s gives %d frames; the limit is %d", in.String("every"), int(n), MaxFrames)
		}
		for i := 0; float64(i)*step < length-1e-6; i++ {
			ts = append(ts, from+float64(i)*step)
		}
		how = "every " + strconv.FormatFloat(step, 'f', -1, 64) + "s" + window
	default:
		n := defCount
		if in.IsSet("count") {
			n = in.Int("count")
		}
		if n < 1 || n > MaxFrames {
			return nil, "", core.Errf(core.ExitLimit, "", "--count must be 1 to %d", MaxFrames)
		}
		for i := range n {
			ts = append(ts, from+length*(float64(i)+0.5)/float64(n))
		}
		how = fmt.Sprintf("%d evenly spaced%s", n, window)
	}
	if len(ts) > MaxFrames {
		return nil, "", core.Errf(core.ExitLimit, "", "%d frames requested; the limit is %d", len(ts), MaxFrames)
	}
	return ts, how, nil
}

// grabber extracts single frames with one ffmpeg process each.
type grabber struct {
	gate    *gate.Gate
	ffmpeg  string
	input   []string // the arguments for the file: see InputArgs
	stream  int      // the index of the video stream, the one that probe names first
	scale   string   // ffmpeg scale filter
	timeout time.Duration
	last    float64 // about when the last frame starts; 0 = unknown
	hold    bool    // after the last frame, take that one, as a player does
	held    *held   // that frame's exact time
}

// lastFrame is about when the last frame of the video starts, rounded down to
// a millisecond so that seeking there finds it; 0 if the file does not tell.
func lastFrame(info *Info) float64 {
	v := info.Video()
	if v == nil || v.FPS <= 0 {
		return 0
	}
	length := v.Duration
	if length <= 0 {
		length = info.Duration
	}
	return max(0, math.Floor((length-1/v.FPS)*1000)/1000)
}

// png is the frame at t, empty if there is none, or if it is not sure that ffmpeg has ended.
func (g grabber) png(ctx context.Context, t float64, whole bool) (out []byte, sure bool, err error) {
	// -ss before -i seeks to the keyframe before t, then decodes up to t:
	// fast and exact. After -i, it decodes the whole file up to t.
	// The picture is turned as players turn it.
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	seek := []string{"-ss", secArg(t)}
	if whole {
		args = append(append(args, g.input...), seek...)
	} else {
		args = append(append(args, seek...), g.input...)
	}
	sure = true
	done := func(out []byte) bool { // only called in doubt
		sure = len(out) > 0
		return !sure || wholePNG(out)
	}
	out, err = runTool(ctx, g.gate, g.ffmpeg, g.timeout, done, append(args, "-map", "0:"+strconv.Itoa(g.stream), "-frames:v", "1",
		"-vf", g.scale, "-f", "image2pipe", "-c:v", "png", "pipe:1")...)
	return out, sure, err
}

// held is found once per call, when it is needed.
type held struct {
	once sync.Once
	at   float64
	err  error
}

// lastExact is when the last frame starts, as -ss counts. It reads the times
// of all frames, since the length of a file and its frame rate do not tell:
// the sound may last longer, and frames may last unequally long.
func (g grabber) lastExact(ctx context.Context) (float64, error) {
	ffprobe, err := findTool(g.gate, exttool.FFprobe)
	if err != nil {
		return 0, err
	}
	out, err := runTool(ctx, g.gate, ffprobe, g.timeout, wholeTimes, append([]string{"-v", "error", "-select_streams", "v:0",
		"-show_entries", "format=start_time:packet=pts_time", "-of", "csv"}, g.input...)...)
	if err != nil {
		return 0, err
	}
	start, last := 0.0, 0.0
	for line := range strings.Lines(string(out)) {
		kind, v, _ := strings.Cut(strings.TrimSpace(line), ",")
		at, err := strconv.ParseFloat(strings.TrimRight(v, ","), 64)
		if err != nil {
			continue // N/A
		}
		if kind == "format" {
			start = at
		} else {
			last = max(last, at)
		}
	}
	return max(0, math.Floor((last-start)*1000-1)/1000), nil // 1 ms before: times are rounded
}

func (g grabber) grab(ctx context.Context, t float64) (image.Image, error) {
	out, sure, err := g.png(ctx, t, false)
	if err == nil && len(out) == 0 && g.hold {
		g.held.once.Do(func() { g.held.at, g.held.err = g.lastExact(ctx) })
		if g.held.err != nil {
			return nil, g.held.err
		}
		t = min(t, g.held.at)
		out, sure, err = g.png(ctx, t, false)
	}
	if err == nil && len(out) == 0 && (g.hold || g.last == 0 || t <= g.last) {
		// Some files, such as .ts, have no index: the seek went too far.
		out, sure, err = g.png(ctx, t, true)
	}
	if err != nil {
		return nil, err
	}
	if len(out) == 0 && !sure {
		return nil, core.Errf(core.ExitFailed, letItWait, "no frame at %s, or not yet: %s", clock(t), mayStillWork(g.ffmpeg))
	}
	if len(out) == 0 {
		next := ""
		if g.last > 0 && g.last < t {
			next = fmt.Sprintf("the last frame is at about %s; use that time or an earlier one", clock(g.last))
		}
		return nil, core.Errf(core.ExitFailed, next, "no frame at %s", clock(t))
	}
	return png.Decode(bytes.NewReader(out))
}

// grabEach grabs every timestamp in parallel and hands each frame to fn as
// soon as it is decoded, so at most one frame per worker is held. fn may run
// concurrently; the first error stops the rest.
func (g grabber) grabEach(ctx context.Context, ts []float64, fn func(i int, m image.Image) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, len(ts))
	sem := make(chan struct{}, max(1, min(runtime.GOMAXPROCS(0), 8)))
	var wg sync.WaitGroup
	for i, t := range ts {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			var err error
			if crash := core.Guard("kx video (reading a frame)", func() {
				var m image.Image
				if m, err = g.grab(ctx, t); err == nil {
					err = fn(i, m)
				}
			}); crash != nil {
				err = crash
			}
			if err != nil {
				errs[i] = err
				cancel()
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	return ctx.Err()
}

// fitScale is a scale filter fitting the picture in max×max, never enlarging.
func fitScale(maxDim int) string {
	return fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", maxDim, maxDim)
}

// closeUp is the part of the picture that --rect of frames and sheet picks.
type closeUp struct {
	spec string
	r    image.Rectangle
}

// oneRect reads --rect of frames and sheet; nil without one.
func oneRect(in *core.Input, info *Info, src string) (*closeUp, error) {
	specs := in.Strings("rect")
	if len(specs) == 0 {
		return nil, nil
	}
	if len(specs) > 1 {
		return nil, core.UsageErr("one call for each region; sample takes several", "frames and sheet take one --rect, got %d", len(specs))
	}
	w, h := info.displayed()
	if w <= 0 || h <= 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s: unknown video size", src)
	}
	rg, err := parseRegion(specs[0], 0, w, h)
	if err != nil {
		return nil, err
	}
	if rg.match {
		return nil, core.UsageErr("leave out =#RRGGBB here; kx video sample measures a colour", "frames and sheet show a region, not a colour")
	}
	return &closeUp{spec: strings.TrimSpace(specs[0]), r: rg.r}, nil
}

// maxEnlarged is the largest side of an enlarged region. More shows nothing
// new, and several pictures are in memory at once.
const maxEnlarged = 2048

// fit is the size of the region in a box: a whole number of times larger, so
// that every pixel stays a square of one colour, or smaller if it must be.
func (c *closeUp) fit(boxW, boxH int) (w, h int) {
	w, h = c.r.Dx(), c.r.Dy()
	switch n := min(boxW/w, boxH/h); {
	case n >= 1:
		n = max(1, min(n, maxEnlarged/max(w, h)))
		return n * w, n * h
	case boxW*h <= boxH*w:
		return boxW, max(1, h*boxW/w)
	default:
		return max(1, w*boxH/h), boxH
	}
}

// reduced reports whether w×h shows less than every pixel. A side of 1 pixel
// cannot shrink, so both count.
func (c *closeUp) reduced(w, h int) bool { return w < c.r.Dx() || h < c.r.Dy() }

// filter crops and scales to w×h. RGB first, so odd sizes and positions are
// exact. When it reduces, every pixel counts in the average: a thin line gets
// fainter but does not vanish.
func (c *closeUp) filter(w, h int) string {
	flags := "neighbor"
	if c.reduced(w, h) {
		flags = "area"
	}
	return fmt.Sprintf("format=rgb24,crop=%d:%d:%d:%d:exact=1,scale=%d:%d:flags=%s",
		c.r.Dx(), c.r.Dy(), c.r.Min.X, c.r.Min.Y, w, h, flags)
}

// describe says how w×h relates to the region in the video.
func (c *closeUp) describe(w, h int) string {
	s := fmt.Sprintf("region %s, ", c.spec)
	switch {
	case c.reduced(w, h):
		return s + fmt.Sprintf("reduced from %dx%d to %dx%d: small details may be lost", c.r.Dx(), c.r.Dy(), w, h)
	case w > c.r.Dx():
		return s + fmt.Sprintf("enlarged %dx to %dx%d", w/c.r.Dx(), w, h)
	}
	return s + "at its own size"
}

// data adds the same to the JSON data.
func (c *closeUp) data(d map[string]any, w, h int) {
	r := map[string]any{"x": c.r.Min.X, "y": c.r.Min.Y, "width": c.r.Dx(), "height": c.r.Dy(), "shown_width": w, "shown_height": h}
	if !c.reduced(w, h) {
		r["enlarged"] = w / c.r.Dx()
	}
	d["rect"] = r
}

func needVideo(info *Info, display string) error {
	if info.Video() == nil {
		return core.Errf(core.ExitPrecondition, "for its audio: kx video convert <file> -o out.mp3 (or .wav, .flac)", "%s has no video stream", display)
	}
	return nil
}

func frames(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	out := in.String("out")
	if out == "" {
		return nil, core.UsageErr("add -o <directory>; frames are written there as JPEG", "frames needs --out")
	}
	maxDim := 640
	if in.IsSet("max") {
		if maxDim = in.Int("max"); maxDim < 16 || maxDim > 8192 {
			return nil, core.UsageErr("", "--max must be 16 to 8192")
		}
	}
	ffmpeg, err := findTool(in.Gate, exttool.FFmpeg)
	if err != nil {
		return nil, err
	}
	info, err := Probe(ctx, in.Gate, in.Path(src), src)
	if err != nil {
		return nil, err
	}
	if err := needVideo(info, src); err != nil {
		return nil, err
	}
	rect, err := oneRect(in, info, src)
	if err != nil {
		return nil, err
	}
	scale := fitScale(maxDim)
	if rect != nil {
		scale = rect.filter(rect.fit(maxDim, maxDim))
	}
	ts, how, err := timestamps(in, info.Duration, 10)
	if err != nil {
		return nil, err
	}
	path, err := in.Gate.PathFor(in.Path(src))
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	dir := in.Folder(out)
	folder := false // that is there: only then can a name be taken
	if st, err := in.Gate.Stat(dir); err == nil {
		folder = st.IsDir()
	}
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = fmt.Sprintf("f%04d-%09.3fs.jpg", i+1, t)
		if !folder {
			continue
		}
		_, err := in.Gate.Stat(filepath.Join(dir, names[i]))
		if errors.Is(err, gate.ErrRefused) { // a link in the folder: say so before the work
			return nil, core.PathErr(filepath.Join(out, names[i]), err)
		}
		if err == nil && !in.Bool("force") {
			return nil, core.UsageErr("pass --force to replace, or choose another --out", "%s already exists", filepath.ToSlash(filepath.Join(out, names[i])))
		}
	}
	if err := in.Gate.MkdirAll(dir); err != nil {
		return nil, core.PathErr(out, err)
	}
	g := grabber{gate: in.Gate, ffmpeg: ffmpeg, input: info.InputArgs(path), stream: info.Video().Index, scale: scale, timeout: in.Duration("timeout"), last: lastFrame(info), hold: !in.IsSet("at"), held: &held{}}
	sizes := make([]int, len(ts))
	var dims image.Point
	var mu sync.Mutex
	err = g.grabEach(ctx, ts, func(i int, m image.Image) error {
		b, err := img.EncodeStill(ctx, m, ".jpg", 85)
		if err != nil {
			return core.Errf(core.ExitInternal, "", "encoding frame: %v", err)
		}
		p := filepath.Join(out, names[i])
		if err := in.Gate.WriteFile(in.Path(p), b, 0o644); err != nil {
			return core.PathErr(p, err)
		}
		sizes[i] = len(b)
		mu.Lock()
		dims = m.Bounds().Size()
		mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	res := &core.Result{}
	var total int64
	var list []map[string]any
	for i := range ts {
		p := filepath.ToSlash(filepath.Join(out, names[i]))
		total += int64(sizes[i])
		res.Lines = append(res.Lines, fmt.Sprintf("%s  %s", p, clock(ts[i])))
		list = append(list, map[string]any{"path": p, "time_s": ts[i], "bytes": sizes[i]})
	}
	sz := dims
	res.Footer = []string{fmt.Sprintf("%d frames (%s), %dx%d JPEG, %s in all, from %s (%s)",
		len(ts), how, sz.X, sz.Y, fsx.HumanSize(total), src, clock(info.Duration))}
	data := map[string]any{"frames": list, "width": sz.X, "height": sz.Y, "duration_s": info.Duration}
	if rect != nil {
		res.Footer = append(res.Footer, rect.describe(sz.X, sz.Y))
		rect.data(data, sz.X, sz.Y)
	}
	res.Data = data
	return res, nil
}

func sheet(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	out := in.String("out")
	if out == "" || !img.IsOutExt(filepath.Ext(out)) {
		return nil, core.UsageErr("add -o sheet.jpg (or .png, .webp)", "sheet needs --out with an image extension")
	}
	if _, err := in.Gate.Stat(in.Path(out)); err == nil && !in.Bool("force") {
		return nil, core.UsageErr("pass --force to replace it", "%s already exists", out)
	}
	width := 1280
	if in.IsSet("max") {
		if width = in.Int("max"); width < 160 || width > 8192 {
			return nil, core.UsageErr("", "--max (the sheet width) must be 160 to 8192")
		}
	}
	ffmpeg, err := findTool(in.Gate, exttool.FFmpeg)
	if err != nil {
		return nil, err
	}
	info, err := Probe(ctx, in.Gate, in.Path(src), src)
	if err != nil {
		return nil, err
	}
	if err := needVideo(info, src); err != nil {
		return nil, err
	}
	rect, err := oneRect(in, info, src)
	if err != nil {
		return nil, err
	}
	ts, how, err := timestamps(in, info.Duration, 12)
	if err != nil {
		return nil, err
	}
	labelW := 0
	for _, t := range ts {
		labelW = max(labelW, labelWidth(clock(t)))
	}
	cols := int(math.Ceil(math.Sqrt(float64(len(ts)))))
	if rect != nil {
		// Wide regions in few columns, tall ones in many: about 16:9 in all.
		shape := float64(rect.r.Dy()) / float64(rect.r.Dx()) * 16 / 9
		cols = min(len(ts), max(1, int(math.Round(math.Sqrt(float64(len(ts))*shape)))), max(1, (width-4)/(labelW+4)))
	}
	rows := (len(ts) + cols - 1) / cols
	const gap = 4
	tileW := (width - gap*(cols+1)) / cols
	if tileW < 32 {
		return nil, core.UsageErr("fewer frames or a larger --max", "tiles would be %d px wide", tileW)
	}
	// The tile height follows the displayed aspect ratio.
	vw, vh := info.displayed()
	if vw <= 0 || vh <= 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s: unknown video size", src)
	}
	tileH := (tileW*vh/vw + 1) &^ 1
	scale := fmt.Sprintf("scale=%d:%d", tileW, tileH)
	cellW, cellH := tileW, tileH
	if rect != nil {
		tileW, tileH = rect.fit(tileW, max(1, width/rows))
		scale = rect.filter(tileW, tileH)
		// The label goes below the tile: in a low one it would hide the picture.
		cellW, cellH = max(tileW, labelW), tileH+labelH
	}
	canvas := image.Rect(0, 0, gap+cols*(cellW+gap), gap+rows*(cellH+gap))
	if img.TooBig(canvas.Dx(), canvas.Dy()) {
		return nil, core.Errf(core.ExitLimit, "fewer frames or a smaller --max",
			"the sheet would be %dx%d (%.0f megapixels); the limit is %d", canvas.Dx(), canvas.Dy(),
			float64(canvas.Dx())*float64(canvas.Dy())/1e6, img.MaxPixels/1_000_000)
	}
	sheetImg := image.NewRGBA(canvas)
	draw.Draw(sheetImg, canvas, image.NewUniform(color.RGBA{32, 32, 32, 255}), image.Point{}, draw.Src)
	path, err := in.Gate.PathFor(in.Path(src))
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	g := grabber{gate: in.Gate, ffmpeg: ffmpeg, input: info.InputArgs(path), stream: info.Video().Index, scale: scale, timeout: in.Duration("timeout"), last: lastFrame(info), hold: !in.IsSet("at"), held: &held{}}
	// Cells do not overlap, and a label stays in its cell, so workers draw into
	// the canvas concurrently.
	err = g.grabEach(ctx, ts, func(i int, p image.Image) error {
		x, y := gap+(i%cols)*(cellW+gap), gap+(i/cols)*(cellH+gap)
		r := image.Rect(x, y, x+p.Bounds().Dx(), y+p.Bounds().Dy()).Intersect(image.Rect(x, y, x+tileW, y+tileH))
		draw.Draw(sheetImg, r, p, p.Bounds().Min, draw.Src)
		label(sheetImg, image.Rect(x, y, x+cellW, y+cellH), clock(ts[i]))
		return nil
	})
	if err != nil {
		return nil, err
	}
	b, err := img.EncodeStill(ctx, sheetImg, filepath.Ext(out), 0)
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "encoding sheet: %v", err)
	}
	if err := in.Gate.WriteFile(in.Path(out), b, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}
	bb := sheetImg.Bounds()
	line := fmt.Sprintf("ok %s: %dx%d, %d frames (%s) in %dx%d, labelled with their time, %s",
		filepath.ToSlash(out), bb.Dx(), bb.Dy(), len(ts), how, cols, rows, fsx.HumanSize(int64(len(b))))
	res := &core.Result{Lines: []string{line, "from " + info.Lines()[0]}}
	data := map[string]any{"path": filepath.ToSlash(out), "width": bb.Dx(), "height": bb.Dy(), "cols": cols, "rows": rows,
		"times_s": ts, "bytes": len(b), "source": info}
	if rect != nil {
		res.Lines = append(res.Lines, rect.describe(tileW, tileH))
		rect.data(data, tileW, tileH)
	}
	res.Data = data
	return res, nil
}

// labelH is the height of a label.
const labelH = 17

func labelWidth(text string) int { return font.MeasureString(basicfont.Face7x13, text).Ceil() + 8 }

// label writes text on a dark box in the bottom-left corner of r, and nothing
// outside r.
func label(canvas *image.RGBA, r image.Rectangle, text string) {
	dst, ok := canvas.SubImage(r).(*image.RGBA)
	if !ok {
		return // cannot be: the part of an RGBA image is one
	}
	face := basicfont.Face7x13
	box := image.Rect(r.Min.X, r.Max.Y-labelH, r.Min.X+labelWidth(text), r.Max.Y).Intersect(r)
	draw.Draw(dst, box, image.NewUniform(color.RGBA{0, 0, 0, 200}), image.Point{}, draw.Over)
	d := font.Drawer{Dst: dst, Src: image.White, Face: face, Dot: fixed.P(r.Min.X+4, r.Max.Y-4)}
	d.DrawString(text)
}
