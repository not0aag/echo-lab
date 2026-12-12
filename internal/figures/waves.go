package main

import (
	"context"
	"fmt"
	"image/gif"
	"math"
	"os"
	"path/filepath"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/internal/wavegif"
	"github.com/not0aag/echo-lab/wave"
)

// wavesFigure runs the wave solver in a slice through the canyon at ear
// height and draws it next to the ray engine's answer at the café, and
// writes the same run as an animation.
func wavesFigure(l loaded) {
	src, rcv := l.scene.Sources[0], l.scene.Listeners[0]
	st := wave.Study{DX: 0.1, Freq: 80, Duration: 0.35, MaxOrder: 8, Margin: 5}
	rec := wavegif.Record(&st, 48, 640)
	r, err := st.Run(context.Background(), l.scene,
		[2]float64{src.Position.X, src.Position.Y},
		[2]float64{rcv.Position.X, rcv.Position.Y}, rcv.Position.Z)
	if err != nil {
		panic(err)
	}
	scale := wavegif.Scale(r)

	// The animation.
	fh, err := os.Create(filepath.Join(out, "waves.gif"))
	if err != nil {
		panic(err)
	}
	if err := gif.EncodeAll(fh, rec.GIF(r, scale, 8)); err != nil {
		panic(err)
	}
	if err := fh.Close(); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s\n", filepath.Join(out, "waves.gif"))

	// One frame of it, 0.2 s after the clap.
	k := min(rec.Frames()-1, int(math.Round(0.2/st.Duration*float64(rec.Frames())))-1)
	img := rec.Picture(r, k, scale)
	pw, ph := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	cellPx := float64(r.NX) / pw * r.DX // metres per pixel
	const W = 1200.0
	H := 70 + ph + 90
	s := newSVG(W, H, surface)
	ew, ed := 0.0, 0.0
	for n := range r.Wave {
		ew += r.Wave[n] * r.Wave[n]
		ed += (r.Wave[n] - r.Rays[n]) * (r.Wave[n] - r.Rays[n])
	}
	s.text(40, 42, 20, ink, "start", "700",
		fmt.Sprintf("The %d echo paths explain %.0f%% of the sound at the café; building corners scatter the rest", len(r.Reflections), 100*(1-ed/ew)))
	s.raster(img, 40, 70, pw, ph)
	p := plan{x0: 40, y0: 70, scale: 1 / cellPx, minX: r.Plan.Origin[0], maxY: r.Plan.Origin[1] + ph*cellPx}
	marker(s, p, geom.V(r.Source[0], r.Source[1], 0), ink, "busker", false)
	marker(s, p, geom.V(r.Listener[0], r.Listener[1], 0), ink, "café", false)
	t := float64(k+1) * float64(st.SnapshotEvery) * r.Dt
	s.text(40, 70+ph+24, 12, inkSoft, "start", "400",
		fmt.Sprintf("Pressure %.0f ms after an 80 Hz pulse, in a slice 1.5 m above the street; red is above air pressure, blue below.", t*1e3))

	// Right: the two signals at the café and what is left between them.
	x0, x1 := 40+pw+50, W-40
	t0, t1 := 0.10, st.Duration
	xOf := func(t float64) float64 { return x0 + (t-t0)/(t1-t0)*(x1-x0) }
	peak := scale / 4
	trace := func(v []float64, mid, amp float64, colour string, w float64) {
		var pts [][2]float64
		for n, a := range v {
			tn := float64(n+1) * r.Dt
			if tn < t0 || tn > t1 {
				continue
			}
			pts = append(pts, [2]float64{xOf(tn), mid - a/peak*amp})
		}
		s.polyline(pts, colour, w, "")
	}
	top, gap := 90.0, 70.0
	s.text(x0, top, 13, ink, "start", "600", "At the café")
	mid1 := top + 30 + gap
	s.line(x0, mid1, x1, mid1, gridLine, 1, "")
	trace(r.Rays, mid1, gap, series[0], 1.5)
	trace(r.Wave, mid1, gap, ink, 1.2)
	mid2 := mid1 + gap + 90
	s.text(x0, mid2-gap/2-14, 13, ink, "start", "600", "Waves minus rays")
	s.line(x0, mid2, x1, mid2, gridLine, 1, "")
	diff := make([]float64, len(r.Wave))
	for n := range diff {
		diff[n] = r.Wave[n] - r.Rays[n]
	}
	trace(diff, mid2, gap, series[1], 1.2)
	// A tick at each path's arrival.
	base := mid2 + gap/2 + 10
	for _, q := range r.Reflections {
		if x := xOf(q.Delay); x >= x0 && x <= x1 {
			s.line(x, base, x, base+8, series[0], 1.5, "")
		}
	}
	for ms := 100.0; ms <= t1*1e3; ms += 50 {
		x := xOf(ms / 1e3)
		s.text(x, base+26, 12, inkSoft, "middle", "400", fmt.Sprintf("%g", ms))
	}
	s.text((x0+x1)/2, base+46, 12, inkSoft, "middle", "400", "milliseconds after the clap; ticks mark when each path arrives")
	y := top + 22
	s.line(x0, y-4, x0+22, y-4, ink, 2, "")
	s.text(x0+28, y, 12, ink, "start", "400", "wave solver")
	s.line(x0+130, y-4, x0+152, y-4, series[0], 2, "")
	s.text(x0+158, y, 12, ink, "start", "400", "sum of the ray paths")
	s.save(filepath.Join(out, "waves.svg"))
}
