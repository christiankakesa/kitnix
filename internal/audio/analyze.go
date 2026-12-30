// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"
)

// biquad is one second-order IIR section (direct form I).
type biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

// kWeighting returns the two BS.1770 K-weighting stages for a sample rate,
// derived for any rate as libebur128 does (exact at 48 kHz).
func kWeighting(rate float64) (shelf, hp biquad) {
	f0, g, q := 1681.974450955533, 3.999843853973347, 0.7071752369554196
	k := math.Tan(math.Pi * f0 / rate)
	vh := math.Pow(10, g/20)
	vb := math.Pow(vh, 0.4996667741545416)
	a0 := 1 + k/q + k*k
	shelf = biquad{b0: (vh + vb*k/q + k*k) / a0, b1: 2 * (k*k - vh) / a0, b2: (vh - vb*k/q + k*k) / a0,
		a1: 2 * (k*k - 1) / a0, a2: (1 - k/q + k*k) / a0}
	f0, q = 38.13547087602444, 0.5003270373238773
	k = math.Tan(math.Pi * f0 / rate)
	a0 = 1 + k/q + k*k
	hp = biquad{b0: 1, b1: -2, b2: 1, a1: 2 * (k*k - 1) / a0, a2: (1 - k/q + k*k) / a0}
	return shelf, hp
}

// channelWeight is the BS.1770 weight of channel i of n: 1 for front
// channels, 1.41 for surround, 0 for LFE (5.1 and 7.1 layouts).
func channelWeight(i, n int, vorbis bool) float64 {
	if n < 6 {
		return 1
	}
	lfe, surround := 3, []int{4, 5, 6, 7} // WAVE order: FL FR FC LFE BL BR SL SR
	if vorbis {
		// Vorbis order: 6ch FL FC FR BL BR LFE; 8ch FL FC FR SL SR BL BR LFE
		lfe, surround = n-1, []int{3, 4, 5, 6}
	}
	if i == lfe && (n == 6 || n == 8) {
		return 0
	}
	if slices.Contains(surround, i) && i < n {
		return 1.41
	}
	return 1
}

// fullScale counts a sample as clipped: 16-bit +32767 is 0.99997.
const fullScale = 32767.0 / 32768

// Span is a time range in seconds.
type Span struct {
	Start float64 `json:"start_s"`
	End   float64 `json:"end_s"`
}

// Analysis is what one pass over a source measures.
type Analysis struct {
	Frames   int64   `json:"frames"`
	Seconds  float64 `json:"duration_s"`
	PeakDB   float64 `json:"peak_dbfs"`
	RMSDB    float64 `json:"rms_dbfs"`
	LUFS     float64 `json:"loudness_lufs"` // integrated; -Inf for silence or under 0.4 s
	Clipped  int64   `json:"clipped_samples"`
	Silences []Span  `json:"silences,omitempty"`
	// Env holds the peak (0..1) of each envelope bucket; filled when
	// Options.Buckets > 0.
	Env []float32 `json:"-"`
	// MinMax holds per-bucket min and max of the mono mix, for drawing.
	Min, Max []float32 `json:"-"`
}

// Options for Analyze.
type Options struct {
	From, To   float64 // seconds; To 0 = to the end
	SilenceDB  float64 // silence threshold, dBFS
	SilenceMin float64 // minimum silence, seconds; 0 = no silence search
	Buckets    int     // envelope buckets over [From, To)
	Loudness   bool    // measure integrated loudness (K-weighted, the costly part)
	// Spectro, when set, gets the mono mix in order (for spectrograms).
	Spectro func(mono []float32)
}

func dB(v float64) float64 {
	if v <= 0 {
		return math.Inf(-1)
	}
	return 20 * math.Log10(v)
}

