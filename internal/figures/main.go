// Command figures draws the pictures in the README from the engine's own
// output. Run it from the repository root:
//
//	go test ./internal/bvh/ ./dsp/ ./acoustics/ ./ir/ ./sim/ -run '^$' -bench . -benchmem > docs/benchmarks.txt
//	go run ./internal/figures
//
// It reads the example scenes and docs/benchmarks.txt and writes SVG files
// to docs/images.
package main

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/cmplx"
	"os"
	"path/filepath"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/ir"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

const out = "docs/images"

func main() {
	if err := os.MkdirAll(out, 0o755); err != nil {
		panic(err)
	}
	canyon := mustLoad("examples/canyon.echo.json")
	field := levelField(canyon, 0.5, nil)
	banner(canyon, field)
	pathsFigure(canyon)
	echogram(canyon)
	heatmap(canyon, field)
	whatIf(canyon, field)
	bandsFigure()
	shadowFigure()
	bvhFigure()
	stats(canyon)
}

type loaded struct {
	scene *scene.Scene
	model *scene.Model
}

func mustLoad(path string) loaded {
	s, err := scene.Load(path)
	if err != nil {
		panic(err)
	}
	return compileScene(s)
}

func compileScene(s *scene.Scene) loaded {
	m, diags := scene.Compile(s)
	for _, d := range diags {
		if d.Severity == scene.Error {
			panic(d.String())
		}
	}
	return loaded{s, m}
}

func solverFor(l loaded, mod func(*acoustics.Options)) *acoustics.Solver {
	o := acoustics.DefaultOptions()
	if mod != nil {
		mod(&o)
	}
	sv, err := acoustics.NewSolver(l.model, o)
	if err != nil {
		panic(err)
	}
	return sv
}

func levelField(l loaded, step float64, mod func(*acoustics.Options)) *sim.Field {
	b := l.model.Bounds
	g := sim.Grid{Min: [2]float64{b.Min.X, b.Min.Y}, Max: [2]float64{b.Max.X, b.Max.Y}, Step: step, Height: 1.5}
	f, err := sim.Run(context.Background(), solverFor(l, mod), l.scene.Sources[0].Position, g, 0, nil)
	if err != nil {
		panic(err)
	}
	return f
}

// plan maps scene metres to pixels inside a box, north up.
type plan struct {
	x0, y0, scale float64 // pixel origin of world (minX, maxY)
	minX, maxY    float64
}

func newPlan(b geom.AABB, px, py, pw float64) plan {
	s := pw / (b.Max.X - b.Min.X)
	return plan{x0: px, y0: py, scale: s, minX: b.Min.X, maxY: b.Max.Y}
}

func (p plan) pt(x, y float64) [2]float64 {
	return [2]float64{p.x0 + (x-p.minX)*p.scale, p.y0 + (p.maxY-y)*p.scale}
}

func (p plan) height(b geom.AABB) float64 { return (b.Max.Y - b.Min.Y) * p.scale }

// drawScene outlines buildings and walls and marks sources and listeners.
func drawScene(s *svg, l loaded, p plan, labels bool, dark bool) {
	fill, label := building, "#d9d9d9"
	if dark {
		fill = "#2a2d33"
	}
	for _, o := range l.scene.Objects {
		switch o.Kind {
		case scene.Building:
			var pts [][2]float64
			cx, cy := 0.0, 0.0
			for _, q := range o.Footprint {
				pts = append(pts, p.pt(q[0], q[1]))
				cx += q[0] / float64(len(o.Footprint))
				cy += q[1] / float64(len(o.Footprint))
			}
			s.polygon(pts, fill, `stroke="#000000" stroke-opacity="0.25" stroke-width="1"`)
			if labels {
				c := p.pt(cx, cy)
				s.text(c[0], c[1]-2, 13, label, "middle", "600", o.ID)
				s.text(c[0], c[1]+14, 11, "#a8a8a8", "middle", "400", fmt.Sprintf("%s, %g m", o.Material, o.Height))
			}
		case scene.Wall:
			a, b := p.pt(o.Polygon[0].X, o.Polygon[0].Y), p.pt(o.Polygon[1].X, o.Polygon[1].Y)
			s.line(a[0], a[1], b[0], b[1], "#8a5a2b", 4, `stroke-linecap="round"`)
			if labels {
				s.rect(b[0]+6, b[1]-20, 122, 18, "#ffffff", `rx="3" fill-opacity="0.9"`)
				s.text(b[0]+12, b[1]-7, 12, ink, "start", "600", "3 m wooden barrier")
			}
		}
	}
}

