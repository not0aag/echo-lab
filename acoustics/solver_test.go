package acoustics

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

func compile(t testing.TB, objs ...scene.Object) *scene.Model {
	t.Helper()
	m, diags := scene.Compile(&scene.Scene{Objects: objs})
	for _, d := range diags {
		if d.Severity == scene.Error {
			t.Fatal(d)
		}
	}
	return m
}

func solver(t testing.TB, m *scene.Model, mod func(*Options)) *Solver {
	t.Helper()
	o := DefaultOptions()
	if mod != nil {
		mod(&o)
	}
	s, err := NewSolver(m, o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ground(mat string, half float64) scene.Object {
	return scene.Object{ID: "ground", Kind: scene.Ground, Material: mat,
		Footprint: [][2]float64{{-half, -half}, {half, -half}, {half, half}, {-half, half}}}
}

// wallX is a wall in the plane x = x0, spanning y and z by ±half.
func wallX(id, mat string, x0, half float64) scene.Object {
	return scene.Object{ID: id, Kind: scene.Wall, Material: mat, Polygon: []geom.Vec3{
		{X: x0, Y: -half, Z: -half}, {X: x0, Y: half, Z: -half},
		{X: x0, Y: half, Z: half}, {X: x0, Y: -half, Z: half}}}
}

func box(id, mat string, x0, y0, x1, y1, h float64) scene.Object {
	return scene.Object{ID: id, Kind: scene.Building, Material: mat, Height: h,
		Footprint: [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}}
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol*max(1, math.Abs(b)) }

func TestFreeFieldInverseSquare(t *testing.T) {
	s := solver(t, compile(t), nil)
	src := geom.V(0, 0, 0)
	c := s.Candidates(src)
	at := func(d float64) Path {
		ps := s.Paths(c, geom.V(d, 0, 0))
		if len(ps) != 1 || ps[0].Order() != 0 {
			t.Fatalf("free field at %v m: %d paths", d, len(ps))
		}
		return ps[0]
	}
	p1, p2 := at(10), at(20)
	if !near(p1.Delay, 10/s.SpeedOfSound(), 1e-12) {
		t.Errorf("delay %v", p1.Delay)
	}
	air := StandardAtmosphere().BandAbsorptionDB()
	for b := range band.N {
		// Doubling the distance costs 6.02 dB of spreading plus the air
		// over the extra 10 m.
		drop := 10 * math.Log10(p1.Gain[b]/p2.Gain[b])
		want := 20*math.Log10(2) + air[b]*10
		if !near(drop, want, 1e-9) {
			t.Errorf("band %v Hz: drop %.6f dB, want %.6f", band.Centers[b], drop, want)
		}
	}
	// Inside MinDistance the level stops rising.
	if g := at(0.01).Gain[0]; !near(g, 1/(0.1*0.1), 1e-6) {
		t.Errorf("gain at 1 cm = %v", g)
	}
}

func TestGroundReflectionMatchesImage(t *testing.T) {
	s := solver(t, compile(t, ground("rigid", 100)), nil)
	src, rcv := geom.V(0, 0, 2), geom.V(10, 0, 1.5)
	ps := s.Paths(s.Candidates(src), rcv)
	if len(ps) != 2 {
		t.Fatalf("want direct + ground reflection, got %d paths", len(ps))
	}
	r := ps[1]
	want := math.Hypot(10, 3.5) // from the image at z = −2
	if !near(r.Length, want, 1e-12) {
		t.Errorf("length %v, want %v", r.Length, want)
	}
	// The reflection point divides the horizontal run in the ratio of
	// the heights: x = 10·2/3.5.
	if p := r.Points[1]; !near(p.X, 10*2/3.5, 1e-9) || math.Abs(p.Z) > 1e-12 {
		t.Errorf("reflection point %v", p)
	}
	// A rigid ground reflects everything, so the reflected path is
	// weaker than the direct one only by its extra length.
	d := ps[0]
	for b := range band.N {
		ratio := r.Gain[b] / d.Gain[b]
		air := StandardAtmosphere().BandAbsorptionDB()[b]
		want := (d.Length * d.Length) / (r.Length * r.Length) * math.Pow(10, -air*(r.Length-d.Length)/10)
		if !near(ratio, want, 1e-9) {
			t.Errorf("band %d: reflected/direct %v, want %v", b, ratio, want)
		}
	}
}

func TestMaterialSetsReflectedEnergy(t *testing.T) {
	src, rcv := geom.V(0, 0, 2), geom.V(10, 0, 1.5)
	gain := func(mat string) []Path {
		s := solver(t, compile(t, ground(mat, 100)), nil)
		return s.Paths(s.Candidates(src), rcv)
	}
	if ps := gain("anechoic"); len(ps) != 1 {
		t.Errorf("anechoic ground: %d paths, want only the direct one", len(ps))
	}
	rigid, glass := gain("rigid"), gain("glass")
	a := scene.Presets["glass"].Absorption
	for b := range band.N {
		if !near(glass[1].Gain[b], rigid[1].Gain[b]*(1-a[b]), 1e-12) {
			t.Errorf("band %d: glass %v, rigid %v, α %v", b, glass[1].Gain[b], rigid[1].Gain[b], a[b])
		}
	}
}

func TestReflectionMustLandOnTheSurface(t *testing.T) {
	// A 2 m wide wall at x = 5. Source and listener 1 m in front of it
	// and 10 m apart along it: the mirror point is at y = 0, on the wall.
	// Move them sideways and the mirror point falls off its edge.
	m := compile(t, wallX("w", "rigid", 5, 1))
	s := solver(t, m, func(o *Options) { o.Search = Exhaustive })
	count := func(y float64) int {
		ps := s.Paths(s.Candidates(geom.V(4, y-5, 0)), geom.V(4, y+5, 0))
		return len(ps)
	}
	if n := count(0); n != 2 {
		t.Errorf("centred: %d paths, want 2", n)
	}
	if n := count(1.5); n != 1 {
		t.Errorf("off the edge: %d paths, want 1", n)
	}
}

func TestBuildingBlocksAndDisablingRestores(t *testing.T) {
	src, rcv := geom.V(0, 0, 1.5), geom.V(30, 0, 1.5)
	objs := []scene.Object{box("b", "brickwork", 10, -20, 20, 20, 15)}
	noDiffraction := func(o *Options) { o.MaxDiffraction = 0 }
	s := solver(t, compile(t, objs...), noDiffraction)
	if ps := s.Paths(s.Candidates(src), rcv); len(ps) != 0 {
		t.Errorf("behind a long building: %d paths, want 0 without diffraction", len(ps))
	}
	objs[0].Disabled = true
	s = solver(t, compile(t, objs...), noDiffraction)
	if ps := s.Paths(s.Candidates(src), rcv); len(ps) != 1 {
		t.Errorf("building disabled: %d paths, want the direct one", len(ps))
	}
}

// Two parallel walls at x = 0 and x = W. The image sources of a source at
// xs sit at 2mW + xs (order 2|m|) and 2mW − xs (order |2m − 1|), which
// gives every path length in closed form.
func TestParallelWallsMatchClosedForm(t *testing.T) {
	const W, xs, xr, maxOrder = 7.0, 2.0, 5.5, 5
	m := compile(t, wallX("a", "rigid", 0, 1000), wallX("b", "rigid", W, 1000))
	s := solver(t, m, func(o *Options) {
		o.Search = Exhaustive
		o.MaxOrder = maxOrder
		o.MaxLength = 1000
	})
	ps := s.Paths(s.Candidates(geom.V(xs, 0, 0)), geom.V(xr, 0, 0))

	type key struct {
		order int
		l     float64
	}
	var want []key
	for mm := -maxOrder; mm <= maxOrder; mm++ {
		if o := 2 * abs(mm); o <= maxOrder {
			want = append(want, key{o, math.Abs(2*float64(mm)*W + xs - xr)})
		}
		if o := abs(2*mm - 1); o <= maxOrder {
			want = append(want, key{o, math.Abs(2*float64(mm)*W - xs - xr)})
		}
	}
	var got []key
	for _, p := range ps {
		got = append(got, key{p.Order(), p.Length})
	}
	sortKeys := func(k []key) {
		slices.SortFunc(k, func(a, b key) int {
			if a.l != b.l {
				if a.l < b.l {
					return -1
				}
				return 1
			}
			return a.order - b.order
		})
	}
	sortKeys(want)
	sortKeys(got)
	if len(got) != len(want) {
		t.Fatalf("%d paths, closed form has %d", len(got), len(want))
	}
	for i := range want {
		if got[i].order != want[i].order || !near(got[i].l, want[i].l, 1e-12) {
			t.Errorf("path %d: order %d length %v, want order %d length %v", i, got[i].order, got[i].l, want[i].order, want[i].l)
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// street is a small canyon: ground, two buildings facing each other and
// one across the end.
func street(t testing.TB) *scene.Model {
	return compile(t,
		ground("pavement", 80),
		box("north", "brickwork", -40, 8, 30, 20, 18),
		box("south", "glass", -40, -20, 10, -8, 24),
		box("end", "concrete", 35, -20, 50, 20, 12),
	)
}

func pathKey(p Path) string {
	b := make([]byte, 0, 8*len(p.Surfaces))
	for _, s := range p.Surfaces {
		b = append(b, byte(s), byte(s>>8), ',')
	}
	return string(b)
}

func TestReciprocity(t *testing.T) {
	s := solver(t, street(t), func(o *Options) { o.Search = Exhaustive; o.MaxOrder = 3 })
	a, b := geom.V(-20, 2, 1.5), geom.V(25, -4, 6)
	fwd := s.Paths(s.Candidates(a), b)
	back := s.Paths(s.Candidates(b), a)
	if len(fwd) != len(back) || len(fwd) < 5 {
		t.Fatalf("%d paths forward, %d back", len(fwd), len(back))
	}
	byKey := map[string]Path{}
	for _, p := range back {
		r := slices.Clone(p.Surfaces)
		slices.Reverse(r)
		byKey[pathKey(Path{Surfaces: r})] = p
	}
	for _, p := range fwd {
		q, ok := byKey[pathKey(p)]
		if !ok {
			t.Errorf("path via %v has no reverse", p.Surfaces)
			continue
		}
		if !near(p.Length, q.Length, 1e-9) {
			t.Errorf("via %v: %v forward, %v back", p.Surfaces, p.Length, q.Length)
		}
		for i := range band.N {
			if !near(p.Gain[i], q.Gain[i], 1e-9) {
				t.Errorf("via %v band %d: gain %v forward, %v back", p.Surfaces, i, p.Gain[i], q.Gain[i])
			}
		}
	}
}

func TestEveryPathIsGeometricallyValid(t *testing.T) {
	m := street(t)
	s := solver(t, m, func(o *Options) { o.Search = Exhaustive; o.MaxOrder = 3 })
	src := geom.V(-10, 0, 2)
	c := s.Candidates(src)
	for _, rcv := range []geom.Vec3{{X: 20, Y: 3, Z: 1.5}, {X: -30, Y: -5, Z: 10}, {X: 0, Y: 0, Z: 30}} {
		for _, p := range s.Paths(c, rcv) {
			for k, sf := range p.Surfaces {
				in, out := p.Points[k], p.Points[k+2]
				q := p.Points[k+1]
				pl := m.Surfaces[sf].Plane
				if math.Abs(pl.Dist(q)) > 1e-9 {
					t.Errorf("reflection point %v is %v m off its plane", q, pl.Dist(q))
				}
				// Angle of incidence equals angle of reflection.
				di, _ := q.Sub(in).Unit()
				do, _ := out.Sub(q).Unit()
				if r := geom.Reflect(di, pl.N); r.Sub(do).Len() > 1e-9 {
					t.Errorf("via %v: reflection %d is not specular", p.Surfaces, k)
				}
			}
			var l float64
			for k := range len(p.Points) - 1 {
				l += p.Points[k].Dist(p.Points[k+1])
			}
			if !near(l, p.Length, 1e-9) {
				t.Errorf("via %v: points add up to %v, length says %v", p.Surfaces, l, p.Length)
			}
		}
	}
}

// The guided search can only find a subset of what the exhaustive one
// does. This measures how much of it, on a street with a grid of
// listeners, and fails if a guided path is not also an exhaustive one.
func TestGuidedIsSubsetOfExhaustive(t *testing.T) {
	m := street(t)
	ex := solver(t, m, func(o *Options) { o.Search = Exhaustive })
	gd := solver(t, m, func(o *Options) { o.Rays = 50000 })
	src := geom.V(-15, 0, 1.5)
	ce, cg := ex.Candidates(src), gd.Candidates(src)
	var total, found int
	for x := -30.0; x <= 30; x += 6 {
		for y := -6.0; y <= 6; y += 3 {
			rcv := geom.V(x, y, 1.5)
			want := map[string]bool{}
			for _, p := range ex.Paths(ce, rcv) {
				want[pathKey(p)] = true
			}
			for _, p := range gd.Paths(cg, rcv) {
				if !want[pathKey(p)] {
					t.Errorf("guided path via %v at %v is not in the exhaustive set", p.Surfaces, rcv)
				}
				found++
			}
			total += len(want)
		}
	}
	recall := float64(found) / float64(total)
	t.Logf("guided search found %d of %d paths (%.1f %%) with %d candidates against %d", found, total, 100*recall, cg.Len(), ce.Len())
	if recall < 0.95 {
		t.Errorf("recall %.3f is below 0.95", recall)
	}
}

func TestOptionsValidate(t *testing.T) {
	bad := []func(*Options){
		func(o *Options) { o.MaxOrder = -1 },
		func(o *Options) { o.MaxOrder = 9 },
		func(o *Options) { o.MaxLength = 0 },
		func(o *Options) { o.MaxLength = math.Inf(1) },
		func(o *Options) { o.MinDistance = 0 },
		func(o *Options) { o.Rays = 0 },
		func(o *Options) { o.Rays = MaxRays + 1 },
		func(o *Options) { o.Search = 7 },
		func(o *Options) { o.Atmosphere.RelativeHumidity = 0 },
	}
	for i, f := range bad {
		o := DefaultOptions()
		f(&o)
		if _, err := NewSolver(compile(t), o); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	if _, err := NewSolver(nil, DefaultOptions()); err != ErrNoModel {
		t.Errorf("nil model: %v", err)
	}
}

func TestCandidatesStop(t *testing.T) {
	m := compile(t,
		box("north", "brickwork", -40, 8, 30, 20, 18),
		box("south", "glass", -40, -20, 10, -8, 24),
		box("end", "concrete", 35, -20, 50, 20, 12))
	src := geom.V(-20, 0, 1.5)
	for _, search := range []Search{Guided, Exhaustive} {
		s := solver(t, m, func(o *Options) { o.Search = search; o.MaxOrder = 3 })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := s.CandidatesContext(ctx, src); !errors.Is(err, context.Canceled) {
			t.Errorf("%v, cancelled: got %v", search, err)
		}
		all, err := s.candidates(context.Background(), src, math.MaxInt)
		if err != nil {
			t.Fatal(err)
		}
		if all.Len() < 2 {
			t.Fatalf("%v: only %d sequences, too few to test the limit", search, all.Len())
		}
		if _, err := s.candidates(context.Background(), src, all.Len()-1); !errors.Is(err, ErrTooManySequences) {
			t.Errorf("%v, limit one short: got %v", search, err)
		}
		if c, err := s.candidates(context.Background(), src, all.Len()); err != nil || c.Len() != all.Len() {
			t.Errorf("%v, limit exact: %v, %d sequences", search, err, c.Len())
		}
	}
}
