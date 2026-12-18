// SPDX-License-Identifier: Apache-2.0

package audio

import (
	"math"
	"math/cmplx"
)

// fft is an in-place iterative radix-2 FFT; len(x) must be a power of 2.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a, b := x[start+k], x[start+k+size/2]*wk
				x[start+k], x[start+k+size/2] = a+b, a-b
				wk *= w
			}
		}
	}
}

// spectrogram accumulates FFT power into width columns × height rows with
// a log frequency axis. Feed it the mono mix in order with add.
type spectrogram struct {
	width, height int
	total         int64 // frames that will be fed
	n             int   // FFT size
	step          int64 // samples between FFTs
	rate          float64
	fmin, fmax    float64
	hist          []float32 // last n samples (ring)
	seen          int64
	next          int64
	win           []float64
	buf           []complex128
	rowLo, rowHi  []int // FFT bin range per row
	power         []float64
	count         []int
}

func newSpectrogram(width, height int, total int64, rate int) *spectrogram {
	n := 2048
	if rate < 32000 {
		n = 1024
	}
	if rate < 12000 {
		n = 512
	}
	step := int64(n)
	if per := total / int64(width); per < step {
		step = max(1, per)
	}
	s := &spectrogram{width: width, height: height, total: total, n: n, step: step, rate: float64(rate),
		hist: make([]float32, n), win: make([]float64, n), buf: make([]complex128, n),
		power: make([]float64, width*height), count: make([]int, width), next: step}
	for i := range s.win {
		s.win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1)) // Hann
	}
	s.fmin = math.Max(20, 2*float64(rate)/float64(n))
	s.fmax = float64(rate) / 2
	s.rowLo, s.rowHi = make([]int, height), make([]int, height)
	binHz := float64(rate) / float64(n)
	for r := range height {
		f0 := s.freq(float64(r) - 0.5)
		f1 := s.freq(float64(r) + 0.5)
		lo, hi := int(math.Floor(f0/binHz)), int(math.Ceil(f1/binHz))
		lo = min(max(lo, 1), n/2)
		hi = min(max(hi, lo+1), n/2+1)
		s.rowLo[r], s.rowHi[r] = lo, hi
	}
	return s
}

// freq is the frequency at row r (0 = bottom).
func (s *spectrogram) freq(r float64) float64 {
	return s.fmin * math.Pow(s.fmax/s.fmin, r/float64(s.height-1))
}

func (s *spectrogram) add(mono []float32) {
	for _, v := range mono {
		s.hist[s.seen%int64(s.n)] = v
		s.seen++
		if s.seen == s.next {
			s.analyze()
			s.next += s.step
		}
	}
}

func (s *spectrogram) analyze() {
	n := int64(s.n)
	for i := int64(0); i < n; i++ {
		idx := s.seen - n + i
		var v float32
		if idx >= 0 {
			v = s.hist[idx%n]
		}
		s.buf[i] = complex(float64(v)*s.win[i], 0)
	}
	fft(s.buf)
	center := s.seen - n/2
	col := int(max(0, center) * int64(s.width) / max(1, s.total))
	col = min(max(col, 0), s.width-1)
	s.count[col]++
	for r := range s.height {
		var p float64
		for b := s.rowLo[r]; b < s.rowHi[r]; b++ {
			p = math.Max(p, real(s.buf[b])*real(s.buf[b])+imag(s.buf[b])*imag(s.buf[b]))
		}
		s.power[col*s.height+r] += p
	}
}

// dB returns the image as dB values, normalised so the loudest cell is 0;
// columns without data copy their left neighbour.
func (s *spectrogram) dB() []float64 {
	out := make([]float64, len(s.power))
	ref := 0.0
	for c := range s.width {
		for r := range s.height {
			if s.count[c] > 0 {
				ref = math.Max(ref, s.power[c*s.height+r]/float64(s.count[c]))
			}
		}
	}
	for c := range s.width {
		for r := range s.height {
			i := c*s.height + r
			switch {
			case s.count[c] > 0 && ref > 0:
				out[i] = 10 * math.Log10(math.Max(s.power[i]/float64(s.count[c])/ref, 1e-12))
			case c > 0:
				out[i] = out[i-s.height]
			default:
				out[i] = -120
			}
		}
	}
	return out
}