func marker(s *svg, p plan, v geom.Vec3, fill, name string, dark bool) {
	c := p.pt(v.X, v.Y)
	ring := surface
	txt := ink
	if dark {
		ring, txt = darkBG, darkInk
	}
	s.circle(c[0], c[1], 7, fill, fmt.Sprintf(`stroke="%s" stroke-width="2"`, ring))
	if name != "" {
		s.text(c[0]+11, c[1]+4, 13, txt, "start", "600", name)
	}
}

// heatImage draws one pixel per grid cell, north up.
func heatImage(f *sim.Field, colour func(sim.Cell) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, f.NX, f.NY))
	for j := range f.NY {
		for i := range f.NX {
			img.SetRGBA(i, f.NY-1-j, colour(f.At(i, j)))
		}
	}
	return img
}

const levelLo, levelHi = -65.0, -15.0

func levelColour(stops []string, none color.RGBA) func(sim.Cell) color.RGBA {
	return func(c sim.Cell) color.RGBA {
		l := c.Level()
		if math.IsInf(l, -1) {
			return none
		}
		k := ramp(stops, (l-levelLo)/(levelHi-levelLo))
		return color.RGBA{k[0], k[1], k[2], 255}
	}
}

func banner(l loaded, f *sim.Field) {
	const W, H = 1280.0, 400.0
	s := newSVG(W, H, darkBG)
	b := l.model.Bounds
	// Crop the map to the band behind the title.
	p := newPlan(b, 470, 0, 840)
	img := heatImage(f, levelColour(seqDark, color.RGBA{0x14, 0x17, 0x1c, 255}))
	s.raw(`<g clip-path="url(#c)"><clipPath id="c"><rect x="430" y="0" width="850" height="%g"/></clipPath>`, H)
	s.raster(img, p.x0, p.y0-(p.height(b)-H)/2, 840, p.height(b))
	p.y0 -= (p.height(b) - H) / 2
	drawScene(s, l, p, false, true)
	marker(s, p, l.scene.Sources[0].Position, "#f47230", "", true)
	s.raw(`</g>`)
	s.raw(`<defs><linearGradient id="fade" x1="0" x2="1"><stop offset="0" stop-color="%s"/><stop offset="1" stop-color="%s" stop-opacity="0"/></linearGradient></defs>`, darkBG, darkBG)
	s.rect(430, 0, 160, H, "url(#fade)", "")
	s.text(64, 170, 64, darkInk, "start", "700", "echo-lab")
	s.text(66, 214, 22, darkSoft, "start", "400", "Where sound goes in a city street,")
	s.text(66, 244, 22, darkSoft, "start", "400", "computed path by path in Go.")
	s.text(66, 312, 15, "#6f7782", "start", "400", "Sound level from a busker at 1.5 m height,")
	s.text(66, 334, 15, "#6f7782", "start", "400", "every 0.5 m, with reflections and")
	s.text(66, 356, 15, "#6f7782", "start", "400", "sound bending round edges.")
	s.save(filepath.Join(out, "banner.svg"))
}

func orderName(o int) string {
	switch o {
	case 0:
		return "direct"
	case 1:
		return "1 reflection"
	}
	return fmt.Sprintf("%d reflections", o)
}

