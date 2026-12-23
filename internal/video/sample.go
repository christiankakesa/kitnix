// SPDX-License-Identifier: Apache-2.0

package video

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// MaxSamples bounds one sample call. Samples are streamed, so the bound is
// the decoding time, not memory.
const MaxSamples = 100_000

// greyBelow is the saturation under which a target colour has no useful hue;
// such a colour is matched by its RGB values instead.
const greyBelow = 0.25

// region is one --rect of sample: a part of the picture, and the colour to
// count in it, if any.
type region struct {
	name string
	spec string
	r    image.Rectangle
	// match: the value is the percentage of pixels like the target colour.
	// Otherwise it is the mean colour.
	match      bool
	target     [3]uint8
	th, ts, tv float64 // target hue (degrees), saturation, value
	tol        float64 // hue degrees, or RGB units for a grey target
}

// parseRegion reads x,y,w,h, optionally followed by =#RRGGBB and ~N.
func parseRegion(spec string, i, w, h int) (region, error) {
	rg := region{name: string(rune('A' + i)), spec: spec}
	if i >= 26 {
		return rg, core.UsageErr("", "at most 26 regions per call")
	}
	geom, col, hasCol := strings.Cut(spec, "=")
	parts := strings.Split(geom, ",")
	bad := core.UsageErr("x,y,width,height in video pixels, then =#RRGGBB to count a colour, e.g. 417,250,3,520=#1699B6", "bad --rect %q", spec)
	if len(parts) != 4 {
		return rg, bad
	}
	var v [4]int
	for k, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return rg, bad
		}
		v[k] = n
	}
	rg.r = image.Rect(v[0], v[1], v[0]+v[2], v[1]+v[3])
	if rg.r.Empty() || !rg.r.In(image.Rect(0, 0, w, h)) {
		return rg, core.UsageErr(fmt.Sprintf("the video is %dx%d as displayed; kx video frames <file> --at T --max %d shows a frame at that size", w, h, max(w, h)),
			"--rect %s is outside the picture", geom)
	}
	if !hasCol {
		return rg, nil
	}
	hex, tol, hasTol := strings.Cut(strings.TrimSpace(col), "~")
	hex = strings.TrimPrefix(hex, "#")
	c, err := strconv.ParseUint(hex, 16, 32)
	if len(hex) != 6 || err != nil {
		return rg, core.UsageErr("a colour as #RRGGBB, e.g. =#1699B6", "bad colour in --rect %q", spec)
	}
	rg.match = true
	rg.target = [3]uint8{uint8(c >> 16), uint8(c >> 8), uint8(c)}
	rg.th, rg.ts, rg.tv = hsv(rg.target[0], rg.target[1], rg.target[2])
	rg.tol = 15
	if rg.grey() {
		rg.tol = 32
	}
	if hasTol {
		t, err := strconv.ParseFloat(tol, 64)
		if err != nil || t < 0 || t > 180 {
			return rg, core.UsageErr("~N: hue degrees (default 15), or RGB units for a grey colour (default 32)", "bad tolerance in --rect %q", spec)
		}
		rg.tol = t
	}
	return rg, nil
}

func (rg *region) grey() bool { return rg.ts < greyBelow }

// like reports whether a pixel counts as the target colour: the same hue
// within the tolerance and at least 60% of the target's saturation and
// brightness, or, for a grey target, every channel within the tolerance.
func (rg *region) like(r, g, b uint8) bool {
	if rg.grey() {
		return math.Abs(float64(r)-float64(rg.target[0])) <= rg.tol &&
			math.Abs(float64(g)-float64(rg.target[1])) <= rg.tol &&
			math.Abs(float64(b)-float64(rg.target[2])) <= rg.tol
	}
	h, s, v := hsv(r, g, b)
	if s < 0.6*rg.ts || v < 0.6*rg.tv {
		return false
	}
	d := math.Abs(h - rg.th)
	return math.Min(d, 360-d) <= rg.tol
}

func (rg *region) describe() string {
	geom, _, _ := strings.Cut(rg.spec, "=")
	if !rg.match {
		return fmt.Sprintf("%s %s: mean colour", rg.name, geom)
	}
	unit := fmt.Sprintf("hue ±%g°", rg.tol)
	if rg.grey() {
		unit = fmt.Sprintf("RGB ±%g", rg.tol)
	}
	return fmt.Sprintf("%s %s: %% of pixels like #%02X%02X%02X (%s)", rg.name, geom, rg.target[0], rg.target[1], rg.target[2], unit)
}

