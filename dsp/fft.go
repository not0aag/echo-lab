// Package dsp holds the signal processing the engine needs: an FFT,
// several ways to convolve, and WAV files. The band-splitting filters
// are in package ir.
//
// Everything here is written against the standard library. The FFT is a
// plain iterative radix-2 transform; it is not the fastest one possible,
// but it is short enough to check by reading, and its tests compare it
// with a direct DFT.
package dsp

import (
	"fmt"
	"math"
	"math/bits"
	"math/cmplx"
)

// FFT is a precomputed radix-2 transform of one size.
type FFT struct {
	n       int
	twiddle []complex128 // e^(−2πik/n) for k < n/2
	rev     []int32      // bit-reversal permutation
}

// NewFFT prepares a transform of size n, which must be a power of two.
func NewFFT(n int) (*FFT, error) {
	if n < 1 || n&(n-1) != 0 {
		return nil, fmt.Errorf("dsp: FFT size %d is not a power of two", n)
	}
	f := &FFT{n: n, twiddle: make([]complex128, n/2), rev: make([]int32, n)}
	for k := range f.twiddle {
		// Computing each twiddle from scratch keeps the error at one
		// rounding instead of letting a recurrence accumulate it.
		s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
		f.twiddle[k] = complex(c, s)
	}
	shift := bits.UintSize - bits.Len(uint(n)) + 1
	for i := range f.rev {
		if n > 1 {
			f.rev[i] = int32(bits.Reverse(uint(i)) >> shift)
		}
	}
	return f, nil
}

// Len is the transform size.
func (f *FFT) Len() int { return f.n }

// Forward transforms x in place: X[k] = Σ x[j]·e^(−2πijk/n).
func (f *FFT) Forward(x []complex128) { f.run(x, false) }

// Inverse transforms x in place and divides by n, so Inverse undoes
// Forward.
func (f *FFT) Inverse(x []complex128) {
	f.run(x, true)
	s := complex(1/float64(f.n), 0)
	for i := range x {
		x[i] *= s
	}
}

func (f *FFT) run(x []complex128, inverse bool) {
	if len(x) != f.n {
		panic(fmt.Sprintf("dsp: FFT of size %d given %d samples", f.n, len(x)))
	}
	for i, j := range f.rev {
		if int(j) > i {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= f.n; size <<= 1 {
		half, step := size/2, f.n/size
		for start := 0; start < f.n; start += size {
			for k := range half {
				w := f.twiddle[k*step]
				if inverse {
					w = cmplx.Conj(w)
				}
				a, b := x[start+k], x[start+k+half]*w
				x[start+k], x[start+k+half] = a+b, a-b
			}
		}
	}
}

// NextPow2 is the smallest power of two that is at least n (1 for n < 1).
func NextPow2(n int) int {
	if n <= 1 {
		return 1
	}
	return 1 << bits.Len(uint(n-1))
}