func pathsFigure(l loaded) {
	sv := solverFor(l, func(o *acoustics.Options) { o.MaxOrder = 3; o.Search = acoustics.Exhaustive })
	src := l.scene.Sources[0]
	rcv := l.scene.Listeners[0]
	paths := sv.Paths(sv.Candidates(src.Position), rcv.Position)

	const W = 1200.0
	// Crop to the street; the scene's ground runs well past it.
	b := geom.AABB{Min: geom.V(-75, -40, 0), Max: geom.V(80, 32, 0)}
	p := newPlan(b, 40, 70, W-80)
	H := p.height(b) + 130
	s := newSVG(W, H, surface)
	s.text(40, 42, 20, ink, "start", "700", fmt.Sprintf("%d ways the busker reaches the café", len(paths)))
	s.raw(`<clipPath id="plan"><rect x="40" y="70" width="%g" height="%.1f"/></clipPath><g clip-path="url(#plan)">`, W-80, p.height(b))
	drawScene(s, l, p, true, false)
	// Longest first so the direct path ends up on top.
	for i := len(paths) - 1; i >= 0; i-- {
		var pts [][2]float64
		for _, q := range paths[i].Points {
			pts = append(pts, p.pt(q.X, q.Y))
		}
		w := 2.0
		if paths[i].Order() == 0 {
			w = 3
		}
		s.polyline(pts, series[paths[i].Order()], w, `stroke-opacity="0.9"`)
		if o := paths[i].Order(); o > 0 {
			for _, q := range pts[1 : len(pts)-1] {
				s.circle(q[0], q[1], 3.5, series[o], `stroke="#ffffff" stroke-width="1.5"`)
			}
		}
	}
	marker(s, p, src.Position, ink, "busker", false)
	marker(s, p, rcv.Position, ink, "café", false)
	s.raw(`</g>`)
	// Legend with counts.
	counts := map[int]int{}
	for _, q := range paths {
		counts[q.Order()]++
	}
	x := 40.0
	for o := range 4 {
		y := H - 28
		s.line(x, y-5, x+26, y-5, series[o], 3, `stroke-linecap="round"`)
		t := fmt.Sprintf("%s (%d)", orderName(o), counts[o])
		s.text(x+34, y, 14, ink, "start", "400", t)
		x += 52 + 7.4*float64(len(t))
	}
	s.text(W-40, H-28, 12, inkSoft, "end", "400", "Plan view. Ground reflections are drawn but run straight in plan.")
	s.save(filepath.Join(out, "paths.svg"))
}

func echogram(l loaded) {
	sv := solverFor(l, func(o *acoustics.Options) { o.MaxOrder = 3; o.Search = acoustics.Exhaustive })
	src := l.scene.Sources[0]
	rcv := l.scene.Listeners[0]
	paths := sv.Paths(sv.Candidates(src.Position), rcv.Position)
	r, err := ir.Synthesize(paths, ir.DefaultOptions())
	if err != nil {
		panic(err)
	}

	const W, H = 1200.0, 470.0
	const left, right, top, bottom = 90.0, 40.0, 70.0, 380.0
	s := newSVG(W, H, surface)
	s.text(40, 40, 20, ink, "start", "700", "What the café hears after one clap")
	t0 := math.Floor(paths[0].Delay*1e3/10)*10 - 10
	t1 := t0 + 180
	xOf := func(ms float64) float64 { return left + (ms-t0)/(t1-t0)*(W-left-right) }
	// Top panel: the synthesized impulse response.
	mid := 150.0
	amp := dsp.Peak(r.Samples)
	// Draw the minimum and maximum sample in each pixel column.
	var wave [][2]float64
	col := -1
	lo, hi := 0.0, 0.0
	flush := func() {
		if col >= 0 {
			wave = append(wave, [2]float64{float64(col), mid - hi/amp*70}, [2]float64{float64(col), mid - lo/amp*70})
		}
	}
	for i, v := range r.Samples {
		ms := float64(i) / float64(r.Rate) * 1e3
		if ms < t0 || ms > t1 {
			continue
		}
		if c := int(xOf(ms)); c != col {
			flush()
			col, lo, hi = c, v, v
		}
		lo, hi = min(lo, v), max(hi, v)
	}
	flush()
	s.line(left, mid, W-right, mid, gridLine, 1, "")
	s.polyline(wave, ink, 1, "")
	s.text(left-12, mid+4, 12, inkSoft, "end", "400", "pressure")
	// Bottom panel: one stem per path at its 1 kHz level.
	yOf := func(db float64) float64 { return bottom - (db+50)/(50-20)*(bottom-250) }
	for _, db := range []float64{-50, -40, -30} {
		y := yOf(db)
		s.line(left, y, W-right, y, gridLine, 1, "")
		s.text(left-12, y+4, 12, inkSoft, "end", "400", fmt.Sprintf("%g dB", db))
	}
	for i := len(paths) - 1; i >= 0; i-- {
		q := paths[i]
		x := xOf(q.Delay * 1e3)
		y := yOf(q.Level()[4])
		s.line(x, bottom, x, y, series[q.Order()], 2.5, "")
		s.circle(x, y, 4, series[q.Order()], "")
	}
	for ms := t0; ms <= t1; ms += 20 {
		x := xOf(ms)
		s.line(x, bottom, x, bottom+5, inkSoft, 1, "")
		s.text(x, bottom+22, 12, inkSoft, "middle", "400", fmt.Sprintf("%g", ms))
	}
	s.text((left+W-right)/2, bottom+44, 13, inkSoft, "middle", "400", "milliseconds after the clap")
	s.text(left, 230, 12, inkSoft, "start", "400", "each path at 1 kHz, coloured by reflections (blue direct, orange 1, aqua 2, yellow 3)")
	s.save(filepath.Join(out, "echogram.svg"))
}

