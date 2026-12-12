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

// Wave is the palette for pressure pictures: Diverging spread over 254
// entries, from full negative to full positive pressure, then a colour for
// solid cells and one for markers.
var Wave = func() color.Palette {
	p := make(color.Palette, 0, 256)
	for k := range waveSteps {
		c := Ramp(Diverging, float64(k)/(waveSteps-1))
		p = append(p, color.RGBA{c[0], c[1], c[2], 255})
	}
	return append(p, color.RGBA{0x2b, 0x2e, 0x35, 255}, color.RGBA{0x19, 0x19, 0x19, 255})
}()

const waveSteps = 254

// WaveSolid and WaveMark are the indices of the solid and marker colours
// in Wave.
const (
	WaveSolid = waveSteps
	WaveMark  = waveSteps + 1
)

// Blocks averages a pressure field of nx by ny cells, stored row by row
// from the south, over blocks of down by down cells. A block with any
// solid cell in it comes out as NaN; solid may be nil. The result has nx/down by ny/down
// values, still from the south.
func Blocks(p []float64, solid []bool, nx, ny, down int) []float32 {
	w, h := nx/down, ny/down
	out := make([]float32, w*h)
	for y := range h {
		for x := range w {
			sum, hard := 0.0, false
			for j := y * down; j < (y+1)*down; j++ {
				for i := x * down; i < (x+1)*down; i++ {
					hard = hard || solid != nil && solid[j*nx+i]
					sum += p[j*nx+i]
				}
			}
			v := float32(sum / float64(down*down))
			if hard {
				v = float32(math.NaN())
			}
			out[y*w+x] = v
		}
	}
	return out
}

// Paint draws blocks from Blocks, w wide, north up. A pressure of ±scale
// gets the ends of the scale. The square root of the magnitude is shown,
// so echoes a hundred times weaker than the pulse still show at a tenth
// of its strength. NaN blocks are drawn solid.
func Paint(b []float32, w int, scale float64) *image.Paletted {
	h := len(b) / w
	img := image.NewPaletted(image.Rect(0, 0, w, h), Wave)
	for y := range h {
		for x := range w {
			idx := uint8(WaveSolid)
			if v := float64(b[y*w+x]); !math.IsNaN(v) {
				v /= scale
				v = math.Copysign(math.Sqrt(min(math.Abs(v), 1)), v)
				idx = uint8(math.Round((v + 1) / 2 * (waveSteps - 1)))
			}
			img.Pix[(h-1-y)*img.Stride+x] = idx
		}
	}
	return img
}

// Mark draws a filled square marker of side 2r+1 pixels centred on (x, y),
// in picture coordinates.
func Mark(img *image.Paletted, x, y, r int) {
	for j := y - r; j <= y+r; j++ {
		for i := x - r; i <= x+r; i++ {
			if (image.Point{i, j}).In(img.Rect) {
				img.SetColorIndex(i, j, WaveMark)
			}
		}
	}
}
