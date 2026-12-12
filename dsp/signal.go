package dsp

import (
	"math"
	"math/rand/v2"
)

// Clap is a synthetic hand clap: a few milliseconds of noise with a fast
// exponential decay, made from a fixed seed so every run is identical.
// It is a stand-in for a recorded dry sample.
func Clap(rate int) []float64 {
	n := rate / 10
	r := rand.New(rand.NewPCG(0xC1A9, 0x5EED))
	x := make([]float64, n)
	for i := range x {
		t := float64(i) / float64(rate)
		x[i] = 0.8 * r.NormFloat64() / 3 * math.Exp(-t/0.006)
	}
	// Soften the first sample so the click has no DC step.
	for i := range min(n, rate/2000) {
		x[i] *= float64(i) / float64(rate/2000)
	}
	return x
}

// Sweep is an exponential sine sweep from f1 to f2 Hz over the given
// duration, the signal used to measure real rooms.
func Sweep(rate int, f1, f2, seconds float64) []float64 {
	n := int(seconds * float64(rate))
	x := make([]float64, n)
	k := math.Log(f2 / f1)
	fade := max(1, rate/100)
	for i := range x {
		t := float64(i) / float64(rate)
		x[i] = 0.5 * math.Sin(2*math.Pi*f1*seconds/k*(math.Exp(t*k/seconds)-1))
		if i < fade {
			x[i] *= float64(i) / float64(fade)
		}
		if n-1-i < fade {
			x[i] *= float64(n-1-i) / float64(fade)
		}
	}
	return x
}

// Peak is the largest absolute sample.
func Peak(x []float64) float64 {
	p := 0.0
	for _, v := range x {
		p = max(p, math.Abs(v))
	}
	return p
}
