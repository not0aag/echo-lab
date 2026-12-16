package acoustics

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// Kurze and Anderson's fit to Maekawa's measurements on a thin screen in
// free field, 5 + 20 lg(√(2πN) / tanh √(2πN)) with N the Fresnel number.
// The ISO formula with C2 = 40 is the free-field form, so the two should
// agree closely; they come from different authors and different fits.
func kurzeAnderson(n float64) float64 {
	x := math.Sqrt(2 * math.Pi * n)
	return 5 + 20*math.Log10(x/math.Tanh(x))
}

func TestIsoMatchesKurzeAndersonOnAThinScreen(t *testing.T) {
	const lambda = 0.343
	for _, n := range []float64{0.1, 0.3, 1, 3, 10, 20} {
		z := n * lambda / 2
		got := isoDz(z, lambda, 0, 40)
		want := min(kurzeAnderson(n), capSingleDB)
		if math.Abs(got-want) > 1 {
			t.Errorf("N = %v: ISO %.2f dB, Kurze-Anderson %.2f dB", n, got, want)
		}
	}
}

func TestIsoCapsAndLimits(t *testing.T) {
	if d := isoDz(0, 1, 0, 20); math.Abs(d-10*math.Log10(3)) > 1e-12 {
		t.Errorf("grazing: %v dB, want 10 lg 3", d)
	}
	if d := isoDz(1e6, 0.01, 0, 20); d != capSingleDB {
		t.Errorf("single edge not capped: %v", d)
	}
	if d := isoDz(1e6, 0.01, 5, 20); d != capDoubleDB {
		t.Errorf("double edge not capped: %v", d)
	}
	// Far-apart edges at a short wavelength act like two screens (C3 → 3);
	// edges close together act like one (C3 → 1).
	far := isoDz(0.1, 0.1, 1e6, 20)
	near := isoDz(0.1, 0.1, 1e-6, 20)
	one := isoDz(0.1, 0.1, 0, 20)
	if math.Abs(near-one) > 1e-6 || !(far > near) {
		t.Errorf("C3: far %v, near %v, single %v", far, near, one)
	}
}

// Keller's law: at a diffraction point the incoming and outgoing rays make
// the same angle with the edge.
func kellerResidual(x, p, y, a, b geom.Vec3) float64 {
	u, _ := b.Sub(a).Unit()
	in, _ := p.Sub(x).Unit()
	out, _ := y.Sub(p).Unit()
	return math.Abs(in.Dot(u) - out.Dot(u))
}

func TestEdgePointObeysKellersLaw(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	rnd := func() geom.Vec3 { return geom.V(r.Float64()*20-10, r.Float64()*20-10, r.Float64()*20-10) }
	for range 1000 {
		x, y, a, b := rnd(), rnd(), rnd(), rnd()
		u, _ := b.Sub(a).Unit()
		p := a.Add(u.Scale(edgePoint(x, y, a, u)))
		if res := kellerResidual(x, p, y, a, b); res > 1e-9 {
			t.Fatalf("residual %g", res)
		}
		// And it is the shortest: moving along the edge either way is longer.
		f := func(q geom.Vec3) float64 { return x.Dist(q) + q.Dist(y) }
		for _, h := range []float64{-1e-3, 1e-3} {
			if f(p.Add(u.Scale(h))) < f(p)-1e-12 {
				t.Fatalf("not a minimum")
			}
		}
	}
}

func longWall(id string, x, top float64) scene.Object {
	return scene.Object{ID: id, Kind: scene.Wall, Material: "rigid", Polygon: []geom.Vec3{
		{X: x, Y: -500, Z: 0}, {X: x, Y: 500, Z: 0}, {X: x, Y: 500, Z: top}, {X: x, Y: -500, Z: top}}}
}

func findEdges(ps []Path, edges ...int) *Path {
	for i := range ps {
		if slices.Equal(ps[i].Edges, edges) {
			return &ps[i]
		}
	}
	return nil
}

func edgeIndex(t *testing.T, m *scene.Model, obj, label string) int {
	t.Helper()
	for i, e := range m.Edges {
		if e.Object == obj && e.Label == label {
			return i
		}
	}
	t.Fatalf("no edge %s %s", obj, label)
	return -1
}