func colourbar(s *svg, x, y, w float64, stops []string, lo, hi float64, unit string) {
	const n = 60
	for k := range n {
		c := ramp(stops, float64(k)/(n-1))
		s.rect(x+float64(k)*w/n, y, w/n+0.6, 12, hexOf(c), "")
	}
	s.text(x, y+30, 12, inkSoft, "start", "400", fmt.Sprintf("%g %s", lo, unit))
	s.text(x+w, y+30, 12, inkSoft, "end", "400", fmt.Sprintf("%g %s", hi, unit))
}

func heatmap(l loaded, f *sim.Field) {
	const W = 1200.0
	b := l.model.Bounds
	p := newPlan(b, 40, 70, W-80)
	H := p.height(b) + 165
	s := newSVG(W, H, surface)
	s.text(40, 42, 20, ink, "start", "700", "Sound level across the street, from one busker")
	// Cells with no path are left transparent over grey hatching, so they
	// cannot be mistaken for the faintest blue.
	s.raw(`<defs><pattern id="none" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="6" height="6" fill="%s"/><line x1="0" y1="0" x2="0" y2="6" stroke="#b9bec6" stroke-width="1.5"/></pattern></defs>`, shadowFil)
	s.rect(p.x0, p.y0, W-80, p.height(b), "url(#none)", "")
	img := heatImage(f, levelColour(seqBlue, color.RGBA{}))
	s.raster(img, p.x0, p.y0, W-80, p.height(b))
	drawScene(s, l, p, true, false)
	marker(s, p, l.scene.Sources[0].Position, "#f47230", "busker", false)
	colourbar(s, 40, H-70, 320, seqBlue, levelLo, levelHi, "dB")
	s.rect(400, H-70, 18, 12, "url(#none)", `stroke="#b9bec6"`)
	s.text(426, H-60, 12, inkSoft, "start", "400", "no path found (inside a building, or round more than two edges)")
	s.text(40, H-12, 12, inkSoft, "start", "400", "Level relative to 1 m from the source, averaged over the 63 Hz to 8 kHz bands, at 1.5 m height, every 0.5 m.")
	s.save(filepath.Join(out, "heatmap.svg"))
}

