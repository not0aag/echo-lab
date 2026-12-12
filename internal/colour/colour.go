// Package colour holds the colour scales shared by the README figures and
// the local server's level maps, so a map in the browser uses the same
// scale as the pictures in the docs.
package colour

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/not0aag/echo-lab/sim"
)

// Scales, as colour stops from low to high.
var (
	// SeqBlue is a light-to-dark blue for levels on a light background.
	SeqBlue = []string{"#eef5fe", "#cce3fd", "#9dc8f7", "#6aabf1", "#338ced", "#2370cd", "#1757ac", "#0e3d7e"}
	// SeqDark runs from the dark background to near white, for levels on
	// a dark background.
	SeqDark = []string{"#14171c", "#0e3d7e", "#1b64be", "#338ced", "#84b9f3", "#e6f1fd"}
	// Diverging is blue through grey to red, for differences.
	Diverging = []string{"#0e3d7e", "#2370cd", "#84b9f3", "#efefef", "#f2a0a0", "#ec4647", "#9e1c1d"}
)

// LevelLo and LevelHi are the ends of the level scale in dB.
const LevelLo, LevelHi = -65.0, -15.0

// RGB parses a #rrggbb colour.
func RGB(hex string) [3]float64 {
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		panic(fmt.Sprintf("colour: bad stop %q", hex))
	}
	return [3]float64{float64(r), float64(g), float64(b)}
}

// Ramp interpolates linearly between stops at t, clamped to [0, 1].
func Ramp(stops []string, t float64) [3]uint8 {
	if math.IsNaN(t) {
		t = 0
	}
	t = max(0, min(1, t))
	f := t * float64(len(stops)-1)
	i := min(int(math.Floor(f)), len(stops)-2)
	u := f - float64(i)
	a, b := RGB(stops[i]), RGB(stops[i+1])
	var out [3]uint8
	for k := range 3 {
		out[k] = uint8(math.Round(a[k] + (b[k]-a[k])*u))
	}
	return out
}

// Hex formats a colour as #rrggbb.
func Hex(c [3]uint8) string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }

// Heat draws one pixel per grid cell, north up, colouring each cell with
// colour.
func Heat(f *sim.Field, colour func(sim.Cell) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.NX, f.NY))
	for j := range f.NY {
		for i := range f.NX {
			img.SetRGBA(i, f.NY-1-j, colour(f.At(i, j)))
		}
	}
	return img
}

// Level colours a cell by its level on stops between lo and hi dB. A cell
// no path reaches gets none.
func Level(stops []string, lo, hi float64, none color.RGBA) func(sim.Cell) color.RGBA {
	return func(c sim.Cell) color.RGBA {
		l := c.Level()
		if math.IsInf(l, -1) {
			return none
		}
		k := Ramp(stops, (l-lo)/(hi-lo))
		return color.RGBA{k[0], k[1], k[2], 255}
	}
}
