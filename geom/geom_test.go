package geom

import (
	"math"
	"math/rand/v2"
	"testing"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func nearVec(a, b Vec3, tol float64) bool { return a.Dist(b) <= tol }

func TestCrossIsPerpendicularAndRightHanded(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 1000 {
		a := randVec(rng, 100)
		b := randVec(rng, 100)
		c := a.Cross(b)
		scale := a.Len() * b.Len()
		if !near(c.Dot(a), 0, 1e-12*scale*a.Len()) || !near(c.Dot(b), 0, 1e-12*scale*b.Len()) {
			t.Fatalf("a×b not perpendicular: a=%v b=%v", a, b)
		}
	}
	if got := V(1, 0, 0).Cross(V(0, 1, 0)); got != V(0, 0, 1) {
		t.Fatalf("x×y = %v, want z", got)
	}
}

func TestUnitRejectsZero(t *testing.T) {
	if _, ok := (Vec3{}).Unit(); ok {
		t.Fatal("zero vector has a direction")
	}
	if _, ok := V(1e-12, 0, 0).Unit(); ok {
		t.Fatal("vector shorter than Eps has a direction")
	}
	u, ok := V(3, 4, 0).Unit()
	if !ok || !nearVec(u, V(0.6, 0.8, 0), 1e-15) {
		t.Fatalf("Unit(3,4,0) = %v, %v", u, ok)
	}
}

func TestIsFiniteDoesNotOverflow(t *testing.T) {
	// Each component is finite but their sum overflows.
	if !V(math.MaxFloat64, math.MaxFloat64, 0).IsFinite() {
		t.Fatal("large finite vector reported as non-finite")
	}
	for _, v := range []Vec3{V(math.NaN(), 0, 0), V(0, math.Inf(1), 0), V(0, 0, math.Inf(-1))} {
		if v.IsFinite() {
			t.Fatalf("%v reported finite", v)
		}
	}
}

func TestReflectKeepsLengthAndFlipsNormalPart(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 1000 {
		d := randVec(rng, 10)
		n, ok := randVec(rng, 1).Unit()
		if !ok {
			continue
		}
		r := Reflect(d, n)
		if !near(r.Len(), d.Len(), 1e-12*d.Len()) {
			t.Fatalf("length changed: %v -> %v", d.Len(), r.Len())
		}
		if !near(r.Dot(n), -d.Dot(n), 1e-12*d.Len()) {
			t.Fatalf("normal component not flipped")
		}
	}
}

func TestMirrorIsAnInvolution(t *testing.T) {
	pl := Plane{N: V(0, 1, 0), D: 5}
	p := V(1, 2, 3)
	m := pl.Mirror(p)
	if m != V(1, 8, 3) {
		t.Fatalf("mirror = %v, want (1,8,3)", m)
	}
	if pl.Mirror(m) != p {
		t.Fatalf("mirroring twice moved the point")
	}
}

func TestTriangleIntersect(t *testing.T) {
	tri := Triangle{V(0, 0, 0), V(1, 0, 0), V(0, 1, 0)}
	down := V(0, 0, -1)
	cases := []struct {
		name  string
		ray   Ray
		hit   bool
		wantT float64
	}{
		{"centre", Ray{V(0.25, 0.25, 1), down, 0, math.Inf(1)}, true, 1},
		{"from below", Ray{V(0.25, 0.25, -2), V(0, 0, 1), 0, math.Inf(1)}, true, 2},
		{"outside", Ray{V(0.8, 0.8, 1), down, 0, math.Inf(1)}, false, 0},
		{"on edge u+v=1", Ray{V(0.5, 0.5, 1), down, 0, math.Inf(1)}, true, 1},
		{"on vertex", Ray{V(0, 0, 1), down, 0, math.Inf(1)}, true, 1},
		{"pointing away", Ray{V(0.25, 0.25, 1), V(0, 0, 1), 0, math.Inf(1)}, false, 0},
		{"parallel in plane", Ray{V(-1, 0.25, 0), V(1, 0, 0), 0, math.Inf(1)}, false, 0},
		{"beyond tMax", Ray{V(0.25, 0.25, 1), down, 0, 0.5}, false, 0},
		{"unnormalised dir", Ray{V(0.25, 0.25, 4), V(0, 0, -2), 0, math.Inf(1)}, true, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := tri.Intersect(c.ray, c.ray.TMax)
			if ok != c.hit {
				t.Fatalf("hit = %v, want %v", ok, c.hit)
			}
			if ok && !near(got, c.wantT, 1e-12) {
				t.Fatalf("t = %v, want %v", got, c.wantT)
			}
		})
	}
}