// hsv returns hue in degrees, saturation and value in 0..1.
func hsv(r, g, b uint8) (h, s, v float64) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	mx, mn := math.Max(rf, math.Max(gf, bf)), math.Min(rf, math.Min(gf, bf))
	v, d := mx, mx-mn
	if mx > 0 {
		s = d / mx
	}
	switch {
	case d == 0:
		h = 0
	case mx == rf:
		h = 60 * math.Mod((gf-bf)/d, 6)
	case mx == gf:
		h = 60 * ((bf-rf)/d + 2)
	default:
		h = 60 * ((rf-gf)/d + 4)
	}
	if h < 0 {
		h += 360
	}
	return h, s, v
}

// value is one region in one sample: a percentage, or a mean colour.
type value struct {
	pct float64
	rgb [3]uint8
}

func (rg *region) measure(frame []byte, stride, top int) value {
	w, h := rg.r.Dx(), rg.r.Dy()
	var sum [3]int
	n := 0
	for y := range h {
		row := frame[(top+y)*stride : (top+y)*stride+w*3]
		for x := 0; x < w*3; x += 3 {
			if rg.match {
				if rg.like(row[x], row[x+1], row[x+2]) {
					n++
				}
				continue
			}
			sum[0] += int(row[x])
			sum[1] += int(row[x+1])
			sum[2] += int(row[x+2])
		}
	}
	area := w * h
	if rg.match {
		return value{pct: 100 * float64(n) / float64(area)}
	}
	var v value
	for k := range sum {
		v.rgb[k] = uint8((sum[k] + area/2) / area)
	}
	return v
}

func (rg *region) format(v value) string {
	if rg.match {
		return strconv.FormatFloat(math.Round(v.pct), 'f', 0, 64) + "%"
	}
	return fmt.Sprintf("#%02X%02X%02X", v.rgb[0], v.rgb[1], v.rgb[2])
}

func (rg *region) jsonValue(v value) any {
	if rg.match {
		return math.Round(v.pct*10) / 10
	}
	return rg.format(v)
}

func sample(ctx context.Context, in *core.Input, src string) (*core.Result, error) {
	out := in.String("out")
	if out != "" {
		if !strings.EqualFold(filepath.Ext(out), ".csv") {
			return nil, core.UsageErr("-o samples.csv", "sample writes CSV: --out must end in .csv")
		}
		if _, err := os.Stat(in.Path(out)); err == nil && !in.Bool("force") {
			return nil, core.UsageErr("pass --force to replace it", "%s already exists", out)
		}
	}
	if in.IsSet("at") {
		return nil, core.UsageErr("kx video frames <file> --at T, or sample --from and --to", "sample takes --every or --count, not --at")
	}
	if in.IsSet("every") && in.IsSet("count") {
		return nil, core.UsageErr("e.g. --every 250ms or --count 100", "use one of --every, --count")
	}
	specs := in.Strings("rect")
	if len(specs) == 0 {
		return nil, core.UsageErr("add --rect x,y,w,h (repeat for more regions); =#RRGGBB after it gives the % of that colour", "sample needs --rect")
	}
	ffmpeg, err := findTool(exttool.FFmpeg)
	if err != nil {
		return nil, err
	}
	info, err := Probe(ctx, in.Path(src), src)
	if err != nil {
		return nil, err
	}
	if err := needVideo(info, src); err != nil {
		return nil, err
	}
	v := info.Video()
	vw, vh := v.Width, v.Height
	if v.Rotation%180 != 0 {
		vw, vh = vh, vw
	}
	if vw <= 0 || vh <= 0 || info.Duration <= 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s: unknown video size or duration", src)
	}
	regions := make([]region, len(specs))
	for i, s := range specs {
		if regions[i], err = parseRegion(s, i, vw, vh); err != nil {
			return nil, err
		}
	}
	from, to, err := span(in, info.Duration)
	if err != nil {
		return nil, err
	}
	if to == 0 || to > info.Duration {
		to = info.Duration
	}
	if from >= to {
		return nil, core.UsageErr(fmt.Sprintf("the video lasts %s", clock(info.Duration)), "--from %s is past the end", clock(from))
	}
	length := to - from
	step := 1.0
	switch {
	case in.IsSet("every"):
		if step, err = ParseTime(in.String("every")); err != nil || step <= 0 {
			return nil, core.UsageErr("e.g. --every 250ms or --every 0.5", "bad --every %q", in.String("every"))
		}
	case in.IsSet("count"):
		n := in.Int("count")
		if n < 1 || n > MaxSamples {
			return nil, core.Errf(core.ExitLimit, "", "--count must be 1 to %d", MaxSamples)
		}
		step = length / float64(n)
	}
	total := int(math.Ceil((length - 1e-6) / step))
	if total > MaxSamples {
		least := math.Max(0.001, math.Ceil(length/MaxSamples*1000)/1000)
		return nil, core.Errf(core.ExitLimit, fmt.Sprintf("use --every %ss or more, or a part with --from and --to", strconv.FormatFloat(least, 'f', -1, 64)),
			"%d samples requested; the limit is %d", total, MaxSamples)
	}
	values, err := runSample(ctx, ffmpeg, in.Path(src), regions, from, length, step, total, in.Duration("timeout"))
	if err != nil {
		return nil, err
	}
	return sampleResult(in, src, out, info.Duration, vw, vh, regions, from, step, values)
}