// Over a long thin wall the path goes straight over the top, and its
// extra length and level are known in closed form.
func TestOverAThinWall(t *testing.T) {
	const H, hs, hr = 3.0, 1.2, 1.5
	src, rcv := geom.V(0, 0, hs), geom.V(25, 0, hr)
	m := compile(t, longWall("w", 10, H))
	s := solver(t, m, nil)
	ps := s.Paths(s.Candidates(src), rcv)
	top := edgeIndex(t, m, "w", "top 3-4")
	p := findEdges(ps, top)
	if p == nil {
		t.Fatalf("no path over the top in %d paths", len(ps))
	}
	l := math.Hypot(10, H-hs) + math.Hypot(15, H-hr)
	d := src.Dist(rcv)
	if math.Abs(p.Length-l) > 1e-9 || p.Points[1].Dist(geom.V(10, 0, H)) > 1e-9 {
		t.Fatalf("over the top: length %v at %v, want %v at (10, 0, %v)", p.Length, p.Points[1], l, H)
	}
	free := s.spread(d)
	for b, f := range band.Centers {
		want := 10*math.Log10(free[b]) - isoDz(l-d, s.c/f, 0, isoC2)
		if got := p.Level()[b]; math.Abs(got-want) > 1e-9 {
			t.Errorf("%v Hz: %.3f dB, want %.3f", f, got, want)
		}
	}
	// Higher frequencies are screened more.
	lv := p.Level()
	for b := 1; b < band.N; b++ {
		if lv[b] > lv[b-1]+1e-12 {
			t.Errorf("band %d louder than band %d behind a screen", b, b-1)
		}
	}
	// The wall's ends are 500 m away and the edge it stands on is not an
	// edge, so nothing else of comparable level arrives.
	for _, q := range ps {
		if q.Length < 200 && !slices.Equal(q.Edges, []int{top}) {
			t.Errorf("unexpected short path %v via %v", q.Length, q.Edges)
		}
	}
}

// Behind a block, sound goes over the roof (two edges) and round each side
// (two corners each), and nowhere through it.
func TestRoundABuilding(t *testing.T) {
	src, rcv := geom.V(0, 0, 1.5), geom.V(30, 0, 1.5)
	m := compile(t, box("b", "brickwork", 10, -20, 20, 20, 15))
	s := solver(t, m, nil)
	ps := s.Paths(s.Candidates(src), rcv)
	if len(ps) != 3 {
		for _, p := range ps {
			t.Log(p.Edges, p.Points)
		}
		t.Fatalf("%d paths, want over the roof and round both sides", len(ps))
	}
	roof := findEdges(ps, edgeIndex(t, m, "b", "roof 4-1"), edgeIndex(t, m, "b", "roof 2-3"))
	left := findEdges(ps, edgeIndex(t, m, "b", "corner 1"), edgeIndex(t, m, "b", "corner 2"))
	right := findEdges(ps, edgeIndex(t, m, "b", "corner 4"), edgeIndex(t, m, "b", "corner 3"))
	if roof == nil || left == nil || right == nil {
		t.Fatalf("missing one of roof %v, left %v, right %v", roof != nil, left != nil, right != nil)
	}
	if want := 2*math.Hypot(10, 13.5) + 10; math.Abs(roof.Length-want) > 1e-9 {
		t.Errorf("over the roof: %v, want %v", roof.Length, want)
	}
	if want := 2*math.Hypot(10, 20) + 10; math.Abs(left.Length-want) > 1e-6 {
		t.Errorf("round the side: %v, want %v", left.Length, want)
	}
	if left.Length != right.Length || left.Gain != right.Gain {
		t.Errorf("the two sides differ: %v %v", left, right)
	}
	for _, p := range ps {
		for k := 1; k+1 < len(p.Points); k++ {
			e := m.Edges[p.Edges[k-1]]
			if r := kellerResidual(p.Points[k-1], p.Points[k], p.Points[k+1], e.A, e.B); r > 1e-7 {
				t.Errorf("path %v breaks Keller's law at edge %d by %g", p.Edges, k, r)
			}
		}
	}
}

func TestDiffractionOnlyInShadow(t *testing.T) {
	// A wall off to the side does not block the line, so it adds nothing.
	m := compile(t, scene.Object{ID: "w", Kind: scene.Wall, Material: "wood", Polygon: []geom.Vec3{
		{X: 5, Y: 5, Z: 0}, {X: 15, Y: 5, Z: 0}, {X: 15, Y: 5, Z: 3}, {X: 5, Y: 5, Z: 3}}})
	s := solver(t, m, nil)
	ps := s.Paths(s.Candidates(geom.V(0, 0, 1.5)), geom.V(20, 0, 1.5))
	for _, p := range ps {
		if p.Diffractions() > 0 {
			t.Errorf("diffracted path %v with a clear line of sight", p.Edges)
		}
	}
}