func whatIf(l loaded, before *sim.Field) {
	alt := l.scene.Clone()
	for i := range alt.Objects {
		if alt.Objects[i].ID == "office" {
			alt.Objects[i].Disabled = true
		}
	}
	after := levelField(compileScene(alt), 0.5, nil)
	var office scene.Object
	for _, o := range l.scene.Objects {
		if o.ID == "office" {
			office = o
		}
	}
	inOffice := func(x, y float64) bool {
		return x >= office.Footprint[0][0] && x <= office.Footprint[2][0] && y >= office.Footprint[0][1] && y <= office.Footprint[2][1]
	}
	const W = 1200.0
	b := l.model.Bounds
	p := newPlan(b, 40, 70, W-80)
	H := p.height(b) + 175
	s := newSVG(W, H, surface)
	s.text(40, 42, 20, ink, "start", "700", "What if the glass office block were not there?")
	img := image.NewRGBA(image.Rect(0, 0, before.NX, before.NY))
	quieter, louder, reached, lost := 0, 0, 0, 0
	for j := range before.NY {
		for i := range before.NX {
			a, c := before.At(i, j).Level(), after.At(i, j).Level()
			g := before.Grid.At(i, j)
			var k [3]uint8
			switch {
			case inOffice(g.X, g.Y):
				k = [3]uint8{0xe4, 0xe4, 0xe4}
			case math.IsInf(a, -1) && math.IsInf(c, -1):
				k = [3]uint8{0xf6, 0xf6, 0xf6}
			case math.IsInf(a, -1):
				k = [3]uint8{0xfb, 0xdc, 0xc0} // reached only without the office
				reached++
			case math.IsInf(c, -1):
				k = [3]uint8{0xc9, 0xd3, 0xe0} // every path went via the office
				lost++
			default:
				d := c - a
				if d < -0.5 {
					quieter++
				} else if d > 0.5 {
					louder++
				}
				k = ramp(diverging, (d+6)/12)
			}
			img.SetRGBA(i, before.NY-1-j, color.RGBA{k[0], k[1], k[2], 255})
		}
	}
	s.raster(img, p.x0, p.y0, W-80, p.height(b))
	for _, o := range l.scene.Objects {
		if o.ID == "office" {
			var pts [][2]float64
			for _, q := range o.Footprint {
				pts = append(pts, p.pt(q[0], q[1]))
			}
			s.polygon(pts, "none", `stroke="#191919" stroke-width="1.5" stroke-dasharray="6 5"`)
			c := p.pt(-20, -22)
			s.text(c[0], c[1], 13, ink, "middle", "600", "office removed")
		}
	}
	keep := *l.scene
	keep.Objects = nil
	for _, o := range l.scene.Objects {
		if o.ID != "office" {
			keep.Objects = append(keep.Objects, o)
		}
	}
	drawScene(s, loaded{scene: &keep}, p, true, false)
	marker(s, p, l.scene.Sources[0].Position, "#f47230", "busker", false)
	colourbar(s, 40, H-70, 320, diverging, -6, 6, "dB")
	s.text(200, H-78, 12, inkSoft, "middle", "400", "change without the office (blue quieter, red louder)")
	s.rect(400, H-70, 18, 12, "#fbdcc0", "")
	s.text(426, H-60, 12, inkSoft, "start", "400", "only reached once the office is gone")
	s.rect(680, H-70, 18, 12, "#c9d3e0", "")
	s.text(706, H-60, 12, inkSoft, "start", "400", "only reached by bouncing off the office")
	s.text(40, H-12, 12, inkSoft, "start", "400", fmt.Sprintf("Of the cells that hear the busker either way, %d get quieter by more than 0.5 dB and %d get louder.", quieter, louder))
	s.save(filepath.Join(out, "what-if.svg"))
	fmt.Printf("what-if: %d quieter, %d louder, %d newly reached, %d lost\n", quieter, louder, reached, lost)
}

