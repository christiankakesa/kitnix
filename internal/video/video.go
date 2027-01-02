// SPDX-License-Identifier: Apache-2.0

// Package video implements `kx video`: probe, frames, sheet, sample, cut,
// convert and audio-extract,
// by running ffmpeg and ffprobe as subprocesses (never linked).
package video

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// Command returns `kx video`.
func Command() *core.Command {
	return &core.Command{
		Name:    "video",
		Summary: "video and audio files via ffmpeg: probe, frames, sheet, sample, cut, convert, audio-extract",
		Args: []core.Arg{
			{Name: "action", Usage: "probe, frames, sheet, sample, cut, convert or audio-extract", Required: true,
				Values: []string{"probe", "frames", "sheet", "sample", "cut", "convert", "audio-extract"}},
			{Name: "path", Usage: "media file (probe: one or more)", Required: true, Variadic: true},
		},
		Flags: []core.Flag{
			{Name: "out", Short: "o", Kind: core.String, Usage: "output file (frames: a directory; sample: .csv); extension picks the format"},
			{Name: "from", Kind: core.String, Usage: "start time (90, 1:30, 1m30s); all but probe"},
			{Name: "to", Kind: core.String, Usage: "end time"},
			{Name: "at", Kind: core.String, Usage: "frames, sheet: times, e.g. 0:05,1:30"},
			{Name: "every", Kind: core.String, Usage: "frames, sheet, sample: one per interval, e.g. 2s (sample: default 1s)"},
			{Name: "count", Kind: core.Int, Usage: "frames, sheet, sample: N evenly spaced (default 10, sheet 12)"},
			{Name: "max", Kind: core.Int, Usage: "fit within NxN, never enlarge without --rect (frames 640; sheet: its width, 1280)"},
			{Name: "rect", Kind: core.Strings, Usage: "region x,y,w,h in video pixels. frames, sheet: enlarge it to --max; sample: repeatable, x,y,w,h=#RRGGBB gives the % of that colour"},
			{Name: "force", Kind: core.Bool, Usage: "replace existing output files"},
			{Name: "timeout", Short: "t", Kind: core.Duration, Default: "10m", Usage: "stop ffmpeg after this long; 0 = never"},
		},
		Examples: []string{"kx video sheet demo.mp4 -o sheet.jpg  (a part: --from 1:30 --to 1:35 --every 250ms; a close-up: --rect 0,0,240,60)",
			"kx video convert screen.mov --max 720 -o small.mp4  (.gif, .mp3 too; audio-extract talk.mp4 copies the track)"},
		Access: access,
		Run:    run,
	}
}

// access is the media files, what is written, and the programs that do it. For a call that is held,
// ffmpeg opens no others: see oneFileFormats.
func access(in *core.Input) []gate.Access {
	action, paths, out := in.Arg(0), in.Args[1:], in.String("out")
	list := in.Access(gate.Read, false, paths...)
	switch action {
	case "probe", "info":
		return append(list, exttool.Access(in.Environ, exttool.FFprobe)...)
	case "audio-extract":
		if out == "" { // the codec decides which of these it is
			for _, ext := range nativeExts {
				list = append(list, in.Access(gate.Write, false, extracted(paths[0], ext))...)
			}
		}
	}
	switch {
	case out == "":
	case action == "frames": // their number and names depend on how long the film is
		list = append(list, gate.Access{Kind: gate.Write, Given: out, Path: in.Folder(out), Tree: true})
	default:
		list = append(list, in.Access(gate.Write, false, out)...)
	}
	return append(list, exttool.Access(in.Environ, exttool.FFmpeg, exttool.FFprobe)...)
}

// extracted is where the sound of src goes when the call does not say it: next to it.
func extracted(src, ext string) string { return strings.TrimSuffix(src, filepath.Ext(src)) + ext }