// Analyze reads the source once and measures it. Source frames before From
// are decoded and dropped.
func Analyze(ctx context.Context, s *Source, o Options) (*Analysis, error) {
	ch, rate := s.Channels, float64(s.Rate)
	startF := int64(o.From * rate)
	endF := int64(-1)
	if o.To > 0 {
		endF = int64(o.To * rate)
	}
	total := endF - startF
	if endF < 0 {
		total = s.Frames - startF
	}
	a := &Analysis{}
	if o.Buckets > 0 {
		if total <= 0 {
			return nil, errors.New("unknown length")
		}
		a.Env = make([]float32, o.Buckets)
		a.Min = make([]float32, o.Buckets)
		a.Max = make([]float32, o.Buckets)
	}
	shelves := make([]biquad, ch)
	hps := make([]biquad, ch)
	for i := range ch {
		shelves[i], hps[i] = kWeighting(rate)
	}
	weights := make([]float64, ch)
	for i := range ch {
		weights[i] = channelWeight(i, ch, s.Vorbis)
	}
	// 100 ms sub-blocks of K-weighted energy; gating blocks are 4 of them.
	sub := int64(math.Round(rate / 10))
	var subE float64
	var subN int64
	var subs []float64
	var peak, sumSq float64
	// Silence: 10 ms windows whose peak is under the threshold.
	win := max(1, int64(rate/100))
	thr := math.Pow(10, o.SilenceDB/20)
	var winPeak float64
	var winN int64
	silStart := int64(-1)
	var mono []float32
	var kw []float64 // K-weighted energy per frame of the current block
	blocks, release, stop := prefetch(ctx, s, 8192*ch)
	defer stop()
	pos := int64(0) // source frame index of buf[0]
	n0 := int64(0)  // frames analyzed
	var prev []float32
	for {
		if prev != nil {
			release(prev)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		blk, ok := <-blocks
		if !ok {
			return nil, ctx.Err()
		}
		buf, n, err := blk.buf, blk.n, blk.err
		prev = buf
		if n == 0 && err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		lo, hi := 0, n
		if pos < startF {
			lo = int(min(int64(n), startF-pos))
		}
		if endF >= 0 && pos+int64(n) > endF {
			hi = int(max(0, endF-pos))
		}
		if o.Spectro != nil {
			mono = mono[:0]
		}
		if o.Loudness && hi > lo {
			kw = kweigh(buf, ch, lo, hi, shelves, hps, weights, kw)
		}
		for f := lo; f < hi; f++ {
			fr := buf[f*ch : f*ch+ch]
			var fp, msum float64
			for _, v := range fr {
				x := float64(v)
				ax := math.Abs(x)
				fp = max(fp, ax)
				if ax >= fullScale {
					a.Clipped++
				}
				sumSq += x * x
				msum += x
			}
			peak = max(peak, fp)
			if o.Loudness {
				subE += kw[f-lo]
				subN++
				if subN == sub {
					subs = append(subs, subE/float64(sub))
					subE, subN = 0, 0
				}
			}
			m := float32(msum / float64(ch))
			if o.Spectro != nil {
				mono = append(mono, m)
			}
			if o.Buckets > 0 {
				b := int(n0 * int64(o.Buckets) / total)
				if b >= o.Buckets {
					b = o.Buckets - 1
				}
				a.Env[b] = max(a.Env[b], float32(fp))
				a.Min[b] = min(a.Min[b], m)
				a.Max[b] = max(a.Max[b], m)
			}
			if o.SilenceMin > 0 {
				winPeak = max(winPeak, fp)
				winN++
				if winN == win {
					at := n0 + 1 - win
					if winPeak < thr {
						if silStart < 0 {
							silStart = at
						}
					} else if silStart >= 0 {
						a.addSilence(silStart, at, rate, o)
						silStart = -1
					}
					winPeak, winN = 0, 0
				}
			}
			n0++
		}
		if o.Spectro != nil && len(mono) > 0 {
			o.Spectro(mono)
		}
		pos += int64(n)
		if endF >= 0 && pos >= endF {
			break
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	if o.SilenceMin > 0 {
		if winN > 0 && winPeak < thr && silStart < 0 {
			silStart = n0 - winN
		}
		if silStart >= 0 && (winN == 0 || winPeak < thr) {
			a.addSilence(silStart, n0, rate, o)
		} else if silStart >= 0 {
			a.addSilence(silStart, n0-winN, rate, o)
		}
	}
	a.Frames = n0
	a.Seconds = float64(n0) / rate
	a.PeakDB = dB(peak)
	if n0 > 0 {
		a.RMSDB = 10 * math.Log10(sumSq/float64(n0*int64(ch)))
	}
	a.LUFS = math.NaN()
	if o.Loudness {
		a.LUFS = integrated(subs)
	}
	return a, nil
}

func (a *Analysis) addSilence(from, to int64, rate float64, o Options) {
	if float64(to-from)/rate < o.SilenceMin {
		return
	}
	ms := func(v float64) float64 { return math.Round(v*1000) / 1000 }
	a.Silences = append(a.Silences, Span{Start: ms(o.From + float64(from)/rate), End: ms(o.From + float64(to)/rate)})
}

// integrated applies BS.1770-4 gating to 100 ms sub-block energies.
func integrated(subs []float64) float64 {
	var blocks []float64
	for i := 0; i+4 <= len(subs); i++ {
		blocks = append(blocks, (subs[i]+subs[i+1]+subs[i+2]+subs[i+3])/4)
	}
	loud := func(e float64) float64 { return -0.691 + 10*math.Log10(e) }
	var sum float64
	var n int
	for _, e := range blocks {
		if e > 0 && loud(e) > -70 {
			sum += e
			n++
		}
	}
	if n == 0 {
		return math.Inf(-1)
	}
	rel := loud(sum/float64(n)) - 10
	sum, n = 0, 0
	for _, e := range blocks {
		if e > 0 && loud(e) > -70 && loud(e) > rel {
			sum += e
			n++
		}
	}
	if n == 0 {
		return math.Inf(-1)
	}
	return loud(sum / float64(n))
}

// kweigh filters frames [lo, hi) of an interleaved block channel by
// channel, keeping each filter's state in locals (several times faster
// than stepping every filter frame by frame), and returns the weighted
// energy of each frame.
func kweigh(buf []float32, ch, lo, hi int, shelves, hps []biquad, weights []float64, e []float64) []float64 {
	n := hi - lo
	if cap(e) < n {
		e = make([]float64, n)
	}
	e = e[:n]
	clear(e)
	for c := range ch {
		w := weights[c]
		if w == 0 {
			continue
		}
		s, h := shelves[c], hps[c]
		sx1, sx2, sy1, sy2 := s.x1, s.x2, s.y1, s.y2
		hx1, hx2, hy1, hy2 := h.x1, h.x2, h.y1, h.y2
		for i := range n {
			x := float64(buf[(lo+i)*ch+c])
			y := s.b0*x + s.b1*sx1 + s.b2*sx2 - s.a1*sy1 - s.a2*sy2
			z := h.b0*y + h.b1*hx1 + h.b2*hx2 - h.a1*hy1 - h.a2*hy2
			// In silence the filter state decays into subnormal floats,
			// which are about 30x slower on x86; flush them to zero
			// (1e-20 is 400 dB below full scale).
			if y > -1e-20 && y < 1e-20 {
				y = 0
			}
			if z > -1e-20 && z < 1e-20 {
				z = 0
			}
			sx2, sx1, sy2, sy1 = sx1, x, sy1, y
			hx2, hx1, hy2, hy1 = hx1, y, hy1, z
			e[i] += w * z * z
		}
		shelves[c].x1, shelves[c].x2, shelves[c].y1, shelves[c].y2 = sx1, sx2, sy1, sy2
		hps[c].x1, hps[c].x2, hps[c].y1, hps[c].y2 = hx1, hx2, hy1, hy2
	}
	return e
}

type block struct {
	buf []float32
	n   int // frames
	err error
}

// prefetch decodes the source on its own goroutine, a few blocks ahead,
// so decoding and analysis run at the same time. release hands a block's
// buffer back; stop ends the goroutine (call it once, when done).
func prefetch(ctx context.Context, s *Source, size int) (<-chan block, func([]float32), func()) {
	out := make(chan block, 2)
	free := make(chan []float32, 4)
	for range 4 {
		free <- make([]float32, size)
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() { // no guard: Source.Read, where the decoders are, recovers
		defer close(finished)
		defer close(out)
		for {
			var buf []float32
			select {
			case buf = <-free:
			case <-done:
				return
			case <-ctx.Done():
				return
			}
			n, err := s.Read(buf)
			select {
			case out <- block{buf, n, err}:
			case <-done:
				return
			case <-ctx.Done():
				return
			}
			if err != nil && n == 0 {
				return
			}
		}
	}()
	release := func(b []float32) {
		select {
		case free <- b:
		default:
		}
	}
	stop := func() {
		close(done)
		<-finished // the source is not read after Analyze returns
	}
	return out, release, stop
}