func TestSegmentSkipsEndpointSurfaces(t *testing.T) {
	// A segment that starts exactly on a wall must not report that wall.
	wall := Triangle{V(0, -5, -5), V(0, 5, -5), V(0, 0, 5)}
	r := Segment(V(0, 0, 0), V(3, 0, 0))
	if _, ok := wall.Intersect(r, r.TMax); ok {
		t.Fatal("segment hit the wall it starts on")
	}
	r = Segment(V(-3, 0, 0), V(3, 0, 0))
	if tt, ok := wall.Intersect(r, r.TMax); !ok || !near(tt, 0.5, 1e-12) {
		t.Fatalf("segment through wall: t=%v ok=%v", tt, ok)
	}
}

func TestAABBHitMatchesClipping(t *testing.T) {
	b := AABB{V(-1, -1, -1), V(1, 1, 1)}
	cases := []struct {
		name string
		r    Ray
		want bool
	}{
		{"through", Ray{V(-5, 0, 0), V(1, 0, 0), 0, math.Inf(1)}, true},
		{"miss", Ray{V(-5, 2, 0), V(1, 0, 0), 0, math.Inf(1)}, false},
		{"start inside", Ray{V(0, 0, 0), V(0, 1, 0), 0, math.Inf(1)}, true},
		{"too short", Ray{V(-5, 0, 0), V(1, 0, 0), 0, 3}, false},
		{"behind", Ray{V(5, 0, 0), V(1, 0, 0), 0, math.Inf(1)}, false},
		// Origin exactly on the slab plane x = 1 with a zero X direction
		// produces 0·Inf = NaN in the slab test.
		{"on slab, parallel", Ray{V(1, 0, -5), V(0, 0, 1), 0, math.Inf(1)}, true},
		{"diagonal", Ray{V(-5, -5, -5), V(1, 1, 1), 0, math.Inf(1)}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := b.Hit(c.r, NewInvDir(c.r), c.r.TMax); got != c.want {
				t.Fatalf("Hit = %v, want %v", got, c.want)
			}
		})
	}
}

func TestTriangleHitImpliesBoxHit(t *testing.T) {
	// The BVH is only correct if a ray that hits a triangle also hits the
	// triangle's box. Check that on random rays and triangles.
	rng := rand.New(rand.NewPCG(5, 6))
	hits := 0
	for range 20000 {
		tri := Triangle{randVec(rng, 5), randVec(rng, 5), randVec(rng, 5)}
		r := Ray{Origin: randVec(rng, 10), Dir: randVec(rng, 1), TMax: math.Inf(1)}
		if _, ok := tri.Intersect(r, r.TMax); ok {
			hits++
			if !tri.Bounds().Hit(r, NewInvDir(r), r.TMax) {
				t.Fatalf("triangle hit but box missed: %v %v", tri, r)
			}
		}
	}
	if hits < 100 {
		t.Fatalf("only %d hits; the test is not exercising anything", hits)
	}
}

func TestDegenerate(t *testing.T) {
	cases := []struct {
		name string
		tri  Triangle
		want bool
	}{
		{"ordinary", Triangle{V(0, 0, 0), V(1, 0, 0), V(0, 1, 0)}, false},
		{"collinear", Triangle{V(0, 0, 0), V(1, 0, 0), V(2, 0, 0)}, true},
		{"point", Triangle{V(1, 1, 1), V(1, 1, 1), V(1, 1, 1)}, true},
		{"sliver", Triangle{V(0, 0, 0), V(100, 0, 0), V(50, 1e-9, 0)}, true},
		{"small but fine", Triangle{V(0, 0, 0), V(1e-3, 0, 0), V(0, 1e-3, 0)}, false},
	}
	for _, c := range cases {
		if got := c.tri.Degenerate(); got != c.want {
			t.Errorf("%s: Degenerate = %v, want %v", c.name, got, c.want)
		}
	}
}

func randVec(rng *rand.Rand, s float64) Vec3 {
	return V((rng.Float64()*2-1)*s, (rng.Float64()*2-1)*s, (rng.Float64()*2-1)*s)
}

func FuzzTriangleIntersect(f *testing.F) {
	f.Add(0.25, 0.25, 1.0, 0.0, 0.0, -1.0)
	f.Add(0.0, 0.0, 0.0, 1.0, 0.0, 0.0)
	f.Fuzz(func(t *testing.T, ox, oy, oz, dx, dy, dz float64) {
		tri := Triangle{V(0, 0, 0), V(1, 0, 0), V(0, 1, 0)}
		r := Ray{Origin: V(ox, oy, oz), Dir: V(dx, dy, dz), TMax: math.Inf(1)}
		tt, ok := tri.Intersect(r, r.TMax)
		if !ok {
			return
		}
		if math.IsNaN(tt) || tt < 0 {
			t.Fatalf("bad t %v", tt)
		}
		p := r.At(tt)
		if !p.IsFinite() {
			return // huge inputs; nothing to check
		}
		scale := max(1, r.Origin.Len())
		if math.Abs(p.Z) > 1e-9*scale {
			t.Fatalf("hit point %v is off the plane z=0", p)
		}
	})
}
