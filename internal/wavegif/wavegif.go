// Package wavegif records the pressure field of a wave study and turns it
// into an animated GIF.
package wavegif

import (
	"image"
	"image/gif"
	"math"

	"github.com/not0aag/echo-lab/internal/colour"
	"github.com/not0aag/echo-lab/wave"
)

// Recorder keeps a shrunk copy of the field every few steps.
type Recorder struct {
	side   int
	down   int
	frames [][]float32
}

// Record sets st up to hand about n frames, each at most side pixels
// across, to a new Recorder.
func Record(st *wave.Study, n, side int) *Recorder {
	r := &Recorder{side: side}
	// The study's time step is 0.6·dx/c; the speed of sound in the
	// study is close enough to the standard one for counting frames.
	steps := st.Duration / (0.6 * st.DX / wave.SpeedOfSound)
	st.SnapshotEvery = max(1, int(math.Round(steps/float64(n))))
	st.Snapshot = func(_, nx, ny int, p []float64) {
		r.down = max(1, int(math.Ceil(float64(max(nx, ny))/float64(side))))
		r.frames = append(r.frames, colour.Blocks(p, nil, nx, ny, r.down))
	}
	return r
}

// Frames is how many frames were kept.
func (r *Recorder) Frames() int { return len(r.frames) }

// Picture draws frame k of res at the given scale, with the solid cells
// and a mark on the source and the listener.
func (r *Recorder) Picture(res *wave.Result, k int, scale float64) *image.Paletted {
	w := res.NX / r.down
	b := append([]float32(nil), r.frames[k]...)
	solid := colour.Blocks(make([]float64, res.NX*res.NY), res.Solid, res.NX, res.NY, r.down)
	for i, v := range solid {
		if v != v {
			b[i] = v
		}
	}
	img := colour.Paint(b, w, scale)
	for _, q := range [][2]float64{res.Source, res.Listener} {
		x, y := r.Pixel(res, q)
		colour.Mark(img, x, y, 3)
	}
	return img
}

// Pixel is where the scene point q lands in a picture of res.
func (r *Recorder) Pixel(res *wave.Result, q [2]float64) (x, y int) {
	h := res.NY / r.down
	fx := (q[0] - res.Plan.Origin[0]) / res.DX / float64(r.down)
	fy := (q[1] - res.Plan.Origin[1]) / res.DX / float64(r.down)
	return int(fx), h - 1 - int(fy)
}

// GIF draws every frame at a fixed scale, delay hundredths of a second
// apart.
func (r *Recorder) GIF(res *wave.Result, scale float64, delay int) *gif.GIF {
	g := &gif.GIF{}
	for k := range r.frames {
		g.Image = append(g.Image, r.Picture(res, k, scale))
		g.Delay = append(g.Delay, delay)
	}
	return g
}

// Scale is the drawing scale the pictures use: four times the loudest
// pressure heard at the listener, so the echoes that reach it show and
// the pulse near the source saturates.
func Scale(res *wave.Result) float64 {
	peak := 0.0
	for _, v := range res.Wave {
		peak = max(peak, math.Abs(v))
	}
	return 4 * peak
}
