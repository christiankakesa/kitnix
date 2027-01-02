// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
	mp3 "github.com/tphakala/go-mp3"
	"github.com/tphakala/go-opus/oggopus"

	"github.com/christiankakesa/kitnix/internal/core"
	"github.com/christiankakesa/kitnix/internal/exttool"
	"github.com/christiankakesa/kitnix/internal/gate"
	"github.com/christiankakesa/kitnix/internal/video"
)

// errNotMine sends a file to ffmpeg after all.
var errNotMine = errors.New("not a format kx decodes")

// MaxMP3Bytes bounds an MP3 file, which is decoded from memory.
const MaxMP3Bytes = 1 << 30

// Source streams decoded audio as interleaved float32 in [-1, 1].
type Source struct {
	Format   string // "WAV", "MP3", "FLAC", "Ogg Vorbis", "Ogg Opus", or ffprobe's name
	Codec    string // e.g. "PCM 16-bit", "MP3 128 kb/s", "Opus"
	Rate     int
	Channels int
	Frames   int64  // total frames; -1 if unknown
	Approx   bool   // Frames is about right (MP3 without a Xing header, ffmpeg)
	Guessed  bool   // Frames may be far off, or unknown: see measure
	Decoder  string // "go" or "ffmpeg"
	Vorbis   bool   // channels in Vorbis order (FL FC FR BL BR LFE), not WAVE order
	Bytes    int64
	Note     string // why ffmpeg decodes it, or other caveats
	Damage   string // what ffmpeg complained about, known at the end

	read  func(p []float32) (int, error) // frames read into p (len(p) multiple of Channels)
	close func() error
}

// Read fills p (a multiple of Channels long) and returns the frames read;
// io.EOF at the end. A panic inside a decoder becomes an error.
func (s *Source) Read(p []float32) (n int, err error) {
	defer func() {
		if r := recover(); r != nil {
			n, err = 0, fmt.Errorf("decoder failed on damaged data: %v", r)
		}
	}()
	return s.read(p)
}

// Close releases the file or the ffmpeg process.
func (s *Source) Close() error {
	if s.close != nil {
		return s.close()
	}
	return nil
}

// Seconds is the duration, or -1 if unknown.
func (s *Source) Seconds() float64 {
	if s.Frames < 0 || s.Rate == 0 {
		return -1
	}
	return float64(s.Frames) / float64(s.Rate)
}

// Open opens an audio file. display names it in messages. If the time of ctx is over, the error is
// context.DeadlineExceeded: the caller knows the limit.
func Open(ctx context.Context, g *gate.Gate, path, display string) (src *Source, err error) {
	f, err := g.Open(path)
	if err != nil {
		return nil, core.PathErr(display, err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, core.PathErr(display, err)
	}
	if st.IsDir() {
		_ = f.Close()
		return nil, core.UsageErr("kx audio info "+core.Quote(display)+" lists its audio files", "%s is a directory", display)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("decoder failed on damaged data: %v", r)
		}
		if err != nil {
			_ = f.Close()
			var ke *core.Error
			if !errors.As(err, &ke) && !errors.Is(err, context.DeadlineExceeded) {
				err = core.Errf(core.ExitPrecondition, "", "%s: %v", display, err)
			}
		}
	}()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var s *Source
	switch {
	case bytes.HasPrefix(head, []byte("RIFF")) && len(head) >= 12 && string(head[8:12]) == "WAVE":
		s, err = openWAV(f, st.Size())
	case bytes.HasPrefix(head, []byte("fLaC")):
		s, err = openFLAC(f)
	case bytes.HasPrefix(head, []byte("OggS")):
		switch {
		case bytes.Contains(head, []byte("OpusHead")):
			s, err = openOpus(f)
		case bytes.Contains(head, []byte("\x01vorbis")):
			s, err = openVorbis(f)
		}
	case bytes.HasPrefix(head, []byte("ID3")) || isMP3Sync(head):
		s, err = openMP3(f, st.Size())
	}
	if errors.Is(err, errNotMine) {
		s, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s == nil {
		_ = f.Close()
		return openFFmpeg(ctx, g, path, display, "kx decodes WAV, MP3, FLAC, Ogg Vorbis and Opus itself")
	}
	if s.close == nil {
		s.close = f.Close
	}
	s.Bytes, s.Decoder = st.Size(), "go"
	return s, nil
}

func isMP3Sync(b []byte) bool {
	_, ok := parseMP3Header(b)
	return ok
}

func openWAV(f *os.File, size int64) (*Source, error) {
	w, err := newWAV(f, size)
	if err != nil {
		return nil, err
	}
	codec := "PCM " + strconv.Itoa(w.bits) + "-bit"
	if w.float {
		codec = "float " + strconv.Itoa(w.bits) + "-bit"
	}
	return &Source{Format: "WAV", Codec: codec, Rate: w.rate, Channels: w.channels, Frames: w.frames, read: w.Read}, nil
}

func openFLAC(f *os.File) (*Source, error) {
	st, err := flac.New(bufio.NewReaderSize(f, 64<<10))
	if err != nil {
		return nil, err
	}
	in := st.Info
	if in.NChannels == 0 || in.SampleRate == 0 || in.BitsPerSample == 0 || in.BitsPerSample > 32 {
		return nil, errors.New("bad FLAC stream info")
	}
	frames := int64(in.NSamples)
	if frames == 0 {
		frames = -1
	}
	ch := int(in.NChannels)
	scale := 1 / float32(int64(1)<<(in.BitsPerSample-1))
	var pend []float32 // decoded but not yet returned
	read := func(p []float32) (int, error) {
		for len(pend) == 0 {
			fr, err := st.ParseNext()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return 0, io.EOF
				}
				return 0, err
			}
			if len(fr.Subframes) != ch {
				return 0, errors.New("FLAC frame channel count changed")
			}
			bs := int(fr.BlockSize)
			pend = pend[:0]
			for i := 0; i < bs; i++ {
				for _, sf := range fr.Subframes {
					if i >= len(sf.Samples) {
						return 0, errors.New("short FLAC subframe")
					}
					pend = append(pend, float32(sf.Samples[i])*scale)
				}
			}
		}
		k := copy(p, pend)
		k -= k % ch
		pend = pend[k:]
		return k / ch, nil
	}
	return &Source{Format: "FLAC", Codec: fmt.Sprintf("%d-bit", in.BitsPerSample), Rate: int(in.SampleRate),
		Channels: ch, Frames: frames, read: read}, nil
}

