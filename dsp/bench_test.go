package dsp

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

var sink []float64

func BenchmarkFFT(b *testing.B) {
	for _, n := range []int{1 << 10, 1 << 16} {
		f, _ := NewFFT(n)
		x := make([]complex128, n)
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			for b.Loop() {
				f.Forward(x)
			}
		})
	}
}

// One second of audio at 48 kHz against a 0.5 s impulse response.
func BenchmarkConvolve(b *testing.B) {
	r := rand.New(rand.NewPCG(9, 9))
	x, h := randSignal(r, 48000), randSignal(r, 24000)
	b.Run("fft", func(b *testing.B) {
		for b.Loop() {
			sink = ConvolveFFT(x, h)
		}
	})
	b.Run("overlap-add/block=16384", func(b *testing.B) {
		for b.Loop() {
			sink = ConvolveOverlapAdd(x, h, 1<<14)
		}
	})
	b.Run("partitioned/block=256", func(b *testing.B) {
		p, _ := NewPartitioned(h, 256)
		out := make([]float64, 256)
		for b.Loop() {
			for i := 0; i+256 <= len(x); i += 256 {
				p.Process(x[i:i+256], out)
			}
		}
	})
	b.Run("direct/first-4800", func(b *testing.B) {
		// The full direct sum is over a billion multiply-adds; a tenth of
		// the input shows the cost per sample.
		for b.Loop() {
			sink = ConvolveDirect(x[:4800], h)
		}
	})
}
