// SPDX-License-Identifier: Apache-2.0

package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
	"github.com/christiankakesa/kitnix/internal/gate"
)

// findTool returns a tool's path, or exit 5 with how to get it.
func findTool(g *gate.Gate, t exttool.Tool) (string, error) {
	p, err := exttool.Find(g, t)
	if err == nil {
		return p, nil
	}
	if errors.Is(err, exttool.ErrNotFound) {
		return "", core.Errf(core.ExitToolMissing, "kx doctor --install ffmpeg (a pinned build of ffmpeg and ffprobe into ~/.kx/bin), or your package manager",
			"%s not found; kx video needs it", t.Name)
	}
	return "", core.Errf(core.ExitToolMissing, exttool.Next(t, err), "%v", err)
}

// fileArg turns a path into an input or output argument ffmpeg reads as a
// plain file: the file: protocol stops a name starting with '-' or
// containing ':' from being taken as an option or a protocol. It does not stop
// the patterns of pictures: see probeArgs and oneFile.
func fileArg(p string) string { return "file:" + fsx.Whole(p) }

// oneFile are the extensions of which ffmpeg makes one file, and which it does not take for
// those of pictures. The others: .mpd, .m3u8 and .chk make several files, over those that
// are there and through links, and the path of a picture can be a pattern for many.
var oneFile = strings.Fields(` a64 264 265 266 302 3g2 3gp a64 aac ac3 ac4 adts adx aea afc aif aifc aiff al amr amv apm apng aptx aptxhd apv asf ass ast au aud avi avif avs avs2
	avs3 bit c2 caf cavs cpk cvg dfpwm dnxhd dnxhr drc dts dv dvd eac3 ec3 evc f4v ffmeta fits flac flm flv g722 gif gsm gxf h261 h263 h264 h265 h266
	hevc iamf ico ircam isma ismv ivf js jss latm lbc lc3 loas lrc m1v m2a m2t m2ts m2v m4a m4b m4v mcc mjpeg mjpg mka mkv mlp mmf mov mp2 mp3 mp4 mpa
	mpeg mpg msbc mts mxf nut obu oga ogg ogv oma opus pcm pdv psp ra rco rcv rgb rm roq rso sb sbc scc sf sox spdif spx srt ssa sub sup sw swf tco thd
	ts tta ttml tun ub ul uw vag vc1 vc2 vob voc vtt vvc w64 wav webm wma wmv wtv wv xml y4m yuv`)

// aPattern finds what ffmpeg takes for a pattern in the path of a picture, in its folders,
// too: a number, as in a%03d.png, or a sign for more than one name, as in %*.png or %].png.
// Version 6 still has the signs.
var aPattern = regexp.MustCompile(`%([0-9]*d|[*?{}\[\]])`)

// maxPattern is how many bytes of a path with a pattern the reader for pictures of ffmpeg 6 takes.
// Of a longer one it opens the file that the first ones name, also if it is told that there is no
// pattern: see Probe.
const maxPattern = 1023