// runSample streams the regions of each sample from one ffmpeg process:
// RGB first, so odd sizes and positions are exact, then one crop per
// region, padded to one width and stacked.
func runSample(ctx context.Context, ffmpeg, path string, regions []region, from, length, step float64, total int, timeout time.Duration) ([][]value, error) {
	width := 0
	for _, rg := range regions {
		width = max(width, rg.r.Dx())
	}
	var g strings.Builder
	rate := strconv.FormatFloat(1/step, 'f', -1, 64)
	// round=up: each sample is the first frame at or after its time, as in
	// frames --at.
	fmt.Fprintf(&g, "[0:v]fps=fps=%s:round=up,format=rgb24", rate)
	if len(regions) > 1 {
		fmt.Fprintf(&g, ",split=%d", len(regions))
		for i := range regions {
			fmt.Fprintf(&g, "[s%d]", i)
		}
		g.WriteString(";")
	}
	tops := make([]int, len(regions))
	height := 0
	for i, rg := range regions {
		if len(regions) > 1 {
			fmt.Fprintf(&g, "[s%d]", i)
		} else {
			g.WriteString(",")
		}
		fmt.Fprintf(&g, "crop=%d:%d:%d:%d:exact=1,pad=%d:ih:0:0", rg.r.Dx(), rg.r.Dy(), rg.r.Min.X, rg.r.Min.Y, width)
		if len(regions) > 1 {
			fmt.Fprintf(&g, "[c%d];", i)
		}
		tops[i] = height
		height += rg.r.Dy()
	}
	if len(regions) > 1 {
		for i := range regions {
			fmt.Fprintf(&g, "[c%d]", i)
		}
		fmt.Fprintf(&g, "vstack=inputs=%d", len(regions))
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if from > 0 {
		args = append(args, "-ss", secArg(from))
	}
	// One second more than the window: the last sample is the first frame
	// at or after its time, which may start after the window ends.
	// -frames:v stops ffmpeg at the last sample.
	args = append(append(args, "-t", secArg(length+1)), inputArgs(path)...)
	args = append(args, "-an", "-sn", "-dn",
		"-filter_complex", g.String(), "-frames:v", strconv.Itoa(total), "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1")

	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "ffmpeg pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, core.Errf(core.ExitFailed, "", "starting ffmpeg: %v", err)
	}
	stride := width * 3
	frame := make([]byte, stride*height)
	var values [][]value
	for len(values) < total {
		if _, err := io.ReadFull(stdout, frame); err != nil {
			break // the video ended, or ffmpeg failed: Wait says which
		}
		row := make([]value, len(regions))
		for i := range regions {
			row[i] = regions[i].measure(frame, stride, tops[i])
		}
		values = append(values, row)
	}
	_, _ = io.Copy(io.Discard, stdout)
	werr := cmd.Wait()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, core.Errf(core.ExitTimeout, "raise --timeout, or sample a part with --from and --to", "ffmpeg did not finish in %s", timeout)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case werr != nil:
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		return nil, core.Errf(core.ExitFailed, "", "ffmpeg failed: %s", core.ClipLine(msg, 300))
	case len(values) == 0:
		return nil, core.Errf(core.ExitFailed, "", "no frame decoded from %s to %s", clock(from), clock(from+length))
	}
	return values, nil
}