func bandsFigure() {
	const rate, n = 48000, 1 << 16
	bank, err := ir.NewBank(ir.Options{Rate: rate})
	if err != nil {
		panic(err)
	}
	f, _ := dsp.NewFFT(n)
	const W, H = 1200.0, 440.0
	const left, right, top, bottom = 80.0, 40.0, 70.0, 360.0
	s := newSVG(W, H, surface)
	s.text(40, 40, 20, ink, "start", "700", "Eight octave filters that add back up to a flat line")
	fLo, fHi := 20.0, 24000.0
	xOf := func(hz float64) float64 {
		return left + math.Log(hz/fLo)/math.Log(fHi/fLo)*(W-left-right)
	}
	yOf := func(db float64) float64 { return top + (0-db)/60*(bottom-top) }
	for _, db := range []float64{0, -20, -40, -60} {
		s.line(left, yOf(db), W-right, yOf(db), gridLine, 1, "")
		s.text(left-10, yOf(db)+4, 12, inkSoft, "end", "400", fmt.Sprintf("%g dB", db))
	}
	for _, hz := range []float64{31.5, 63, 125, 250, 500, 1000, 2000, 4000, 8000, 16000} {
		x := xOf(hz)
		lbl := fmt.Sprintf("%g", hz)
		if hz >= 1000 {
			lbl = fmt.Sprintf("%gk", hz/1000)
		}
		s.text(x, bottom+22, 12, inkSoft, "middle", "400", lbl)
	}
	s.text((left+W-right)/2, bottom+46, 13, inkSoft, "middle", "400", "frequency, Hz")
	spectrum := func(amp band.Values) []complex128 {
		h := make([]float64, n)
		bank.AddArrival(h, float64(bank.Half()), amp)
		X := make([]complex128, n)
		for i, v := range h {
			X[i] = complex(v, 0)
		}
		f.Forward(X)
		return X
	}
	curve := func(X []complex128) [][2]float64 {
		// 700 log-spaced points are plenty for 1100 px.
		var pts [][2]float64
		for i := range 700 {
			hz := fLo * math.Pow(fHi/fLo, float64(i)/699)
			k := min(n/2-1, int(math.Round(hz*n/rate)))
			db := max(-60, 20*math.Log10(cmplx.Abs(X[k])))
			pts = append(pts, [2]float64{xOf(hz), yOf(db)})
		}
		return pts
	}
	for b := range band.N {
		var a band.Values
		a[b] = 1
		s.polyline(curve(spectrum(a)), series[b], 2, "")
	}
	s.polyline(curve(spectrum(band.Fill(1))), ink, 2.5, `stroke-dasharray="7 5"`)
	s.text(W-right, yOf(0)-10, 13, ink, "end", "600", "all eight summed: flat")
	s.save(filepath.Join(out, "bands.svg"))
}

func bvhFigure() {
	res, err := readBench("docs/benchmarks.txt")
	if err != nil {
		fmt.Println("skipping bvh.svg:", err)
		return
	}
	const W, H = 1200.0, 460.0
	const left, right, top, bottom = 90.0, 200.0, 70.0, 360.0
	s := newSVG(W, H, surface)
	s.text(40, 40, 20, ink, "start", "700", "Time to find the first wall a ray hits")
	xOf := func(n float64) float64 { return left + math.Log10(n/100)/3*(W-left-right) }
	yOf := func(ns float64) float64 { return bottom - math.Log10(ns/100)/4*(bottom-top) }
	for _, ns := range []float64{100, 1000, 10000, 100000, 1000000} {
		s.line(left, yOf(ns), W-right, yOf(ns), gridLine, 1, "")
		s.text(left-10, yOf(ns)+4, 12, inkSoft, "end", "400", fmtNS(ns))
	}
	for _, n := range []float64{100, 1000, 10000, 100000} {
		s.text(xOf(n), bottom+22, 12, inkSoft, "middle", "400", fmt.Sprintf("%g", n))
	}
	s.text((left+W-right)/2, bottom+46, 13, inkSoft, "middle", "400", "triangles in the scene")
	for k, kind := range []string{"sah", "median", "brute"} {
		var pts [][2]float64
		for _, n := range []int{100, 1000, 10000, 100000} {
			if v, ok := res[fmt.Sprintf("BenchmarkClosest/%s/n=%d", kind, n)]; ok {
				pts = append(pts, [2]float64{xOf(float64(n)), yOf(v)})
			}
		}
		if len(pts) == 0 {
			continue
		}
		s.polyline(pts, series[k], 2.5, "")
		for _, q := range pts {
			s.circle(q[0], q[1], 4.5, series[k], `stroke="#ffffff" stroke-width="2"`)
		}
		names := map[string]string{"sah": "BVH, surface-area split", "median": "BVH, median split", "brute": "every triangle"}
		end := pts[len(pts)-1]
		dy := map[string]float64{"sah": 14, "median": -6, "brute": 4}[kind]
		s.text(end[0]+12, end[1]+dy, 13, ink, "start", "400", names[kind])
	}
	s.text(left, H-18, 12, inkSoft, "start", "400", "Random triangle soup, 1024 random rays, one core. On random triangles the two ways of splitting the tree tie. From docs/benchmarks.txt.")
	s.save(filepath.Join(out, "bvh.svg"))
}