func run(ctx context.Context, in *core.Input) (*core.Result, error) {
	action, paths := in.Arg(0), in.Args[1:]
	switch action {
	case "probe", "info":
		return probe(ctx, in, paths)
	case "frames", "sheet", "sample", "cut", "convert", "audio-extract":
	default:
		return nil, core.UsageErr("actions: probe, frames, sheet, sample, cut, convert, audio-extract", "unknown action %q", action)
	}
	if len(paths) != 1 {
		return nil, core.UsageErr("one input file per call: kx video "+action+" <file> -o <out>", "%s takes one input, got %d", action, len(paths))
	}
	src := paths[0]
	if err := checkInput(in, src); err != nil {
		return nil, err
	}
	if in.IsSet("rect") && (action == "cut" || action == "convert" || action == "audio-extract") {
		return nil, core.UsageErr("--rect is for frames, sheet and sample", "%s cannot cut out a region", action)
	}
	switch action {
	case "frames":
		return frames(ctx, in, src)
	case "sheet":
		return sheet(ctx, in, src)
	case "sample":
		return sample(ctx, in, src)
	}
	return transcode(ctx, in, action, src)
}

func checkInput(in *core.Input, src string) error {
	st, err := in.Gate.Stat(in.Path(src))
	if err != nil {
		return core.PathErr(src, err)
	}
	if fsx.IsPipeName(in.Path(src)) || fsx.IsSpecial(st) {
		return core.PathErr(src, &fs.PathError{Op: "open", Path: src, Err: fsx.ErrSpecial})
	}
	if st.IsDir() {
		return core.UsageErr("give a media file", "%s is a directory", src)
	}
	return nil
}

func probe(ctx context.Context, in *core.Input, paths []string) (*core.Result, error) {
	res := &core.Result{}
	var infos []any
	failed := 0
	for _, p := range paths {
		if err := checkInput(in, p); err != nil {
			if len(paths) == 1 {
				return nil, err
			}
			failed++
			res.Lines = append(res.Lines, err.Error())
			infos = append(infos, map[string]string{"path": p, "error": err.Error()})
			continue
		}
		info, err := Probe(ctx, in.Gate, in.Path(p), p)
		if err != nil {
			var ke *core.Error
			if len(paths) == 1 || !errors.As(err, &ke) || ke.Code != core.ExitPrecondition {
				return nil, err
			}
			failed++
			res.Lines = append(res.Lines, ke.Msg)
			infos = append(infos, map[string]string{"path": p, "error": ke.Msg})
			continue
		}
		res.Lines = append(res.Lines, info.Lines()...)
		infos = append(infos, info)
	}
	if len(paths) == 1 {
		res.Data = infos[0]
		return res, nil
	}
	res.Data = map[string]any{"files": infos}
	if failed > 0 {
		res.Footer = []string{fmt.Sprintf("%d of %d files could not be read", failed, len(paths))}
		if failed == len(paths) {
			res.Exit = core.ExitPrecondition
		}
	}
	return res, nil
}

// span reads --from/--to against the duration; to is 0 when unset.
func span(in *core.Input, duration float64) (from, to float64, err error) {
	if in.IsSet("from") {
		if from, err = ParseTime(in.String("from")); err != nil {
			return 0, 0, core.UsageErr("", "--from: %v", err)
		}
	}
	if in.IsSet("to") {
		if to, err = ParseTime(in.String("to")); err != nil {
			return 0, 0, core.UsageErr("", "--to: %v", err)
		}
		if to <= from {
			return 0, 0, core.UsageErr("for one moment: kx video frames <file> --at T", "--to must be after --from")
		}
	}
	if duration > 0 && from >= duration {
		return 0, 0, core.UsageErr(fmt.Sprintf("the file lasts %s", clock(duration)), "--from is past the end")
	}
	if duration > 0 && to > duration {
		to = 0 // to the end
	}
	return from, to, nil
}

// outPath checks --out (or def when --out is unset): set, not the input
// (unless --force), not existing (unless --force).
func outPath(in *core.Input, src, def string) (string, error) {
	out := in.String("out")
	if out == "" {
		out = def
	}
	if out == "" {
		return "", core.UsageErr("add -o <file>; its extension picks the format", "--out is required")
	}
	if filepath.Ext(out) == "" {
		return "", core.UsageErr("e.g. -o part.mp4", "--out needs an extension to pick the format")
	}
	if _, err := in.Gate.Stat(in.Path(out)); err == nil && !in.Bool("force") {
		return "", core.UsageErr("pass --force to replace it", "%s already exists", out)
	}
	if same(in, out, src) && !in.Bool("force") {
		return "", core.UsageErr("choose another --out", "--out is the input file")
	}
	return out, nil
}

