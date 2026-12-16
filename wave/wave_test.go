package wave

import (
	"context"
	"math"
	"testing"
)

// exact is the pressure at distance r and time t from a Gaussian pulse
// exp(-r²/2w²) released from rest in free 2D space with speed c. It is
// the Hankel transform solution
//
//	p(r, t) = ∫₀^∞ w² exp(-k²w²/2) cos(ckt) J₀(kr) k dk,
//
// integrated with Simpson's rule up to where the integrand is below 1e-17.
func exact(r, t, w, c float64) float64 {
	const n = 6000
	kmax := 9 / w
	h := kmax / n
	f := func(k float64) float64 {
		return w * w * math.Exp(-k*k*w*w/2) * math.Cos(c*k*t) * math.J0(k*r) * k
	}
	s := f(0) + f(kmax)
	for i := 1; i < n; i++ {
		wt := 2.0
		if i%2 == 1 {
			wt = 4
		}
		s += wt * f(float64(i)*h)
	}
	return s * h / 3
}

func TestExactAtTimeZero(t *testing.T) {
	for _, r := range []float64{0, 0.5, 1, 2, 3} {
		if got, want := exact(r, 0, 1, 1), math.Exp(-r*r/2); math.Abs(got-want) > 1e-12 {
			t.Errorf("r = %g: %.15f, want %.15f", r, got, want)
		}
	}
}

// pulseError releases a pulse of width w metres at the centre of a rigid
// box of n by n cells of size dx, runs it to time T and returns the
// largest error along a radius as a fraction of the largest exact value
// there. The box is big enough that nothing comes back from its walls.
func pulseError(t *testing.T, n int, dx, w, T float64) float64 {
	t.Helper()
	g, err := New[float64](n, n, dx, Options{Courant: 0.6})
	if err != nil {
		t.Fatal(err)
	}
	x0, y0 := g.Centre(n/2, n/2)
	g.SetInitial(func(x, y float64) float64 {
		r2 := (x-x0)*(x-x0) + (y-y0)*(y-y0)
		return math.Exp(-r2 / (2 * w * w))
	})
	steps := int(math.Round(T / g.Dt))
	if math.Abs(float64(steps)*g.Dt-T) > 1e-9*T {
		t.Fatalf("T = %g is not a whole number of steps of %g", T, g.Dt)
	}
	g.Run(steps, nil)
	worst, peak := 0.0, 0.0
	for i := n / 2; i < n/2+int(0.45*float64(n)) && i < n; i++ {
		x, y := g.Centre(i, n/2)
		want := exact(math.Hypot(x-x0, y-y0), T, w, g.C)
		worst = max(worst, math.Abs(float64(g.P(i, n/2))-want))
		peak = max(peak, math.Abs(want))
	}
	return worst / peak
}

// TestFreeFieldConverges checks the scheme against the exact solution and
// that halving the cell size cuts the error by about four, as a second
// order scheme should.
func TestFreeFieldConverges(t *testing.T) {
	const w = 0.2   // pulse width, m
	const c = 343.2 // default speed
	const T = 30 * 0.6 * 0.05 / c
	coarse := pulseError(t, 240, 0.05, w, T)
	fine := pulseError(t, 480, 0.025, w, T)
	t.Logf("error at 4 cells per width %.2e, at 8 %.2e, ratio %.2f", coarse, fine, coarse/fine)
	if coarse > 0.05 {
		t.Errorf("coarse error %.3f", coarse)
	}
	if r := coarse / fine; r < 3.5 || r > 4.5 {
		t.Errorf("error ratio %.2f, want about 4", r)
	}
}

