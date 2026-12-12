package dsp

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"slices"
	"testing"
)

func randSignal(r *rand.Rand, n int) []float64 {
	x := make([]float64, n)
	for i := range x {
		x[i] = r.NormFloat64()
	}
	return x
}

func dft(x []complex128) []complex128 {
	n := len(x)
	y := make([]complex128, n)
	for k := range y {
		for j, v := range x {
			y[k] += v * cmplx.Rect(1, -2*math.Pi*float64(j*k%n)/float64(n))
		}
	}
	return y
}

func TestFFTMatchesDFT(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{1, 2, 4, 8, 64, 256} {
		f, err := NewFFT(n)
		if err != nil {
			t.Fatal(err)
		}
		x := make([]complex128, n)
		for i := range x {
			x[i] = complex(r.NormFloat64(), r.NormFloat64())
		}
		want := dft(x)
		got := append([]complex128(nil), x...)
		f.Forward(got)
		for k := range want {
			if cmplx.Abs(got[k]-want[k]) > 1e-9*float64(n) {
				t.Fatalf("n=%d bin %d: %v, DFT %v", n, k, got[k], want[k])
			}
		}
		f.Inverse(got)
		for i := range x {
			if cmplx.Abs(got[i]-x[i]) > 1e-12*float64(n) {
				t.Fatalf("n=%d: inverse does not undo forward at %d", n, i)
			}
		}
	}
}

func TestFFTRejectsBadSizes(t *testing.T) {
	for _, n := range []int{0, -4, 3, 12, 1000} {
		if _, err := NewFFT(n); err == nil {
			t.Errorf("size %d accepted", n)
		}
	}
}

func TestNextPow2(t *testing.T) {
	for in, want := range map[int]int{-3: 1, 0: 1, 1: 1, 2: 2, 3: 4, 1024: 1024, 1025: 2048} {
		if got := NextPow2(in); got != want {
			t.Errorf("NextPow2(%d) = %d, want %d", in, got, want)
		}
	}
}

func closeTo(t *testing.T, name string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: length %d, want %d", name, len(got), len(want))
	}
	scale := 0.0
	for _, v := range want {
		scale = max(scale, math.Abs(v))
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-10*max(scale, 1) {
			t.Fatalf("%s: sample %d is %v, want %v", name, i, got[i], want[i])
		}
	}
}

func TestConvolutionMethodsAgree(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, c := range []struct{ nx, nh, block int }{
		{1, 1, 1}, {5, 1, 2}, {1, 7, 4}, {100, 17, 16}, {1000, 300, 64}, {257, 1024, 128},
	} {
		x, h := randSignal(r, c.nx), randSignal(r, c.nh)
		want := ConvolveDirect(x, h)
		closeTo(t, "fft", ConvolveFFT(x, h), want)
		closeTo(t, "overlap-add", ConvolveOverlapAdd(x, h, c.block), want)

		// Stream x through the partitioned convolver, padded so the tail
		// comes out too.
		b := NextPow2(c.block)
		p, err := NewPartitioned(h, b)
		if err != nil {
			t.Fatal(err)
		}
		padded := make([]float64, (len(want)+b-1)/b*b)
		copy(padded, x)
		out := make([]float64, len(padded))
		for i := 0; i < len(padded); i += b {
			p.Process(padded[i:i+b], out[i:i+b])
		}
		closeTo(t, "partitioned", out[:len(want)], want)
	}
}

func TestConvolveWithUnitImpulse(t *testing.T) {
	x := []float64{1, -2, 3.5, 0, 4}
	delta := []float64{0, 0, 1}
	got := ConvolveFFT(x, delta)
	want := []float64{0, 0, 1, -2, 3.5, 0, 4}
	closeTo(t, "delayed impulse", got, want)
	if ConvolveDirect(nil, x) != nil || ConvolveFFT(x, nil) != nil || ConvolveOverlapAdd(nil, nil, 4) != nil {
		t.Error("empty input should give nil")
	}
}

func TestPartitionedInPlaceAndReset(t *testing.T) {
	h := []float64{1, 0.5, 0.25, 0.125, 0.0625}
	p, err := NewPartitioned(h, 2)
	if err != nil {
		t.Fatal(err)
	}
	run := func() []float64 {
		var out []float64
		for _, blk := range [][]float64{{1, 0}, {0, 0}, {0, 0}} {
			b := append([]float64(nil), blk...)
			p.Process(b, b) // same slice in and out
			out = append(out, b...)
		}
		return out
	}
	first := run()
	closeTo(t, "impulse response", first[:5], h)
	p.Reset()
	closeTo(t, "after reset", run(), first)
	if _, err := NewPartitioned(h, 3); err == nil {
		t.Error("block of 3 accepted")
	}
	if _, err := NewPartitioned(nil, 4); err == nil {
		t.Error("empty filter accepted")
	}
}

func TestPartitionedDoesNotAllocate(t *testing.T) {
	p, _ := NewPartitioned(randSignal(rand.New(rand.NewPCG(5, 6)), 4096), 256)
	in, out := make([]float64, 256), make([]float64, 256)
	if n := testing.AllocsPerRun(20, func() { p.Process(in, out) }); n != 0 {
		t.Errorf("Process allocates %v times per call", n)
	}
}

func TestSignals(t *testing.T) {
	c := Clap(48000)
	if len(c) != 4800 || Peak(c) == 0 || Peak(c) > 1 {
		t.Errorf("clap: %d samples, peak %v", len(c), Peak(c))
	}
	if c2 := Clap(48000); c2[100] != c[100] {
		t.Error("clap is not deterministic")
	}
	s := Sweep(48000, 50, 16000, 1)
	if len(s) != 48000 || Peak(s) > 0.5 || s[0] != 0 {
		t.Errorf("sweep: %d samples, peak %v, first %v", len(s), Peak(s), s[0])
	}
}

func TestMonoAndHeadroom(t *testing.T) {
	a := &Audio{Rate: 8000, Channels: [][]float64{{1, 0.5, -1}, {0, 0.5, 1}}}
	if got := Mono(a); !slices.Equal(got, []float64{0.5, 0.5, 0}) {
		t.Errorf("Mono = %v", got)
	}
	quiet, loud := []float64{0.2, -0.4}, []float64{0.5, -2}
	g := Headroom(0.99, quiet, loud)
	if math.Abs(g-0.495) > 1e-15 || math.Abs(Peak(loud)-0.99) > 1e-15 || math.Abs(quiet[1]+0.198) > 1e-15 {
		t.Errorf("gain %v, signals %v %v", g, quiet, loud)
	}
	if g := Headroom(0.99, quiet); g != 1 {
		t.Errorf("a quiet signal was turned down by %v", g)
	}
}
