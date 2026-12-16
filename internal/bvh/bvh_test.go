package bvh

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/not0aag/echo-lab/geom"
)

// soup returns n random triangles of size ~s scattered in a cube of side
// 2·w. Small triangles in a big box resemble a city: lots of empty space.
func soup(rng *rand.Rand, n int, w, s float64) []geom.Triangle {
	tris := make([]geom.Triangle, n)
	for i := range tris {
		c := randIn(rng, w)
		tris[i] = geom.Tri(c.Add(randIn(rng, s)), c.Add(randIn(rng, s)), c.Add(randIn(rng, s)))
	}
	return tris
}

func randIn(rng *rand.Rand, w float64) geom.Vec3 {
	return geom.V((rng.Float64()*2-1)*w, (rng.Float64()*2-1)*w, (rng.Float64()*2-1)*w)
}

func randRay(rng *rand.Rand, w float64) geom.Ray {
	return geom.Ray{Origin: randIn(rng, w*1.2), Dir: randIn(rng, 1), TMax: math.Inf(1)}
}

func TestTreeAgreesWithBruteForce(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		opt  Options
	}{
		{"empty", 0, Options{}},
		{"one", 1, Options{}},
		{"small", 7, Options{}},
		{"sah", 3000, Options{}},
		{"median", 3000, Options{Median: true}},
		{"leaf1", 500, Options{LeafSize: 1}},
		{"bins2", 500, Options{Bins: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(uint64(tc.n), 7))
			tris := soup(rng, tc.n, 50, 2)
			tree, brute := Build(tris, tc.opt), Brute(tris)
			hits := 0
			for range 4000 {
				r := randRay(rng, 50)
				bh, bok := brute.Closest(r)
				th, tok := tree.Closest(r)
				if bok != tok {
					t.Fatalf("ray %v: brute hit=%v tree hit=%v", r, bok, tok)
				}
				if bok {
					hits++
					// Two triangles can share the nearest t (touching
					// soup); compare distance, not identity.
					if math.Abs(bh.T-th.T) > 1e-9*max(1, bh.T) {
						t.Fatalf("ray %v: brute t=%v (prim %d), tree t=%v (prim %d)", r, bh.T, bh.Prim, th.T, th.Prim)
					}
				}
				if brute.Occluded(r) != tree.Occluded(r) {
					t.Fatalf("ray %v: Occluded disagrees", r)
				}
			}
			if tc.n >= 500 && hits < 50 {
				t.Fatalf("only %d hits", hits)
			}
		})
	}
}

func TestCoincidentCentroidsStillSplit(t *testing.T) {
	// 1000 copies of one triangle: no SAH split can separate them, but
	// the builder must still produce a valid tree within the depth limit.
	tri := geom.Tri(geom.V(0, 0, 0), geom.V(1, 0, 0), geom.V(0, 1, 0))
	tris := make([]geom.Triangle, 1000)
	for i := range tris {
		tris[i] = tri
	}
	tree := Build(tris, Options{})
	r := geom.Ray{Origin: geom.V(0.2, 0.2, 1), Dir: geom.V(0, 0, -1), TMax: math.Inf(1)}
	if h, ok := tree.Closest(r); !ok || math.Abs(h.T-1) > 1e-12 {
		t.Fatalf("Closest = %v, %v", h, ok)
	}
}

func TestEveryTriangleIsInExactlyOneLeaf(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	tris := soup(rng, 2000, 30, 1)
	tree := Build(tris, Options{})
	seen := make([]int, len(tris))
	var walk func(i uint32, parent geom.AABB)
	walk = func(i uint32, parent geom.AABB) {
		n := tree.nodes[i]
		box := n.box()
		if parent.Union(box) != parent {
			t.Fatalf("node %d box %v is not inside its parent %v", i, box, parent)
		}
		if n.count > 0 {
			for k := n.first; k < n.first+n.count; k++ {
				seen[tree.ids[k]]++
				if box.Union(tree.tris[k].Bounds()) != box {
					t.Fatalf("triangle %d sticks out of its leaf", tree.ids[k])
				}
			}
			return
		}
		walk(i+1, box)
		walk(n.first, box)
	}
	walk(0, tree.nodes[0].box())
	for id, c := range seen {
		if c != 1 {
			t.Fatalf("triangle %d appears in %d leaves", id, c)
		}
	}
}

func TestQueriesDoNotAllocate(t *testing.T) {
	rng := rand.New(rand.NewPCG(4, 4))
	tree := Build(soup(rng, 1000, 20, 1), Options{})
	r := randRay(rng, 20)
	if n := testing.AllocsPerRun(100, func() { tree.Closest(r) }); n != 0 {
		t.Errorf("Closest allocates %v times per call", n)
	}
	if n := testing.AllocsPerRun(100, func() { tree.Occluded(r) }); n != 0 {
		t.Errorf("Occluded allocates %v times per call", n)
	}
}

// TestNodeHitMatchesAABB checks the written-out slab test in node.hit
// against geom.AABB.Hit, including rays that run along a face of the box
// (0·Inf gives NaN there) and boxes of zero thickness.
func TestNodeHitMatchesAABB(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	pick := func() float32 { return float32(rng.IntN(5) - 2) }
	for range 200000 {
		var n node
		for a := range 3 {
			lo, hi := pick(), pick()
			n.min[a], n.max[a] = min(lo, hi), max(lo, hi)
		}
		// Small integer origins and directions with zeros hit the faces
		// and edges of the box exactly.
		r := geom.Ray{
			Origin: geom.V(float64(pick()), float64(pick()), float64(pick())),
			Dir:    geom.V(float64(pick()), float64(pick()), float64(pick())),
			TMin:   0,
			TMax:   float64(rng.IntN(4)),
		}
		inv := geom.NewInvDir(r)
		for _, tMax := range []float64{r.TMax, math.Inf(1), 0.5} {
			if got, want := n.hit(r, inv, tMax), n.box().Hit(r, inv, tMax); got != want {
				t.Fatalf("node %v ray %+v tMax %v: hit %v, AABB.Hit %v", n, r, tMax, got, want)
			}
		}
	}
}