// wallError releases a pulse 0.6 m in front of a solid region on a grid
// of cell size dx and returns the largest error against the exact
// solution plus its mirror image in the wall, as a fraction of the peak.
func wallError(t *testing.T, dx float64) float64 {
	t.Helper()
	const w, size, gap, T = 0.25, 15.0, 0.6, 1.8 / 343.2
	n := int(math.Round(size / dx))
	g, err := New[float64](n, n, dx, Options{Courant: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	wall := n / 3 // cells i < wall are solid; the surface is at x = wall·dx
	for j := range n {
		for i := range wall {
			g.SetSolid(i, j, true)
		}
	}
	x0, y0 := float64(wall)*dx+gap, size/2
	xi := 2*float64(wall)*dx - x0
	// The exact solution is the pulse plus its image, and the image's tail
	// reaches into the open side at t = 0 too.
	g.SetInitial(func(x, y float64) float64 {
		return math.Exp(-((x-x0)*(x-x0)+(y-y0)*(y-y0))/(2*w*w)) + math.Exp(-((x-xi)*(x-xi)+(y-y0)*(y-y0))/(2*w*w))
	})
	g.Run(int(math.Round(T/g.Dt)), nil)
	// Compare at the same points on both grids, every 0.1 m.
	every := int(math.Round(0.1 / dx))
	worst, peak := 0.0, 0.0
	for j := 0; j < n; j += every {
		for i := wall; i < n; i += every {
			x, y := g.Centre(i, j)
			if math.Hypot(x-x0, y-y0) > 3 {
				continue
			}
			want := exact(math.Hypot(x-x0, y-y0), T, w, g.C) + exact(math.Hypot(x-xi, y-y0), T, w, g.C)
			worst = max(worst, math.Abs(g.P(i, j)-want))
			peak = max(peak, math.Abs(want))
		}
	}
	return worst / peak
}

// TestRigidWall checks the reflection from solid cells, which is where a
// staircase or an off-by-half error in the boundary would show, and that
// it converges at second order like free space.
func TestRigidWall(t *testing.T) {
	if raceEnabled {
		t.Skip("a long run; the race detector adds nothing to it")
	}
	coarse, fine := wallError(t, 0.05), wallError(t, 0.025)
	t.Logf("error at 5 cells per width %.2e, at 10 %.2e, ratio %.2f", coarse, fine, coarse/fine)
	if coarse > 0.03 {
		t.Errorf("coarse error %.3f", coarse)
	}
	if r := coarse / fine; r < 3.5 || r > 4.5 {
		t.Errorf("error ratio %.2f, want about 4", r)
	}
}

// TestEnergyIsConserved runs a closed box with an obstacle in it. With no
// absorbing layer the scheme's discrete energy is constant to rounding.
func TestEnergyIsConserved(t *testing.T) {
	g, err := New[float64](90, 70, 0.1, Options{Courant: MaxCourant})
	if err != nil {
		t.Fatal(err)
	}
	for j := 20; j < 40; j++ {
		for i := 30; i < 34; i++ {
			g.SetSolid(i, j, true)
		}
	}
	g.SetInitial(func(x, y float64) float64 {
		return math.Exp(-((x-2)*(x-2)+(y-3.5)*(y-3.5))/0.3) - 0.5*math.Exp(-((x-6)*(x-6)+(y-5)*(y-5))/0.2)
	})
	e0 := g.Energy()
	g.Run(3000, nil)
	if e := g.Energy(); math.Abs(e-e0) > 1e-10*e0 {
		t.Errorf("energy went from %.15g to %.15g", e0, e)
	}
}

// TestLayerAbsorbs compares a small grid with an absorbing layer against
// a big one whose walls are too far away to matter, at a point near the
// layer, for long enough that anything the layer reflects has come back.
func TestLayerAbsorbs(t *testing.T) {
	const dx, w, pml = 0.05, 0.2, 20
	run := func(n, layer int) []float64 {
		g, err := New[float64](n, n, dx, Options{PML: layer})
		if err != nil {
			t.Fatal(err)
		}
		x0, y0 := g.Centre(n/2, n/2)
		g.SetInitial(func(x, y float64) float64 {
			return math.Exp(-((x-x0)*(x-x0) + (y-y0)*(y-y0)) / (2 * w * w))
		})
		var rec []float64
		g.Run(250, func(g *Grid[float64]) { rec = append(rec, g.P(n/2+35, n/2+20)) })
		return rec
	}
	small, big := run(120, pml), run(520, 0)
	worst, peak := 0.0, 0.0
	for k := range big {
		worst = max(worst, math.Abs(small[k]-big[k]))
		peak = max(peak, math.Abs(big[k]))
	}
	t.Logf("largest difference %.2e of the peak (%.1f dB)", worst/peak, 20*math.Log10(worst/peak))
	if worst/peak > 0.01 {
		t.Errorf("the layer reflects %.3f of the peak", worst/peak)
	}
}

// TestReciprocity swaps source and receiver around an obstacle. The
// discrete scheme is symmetric, so the two recordings agree to rounding.
func TestReciprocity(t *testing.T) {
	record := func(si, sj, ri, rj int) []float64 {
		g, err := New[float64](80, 60, 0.1, Options{PML: 10})
		if err != nil {
			t.Fatal(err)
		}
		for j := 15; j < 45; j++ {
			g.SetSolid(40, j, true)
			g.SetSolid(41, j, true)
		}
		var rec []float64
		src := Ricker(150, 0.01)
		g.Run(400, func(g *Grid[float64]) {
			g.Inject(si, sj, src(g.Time()))
			rec = append(rec, g.P(ri, rj))
		})
		return rec
	}
	ab, ba := record(25, 30, 60, 35), record(60, 35, 25, 30)
	peak, worst := 0.0, 0.0
	for k := range ab {
		peak = max(peak, math.Abs(ab[k]))
		worst = max(worst, math.Abs(ab[k]-ba[k]))
	}
	if peak == 0 || worst > 1e-9*peak {
		t.Errorf("A to B and B to A differ by %.2e of the peak %.2e", worst/peak, peak)
	}
}

// TestWorkersAgree checks that splitting rows between goroutines changes
// nothing, bit for bit, and that float32 follows float64 closely.
func TestWorkersAgree(t *testing.T) {
	field := func(x, y float64) float64 { return math.Exp(-((x-3)*(x-3) + (y-2)*(y-2)) / 0.1) }
	one, _ := New[float64](97, 53, 0.1, Options{PML: 8, Workers: 1})
	four, _ := New[float64](97, 53, 0.1, Options{PML: 8, Workers: 4})
	single, _ := New[float32](97, 53, 0.1, Options{PML: 8, Workers: 3})
	for _, g := range []interface{ SetSolid(int, int, bool) }{one, four, single} {
		for j := 10; j < 30; j++ {
			g.SetSolid(50, j, true)
		}
	}
	one.SetInitial(field)
	four.SetInitial(field)
	single.SetInitial(field)
	one.Run(200, nil)
	four.Run(200, nil)
	single.Run(200, nil)
	a, b, c := one.Pressure(nil), four.Pressure(nil), single.Pressure(nil)
	peak, worst := 0.0, 0.0
	for k := range a {
		if a[k] != b[k] {
			t.Fatalf("cell %d: %g with 1 worker, %g with 4", k, a[k], b[k])
		}
		peak = max(peak, math.Abs(a[k]))
		worst = max(worst, math.Abs(a[k]-float64(c[k])))
	}
	if worst > 1e-4*peak {
		t.Errorf("float32 is %.2e of the peak away from float64", worst/peak)
	}
}

func TestOptions(t *testing.T) {
	bad := []struct {
		nx, ny int
		dx     float64
		o      Options
	}{
		{0, 10, 1, Options{}},
		{10, 10, 0, Options{}},
		{10, 10, math.NaN(), Options{}},
		{10, 10, 1, Options{Courant: 0.71}},
		{10, 10, 1, Options{Courant: -1}},
		{10, 10, 1, Options{PML: 5}},
		{10, 10, 1, Options{C: -1}},
		{10, 10, 1, Options{Reflection: 2}},
		{1 << 14, 1 << 14, 1, Options{}},
	}
	for _, b := range bad {
		if _, err := New[float32](b.nx, b.ny, b.dx, b.o); err == nil {
			t.Errorf("New(%d, %d, %g, %+v) was accepted", b.nx, b.ny, b.dx, b.o)
		}
	}
	g, err := New[float32](10, 10, 0.5, Options{Courant: MaxCourant})
	if err != nil {
		t.Fatal(err)
	}
	if i, j, ok := g.Index(4.99, 0.2); !ok || i != 9 || j != 0 {
		t.Errorf("Index(4.99, 0.2) = %d, %d, %v", i, j, ok)
	}
	if _, _, ok := g.Index(5, 1); ok {
		t.Error("Index(5, 1) is outside a 5 m grid")
	}
}

// TestFreeFieldStrip checks that the narrow strip FreeField records in
// behaves like open space: a grid big enough that nothing comes back from
// its edges in time must record the same thing along the same line.
func TestFreeFieldStrip(t *testing.T) {
	const dx, rmax, steps = 0.05, 4.0, 300
	src := Ricker(200, 1.2/200)
	ff, err := FreeField(context.Background(), dx, Options{}, src, rmax, steps)
	if err != nil {
		t.Fatal(err)
	}
	// 300 steps at 0.6·dx/c is 9 m of travel; with the source in the
	// middle of a 16 m square no edge echo reaches 4 m out in that time.
	const n = 320
	g, err := New[float64](n, n, dx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var peak, worst float64
	for k := range steps {
		g.Inject(n/2, n/2, src(g.Time()))
		g.Step()
		for _, d := range []int{20, 80} {
			want := g.P(n/2+d, n/2)
			peak = max(peak, math.Abs(want))
			worst = max(worst, math.Abs(ff.At(float64(d)*dx, k)-want))
		}
	}
	t.Logf("largest difference %.2g of the peak", worst/peak)
	if worst > 1e-3*peak {
		t.Errorf("the strip differs from open space by %.2g of the peak, want under 1e-3", worst/peak)
	}
}
