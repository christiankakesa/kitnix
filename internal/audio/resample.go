// SPDX-License-Identifier: Apache-2.0

package audio

import "math"

// resampler converts a mono stream between sample rates with a Kaiser-
// windowed sinc (16 zero crossings each side, cutoff just under the lower
// Nyquist): about 90 dB of stopband, plenty for speech recognition.
type resampler struct {
	in, out int64   // rates: output sample n sits at input position n*in/out
	cutoff  float64 // fraction of the input Nyquist
	half    int     // taps each side, in input samples
	hist    []float32
	base    int64 // input index of hist[0]
	n       int64 // next output sample
	kaiser  func(x float64) float64
	g       int64       // gcd(in, out): output n has phase (n*in mod out)/g
	taps    [][]float64 // per phase: 2*half coefficients, for k = center-half+1 .. center+half
}

const zeroCrossings = 16

func newResampler(in, out int) *resampler {
	r := &resampler{in: int64(in), out: int64(out), cutoff: math.Min(1, float64(out)/float64(in)) * 0.95}
	r.half = int(math.Ceil(zeroCrossings / r.cutoff))
	beta := 8.6
	i0b := besselI0(beta)
	r.kaiser = func(x float64) float64 { // x in [-1, 1]
		if x <= -1 || x >= 1 {
			return 0
		}
		return besselI0(beta*math.Sqrt(1-x*x)) / i0b
	}
	// Output positions repeat with out/gcd phases; when that table is small
	// (any common rate pair), compute the coefficients once.
	r.g = gcd(r.in, r.out)
	if phases := r.out / r.g; phases*int64(2*r.half) <= 1<<22 {
		r.taps = make([][]float64, phases)
		for p := range phases {
			frac := float64(p*r.g) / float64(r.out)
			row := make([]float64, 2*r.half)
			for j := range row {
				row[j] = r.coef(frac - float64(j-r.half+1))
			}
			r.taps[p] = row
		}
	}
	return r
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// coef is the filter weight for an input sample d input samples before
// the output position.
func (r *resampler) coef(d float64) float64 {
	x := d * r.cutoff
	s := 1.0
	if x != 0 {
		s = math.Sin(math.Pi*x) / (math.Pi * x)
	}
	return s * r.kaiser(d/float64(r.half)) * r.cutoff
}

func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1; k < 50; k++ {
		term *= (x / 2) / float64(k)
		sum += term * term
		if term*term < sum*1e-16 {
			break
		}
	}
	return sum
}

// process takes input samples and returns the output samples now
// computable; flush with final=true at the end.
func (r *resampler) process(in []float32, final bool) []float32 {
	r.hist = append(r.hist, in...)
	end := r.base + int64(len(r.hist))
	var out []float32
	for {
		// Exact integer position: no drift over hours of audio.
		center := r.n * r.in / r.out
		t := float64(center) + float64(r.n*r.in%r.out)/float64(r.out)
		if !final && center+int64(r.half) >= end {
			break
		}
		if final && center >= end {
			break
		}
		var acc float64
		k0 := center - int64(r.half) + 1
		if r.taps != nil && k0 >= r.base && center+int64(r.half) < end {
			row := r.taps[(r.n*r.in%r.out)/r.g]
			h := r.hist[k0-r.base : k0-r.base+int64(len(row))]
			for j, c := range row {
				acc += float64(h[j]) * c
			}
		} else {
			for k := k0; k <= center+int64(r.half); k++ {
				if k < r.base || k >= end {
					continue
				}
				acc += float64(r.hist[k-r.base]) * r.coef(t-float64(k))
			}
		}
		out = append(out, float32(acc))
		r.n++
	}
	// Drop history no output will need again.
	keep := r.n*r.in/r.out - int64(r.half)
	if drop := keep - r.base; drop > 0 && drop <= int64(len(r.hist)) {
		r.hist = append(r.hist[:0], r.hist[drop:]...)
		r.base += drop
	}
	return out
}
