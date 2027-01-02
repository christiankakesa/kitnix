// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/fsx"
)

// Segment is one piece of a transcript.
type Segment struct {
	Start float64 `json:"start_s"`
	End   float64 `json:"end_s"`
	Text  string  `json:"text"`
}

// writeWhisperWAV decodes [from, to) of s, mixes it to mono, resamples it
// to 16 kHz and writes 16-bit PCM WAV to w. It returns the seconds written.
func writeWhisperWAV(ctx context.Context, s *Source, from, to float64, w io.WriteSeeker) (float64, error) {
	bw := bufio.NewWriterSize(w, 256<<10)
	var hdr [44]byte
	if _, err := bw.Write(hdr[:]); err != nil {
		return 0, err
	}
	rs := newResampler(s.Rate, 16000)
	ch := s.Channels
	startF := int64(from * float64(s.Rate))
	endF := int64(-1)
	if to > 0 {
		endF = int64(to * float64(s.Rate))
	}
	buf := make([]float32, 8192*ch)
	mono := make([]float32, 0, 8192)
	pos := int64(0)
	var written int64
	var pcm []byte
	emit := func(out []float32) error {
		pcm = pcm[:0]
		for _, v := range out {
			x := int16(math.Round(math.Max(-1, math.Min(1, float64(v))) * 32767))
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(x))
		}
		written += int64(len(out))
		_, err := bw.Write(pcm)
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := s.Read(buf)
		if n == 0 && err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, err
		}
		mono = mono[:0]
		for f := range n {
			at := pos + int64(f)
			if at < startF || (endF >= 0 && at >= endF) {
				continue
			}
			var sum float32
			for c := range ch {
				sum += buf[f*ch+c]
			}
			mono = append(mono, sum/float32(ch))
		}
		pos += int64(n)
		if err := emit(rs.process(mono, false)); err != nil {
			return 0, err
		}
		if endF >= 0 && pos >= endF {
			break
		}
	}
	if err := emit(rs.process(nil, true)); err != nil {
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		return 0, err
	}
	data := uint32(written * 2)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], 36+data)
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1)
	binary.LittleEndian.PutUint16(hdr[22:], 1)
	binary.LittleEndian.PutUint32(hdr[24:], 16000)
	binary.LittleEndian.PutUint32(hdr[28:], 32000)
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], data)
	if _, err := w.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := w.Write(hdr[:]); err != nil {
		return 0, err
	}
	return float64(written) / 16000, nil
}

// whisperJSON is the part of whisper-cli's -oj output kx reads.
type whisperJSON struct {
	Result struct {
		Language string `json:"language"`
	} `json:"result"`
	Transcription []struct {
		Offsets struct {
			From int64 `json:"from"`
			To   int64 `json:"to"`
		} `json:"offsets"`
		Text string `json:"text"`
	} `json:"transcription"`
}

// model is the whisper model of --model or $KX_WHISPER_MODEL: its path, how it was given, and
// by which of the two. The path is empty for one that is relative and must not be.
func model(in *core.Input) (path, given, from string) {
	if given = in.String("model"); given != "" {
		return in.Path(given), given, "--model"
	}
	path, ok := in.Environ.Path("KX_WHISPER_MODEL")
	if !ok {
		return "", path, "$KX_WHISPER_MODEL"
	}
	return path, path, "$KX_WHISPER_MODEL"
}

// modelPath finds the model.
func modelPath(in *core.Input) (string, error) {
	m, given, from := model(in)
	if m == "" && given != "" {
		return "", core.Errf(core.ExitNotFound, "give the whole path", "%s: %s is not an absolute path", from, given)
	}
	if m == "" {
		return "", core.Errf(core.ExitPrecondition,
			"pass --model path/to/ggml-base.bin or set KX_WHISPER_MODEL; models: huggingface.co/ggerganov/whisper.cpp (kx does not download them)",
			"transcribe needs a whisper.cpp model")
	}
	// The message names the path as given, so it reads the same on every OS.
	if st, err := in.Gate.Stat(m); err != nil || st.IsDir() {
		return "", core.Errf(core.ExitNotFound, "check the path", "%s: no model file at %s", from, given)
	}
	return m, nil
}

