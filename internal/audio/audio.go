// SPDX-License-Identifier: Apache-2.0

// Package audio implements `kx audio`: info, silence, wave, spectro and
// transcribe. WAV, MP3, FLAC, Ogg Vorbis and Opus are decoded in Go; other
// formats go through ffmpeg; transcription runs whisper.cpp.
package audio

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/img"
	"github.com/christiankakesa/kitnix/internal/video"
)

// Command returns `kx audio`.
func Command() *core.Command {
	return &core.Command{
		Name:    "audio",
		Summary: "audio files: info, silence, wave, spectro, transcribe (whisper.cpp)",
		Args: []core.Arg{
			{Name: "action", Usage: "info, silence, wave, spectro or transcribe", Required: true,
				Values: []string{"info", "silence", "wave", "spectro", "transcribe"}},
			{Name: "path", Usage: "audio file (info: files or folders)", Required: true, Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "out", Short: "o", Kind: core.String, Usage: "wave, spectro: write an image (.png, .jpg, .webp)"},
			{Name: "from", Kind: core.String, Usage: "start time (90, 1:30, 1m30s)"},
			{Name: "to", Kind: core.String, Usage: "end time"},
			{Name: "threshold", Kind: core.String, Default: "-50", Usage: "silence: level in dBFS under which it is silent"},
			{Name: "min", Kind: core.String, Default: "0.5", Usage: "silence: shortest gap reported, seconds"},
			{Name: "size", Kind: core.String, Usage: "image WxH (default 1200x300); text wave: columns x rows (64x4)"},
			{Name: "model", Kind: core.String, Usage: "transcribe: whisper.cpp model file (or $KX_WHISPER_MODEL)"},
			{Name: "lang", Kind: core.String, Usage: "transcribe: language code, e.g. en, fr (default: detect)"},
			{Name: "force", Kind: core.Bool, Usage: "replace an existing --out file"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "10m", Usage: "stop after this long; 0 = never"},
		},
		Examples: []string{"kx audio wave talk.mp3  (levels as text; -o wave.png for an image)",
			"kx audio transcribe memo.opus --model ggml-base.bin --lang en"},
		Access: access,
		Run:    run,
	}
}

// access is the audio files, or the folders of info, what is written, and the programs that
// may be needed: what is in a file decides whether kx can decode it itself.
func access(in *core.Input) []gate.Access {
	action, out := in.Arg(0), in.String("out")
	list := in.Access(gate.Read, action == "info", in.Args[1:]...)
	if out != "" && (action == "wave" || action == "spectro") {
		list = append(list, in.Access(gate.Write, false, out)...)
	}
	list = append(list, exttool.Access(in.Environ, exttool.FFmpeg, exttool.FFprobe)...)
	if action == "transcribe" {
		if m, given, _ := model(in); m != "" {
			list = append(list, gate.Access{Kind: gate.Read, Given: given, Path: m})
		}
		list = append(list, exttool.Access(in.Environ, exttool.Whisper)...)
	}
	return list
}

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, paths, call := in.Arg(0), in.Args[1:], ctx
	if d := in.Duration("timeout"); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	switch action {
	case "info":
		return info(call, ctx, in, paths)
	case "silence", "wave", "spectro", "transcribe":
	default:
		return nil, core.UsageErr("actions: info, silence, wave, spectro, transcribe", "unknown action %q", action)
	}
	if len(paths) != 1 {
		return nil, core.UsageErr("one file per call: kx audio "+action+" <file>", "%s takes one input, got %d", action, len(paths))
	}
	src := paths[0]
	s, err := Open(ctx, in.Gate, in.Path(src), src)
	if err != nil {
		return nil, runErr(in, src, err)
	}
	defer func() { _ = s.Close() }()
	if s, err = measure(ctx, in.Gate, s, in.Path(src), src); err != nil {
		return nil, runErr(in, src, err)
	}
	from, to, err := span(in, s.Seconds())
	if err != nil {
		return nil, err
	}
	var res *core.Result
	switch action {
	case "silence":
		res, err = silence(ctx, in, s, src, from, to)
	case "wave":
		res, err = wave(ctx, in, s, src, from, to)
	case "spectro":
		res, err = spectro(ctx, in, s, src, from, to)
	case "transcribe":
		res, err = transcribe(ctx, in, s, src, from, to)
	}
	if err != nil {
		return nil, runErr(in, src, err)
	}
	if s.Note != "" {
		res.Footer = append(res.Footer, "note: "+s.Note)
	}
	if s.Damage != "" {
		res.Notes = append(res.Notes, "note: "+s.Damage)
	}
	return res, nil
}

