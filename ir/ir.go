// Package ir turns acoustic paths into an impulse response: the sound a
// single click at the source makes at the listener, sample by sample.
//
// Each path arrives as a short burst whose spectrum follows the path's
// octave-band gains. The burst is built from a bank of linear-phase
// filters that split the spectrum at the octave edges. Every band filter
// is the difference of two windowed-sinc lowpasses, so the bank telescopes:
// with equal gain in every band the bands add back up to a single
// band-limited impulse, and the impulse response of a flat path is exactly
// a delayed click. The lowpasses are evaluated as continuous functions, so
// each path lands at its true fractional delay rather than the nearest
// sample.
package ir

import (
	"errors"
	"fmt"
	"math"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
)

// Options control synthesis.
type Options struct {
	// Rate is the sample rate in Hz.
	Rate int
	// Taps is the length of the band filters, odd. Longer filters
	// separate the low bands more sharply. Zero picks a length that gives
	// roughly a 60 Hz transition at any rate.
	Taps int
	// Tail is extra silence after the last arrival, in seconds, so the
	// filters' ringing is not cut off.
	Tail float64
}

// DefaultOptions are 48 kHz with automatic filter length.
func DefaultOptions() Options { return Options{Rate: 48000, Tail: 0.05} }

func (o Options) taps() int {
	if o.Taps > 0 {
		return o.Taps | 1
	}
	// A Blackman window's transition band is about 5.5·rate/taps wide.
	n := int(math.Ceil(5.5*float64(o.Rate)/60)) | 1
	return n
}

// Bank is a set of band filters at one rate and length.
type Bank struct {
	rate  float64
	half  int       // taps = 2·half + 1
	edges []float64 // lowpass cutoffs: band edges, then Nyquist
}

// NewBank prepares filters for the given options.
func NewBank(o Options) (*Bank, error) {
	if o.Rate < 8000 || o.Rate > 384000 {
		return nil, fmt.Errorf("ir: sample rate %d is outside 8 to 384 kHz", o.Rate)
	}
	taps := o.taps()
	if taps < 3 || taps > 1<<20 {
		return nil, fmt.Errorf("ir: %d filter taps", taps)
	}
	b := &Bank{rate: float64(o.Rate), half: taps / 2}
	for i := range band.N - 1 {
		_, hi := band.Edges(i)
		b.edges = append(b.edges, min(hi, b.rate/2))
	}
	b.edges = append(b.edges, b.rate/2)
	return b, nil
}

// Half is half the filter length. An arrival's filter is symmetric about
// the arrival time and rings for this many samples either side of it.
// Synthesize keeps arrivals at their true time, so the ringing before a
// path that arrives in the first Half samples is cut off.
func (b *Bank) Half() int { return b.half }

// lowpass is a Blackman-windowed ideal lowpass with cutoff fc, evaluated
// at t samples from its centre. Its sum over integer t is 1 (unity gain
// at DC) up to the window's truncation.
func (b *Bank) lowpass(fc, t float64) float64 {
	m := float64(b.half) + 1 // window reaches zero just past the last tap
	if math.Abs(t) >= m {
		return 0
	}
	w := 0.42 + 0.5*math.Cos(math.Pi*t/m) + 0.08*math.Cos(2*math.Pi*t/m)
	x := 2 * fc / b.rate
	return x * sinc(x*t) * w
}

func sinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// AddArrival adds to out the response of one arrival at fractional sample
// position pos with the given pressure amplitude per band. Samples that
// fall outside out are dropped.
//
// With amplitudes a_0 … a_7 the arrival's filter is
//
//	Σ_b a_b·(LP(e_b) − LP(e_{b−1})) = Σ_b (a_b − a_{b+1})·LP(e_b)
//
// with LP(e_−1) = 0 and a_8 = 0, so it costs one lowpass per band edge.
func (b *Bank) AddArrival(out []float64, pos float64, amp band.Values) {
	var coef [band.N]float64
	for i := range band.N {
		next := 0.0
		if i+1 < band.N {
			next = amp[i+1]
		}
		coef[i] = amp[i] - next
	}
	centre := int(math.Floor(pos))
	lo := max(0, centre-b.half)
	hi := min(len(out)-1, centre+b.half+1)
	for n := lo; n <= hi; n++ {
		t := float64(n) - pos
		v := 0.0
		for i, c := range coef {
			if c != 0 {
				v += c * b.lowpass(b.edges[i], t)
			}
		}
		out[n] += v
	}
}

// Response is a synthesized impulse response.
type Response struct {
	Rate    int
	Samples []float64
}

// ErrTooLong is returned when the paths would need an unreasonably long
// response.
var ErrTooLong = errors.New("ir: response would be longer than 60 seconds")

// Synthesize builds the impulse response of a set of paths. Amplitude is
// pressure relative to the same source heard 1 m away in free air, so a
// lone direct path at 2 m peaks near 0.5.
func Synthesize(paths []acoustics.Path, o Options) (*Response, error) {
	b, err := NewBank(o)
	if err != nil {
		return nil, err
	}
	last := 0.0
	for _, p := range paths {
		if !(p.Delay >= 0) || math.IsInf(p.Delay, 0) {
			return nil, fmt.Errorf("ir: path delay %v", p.Delay)
		}
		last = max(last, p.Delay)
	}
	if last+o.Tail > 60 {
		return nil, ErrTooLong
	}
	n := int(math.Ceil((last+max(o.Tail, 0))*b.rate)) + b.half + 1
	out := make([]float64, n)
	for _, p := range paths {
		var amp band.Values
		for i, g := range p.Gain {
			amp[i] = math.Sqrt(g) // energy to pressure
		}
		b.AddArrival(out, p.Delay*b.rate, amp)
	}
	return &Response{Rate: o.Rate, Samples: out}, nil
}