func transcribe(ctx context.Context, in *core.Input, s *Source, display string, from, to float64) (*core.Result, error) {
	model, err := modelPath(in)
	if err != nil {
		return nil, err
	}
	bin, err := exttool.Find(in.Gate, exttool.Whisper)
	if errors.Is(err, exttool.ErrBatch) {
		return nil, core.Errf(core.ExitToolMissing, exttool.Next(exttool.Whisper, err), "%v", err)
	}
	if err != nil {
		return nil, core.Errf(core.ExitToolMissing, exttool.Whisper.Install, "whisper.cpp (whisper-cli) not found")
	}
	folder, remove, err := in.Gate.TempFolder("kx-whisper-")
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "%v", err)
	}
	defer remove()
	f, err := folder.Create("in.wav")
	if err != nil {
		return nil, core.Errf(core.ExitInternal, "", "%v", err)
	}
	secs, err := writeWhisperWAV(ctx, s, from, to, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, err // a timeout: run reports it as exit 6
		}
		return nil, core.Errf(core.ExitPrecondition, "", "%s: %v", display, err)
	}
	if secs < 0.1 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s: nothing to transcribe in the chosen range", display)
	}
	lang := in.String("lang")
	if lang == "" {
		lang = "auto"
	}
	opened, err := in.Gate.PathFor(model)
	if err != nil {
		return nil, core.PathErr(model, err)
	}
	own := folder.Name() + string(filepath.Separator) // from the root, since whisper starts in another folder
	args := []string{"-m", fsx.Whole(opened), "-f", own + "in.wav", "-l", lang, "-oj", "-of", own + "out", "-np",
		"-t", strconv.Itoa(max(1, min(runtime.NumCPU(), 8)))}
	tctx := ctx
	if d := in.Duration("timeout"); d > 0 {
		var cancel context.CancelFunc
		tctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	start := time.Now()
	cmd, err := in.Gate.Tool(tctx, bin, args...)
	if err != nil {
		return nil, core.PathErr(filepath.Base(bin), err)
	}
	exttool.InOwnFolder(in.Gate.Environ(), exttool.Whisper, cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	cmd.Stdout = io.Discard
	cmd.WaitDelay = 2 * time.Second                                         // for a wrapper script that leaves its child behind
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) { // with that one, whisper itself ended well
		if errors.Is(tctx.Err(), context.DeadlineExceeded) {
			const less = "transcribe a part with --from/--to"
			return nil, core.TimeErr("raise --timeout, or "+less, less, "whisper did not finish in %s", in.Duration("timeout"))
		}
		return nil, core.Errf(core.ExitFailed, "", "whisper-cli failed: %s", lastLine(stderr.String()))
	}
	took := time.Since(start)
	b, err := folder.ReadFile("out.json")
	if err != nil {
		return nil, core.Errf(core.ExitFailed, "", "whisper-cli wrote no JSON (%v): %s", err, lastLine(stderr.String()))
	}
	var wj whisperJSON
	if err := json.Unmarshal(b, &wj); err != nil {
		return nil, core.Errf(core.ExitFailed, "", "cannot read whisper-cli JSON: %v", err)
	}
	var segs []Segment
	for _, t := range wj.Transcription {
		txt := strings.TrimSpace(t.Text)
		if txt == "" {
			continue
		}
		segs = append(segs, Segment{Start: from + float64(t.Offsets.From)/1000, End: from + float64(t.Offsets.To)/1000, Text: txt})
	}
	res := &core.Result{}
	start2, end := in.Window(len(segs))
	for _, sg := range segs[start2:end] {
		res.Lines = append(res.Lines, fmt.Sprintf("[%s - %s] %s", clock(sg.Start), clock(sg.End), sg.Text))
	}
	res.Page = core.OffsetPage("segments", start2, end, len(segs), 0)
	res.Page.Items = "segments"
	langNote := wj.Result.Language
	if langNote == "" {
		langNote = lang
	}
	res.Footer = []string{fmt.Sprintf("%s, %s of audio from %s, language %s, model %s, %.1f s",
		plural(len(segs), "segment"), clock(secs), display, langNote, filepath.Base(model), took.Seconds())}
	if len(segs) == 0 {
		res.Lines = []string{"no speech found"}
	}
	res.Data = map[string]any{"segments": segs, "language": langNote, "model": filepath.Base(model), "seconds": secs}
	return res, nil
}