func runErr(in *core.Input, src string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		if in.Arg(0) == "info" { // it has no part
			return core.TimeErr("raise --timeout", "", "stopped after %s", in.Duration("timeout"))
		}
		const less = "analyse a part with --from/--to"
		return core.TimeErr("raise --timeout, or "+less, less, "stopped after %s", in.Duration("timeout"))
	}
	var ke *core.Error
	if errors.As(err, &ke) {
		return err
	}
	return core.Errf(core.ExitPrecondition, "", "%s: %v", src, err)
}

// describe is the one-line summary of a source.
func describe(s *Source, display string) string {
	parts := []string{s.Format}
	if s.Codec != "" && s.Codec != s.Format {
		parts = append(parts, s.Codec)
	}
	parts = append(parts, fmt.Sprintf("%d Hz", s.Rate), channels(s.Channels))
	if sec := s.Seconds(); sec >= 0 {
		d := fmt.Sprintf("%.2f s", sec)
		if sec >= 60 {
			d += " (" + clock(sec) + ")"
		}
		if s.Approx {
			d = "about " + d
		}
		parts = append(parts, d)
	}
	if s.Bytes > 0 {
		parts = append(parts, fsx.HumanSize(s.Bytes))
	}
	return display + ": " + strings.Join(parts, ", ")
}