func isOneFile(path string) bool {
	return slices.Contains(oneFile, strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")))
}

// probeArgs are the arguments of ffprobe for an input file that nothing is known about. It
// opens that file and no other: it leaves out the option if the file is no picture for it.
// Versions that refuse it then get it only for extensions that are not known.
func probeArgs(p string) []string {
	arg := fileArg(p)
	if aPattern.MatchString(arg) && filepath.Ext(p) != "" && !isOneFile(p) {
		return []string{"-pattern_type", "none", "-i", arg}
	}
	return []string{"-i", arg}
}

// InputArgs are the arguments of ffmpeg for the file that Probe has read, which is at p. It
// opens that file and no other. ffmpeg knows the option for pictures only, and refuses it
// for the others: so it reads the file as what ffprobe has found, and does not decide itself.
func (in *Info) InputArgs(p string) []string {
	if in.held {
		return onlyThis(in.inputArgs(p))
	}
	return in.inputArgs(p)
}

func (in *Info) inputArgs(p string) []string {
	arg := fileArg(p)
	if !aPattern.MatchString(arg) {
		return []string{"-i", arg}
	}
	format, _, _ := strings.Cut(in.demuxer, ",") // of the names for the same one
	switch format {
	case "":
		return []string{"-pattern_type", "none", "-i", arg}
	case "image2":
		return []string{"-f", format, "-pattern_type", "none", "-i", arg}
	}
	return []string{"-f", format, "-i", arg}
}

// whole reports whether the output of a program is complete, by what comes last in it.
type whole func(out []byte) bool

// wholeEncoders: -encoders lists those for subtitles last.
var wholeEncoders whole = regexp.MustCompile(`(?m)^ S\S{5} [^=]`).Match

// wholePNG: nothing at all is whole, too, as there may be no picture at that time.
func wholePNG(out []byte) bool {
	return len(out) == 0 || bytes.HasSuffix(out, []byte("IEND\xaeB`\x82"))
}

// wholeTimes: ffprobe -of csv has the line of the format after those of the packets.
func wholeTimes(out []byte) bool {
	lines, ended := bytes.CutSuffix(out, []byte("\n"))
	return ended && bytes.HasPrefix(lines[bytes.LastIndexByte(lines, '\n')+1:], []byte("format,"))
}

// wholeFile is for a call with -progress pipe:1, which ends so after the last byte of the file, and
// also when ffmpeg has failed: see runTool.
func wholeFile(out []byte) bool {
	return bytes.HasSuffix(bytes.TrimSpace(out), []byte("progress=end"))
}

// runTool runs ffmpeg or ffprobe with a timeout. Failures carry the tool's own message. If path is a
// script that ends and leaves a program behind, that can be one that is of no interest, or ffmpeg
// itself, which still works: done tells it from the output. Such a script may also lose the exit
// code, so ffmpeg must not have reported an error either. One case is not seen: a SIGTERM from
// somebody else ends ffmpeg early without a word, and only the exit code would tell.
func runTool(ctx context.Context, g *gate.Gate, path string, timeout time.Duration, done whole, args ...string) ([]byte, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var stdout, stderr bytes.Buffer
	cmd, err := g.Tool(ctx, path, args...)
	if err != nil {
		return nil, core.PathErr(filepath.Base(path), err)
	}
	exttool.InOwnFolder(g.Environ(), exttool.FFmpeg, cmd)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second // for a wrapper script that leaves its child behind
	err = cmd.Run()
	left := cmd.LeftBehind(err)
	if err == nil || left && stderr.Len() == 0 && done(stdout.Bytes()) {
		return stdout.Bytes(), nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, core.TimeErr("raise --timeout", "", "%s did not finish in %s", filepath.Base(path), timeout)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	msg := strings.TrimSpace(stderr.String())
	if err := Refusal(g, "", msg); err != nil {
		return nil, err
	}
	if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 300 {
		msg = msg[i+1:] // the last line says what failed
	}
	if msg == "" && left {
		return nil, core.Errf(core.ExitFailed, "let the script wait for ffmpeg, and start what stays with >/dev/null 2>&1",
			"%s has ended, but not what it started, and ffmpeg may still be at work", filepath.Base(path))
	}
	if msg == "" { // it did not start, or was killed
		msg = err.Error()
	}
	return nil, core.Errf(core.ExitFailed, "", "%s failed: %s", filepath.Base(path), core.ClipLine(msg, 300))
}

// encoders caches `ffmpeg -encoders` per executable: a long-lived kx mcp
// sees a newly installed ffmpeg, which has a new path. It holds only what was asked in the
// environment of the process: in another one, a script of the same path can give another answer.
var encoders sync.Map // path -> string

// hasEncoder reports whether ffmpeg was built with an encoder.
func hasEncoder(ctx context.Context, in *core.Input, name string) (bool, error) {
	p, err := findTool(in.Gate, exttool.FFmpeg)
	if err != nil {
		return false, err
	}
	list, ok := encoders.Load(p)
	if !ok || in.Environ != nil {
		limit := 30 * time.Second
		if t := in.Duration("timeout"); t > 0 {
			limit = min(limit, t)
		}
		out, err := runTool(ctx, in.Gate, p, limit, wholeEncoders, "-hide_banner", "-encoders")
		if err != nil {
			return false, err
		}
		list = string(out)
		if in.Environ == nil {
			encoders.Store(p, list)
		}
	}
	return strings.Contains(list.(string), " "+name+" "), nil
}

var clockRe = regexp.MustCompile(`^(?:(\d+):)?(\d+):(\d+(?:\.\d+)?)$`)

// ParseTime reads 90, 90.5, 1:30, 1:02:03.5, or a Go duration (2s, 1m30s,
// 500ms) as seconds.
func ParseTime(s string) (float64, error) {
	s = strings.TrimSpace(s)
	const most = 1e9 // 30 years: no sum or product overflows
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 && f <= most {
		return f, nil
	}
	if m := clockRe.FindStringSubmatch(s); m != nil {
		h, _ := strconv.ParseFloat("0"+m[1], 64)
		mi, _ := strconv.ParseFloat(m[2], 64)
		sec, _ := strconv.ParseFloat(m[3], 64)
		if f := h*3600 + mi*60 + sec; f <= most {
			return f, nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return d.Seconds(), nil
	}
	return 0, fmt.Errorf("bad time %q: use 90, 1:30, 1:02:03.5 or 2s, 1m30s", s)
}

// clock formats seconds as m:ss.mmm, or h:mm:ss.mmm from an hour.
func clock(sec float64) string {
	ms := int64(math.Round(sec * 1000))
	h, m := ms/3600000, ms/60000%60
	s := float64(ms%60000) / 1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%06.3f", h, m, s)
	}
	return fmt.Sprintf("%d:%06.3f", m, s)
}

// secArg formats seconds for ffmpeg's -ss/-to.
func secArg(sec float64) string { return strconv.FormatFloat(sec, 'f', 3, 64) }