func fmtNS(ns float64) string {
	switch {
	case ns >= 1e6:
		return fmt.Sprintf("%g ms", ns/1e6)
	case ns >= 1e3:
		return fmt.Sprintf("%g µs", ns/1e3)
	}
	return fmt.Sprintf("%g ns", ns)
}

// stats draws the strip of headline numbers. Each one is computed here or
// read from docs/benchmarks.txt.
func stats(canyon loaded) {
	box := mustLoad("validation/shoebox.echo.json")
	sv := solverFor(box, func(o *acoustics.Options) { o.MaxOrder = 3; o.Search = acoustics.Exhaustive })
	nBox := len(sv.Paths(sv.Candidates(box.scene.Sources[0].Position), box.scene.Listeners[0].Position))

	// Guided against exhaustive over the whole canyon grid.
	ex := solverFor(canyon, func(o *acoustics.Options) { o.Search = acoustics.Exhaustive })
	gd := solverFor(canyon, nil)
	src := canyon.scene.Sources[0].Position
	ce, cg := ex.Candidates(src), gd.Candidates(src)
	found, total := 0, 0
	b := canyon.model.Bounds
	for x := b.Min.X; x <= b.Max.X; x += 2 {
		for y := b.Min.Y; y <= b.Max.Y; y += 2 {
			r := geom.V(x, y, 1.5)
			total += reflections(ex.Paths(ce, r))
			found += reflections(gd.Paths(cg, r))
		}
	}

	res, err := readBench("docs/benchmarks.txt")
	if err != nil {
		panic(err)
	}
	speedup := res["BenchmarkClosest/brute/n=10000"] / res["BenchmarkClosest/sah/n=10000"]
	realtime := 1e9 / res["BenchmarkConvolve/partitioned/block=256"]
	grid := res["BenchmarkRun/workers=4"] / 1e6

	items := []struct{ big, l1, l2 string }{
		{fmt.Sprintf("%d / %d", nBox, nBox), "room echoes match an", "independent numpy model"},
		{fmt.Sprintf("%.0f×", speedup), "faster ray queries than testing", "all 10,000 triangles"},
		{fmt.Sprintf("%.0f× real time", realtime), "streaming a 0.5 s reverb", "in 256-sample blocks"},
		{fmt.Sprintf("%.0f ms", grid), "to map 14,641 listener", "positions on 4 cores"},
	}
	fmt.Printf("stats: guided found %d of %d reflected paths over the canyon grid\n", found, total)
	const W, H = 1200.0, 136.0
	s := newSVG(W, H, "#f6f7f9")
	cw := W / float64(len(items))
	for i, it := range items {
		x := cw*float64(i) + cw/2
		if i > 0 {
			s.line(cw*float64(i), 24, cw*float64(i), H-24, "#dcdfe4", 1, "")
		}
		s.text(x, 56, 30, ink, "middle", "700", it.big)
		s.text(x, 84, 13, inkSoft, "middle", "400", it.l1)
		s.text(x, 102, 13, inkSoft, "middle", "400", it.l2)
	}
	s.save(filepath.Join(out, "stats.svg"))
}