func channels(n int) string {
	switch n {
	case 1:
		return "mono"
	case 2:
		return "stereo"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return strconv.Itoa(n) + " channels"
}

// audioExts are the files info picks up when it walks a folder. Some need ffmpeg.
var audioExts = map[string]bool{".wav": true, ".mp3": true, ".flac": true, ".ogg": true, ".oga": true, ".opus": true,
	".m4a": true, ".aac": true, ".aif": true, ".aiff": true, ".wma": true}

// source is a file for info: its path for the system, and as it is shown.
type source struct{ path, name string }

// expand replaces the folders in paths by the audio files below them, but not by
// links that lead out. One that cannot be read is in skipped, or the error when
// there is nothing else.
func expand(ctx context.Context, in *core.Input, paths []string, links *fsx.LinksOut) (files []source, skipped []string, folders bool, err error) {
	for _, p := range paths {
		if st, statErr := in.Gate.Stat(in.Path(p)); statErr != nil || !st.IsDir() {
			files = append(files, source{in.Path(p), p}) // info says what is wrong with it
			continue
		}
		folders = true
		opt := fsx.WalkOptions{OnUnreadable: func(rel string, _ error) {
			skipped = append(skipped, fsx.Display(p, rel)+"/: not readable")
		}}
		walkErr := in.Gate.Walk(ctx, in.Path(p), opt, func(e fsx.Entry) error {
			if name := fsx.Display(p, e.Rel); !e.Dir && audioExts[strings.ToLower(filepath.Ext(name))] && !links.LeadOut(e, name) {
				files = append(files, source{e.Path, name})
			}
			return nil
		})
		if ctx.Err() != nil {
			return nil, nil, true, runErr(in, p, ctx.Err())
		}
		if walkErr != nil {
			err = core.PathErr(p, walkErr)
			skipped = append(skipped, core.AsError(err).Msg)
		}
	}
	if len(files) > 0 || len(paths) > 1 {
		err = nil
	}
	return files, skipped, folders, err
}

// info tells of each file. ctx ends with the time limit, and call with the whole call.
func info(call, ctx context.Context, in *core.Input, given []string) (*core.Result, error) {
	links := in.LinksOut(given)
	paths, skipped, folders, err := expand(ctx, in, given, links)
	if err != nil {
		return nil, err
	}
	res := &core.Result{}
	part := false // of the files
	if folders {  // of any size; what is named one by one is shown whole
		start, end := in.Window(len(paths))
		part = end-start < len(paths)
		res.Page = core.OffsetPage("files", start, end, len(paths), 0)
		res.Page.Items = "files"
		if len(paths) == 0 {
			res.Lines, res.Exit = []string{"no audio files found; those that .gitignore covers are left out"}, core.ExitNoMatch
		}
		paths = paths[start:end]
	}
	items := []any{}
	failed, late := 0, 0
	for _, f := range paths {
		p := f.name
		s, err := Open(ctx, in.Gate, f.path, p)
		if err != nil {
			err = runErr(in, p, err)
		} else {
			m, merr := measure(ctx, in.Gate, s, f.path, p)
			if merr == nil {
				s = m
			} else if ctx.Err() != nil {
				_ = s.Close()
				err = runErr(in, p, ctx.Err())
			} // else about right, as the file says
		}
		if err != nil {
			if len(paths) == 1 && !folders || errors.Is(ctx.Err(), context.Canceled) {
				return nil, err
			}
			msg := err.Error()
			var ke *core.Error
			if errors.As(err, &ke) && ke.Code == core.ExitTimeout {
				late++
				msg = p + ": " + msg
				if call.Err() != nil {
					msg = p + ": stopped before the end"
				} else if ctx.Err() != nil { // not the limit of ffprobe itself
					msg = p + ": stopped after " + in.Duration("timeout").String()
				}
			}
			failed++
			res.Lines = append(res.Lines, msg)
			items = append(items, map[string]string{"path": p, "error": msg})
			continue
		}
		line := describe(s, p)
		if s.Decoder == "ffmpeg" {
			line += " (via ffmpeg)"
		}
		res.Lines = append(res.Lines, line)
		if s.Damage != "" {
			res.Notes = append(res.Notes, "note: "+p+": "+s.Damage)
		}
		items = append(items, map[string]any{"path": p, "format": s.Format, "codec": s.Codec, "sample_rate": s.Rate,
			"channels": s.Channels, "duration_s": s.Seconds(), "duration_approx": s.Approx, "bytes": s.Bytes, "decoder": s.Decoder})
		_ = s.Close()
	}
	switch {
	case folders:
		res.Data = map[string]any{"files": items, "skipped": append(append([]string{}, skipped...), links.List(in.WholeData())...)}
	case len(paths) == 1:
		res.Data = items[0]
	default:
		res.Data = map[string]any{"files": items}
	}
	if failed > 0 {
		if part {
			res.Footer = []string{fmt.Sprintf("%d of the %d files tried could not be read", failed, len(paths))}
		} else {
			res.Footer = []string{fmt.Sprintf("%d of %d files could not be read", failed, len(paths))}
		}
		if failed == len(paths) && !part {
			res.Exit = core.ExitPrecondition
		}
	}
	if late > 0 {
		res.Exit, res.Truncated = core.ExitTimeout, true
		fewer := "give fewer files"
		if folders {
			fewer = "lower --limit"
		}
		if call.Err() == nil { // else the call has less time than the limit says
			fewer = "raise --timeout, or " + fewer
		}
		res.Notes = append(res.Notes, fmt.Sprintf("the time was up for %d of %d files. next: %s", late, len(paths), fewer))
	}
	for _, s := range skipped {
		res.Footer = append(res.Footer, "skipped: "+s)
	}
	if note := links.Note(); note != "" {
		res.Footer = append(res.Footer, "skipped: "+note)
	}
	return res, nil
}

func span(in *core.Input, duration float64) (from, to float64, err error) {
	if in.IsSet("from") {
		if from, err = parseTime(in.String("from")); err != nil {
			return 0, 0, core.UsageErr("", "--from: %v", err)
		}
	}
	if in.IsSet("to") {
		if to, err = parseTime(in.String("to")); err != nil {
			return 0, 0, core.UsageErr("", "--to: %v", err)
		}
		if to <= from {
			return 0, 0, core.UsageErr("", "--to must be after --from")
		}
	}
	if duration > 0 && from >= duration {
		return 0, 0, core.UsageErr(fmt.Sprintf("the file lasts %s", clock(duration)), "--from is past the end")
	}
	if duration > 0 && to > duration {
		to = 0
	}
	return from, to, nil
}

// length is the analysed length in seconds, or -1 if unknown.
func length(s *Source, from, to float64) float64 {
	if to > 0 {
		return to - from
	}
	if sec := s.Seconds(); sec >= 0 {
		return sec - from
	}
	return -1
}

func levelsLine(a *Analysis) string {
	l := fmt.Sprintf("peak %s dBFS, RMS %s dBFS, loudness %s LUFS", num(a.PeakDB), num(a.RMSDB), num(a.LUFS))
	if a.Clipped > 0 {
		l += fmt.Sprintf(", %d samples at full scale (clipping?)", a.Clipped)
	}
	return l
}

func num(v float64) string {
	if math.IsInf(v, -1) {
		return "-inf"
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func silence(ctx context.Context, in *core.Input, s *Source, display string, from, to float64) (*core.Result, error) {
	thr, err := strconv.ParseFloat(in.String("threshold"), 64)
	if err != nil || thr >= 0 || thr < -120 {
		return nil, core.UsageErr("e.g. --threshold -45 (dBFS, below 0)", "bad --threshold %q", in.String("threshold"))
	}
	minS, err := parseTime(in.String("min"))
	if err != nil || minS < 0.01 {
		return nil, core.UsageErr("e.g. --min 0.5 (seconds, at least 0.01)", "bad --min %q", in.String("min"))
	}
	a, err := Analyze(ctx, s, Options{From: from, To: to, SilenceDB: thr, SilenceMin: minS})
	if err != nil {
		return nil, err
	}
	res := &core.Result{}
	var total float64
	for _, sp := range a.Silences {
		total += sp.End - sp.Start
	}
	start, end := in.Window(len(a.Silences))
	for i, sp := range a.Silences[start:end] {
		l := fmt.Sprintf("%s - %s  %.2f s", clock(sp.Start), clock(sp.End), sp.End-sp.Start)
		switch {
		case start+i == 0 && sp.Start <= from+0.0001:
			l += "  (start)"
		case math.Abs(sp.End-(from+a.Seconds)) < 0.0001:
			l += "  (end)"
		}
		res.Lines = append(res.Lines, l)
	}
	res.Page = core.OffsetPage("silences", start, end, len(a.Silences), 0)
	res.Page.Items = "silences"
	res.Footer = []string{fmt.Sprintf("%s of %s s or more under %s dBFS, %.2f s in all, in %s of %s",
		plural(len(a.Silences), "silence"), strconv.FormatFloat(minS, 'f', -1, 64), num(thr), total, clock(a.Seconds), display)}
	if len(a.Silences) == 0 {
		res.Lines = []string{"no silence found"}
		res.Exit = core.ExitNoMatch
	}
	res.Data = map[string]any{"silences": nonNil(a.Silences), "total_s": math.Round(total*1000) / 1000, "threshold_dbfs": thr, "min_s": minS,
		"duration_s": a.Seconds, "peak_dbfs": jsonNum(a.PeakDB)}
	return res, nil
}

func nonNil(s []Span) []Span {
	if s == nil {
		return []Span{}
	}
	return s
}

// jsonNum keeps -Inf out of JSON.
func jsonNum(v float64) any {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return nil
	}
	return math.Round(v*100) / 100
}

func parseSize(in *core.Input, defW, defH, maxW, maxH int) (int, int, error) {
	if !in.IsSet("size") {
		return defW, defH, nil
	}
	w, h, ok := strings.Cut(strings.ToLower(in.String("size")), "x")
	wi, err1 := strconv.Atoi(w)
	hi, err2 := strconv.Atoi(h)
	if !ok || err1 != nil || err2 != nil || wi < 1 || hi < 1 || wi > maxW || hi > maxH {
		return 0, 0, core.UsageErr(fmt.Sprintf("WxH, at most %dx%d", maxW, maxH), "bad --size %q", in.String("size"))
	}
	return wi, hi, nil
}

func needLength(s *Source, display string, from, to float64) (float64, error) {
	l := length(s, from, to)
	if l <= 0 {
		return 0, core.Errf(core.ExitPrecondition, "give --to", "%s: unknown duration", display)
	}
	return l, nil
}

func wave(ctx context.Context, in *core.Input, s *Source, display string, from, to float64) (*core.Result, error) {
	if _, err := needLength(s, display, from, to); err != nil {
		return nil, err
	}
	out := in.String("out")
	if out == "" {
		cols, rows, err := parseSize(in, 64, 4, 200, 50)
		if err != nil {
			return nil, err
		}
		a, err := Analyze(ctx, s, Options{From: from, To: to, Buckets: cols * rows, Loudness: true})
		if err != nil {
			return nil, err
		}
		res := &core.Result{Lines: []string{describe(s, display), levelsLine(a)}}
		res.Lines = append(res.Lines, waveText(a.Env, cols, from, a.Seconds)...)
		res.Footer = []string{fmt.Sprintf("each mark is %s of peak level: ▁ -60 dBFS to █ 0 dBFS, · quieter", seconds(a.Seconds/float64(cols*rows)))}
		res.Data = map[string]any{"source": sourceData(s, display), "levels": levelsData(a), "bucket_s": a.Seconds / float64(cols*rows),
			"peak_dbfs": envDB(a.Env)}
		return res, nil
	}
	w, h, err := parseSize(in, 1200, 300, 8192, 4096)
	if err != nil {
		return nil, err
	}
	if err := checkOut(in, out, w, h); err != nil {
		return nil, err
	}
	plotW := max(1, w-margin.left-margin.right)
	a, err := Analyze(ctx, s, Options{From: from, To: to, Buckets: plotW, Loudness: true})
	if err != nil {
		return nil, err
	}
	m := waveImage(a, w, h, from, a.Seconds)
	return writeImage(ctx, in, out, m, describe(s, display), levelsLine(a), map[string]any{"levels": levelsData(a)}, s, display)
}

func spectro(ctx context.Context, in *core.Input, s *Source, display string, from, to float64) (*core.Result, error) {
	out := in.String("out")
	if out == "" {
		return nil, core.UsageErr("add -o spectro.png", "spectro writes an image: --out is required")
	}
	l, err := needLength(s, display, from, to)
	if err != nil {
		return nil, err
	}
	w, h, err := parseSize(in, 1200, 400, 8192, 4096)
	if err != nil {
		return nil, err
	}
	if err := checkOut(in, out, w, h); err != nil {
		return nil, err
	}
	plotW, plotH := max(1, w-margin.left-margin.right), max(2, h-margin.top-margin.bottom)
	total := int64(math.Round(l * float64(s.Rate)))
	sp := newSpectrogram(plotW, plotH, total, s.Rate)
	a, err := Analyze(ctx, s, Options{From: from, To: to, Spectro: sp.add})
	if err != nil {
		return nil, err
	}
	m := specImage(sp, from, a.Seconds, w, h)
	extra := fmt.Sprintf("frequency %s to %s Hz (log scale), 90 dB range, FFT %d", strconv.FormatFloat(math.Round(sp.fmin), 'f', -1, 64),
		strconv.FormatFloat(sp.fmax, 'f', -1, 64), sp.n)
	return writeImage(ctx, in, out, m, describe(s, display), extra, map[string]any{"fft_size": sp.n, "fmin_hz": sp.fmin, "fmax_hz": sp.fmax}, s, display)
}

func checkOut(in *core.Input, out string, w, h int) error {
	if !img.IsOutExt(filepath.Ext(out)) {
		return core.UsageErr("use .png, .jpg or .webp", "unknown image extension %q", filepath.Ext(out))
	}
	if _, err := in.Gate.Stat(in.Path(out)); err == nil && !in.Bool("force") {
		return core.UsageErr("pass --force to replace it, or choose another --out", "%s already exists", out)
	}
	if w < margin.left+margin.right+16 || h < margin.top+margin.bottom+16 {
		return core.UsageErr("", "--size %dx%d is too small for the axes", w, h)
	}
	return nil
}

func writeImage(ctx context.Context, in *core.Input, out string, m image.Image, desc, extra string, data map[string]any, s *Source, display string) (*core.Result, error) {
	b, err := img.EncodeStill(ctx, m, filepath.Ext(out), 0)
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "encoding image: %v", err)
	}
	if err := in.Gate.WriteFile(in.Path(out), b, 0o644); err != nil {
		return nil, core.PathErr(out, err)
	}
	r := m.Bounds()
	data["path"] = filepath.ToSlash(out)
	data["width"], data["height"], data["bytes"] = r.Dx(), r.Dy(), len(b)
	data["source"] = sourceData(s, display)
	return &core.Result{Lines: []string{fmt.Sprintf("ok %s: %dx%d, %s", filepath.ToSlash(out), r.Dx(), r.Dy(), fsx.HumanSize(int64(len(b)))),
		"from " + desc, extra}, Data: data}, nil
}

func sourceData(s *Source, display string) map[string]any {
	return map[string]any{"path": display, "format": s.Format, "codec": s.Codec, "sample_rate": s.Rate, "channels": s.Channels,
		"duration_s": s.Seconds(), "decoder": s.Decoder}
}

func levelsData(a *Analysis) map[string]any {
	return map[string]any{"peak_dbfs": jsonNum(a.PeakDB), "rms_dbfs": jsonNum(a.RMSDB), "loudness_lufs": jsonNum(a.LUFS),
		"clipped_samples": a.Clipped, "duration_s": a.Seconds}
}

func envDB(env []float32) []any {
	out := make([]any, len(env))
	for i, v := range env {
		out[i] = jsonNum(dB(float64(v)))
	}
	return out
}

func seconds(s float64) string {
	switch {
	case s >= 1:
		return strconv.FormatFloat(math.Round(s*100)/100, 'f', -1, 64) + " s"
	default:
		return strconv.FormatFloat(math.Round(s*10000)/10, 'f', -1, 64) + " ms"
	}
}

func parseTime(s string) (float64, error) { return video.ParseTime(s) }

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}
