package band

import (
	"math"
	"testing"
)

func TestEdgesTileTheSpectrum(t *testing.T) {
	for i := range N {
		lo, hi := Edges(i)
		if math.Abs(hi/lo-2) > 1e-12 {
			t.Errorf("band %d spans a ratio of %v, not an octave", i, hi/lo)
		}
		// The nominal centre is within 2 % of the exact base-2 one.
		if c := math.Sqrt(lo * hi); math.Abs(c-Centers[i])/Centers[i] > 0.02 {
			t.Errorf("band %d: exact centre %v, nominal %v", i, c, Centers[i])
		}
		if i > 0 {
			if _, prevHi := Edges(i - 1); math.Abs(prevHi-lo) > 1e-9 {
				t.Errorf("gap between bands %d and %d", i-1, i)
			}
		}
	}
}

func TestArithmetic(t *testing.T) {
	a := Fill(2)
	b := Values{1, 2, 3, 4, 5, 6, 7, 8}
	if got := a.Mul(b).Add(b).Scale(0.5); got != (Values{1.5, 3, 4.5, 6, 7.5, 9, 10.5, 12}) {
		t.Errorf("got %v", got)
	}
	if b.Max() != 8 || b.Mean() != 4.5 {
		t.Errorf("max %v mean %v", b.Max(), b.Mean())
	}
	if a != Fill(2) {
		t.Error("Mul changed its receiver")
	}
}