func openVorbis(f *os.File) (*Source, error) {
	if err := checkVorbis(bufio.NewReaderSize(f, 64<<10)); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	frames, _, err := oggvorbis.GetLength(f)
	if err != nil {
		frames = -1
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	r, err := oggvorbis.NewReader(bufio.NewReaderSize(f, 64<<10))
	if err != nil {
		return nil, err
	}
	ch := r.Channels()
	if ch < 1 || r.SampleRate() < 1 {
		return nil, errors.New("bad Vorbis header")
	}
	codec := ""
	if b := r.Bitrate(); b.Nominal > 0 {
		codec = fmt.Sprintf("%d kb/s nominal", b.Nominal/1000)
	}
	read := func(p []float32) (int, error) {
		n, err := r.Read(p)
		if n > 0 {
			return n / ch, nil
		}
		if err == nil {
			err = io.EOF
		}
		return 0, err
	}
	return &Source{Format: "Ogg Vorbis", Codec: codec, Rate: r.SampleRate(), Channels: ch, Frames: frames,
		Vorbis: true, read: read}, nil
}

func openOpus(f *os.File) (*Source, error) {
	d, err := oggopus.NewDecoder(f)
	if err != nil {
		return nil, err
	}
	frames, err := d.Length()
	if err != nil {
		frames = -1
	}
	// Length may read ahead; start the decode from the top again.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := d.Reset(bufio.NewReaderSize(f, 64<<10)); err != nil {
		return nil, err
	}
	ch := d.Info().Channels
	codec := ""
	if r := d.Info().InputSampleRate; r > 0 && r != oggopus.OutputSampleRate {
		codec = fmt.Sprintf("encoded from %d Hz", r)
	}
	buf := make([]byte, 0)
	read := func(p []float32) (int, error) {
		want := len(p) * 2
		if cap(buf) < want {
			buf = make([]byte, want)
		}
		b := buf[:want]
		n, err := io.ReadFull(d, b)
		n -= n % (2 * ch)
		for i := 0; i < n/2; i++ {
			p[i] = float32(int16(binary.LittleEndian.Uint16(b[2*i:]))) / 32768
		}
		if n > 0 {
			return n / (2 * ch), nil
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || err == nil {
			err = io.EOF
		}
		return 0, err
	}
	return &Source{Format: "Ogg Opus", Codec: codec, Rate: oggopus.OutputSampleRate, Channels: ch, Frames: frames,
		Vorbis: true, read: read}, nil
}

func openMP3(f *os.File, size int64) (*Source, error) {
	if size > MaxMP3Bytes {
		return nil, core.Errf(core.ExitLimit, "", "MP3 over %d MB", MaxMP3Bytes>>20)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	start := mp3Start(data)
	h, ok := parseMP3Header(data[start:])
	if !ok {
		return nil, errNotMine // an ID3 tag over Layer I/II or something else: ffmpeg
	}
	ch := 2
	if h.mono {
		ch = 1
	}
	s := &Source{Format: "MP3", Rate: h.rate, Channels: ch}
	gap, hasGap := readGapless(data[start:])
	skip, total := 0, int64(-1)
	if hasGap {
		// ffmpeg-compatible gapless trim: the decoder adds 529 samples of
		// delay to the encoder's own.
		skip = gap.delay + 529
		total = int64(gap.frames*h.samples - gap.delay - gap.padding)
		if !gap.lame {
			skip, total = 529, int64(gap.frames*h.samples)
		}
		start += gap.infoSize
		s.Codec = ""
	} else {
		total = mp3Samples(data[start:], h)
		s.Approx = true // the delay of the encoder is not known
	}
	if total > 0 {
		kbps := float64(len(data)-start) * 8 / (float64(total) / float64(h.rate)) / 1000
		s.Codec = fmt.Sprintf("%.0f kb/s", kbps)
	}
	s.Frames = total
	d := mp3.NewDecoder()
	frameBuf := make([]float32, 1152*2)
	var pend []float32
	pos := start
	emitted := int64(0)
	s.read = func(p []float32) (int, error) {
		for len(pend) == 0 {
			if pos >= len(data) {
				return 0, io.EOF
			}
			n, info, err := d.DecodeFrame(data[pos:], frameBuf)
			if info.FrameBytes == 0 {
				return 0, io.EOF
			}
			pos += info.FrameBytes
			if err != nil {
				if errors.Is(err, mp3.ErrUnsupported) {
					continue // a stray Layer I/II frame
				}
				return 0, err
			}
			if n == 0 {
				continue
			}
			if info.Channels != ch {
				return 0, errors.New("MP3 channel count changed mid-stream")
			}
			out := frameBuf[:n*ch]
			if skip > 0 {
				k := min(skip, n)
				out = out[k*ch:]
				skip -= k
			}
			if hasGap && emitted+int64(len(out)/ch) > total {
				out = out[:max(0, total-emitted)*int64(ch)]
			}
			emitted += int64(len(out) / ch)
			pend = append(pend[:0], out...)
			if len(pend) == 0 && hasGap && emitted >= total {
				return 0, io.EOF
			}
		}
		k := copy(p, pend)
		pend = pend[k:]
		return k / ch, nil
	}
	return s, nil
}

// openFFmpeg decodes anything else through ffmpeg, at the file's own rate
// and channel count.
func openFFmpeg(ctx context.Context, g *gate.Gate, path, display, why string) (*Source, error) {
	ff, err := exttool.Find(g, exttool.FFmpeg)
	if errors.Is(err, exttool.ErrBatch) {
		return nil, core.Errf(core.ExitToolMissing, exttool.Next(exttool.FFmpeg, err), "%v", err)
	}
	if err != nil {
		return nil, core.Errf(core.ExitToolMissing, "convert it to WAV, FLAC or MP3 first, or install ffmpeg: kx doctor --install ffmpeg",
			"%s: not WAV, MP3, FLAC, Ogg Vorbis or Opus, and ffmpeg (needed for other formats) is not installed", display)
	}
	info, err := video.Probe(ctx, g, path, display)
	if err != nil {
		var ke *core.Error
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.As(err, &ke) && ke.Code == core.ExitTimeout {
			return nil, ctx.Err() // err has the limit of ffprobe itself
		}
		return nil, err
	}
	var a *video.Stream
	for i := range info.Streams {
		if info.Streams[i].Type == "audio" {
			a = &info.Streams[i]
			break
		}
	}
	if a == nil || a.SampleRate <= 0 || a.Channels <= 0 {
		return nil, core.Errf(core.ExitPrecondition, "", "%s has no audio stream", display)
	}
	if path, err = g.PathFor(path); err != nil {
		return nil, core.PathErr(display, err)
	}
	args := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin"}, info.InputArgs(path)...)
	cmd, err := g.Tool(ctx, ff, append(args, "-map", "0:a:0", "-f", "f32le", "-c:a", "pcm_f32le", "pipe:1")...)
	if err != nil {
		return nil, core.PathErr(filepath.Base(ff), err)
	}
	exttool.InOwnFolder(g.Environ(), exttool.FFmpeg, cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second // for a wrapper script that leaves its child behind
	src := &Source{}
	warned := false
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, core.Errf(core.ExitFailed, "", "starting ffmpeg: %v", err)
	}
	br := bufio.NewReaderSize(out, 256<<10)
	ch := a.Channels
	buf := make([]byte, 0)
	gave := 0 // so many frames
	read := func(p []float32) (int, error) {
		want := len(p) * 4
		if cap(buf) < want {
			buf = make([]byte, want)
		}
		b := buf[:want]
		n, err := io.ReadFull(br, b)
		n -= n % (4 * ch)
		for i := 0; i < n/4; i++ {
			p[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		if n > 0 {
			gave += n / (4 * ch)
			return n / (4 * ch), nil
		}
		if werr := cmd.Wait(); werr != nil {
			if err := ctx.Err(); err != nil {
				return 0, err // killed: what came before is not the whole audio
			}
			if err := video.Refusal(g, display, stderr.String()); err != nil {
				return 0, err
			}
			msg := lastLine(stderr.String())
			got, all := float64(gave)/float64(a.SampleRate), a.Duration
			if all <= 0 {
				all = info.Duration
			}
			switch {
			case !cmd.LeftBehind(werr) || msg != "":
				return 0, core.Errf(core.ExitFailed, "", "ffmpeg failed decoding %s: %s", display, msg)
			case all <= 0 || got < all-1: // the script may have lost the exit code of ffmpeg
				return 0, core.Errf(core.ExitFailed, "let the script end with the exit code of ffmpeg, and start what stays with >/dev/null 2>&1",
					"ffmpeg gave %.2f s of the %.2f s of %s, and the script around it has left a program behind", got, all, display)
			}
		}
		if msg := lastLine(stderr.String()); msg != "" && !warned {
			warned = true
			src.Damage = "ffmpeg reported errors, so some audio may be missing: " + ffPrefix.ReplaceAllString(msg, "")
		}
		if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
			err = io.EOF
		}
		return 0, err
	}
	frames := int64(-1)
	if info.Duration > 0 {
		frames = int64(math.Round(info.Duration * float64(a.SampleRate)))
	}
	*src = Source{Format: info.Format, Codec: a.Codec, Rate: a.SampleRate, Channels: ch, Frames: frames, Approx: true,
		Guessed: frames < 0 || strings.HasPrefix(info.Format, "raw ") || strings.HasPrefix(info.Format, "MP2/3 "),
		Decoder: "ffmpeg", Bytes: info.Bytes, Note: "decoded by ffmpeg (" + why + ")", read: read,
		close: func() error {
			if cmd.ProcessState == nil && cmd.Process != nil {
				_ = cmd.Cancel() // with what it has started
				_ = cmd.Wait()
			}
			return nil
		}}
	return src, nil
}

// measure replaces a guessed length by the real one, which takes a pass over
// the whole file. s is used up then: the result is to be read instead.
func measure(ctx context.Context, g *gate.Gate, s *Source, path, display string) (*Source, error) {
	if !s.Guessed {
		return s, nil
	}
	n := int64(0)
	for buf := make([]float32, 8192*s.Channels); ; {
		k, err := s.Read(buf)
		n += int64(k)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return s, err
		}
	}
	_ = s.Close()
	again, err := Open(ctx, g, path, display)
	if err != nil {
		return s, err
	}
	again.Frames, again.Guessed, again.Approx, again.Damage = n, false, false, s.Damage
	return again, nil
}

// ffPrefix is what ffmpeg puts before its messages: [aac @ 0x5746ae2845c0].
var ffPrefix = regexp.MustCompile(`^(\[[^\]]*\] *)+`)

func lastLine(s string) string {
	s = string(bytes.TrimSpace([]byte(s)))
	if i := bytes.LastIndexByte([]byte(s), '\n'); i >= 0 {
		s = s[i+1:]
	}
	return core.ClipLine(s, 300)
}

// mp3Start is the offset of the first frame header: after an ID3v2 tag
// (syncsafe size, optional footer) and any junk.
func mp3Start(data []byte) int {
	start := 0
	if len(data) >= 10 && string(data[:3]) == "ID3" {
		start = 10 + (int(data[6]&0x7f)<<21 | int(data[7]&0x7f)<<14 | int(data[8]&0x7f)<<7 | int(data[9]&0x7f))
		if data[5]&0x10 != 0 {
			start += 10
		}
		start = min(start, len(data))
	}
	for start+4 <= len(data) && !isMP3Sync(data[start:]) {
		start++
	}
	return start
}
