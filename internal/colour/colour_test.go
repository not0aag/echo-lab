package colour

import (
	"image/color"
	"math"
	"testing"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/sim"
)

func TestRamp(t *testing.T) {
	stops := []string{"#000000", "#ff8000", "#ffffff"}
	for _, c := range []struct {
		t    float64
		want string
	}{
		{-1, "#000000"}, {0, "#000000"}, {0.25, "#804000"}, {0.5, "#ff8000"},
		{0.75, "#ffc080"}, {1, "#ffffff"}, {2, "#ffffff"}, {math.NaN(), "#000000"},
	} {
		if got := Hex(Ramp(stops, c.t)); got != c.want {
			t.Errorf("Ramp(%v) = %s, want %s", c.t, got, c.want)
		}
	}
	for _, s := range [][]string{SeqBlue, SeqDark, Diverging} {
		if Hex(Ramp(s, 0)) != s[0] || Hex(Ramp(s, 1)) != s[len(s)-1] {
			t.Errorf("%v does not run from its first stop to its last", s)
		}
	}
}

func TestHeatIsNorthUp(t *testing.T) {
	f := &sim.Field{NX: 2, NY: 3, Cells: make([]sim.Cell, 6)}
	loud := band.Values{}
	for k := range loud {
		loud[k] = math.Pow(10, LevelHi/10)
	}
	f.Cells[2*2+1].Energy = loud // top right in plan, i=1 j=2
	none := color.RGBA{1, 2, 3, 4}
	img := Heat(f, Level(SeqBlue, LevelLo, LevelHi, none))
	if got := img.RGBAAt(1, 0); Hex([3]uint8{got.R, got.G, got.B}) != SeqBlue[len(SeqBlue)-1] {
		t.Errorf("top right pixel is %v, want the loud end of the scale", got)
	}
	if got := img.RGBAAt(0, 2); got != none {
		t.Errorf("bottom left pixel is %v, want the no-path colour", got)
	}
}