func same(in *core.Input, a, b string) bool {
	sa, err1 := in.Gate.Stat(in.Path(a))
	sb, err2 := in.Gate.Stat(in.Path(b))
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

func transcode(ctx context.Context, in *core.Input, action, src string) (*core.Result, error) {
	ffmpeg, err := findTool(in.Gate, exttool.FFmpeg)
	if err != nil {
		return nil, err
	}
	info, err := Probe(ctx, in.Gate, in.Path(src), src)
	if err != nil {
		return nil, err
	}
	def := ""
	if action == "audio-extract" && !in.IsSet("out") {
		// Next to the input, in the format that holds the track as-is.
		a := info.Audio()
		if a == nil {
			return nil, core.Errf(core.ExitPrecondition, "", "%s has no audio stream", src)
		}
		def = extracted(src, nativeExt(a.Codec))
		if same(in, def, src) {
			return nil, core.Errf(core.ExitPrecondition, "to change its format: kx video convert "+src+" -o out.mp3 (or .m4a .opus .flac)",
				"%s is already %s audio with nothing else to extract", src, a.Codec)
		}
	}
	out, err := outPath(in, src, def)
	if err != nil {
		return nil, err
	}
	from, to, err := span(in, info.Duration)
	if err != nil {
		return nil, err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-progress", "pipe:1"} // see wholeFile
	if from > 0 {
		args = append(args, "-ss", secArg(from))
	}
	if to > 0 {
		args = append(args, "-t", secArg(to-from)) // a length: no doubt about what -to is relative to
	}
	path, err := in.Gate.PathFor(in.Path(src))
	if err != nil {
		return nil, core.PathErr(src, err)
	}
	args = append(args, info.InputArgs(path)...)
	var how string
	var notes []string
	switch action {
	case "audio-extract":
		enc, err := extractArgs(ctx, in, info, strings.ToLower(filepath.Ext(out)))
		if err != nil {
			return nil, err
		}
		args = append(args, enc.args...)
		how = enc.how
		if enc.note != "" {
			notes = append(notes, enc.note)
		}
		if n := info.count("audio"); n > 1 {
			a := info.Audio()
			lang := ""
			if a.Language != "" {
				lang = ", " + a.Language
			}
			notes = append(notes, fmt.Sprintf("took audio stream #%d (%s%s), the first of %d", a.Index, a.Codec, lang, n))
		}
	case "cut":
		if in.IsSet("max") {
			return nil, core.UsageErr("kx video convert --from --to --max re-encodes", "cut copies streams; it cannot resize")
		}
		if !isOneFile(out) {
			return nil, core.UsageErr("use the extension of the source, or .mkv, which holds most streams", "cut writes one video or audio file, and %s is not the name of one", filepath.ToSlash(out))
		}
		// Stream copy: fast and lossless, but the output starts at the
		// keyframe at or before --from.
		args = append(args, "-map", "0:v?", "-map", "0:a?", "-map", "0:s?", "-c", "copy", "-avoid_negative_ts", "make_zero")
		how = "streams copied"
	default:
		enc, err := encodeArgs(ctx, in, info, strings.ToLower(filepath.Ext(out)))
		if err != nil {
			return nil, err
		}
		args = append(args, enc.args...)
		how = enc.how
	}
	dst := in.Path(out)
	tmp, finish, err := in.Gate.Output(dst, 0o644)
	if err != nil {
		return nil, core.PathErr(out, err)
	}
	args = append(args, fileArg(tmp))
	start := time.Now()
	_, err = runTool(ctx, in.Gate, ffmpeg, in.Duration("timeout"), wholeFile, args...)
	if err != nil {
		_ = finish(false)
		return nil, err
	}
	if err := finish(true); err != nil {
		return nil, core.PathErr(out, err)
	}
	took := time.Since(start)
	got, err := Probe(ctx, in.Gate, dst, out)
	if err != nil {
		return nil, core.Errf(core.ExitFailed, "", "ffmpeg wrote %s but it cannot be read back: %v", out, err)
	}
	res := &core.Result{Data: map[string]any{"path": filepath.ToSlash(out), "action": action, "how": how,
		"seconds": took.Seconds(), "output": got, "source": info}}
	res.Lines = append(res.Lines, fmt.Sprintf("ok %s (%s, %.1f s)", filepath.ToSlash(out), how, took.Seconds()))
	res.Lines = append(res.Lines, got.Lines()[1:]...)
	want := info.Duration - from
	if to > 0 {
		want = to - from
	}
	line := fmt.Sprintf("%s, %s (source %s, %s)", seconds(got.Duration), fsx.HumanSize(got.Bytes), seconds(info.Duration), fsx.HumanSize(info.Bytes))
	res.Lines = append(res.Lines, line)
	res.Footer = append(res.Footer, notes...)
	if len(notes) > 0 {
		res.Data.(map[string]any)["notes"] = notes
	}
	if action == "cut" && from > 0 && got.Duration > want+0.1 {
		res.Footer = append(res.Footer, fmt.Sprintf("starts about %.2f s before --from, at a keyframe; for an exact start: kx video convert --from --to", got.Duration-want))
	}
	return res, nil
}

type encoding struct {
	args []string
	how  string
	note string // shown under the result
}

var audioOnly = map[string][]string{
	".mp3": {"libmp3lame", "-q:a", "2"}, ".wav": {"pcm_s16le"}, ".flac": {"flac"},
	".ogg": {"libvorbis", "-q:a", "5"}, ".opus": {"libopus", "-b:a", "96k"}, ".m4a": {"aac", "-b:a", "160k"},
}

// encodeArgs picks codecs for the output extension from the encoders this
// ffmpeg has.
func encodeArgs(ctx context.Context, in *core.Input, info *Info, ext string) (encoding, error) {
	if a, ok := audioOnly[ext]; ok {
		if !info.HasAudio() {
			return encoding{}, core.Errf(core.ExitPrecondition, "", "the input has no audio stream")
		}
		if err := needEncoder(ctx, in, a[0], ext); err != nil {
			return encoding{}, err
		}
		return encoding{args: append([]string{"-vn", "-sn", "-dn", "-map", "0:a:0", "-c:a"}, a...), how: "audio " + a[0]}, nil
	}
	if info.Video() == nil {
		return encoding{}, core.Errf(core.ExitPrecondition, "for audio use -o x.mp3, .wav, .flac, .ogg, .opus or .m4a", "the input has no video stream")
	}
	maxDim := 0
	if in.IsSet("max") {
		if maxDim = in.Int("max"); maxDim < 16 || maxDim > 8192 {
			return encoding{}, core.UsageErr("", "--max must be 16 to 8192")
		}
	}
	// Even sizes: most encoders refuse odd ones with yuv420p.
	scale := "scale=trunc(iw/2)*2:trunc(ih/2)*2"
	if maxDim > 0 {
		scale = fitScale(maxDim) + "," + scale
	}
	switch ext {
	case ".gif":
		if maxDim == 0 {
			scale = fitScale(480)
		}
		// One palette for the whole clip, built from its own colors.
		return encoding{args: []string{"-an", "-sn", "-dn", "-filter_complex",
			"[0:v:0]fps=10," + scale + ",split[a][b];[a]palettegen=stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=4",
			"-loop", "0"}, how: "GIF, 10 fps, one palette"}, nil
	case ".mp4", ".mov", ".m4v", ".mkv":
		v := []string{"-c:v", "libx264", "-crf", "23", "-preset", "medium", "-pix_fmt", "yuv420p"}
		vname := "h264"
		if ok, err := hasEncoder(ctx, in, "libx264"); err != nil {
			return encoding{}, err
		} else if !ok {
			v, vname = []string{"-c:v", "mpeg4", "-q:v", "4", "-pix_fmt", "yuv420p"}, "mpeg4 (this ffmpeg has no libx264)"
		}
		args := append([]string{"-map", "0:v:0", "-map", "0:a?", "-sn", "-dn", "-vf", scale}, v...)
		args = append(args, "-c:a", "aac", "-b:a", "160k")
		if ext != ".mkv" {
			args = append(args, "-movflags", "+faststart")
		}
		return encoding{args: args, how: vname + " + aac"}, nil
	case ".webm":
		v, a := "libvpx-vp9", "libopus"
		if ok, err := hasEncoder(ctx, in, v); err != nil {
			return encoding{}, err
		} else if !ok {
			v = "libvpx"
		}
		if ok, err := hasEncoder(ctx, in, a); err != nil {
			return encoding{}, err
		} else if !ok {
			a = "libvorbis"
		}
		for _, e := range []string{v, a} {
			if err := needEncoder(ctx, in, e, ext); err != nil {
				return encoding{}, err
			}
		}
		args := []string{"-map", "0:v:0", "-map", "0:a?", "-sn", "-dn", "-vf", scale, "-c:v", v, "-crf", "32", "-b:v", "0",
			"-row-mt", "1", "-c:a", a}
		return encoding{args: args, how: strings.TrimPrefix(v, "lib") + " + " + strings.TrimPrefix(a, "lib")}, nil
	case ".png", ".jpg", ".jpeg", ".webp":
		return encoding{}, core.UsageErr("kx video frames <file> --at 0:05 -o dir/, or kx video sheet", "convert writes video or audio; for stills use frames")
	}
	return encoding{}, core.UsageErr("video: .mp4 .mov .mkv .webm .gif; audio: .mp3 .wav .flac .ogg .opus .m4a", "unknown output format %q", ext)
}

func needEncoder(ctx context.Context, in *core.Input, enc, ext string) error {
	if ok, err := hasEncoder(ctx, in, enc); ok || err != nil {
		return err
	}
	return core.Errf(core.ExitToolMissing, "pick another format, or point $KX_FFMPEG at a build with it (kx doctor --install ffmpeg has x264, Opus, Vorbis, MP3, and VP9 except on Windows arm64)",
		"this ffmpeg has no %s encoder, needed for %s", enc, ext)
}

// copyInto lists, per audio output extension, the codecs its container
// holds as they are; anything else is re-encoded.
var copyInto = map[string][]string{
	".m4a":  {"aac", "alac"},
	".mp3":  {"mp3"},
	".opus": {"opus"},
	".ogg":  {"vorbis", "opus", "flac"},
	".flac": {"flac"},
	".wav":  {"pcm_s16le", "pcm_s24le", "pcm_s32le", "pcm_f32le", "pcm_u8"},
	".mka":  nil, // Matroska holds any audio codec
}

// nativeExts are the extensions that nativeExt can choose. The last one holds AC-3, E-AC-3,
// DTS, TrueHD, big-endian PCM and all others.
var nativeExts = []string{".m4a", ".mp3", ".opus", ".ogg", ".flac", ".wav", ".mka"}

// nativeExt is the extension that holds codec as-is.
func nativeExt(codec string) string {
	last := len(nativeExts) - 1
	for _, ext := range nativeExts[:last] {
		if slices.Contains(copyInto[ext], codec) {
			return ext
		}
	}
	return nativeExts[last]
}

// extractArgs copies the first audio stream when ext's container holds
// its codec, else re-encodes it as convert would.
func extractArgs(ctx context.Context, in *core.Input, info *Info, ext string) (encoding, error) {
	a := info.Audio()
	if a == nil {
		return encoding{}, core.Errf(core.ExitPrecondition, "", "the input has no audio stream")
	}
	holds, known := copyInto[ext]
	if !known {
		return encoding{}, core.UsageErr("omit -o to keep the track as it is, or use .m4a .mp3 .opus .ogg .flac .wav .mka",
			"audio-extract writes audio; unknown output format %q", ext)
	}
	ok := ext == ".mka"
	for _, c := range holds {
		ok = ok || c == a.Codec
	}
	base := []string{"-vn", "-sn", "-dn", "-map", "0:a:0"}
	if ok {
		return encoding{args: append(base, "-c:a", "copy"), how: "audio " + a.Codec + " copied"}, nil
	}
	enc := audioOnly[ext]
	if err := needEncoder(ctx, in, enc[0], ext); err != nil {
		return encoding{}, err
	}
	return encoding{args: append(append(base, "-c:a"), enc...),
		how:  fmt.Sprintf("audio %s re-encoded to %s", a.Codec, enc[0]),
		note: fmt.Sprintf("%s cannot hold %s as it is; without -o the track is copied losslessly (%s)", ext, a.Codec, nativeExt(a.Codec))}, nil
}
