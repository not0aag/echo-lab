package ir

import (
	"math"
	"math/cmplx"
	"testing"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/dsp"
)

func TestFlatArrivalIsAClick(t *testing.T) {
	b, err := NewBank(Options{Rate: 48000})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float64, 3*b.half)
	b.AddArrival(out, 1000, band.Fill(0.5))
	for n, v := range out {
		want := 0.0
		if n == 1000 {
			want = 0.5
		}
		if math.Abs(v-want) > 1e-12 {
			t.Fatalf("sample %d = %v, want %v", n, v, want)
		}
	}
}

func TestFractionalArrivalIsABandLimitedClick(t *testing.T) {
	b, _ := NewBank(Options{Rate: 48000, Taps: 255})
	out := make([]float64, 600)
	const pos = 300.37
	b.AddArrival(out, pos, band.Fill(1))
	// The peak sits on the samples either side of the true position, and
	// the response is a windowed sinc centred there.
	for n := 250; n < 350; n++ {
		want := b.lowpass(24000, float64(n)-pos)
		if math.Abs(out[n]-want) > 1e-12 {
			t.Fatalf("sample %d = %v, want %v", n, out[n], want)
		}
	}
	if !(out[300] > 0.5 && out[300] > out[301]) {
		t.Errorf("peak in the wrong place: %v %v", out[300], out[301])
	}
}

// The bank should put each band's energy where it belongs. Drive one
// band at a time and measure the spectrum at every band centre.
func TestBandsSeparate(t *testing.T) {
	const rate, n = 48000, 1 << 15
	b, _ := NewBank(Options{Rate: rate})
	f, _ := dsp.NewFFT(n)
	for k := range band.N {
		var amp band.Values
		amp[k] = 1
		h := make([]float64, n)
		b.AddArrival(h, float64(b.half), amp)
		X := make([]complex128, n)
		for i, v := range h {
			X[i] = complex(v, 0)
		}
		f.Forward(X)
		for j, fc := range band.Centers {
			g := 20 * math.Log10(cmplx.Abs(X[int(math.Round(fc*n/rate))]))
			switch {
			case j == k && math.Abs(g) > 0.5:
				t.Errorf("band %v Hz passes its own centre at %.2f dB", band.Centers[k], g)
			case (j-k >= 2 || k-j >= 2) && g > -40:
				t.Errorf("band %v Hz leaks %.1f dB at %v Hz", band.Centers[k], g, fc)
			}
		}
	}
}

func TestSynthesizePlacesAndScalesPaths(t *testing.T) {
	paths := []acoustics.Path{
		{Delay: 0.01, Gain: band.Fill(0.25)},   // 2 m away: amplitude 0.5
		{Delay: 0.02, Gain: band.Fill(0.0625)}, // amplitude 0.25
	}
	r, err := Synthesize(paths, Options{Rate: 48000, Tail: 0.01})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(r.Samples[480]-0.5) > 1e-12 || math.Abs(r.Samples[960]-0.25) > 1e-12 {
		t.Errorf("samples at the arrivals: %v, %v", r.Samples[480], r.Samples[960])
	}
	b, _ := NewBank(Options{Rate: 48000})
	if want := int(math.Ceil(0.03*48000)) + b.half + 1; len(r.Samples) != want {
		t.Errorf("length %d, want %d", len(r.Samples), want)
	}
}

func TestSynthesizeRefuses(t *testing.T) {
	if _, err := Synthesize([]acoustics.Path{{Delay: math.NaN()}}, DefaultOptions()); err == nil {
		t.Error("NaN delay accepted")
	}
	if _, err := Synthesize([]acoustics.Path{{Delay: 120}}, DefaultOptions()); err != ErrTooLong {
		t.Errorf("two-minute delay: %v", err)
	}
	if _, err := Synthesize(nil, Options{Rate: 100}); err == nil {
		t.Error("100 Hz rate accepted")
	}
}