func TestDiffractionIsReciprocal(t *testing.T) {
	m := compile(t, box("b", "brickwork", 10, -20, 20, 20, 15), longWall("w", 28, 4),
		box("c", "concrete", 32, -5, 40, 9, 25))
	s := solver(t, m, nil)
	a, b := geom.V(0, 3, 1.5), geom.V(45, -2, 2)
	key := func(ps []Path) []float64 {
		var out []float64
		for _, p := range ps {
			if p.Diffractions() > 0 {
				out = append(out, math.Round(p.Length*1e6)/1e6, math.Round(p.Level()[4]*1e6)/1e6)
			}
		}
		slices.Sort(out)
		return out
	}
	ab := key(s.Paths(s.Candidates(a), b))
	ba := key(s.Paths(s.Candidates(b), a))
	if !slices.Equal(ab, ba) {
		t.Errorf("a→b %v\nb→a %v", ab, ba)
	}
}

func TestSolidInside(t *testing.T) {
	sol := scene.Solid{Ring: [][2]float64{{0, 0}, {10, 0}, {10, 10}, {0, 10}}, Z0: 0, Z1: 5}
	for _, c := range []struct {
		p  geom.Vec3
		in bool
	}{
		{geom.V(5, 5, 2), true},
		{geom.V(5, 5, 5), false},  // on the roof
		{geom.V(10, 5, 2), false}, // on a wall
		{geom.V(11, 5, 2), false},
		{geom.V(5, 5, -1), false},
	} {
		if got := sol.Inside(c.p, 1e-6); got != c.in {
			t.Errorf("%v: inside %v, want %v", c.p, got, c.in)
		}
	}
}

func TestNoPathAlongAThinWall(t *testing.T) {
	// A short barrier: sound can go over it or round either end, but not
	// round one end and back round the other, which would run along the
	// wall's own face.
	m := compile(t, scene.Object{ID: "w", Kind: scene.Wall, Material: "wood", Polygon: []geom.Vec3{
		{X: 10, Y: -4, Z: 0}, {X: 10, Y: 4, Z: 0}, {X: 10, Y: 4, Z: 3}, {X: 10, Y: -4, Z: 3}}})
	s := solver(t, m, nil)
	ps := s.Paths(s.Candidates(geom.V(0, 0, 1.5)), geom.V(20, 0, 1.5))
	if len(ps) != 3 {
		for _, p := range ps {
			t.Log(p.Edges)
		}
		t.Fatalf("%d paths, want over the top and round each end", len(ps))
	}
	for _, p := range ps {
		if p.Diffractions() != 1 {
			t.Errorf("path %v bends round %d edges", p.Edges, p.Diffractions())
		}
	}
}

// Raise the listener through the edge of the wall's shadow: the level must
// not jump where the line of sight is cut.
func TestNoJumpAtTheShadowBoundary(t *testing.T) {
	const H = 3.0
	src := geom.V(0, 0, 1)
	m := compile(t, longWall("w", 10, H))
	s := solver(t, m, nil)
	c := s.Candidates(src)
	// The line from src over the top reaches x = 20 at z = 1 + 2·(H−1).
	zEdge := 1 + 2*(H-1)
	total := func(z float64) band.Values {
		var g band.Values
		for _, p := range s.Paths(c, geom.V(20, 0, z)) {
			if p.Order() == 0 { // direct or diffracted, not the reflection off the wall
				g = g.Add(p.Gain)
			}
		}
		return g
	}
	below, above := total(zEdge-1e-6), total(zEdge+1e-6)
	for b := range band.N {
		jump := 10 * math.Log10(above[b]/below[b])
		if math.Abs(jump) > 0.01 {
			t.Errorf("band %d jumps %.3f dB across the shadow edge", b, jump)
		}
	}
	// Well clear of the edge the direct path is untouched. (Only a few metres
	// clear, the 63 Hz band still loses about a decibel: its Fresnel zone is
	// wider than the gap. That is the ISO formula working, not a leak.)
	far := total(zEdge + 25)
	free := s.spread(src.Dist(geom.V(20, 0, zEdge+25)))
	if far != free {
		t.Errorf("clear line still screened: %v vs %v", far, free)
	}
}
