package dsp

import "fmt"

// ConvolveDirect is the textbook sum y[n] = Σ x[k]·h[n−k]. It costs
// len(x)·len(h) multiplications and is the reference the faster methods
// are tested against.
func ConvolveDirect(x, h []float64) []float64 {
	if len(x) == 0 || len(h) == 0 {
		return nil
	}
	y := make([]float64, len(x)+len(h)-1)
	for i, xv := range x {
		if xv == 0 {
			continue
		}
		for j, hv := range h {
			y[i+j] += xv * hv
		}
	}
	return y
}

// ConvolveFFT multiplies the spectra of x and h in one transform large
// enough to hold the whole result.
func ConvolveFFT(x, h []float64) []float64 {
	if len(x) == 0 || len(h) == 0 {
		return nil
	}
	out := len(x) + len(h) - 1
	f, _ := NewFFT(NextPow2(out))
	X := toComplex(x, f.Len())
	H := toComplex(h, f.Len())
	f.Forward(X)
	f.Forward(H)
	for i := range X {
		X[i] *= H[i]
	}
	f.Inverse(X)
	y := make([]float64, out)
	for i := range y {
		y[i] = real(X[i])
	}
	return y
}

// ConvolveOverlapAdd cuts x into blocks, convolves each with h through
// one FFT size, and adds the overlapping tails. The memory it needs grows
// with the block and the filter, not with x.
func ConvolveOverlapAdd(x, h []float64, block int) []float64 {
	if len(x) == 0 || len(h) == 0 {
		return nil
	}
	if block < 1 {
		block = 1
	}
	f, _ := NewFFT(NextPow2(block + len(h) - 1))
	H := toComplex(h, f.Len())
	f.Forward(H)
	y := make([]float64, len(x)+len(h)-1)
	buf := make([]complex128, f.Len())
	for start := 0; start < len(x); start += block {
		end := min(start+block, len(x))
		clear(buf)
		for i, v := range x[start:end] {
			buf[i] = complex(v, 0)
		}
		f.Forward(buf)
		for i := range buf {
			buf[i] *= H[i]
		}
		f.Inverse(buf)
		n := min(len(y)-start, end-start+len(h)-1)
		for i := range n {
			y[start+i] += real(buf[i])
		}
	}
	return y
}

// Partitioned convolves a stream, one block at a time, with a long
// filter. The filter is cut into partitions of the block length, each
// held as a spectrum; every input block is transformed once and
// multiplied against all of them through a delay line of past input
// spectra (uniformly partitioned overlap-save). Output for a block is
// ready as soon as that block arrives, so the latency is one block no
// matter how long the filter is. This is how a reverb runs live.
type Partitioned struct {
	block int
	fft   *FFT
	parts [][]complex128 // filter partition spectra
	fdl   [][]complex128 // past input spectra, newest at head
	head  int
	in    []float64 // last two blocks of input
	acc   []complex128
}

// NewPartitioned prepares to convolve with h in blocks of the given size.
func NewPartitioned(h []float64, block int) (*Partitioned, error) {
	if block < 1 || block&(block-1) != 0 {
		return nil, fmt.Errorf("dsp: block size %d is not a power of two", block)
	}
	if len(h) == 0 {
		return nil, fmt.Errorf("dsp: empty filter")
	}
	f, _ := NewFFT(2 * block)
	p := &Partitioned{block: block, fft: f, in: make([]float64, 2*block), acc: make([]complex128, 2*block)}
	for start := 0; start < len(h); start += block {
		end := min(start+block, len(h))
		H := toComplex(h[start:end], 2*block)
		f.Forward(H)
		p.parts = append(p.parts, H)
		p.fdl = append(p.fdl, make([]complex128, 2*block))
	}
	return p, nil
}

// Block is the number of samples Process takes and returns.
func (p *Partitioned) Block() int { return p.block }

// Process convolves the next block of input and writes the next block of
// output. in and out must both be Block() long; they may be the same
// slice.
func (p *Partitioned) Process(in, out []float64) {
	b := p.block
	if len(in) != b || len(out) != b {
		panic(fmt.Sprintf("dsp: Process wants blocks of %d, got %d and %d", b, len(in), len(out)))
	}
	copy(p.in, p.in[b:])
	copy(p.in[b:], in)
	p.head = (p.head + len(p.fdl) - 1) % len(p.fdl)
	X := p.fdl[p.head]
	for i, v := range p.in {
		X[i] = complex(v, 0)
	}
	p.fft.Forward(X)
	clear(p.acc)
	for k, H := range p.parts {
		Xk := p.fdl[(p.head+k)%len(p.fdl)]
		for i := range p.acc {
			p.acc[i] += Xk[i] * H[i]
		}
	}
	p.fft.Inverse(p.acc)
	// Overlap-save: the first half is circular wrap-around, the second
	// half is the valid output.
	for i := range out {
		out[i] = real(p.acc[b+i])
	}
}

// Reset clears the input history.
func (p *Partitioned) Reset() {
	clear(p.in)
	for _, X := range p.fdl {
		clear(X)
	}
}

func toComplex(x []float64, n int) []complex128 {
	c := make([]complex128, n)
	for i, v := range x {
		c[i] = complex(v, 0)
	}
	return c
}