func sampleResult(in *core.Input, src, out string, duration float64, vw, vh int, regions []region, from, step float64, values [][]value) (*core.Result, error) {
	n := len(values)
	times := make([]float64, n)
	for i := range times {
		times[i] = from + float64(i)*step
	}
	stepText := strconv.FormatFloat(math.Round(step*1000)/1000, 'f', -1, 64) + "s"
	head := []string{fmt.Sprintf("%s %dx%d: %d samples every %s, %s to %s", src, vw, vh, n, stepText, clock(times[0]), clock(times[n-1]))}
	if n == 1 {
		head[0] = fmt.Sprintf("%s %dx%d: 1 sample at %s", src, vw, vh, clock(times[0]))
	}
	cols := []string{fmt.Sprintf("%-12s", "time")}
	for i := range regions {
		head = append(head, regions[i].describe())
		cols = append(cols, fmt.Sprintf("%8s", regions[i].name))
	}
	row := func(i int) string {
		cells := []string{fmt.Sprintf("%-12s", clock(times[i]))}
		for k := range regions {
			cells = append(cells, fmt.Sprintf("%8s", regions[k].format(values[i][k])))
		}
		return strings.TrimRight(strings.Join(cells, ""), " ")
	}

	// The range of each region, over every sample.
	var ranges []string
	for k := range regions {
		lo, hi := math.Inf(1), math.Inf(-1)
		for i := range values {
			x := values[i][k].pct
			if !regions[k].match {
				c := values[i][k].rgb
				x = 0.299*float64(c[0]) + 0.587*float64(c[1]) + 0.114*float64(c[2])
			}
			lo, hi = math.Min(lo, x), math.Max(hi, x)
		}
		if regions[k].match {
			ranges = append(ranges, fmt.Sprintf("%s %.0f%% to %.0f%%", regions[k].name, lo, hi))
		} else {
			ranges = append(ranges, fmt.Sprintf("%s brightness %.0f to %.0f", regions[k].name, lo, hi))
		}
	}
	res := &core.Result{Footer: []string{"range: " + strings.Join(ranges, ", ")}}

	samples := make([]map[string]any, n)
	for i := range values {
		vals := make([]any, len(regions))
		for k := range regions {
			vals[k] = regions[k].jsonValue(values[i][k])
		}
		samples[i] = map[string]any{"time_s": math.Round(times[i]*1000) / 1000, "values": vals}
	}
	regs := make([]map[string]any, len(regions))
	for k, rg := range regions {
		regs[k] = map[string]any{"name": rg.name, "rect": []int{rg.r.Min.X, rg.r.Min.Y, rg.r.Dx(), rg.r.Dy()}, "measure": "mean colour"}
		if rg.match {
			regs[k]["measure"] = fmt.Sprintf("%% like #%02X%02X%02X", rg.target[0], rg.target[1], rg.target[2])
		}
	}
	data := map[string]any{"width": vw, "height": vh, "duration_s": duration, "every_s": step, "regions": regs}

	if out != "" {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		rec := []string{"time_s"}
		for _, rg := range regions {
			rec = append(rec, rg.name)
		}
		_ = w.Write(rec)
		for i := range values {
			rec = []string{strconv.FormatFloat(math.Round(times[i]*1000)/1000, 'f', -1, 64)}
			for k := range regions {
				rec = append(rec, fmt.Sprint(regions[k].jsonValue(values[i][k])))
			}
			_ = w.Write(rec)
		}
		w.Flush()
		if err := fsx.WriteFileAtomic(in.Path(out), b.Bytes(), 0o644); err != nil {
			return nil, core.PathErr(out, err)
		}
		res.Lines = append(slices.Clone(head), fmt.Sprintf("ok %s: %d rows (time_s, %s), %s", out, n, regionNames(regions), fsx.HumanSize(int64(b.Len()))))
		res.Footer = append(res.Footer, fmt.Sprintf("next: kx csv %s, with a jq query to find the moments you need", out))
		data["out"] = out
		res.Data = data
		return res, nil
	}
	start, end := in.Window(n)
	res.Lines = append(slices.Clone(head), strings.Join(cols, ""))
	for i := start; i < end; i++ {
		res.Lines = append(res.Lines, row(i))
	}
	res.Page = core.OffsetPage("samples", start, end, n, len(head)+1)
	res.Page.Items = "samples"
	if res.Page.More() {
		res.Footer = append(res.Footer, "each page decodes the video again: -o samples.csv writes every row once")
	}
	data["samples"] = samples[start:end]
	res.Data = data
	return res, nil
}

func regionNames(regions []region) string {
	names := make([]string, len(regions))
	for i, rg := range regions {
		names[i] = rg.name
	}
	return strings.Join(names, ", ")
}