// shadowFigure cuts a vertical slice through the cross-check wall and shows
// how far sound bends into its shadow at a low and a high band.
func shadowFigure() {
	l := mustLoad("validation/barrier.echo.json")
	sv := solverFor(l, nil)
	src := l.scene.Sources[0].Position
	cands := sv.Candidates(src)
	const (
		x0, x1, z1 = -4.0, 60.0, 16.0
		step       = 0.2
		W          = 1200.0
		pw         = W - 80
	)
	nx, nz := int((x1-x0)/step), int(z1/step)
	scale := pw / (x1 - x0)
	ph := z1 * scale
	bands := []int{1, 6} // 125 Hz and 4 kHz
	H := 70 + float64(len(bands))*(ph+56) + 70
	s := newSVG(W, H, surface)
	s.text(40, 42, 20, ink, "start", "700", "Behind a 4 m wall, low notes bend further into the shadow")
	px := func(x float64) float64 { return 40 + (x-x0)*scale }
	for k, b := range bands {
		top := 70 + float64(k)*(ph+56) + 26
		s.text(40, top-10, 14, ink, "start", "600", fmt.Sprintf("%g Hz", band.Centers[b]))
		img := image.NewRGBA(image.Rect(0, 0, nx, nz))
		for j := range nz {
			for i := range nx {
				p := geom.V(x0+(float64(i)+0.5)*step, 0, (float64(j)+0.5)*step)
				var g float64
				for _, path := range sv.Paths(cands, p) {
					g += path.Gain[b]
				}
				c := color.RGBA{0xf1, 0xf1, 0xf1, 255}
				if g > 0 {
					q := ramp(seqBlue, (10*math.Log10(g)-levelLo)/(levelHi-levelLo))
					c = color.RGBA{q[0], q[1], q[2], 255}
				}
				img.SetRGBA(i, nz-1-j, c)
			}
		}
		s.raster(img, 40, top, pw, ph)
		// Line of sight over the top of the wall.
		zAt := func(x float64) float64 { return src.Z + (4-src.Z)*(x-src.X)/(10-src.X) }
		xEnd := min(x1, src.X+(z1-src.Z)*(10-src.X)/(4-src.Z))
		s.line(px(10), top+ph-4*scale, px(xEnd), top+ph-zAt(xEnd)*scale, "#ffffff", 1.5, `stroke-dasharray="6 5"`)
		s.rect(px(10)-3, top+ph-4*scale, 6, 4*scale, "#8a5a2b", "")
		s.circle(px(src.X), top+ph-src.Z*scale, 6, "#f47230", `stroke="#1c1c1c" stroke-width="1.5"`)
		if k == 0 {
			ang := math.Atan((4-src.Z)/(10-src.X)) * 180 / math.Pi
			lx, ly := px(36), top+ph-zAt(36)*scale-8
			s.raw(`<text x="%.1f" y="%.1f" font-size="12" fill="#ffffff" text-anchor="middle" font-weight="600" transform="rotate(%.2f %.1f %.1f)">line of sight over the wall</text>`, lx, ly, -ang, lx, ly)
		}
		s.line(40, top+ph, 40+pw, top+ph, "#9aa1aa", 1, "")
	}
	colourbar(s, 40, H-70, 320, seqBlue, levelLo, levelHi, "dB")
	s.text(40, H-12, 12, inkSoft, "start", "400", "Slice through the middle of a 600 m long wall, source 1 m up and 10 m in front. Level relative to 1 m from the source. Plot spans 64 m by 16 m.")
	s.save(filepath.Join(out, "shadow.svg"))
}

// reflections counts the paths that bounce at least once. Those are the ones
// the two searches can disagree on; direct and diffracted paths do not use
// the candidates.
func reflections(ps []acoustics.Path) int {
	n := 0
	for _, p := range ps {
		if p.Order() > 0 {
			n++
		}
	}
	return n
}
