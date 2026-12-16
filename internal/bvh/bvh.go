// Package bvh answers ray queries against a triangle soup: which triangle
// does this ray hit first, and does anything block this segment at all.
//
// The tree is built top-down with the surface area heuristic over binned
// centroids, then stored as one flat slice of 32-byte nodes in depth-first
// order. A node's left child always sits right after it, so only the right
// child's index is stored, and traversal walks the slice with a small fixed
// stack instead of recursion or pointers. Triangles are copied into leaf
// order so a leaf's triangles are contiguous in memory.
//
// Brute answers the same queries by testing every triangle. It exists to
// check the tree and to measure where the tree starts paying for itself.
package bvh

import (
	"math"

	"github.com/not0aag/echo-lab/geom"
)

// Hit is the nearest intersection along a ray.
type Hit struct {
	T    float64 // ray parameter
	Prim int     // index of the triangle in the slice passed to Build
}

// node is 32 bytes so two fit in a cache line. Bounds are float32: they
// only steer traversal, and rounding them outward keeps them conservative.
// Triangles themselves stay float64 for the exact tests.
type node struct {
	min, max [3]float32
	// Leaf: first triangle index and count > 0.
	// Interior: count == 0 and first is the right child's node index.
	first uint32
	count uint32
}

// BVH is immutable after Build and safe for concurrent queries.
type BVH struct {
	nodes []node
	tris  []geom.Triangle // in leaf order
	ids   []int32         // ids[i] is the original index of tris[i]
}

// Stats counts the work one query did.
type Stats struct {
	Nodes, Tests int
}

// Closest returns the nearest triangle r hits in [r.TMin, r.TMax].
func (b *BVH) Closest(r geom.Ray) (Hit, bool) {
	return b.closest(r, nil)
}

// ClosestStats is Closest that also reports how many nodes and triangles
// it looked at.
func (b *BVH) ClosestStats(r geom.Ray) (Hit, bool, Stats) {
	var s Stats
	h, ok := b.closest(r, &s)
	return h, ok, s
}

// maxDepth bounds the traversal stack. Build stops splitting at this depth,
// so the stack can live in a fixed array on the goroutine's stack and a
// query never allocates.
const maxDepth = 64

func (b *BVH) closest(r geom.Ray, st *Stats) (Hit, bool) {
	if len(b.nodes) == 0 {
		return Hit{}, false
	}
	inv := geom.NewInvDir(r)
	best := Hit{T: r.TMax, Prim: -1}
	var stack [maxDepth]uint32
	sp := 0
	i := uint32(0)
	for {
		n := &b.nodes[i]
		if st != nil {
			st.Nodes++
		}
		if n.hit(r, inv, best.T) {
			if n.count > 0 {
				for k := n.first; k < n.first+n.count; k++ {
					if st != nil {
						st.Tests++
					}
					if t, ok := b.tris[k].Intersect(r, best.T); ok {
						best = Hit{T: t, Prim: int(b.ids[k])}
					}
				}
			} else {
				// Visit the child nearer along the ray first so best.T
				// shrinks early and prunes the far child more often.
				near, far := i+1, n.first
				if b.nodes[near].entry(r, inv) > b.nodes[far].entry(r, inv) {
					near, far = far, near
				}
				stack[sp] = far
				sp++
				i = near
				continue
			}
		}
		if sp == 0 {
			break
		}
		sp--
		i = stack[sp]
	}
	return best, best.Prim >= 0
}

// Occluded reports whether any triangle lies on r within [r.TMin, r.TMax].
// It stops at the first hit, which makes it the cheap query: visibility
// checks along acoustic paths only need a yes or no.
func (b *BVH) Occluded(r geom.Ray) bool {
	if len(b.nodes) == 0 {
		return false
	}
	inv := geom.NewInvDir(r)
	var stack [maxDepth]uint32
	sp := 0
	i := uint32(0)
	for {
		n := &b.nodes[i]
		if n.hit(r, inv, r.TMax) {
			if n.count > 0 {
				for k := n.first; k < n.first+n.count; k++ {
					if _, ok := b.tris[k].Intersect(r, r.TMax); ok {
						return true
					}
				}
			} else {
				stack[sp] = n.first
				sp++
				i++
				continue
			}
		}
		if sp == 0 {
			return false
		}
		sp--
		i = stack[sp]
	}
}

func (n *node) box() geom.AABB {
	return geom.AABB{
		Min: geom.V(float64(n.min[0]), float64(n.min[1]), float64(n.min[2])),
		Max: geom.V(float64(n.max[0]), float64(n.max[1]), float64(n.max[2])),
	}
}

// hit is geom.AABB.Hit on the node's float32 bounds, written out so the
// box is never widened into an AABB value first. Traversal calls it more
// than anything else; the arithmetic and the NaN rule are the same.
func (n *node) hit(r geom.Ray, inv geom.InvDir, tMax float64) bool {
	t0, t1 := r.TMin, tMax
	near, far := n.min[0], n.max[0]
	if inv.Sign[0] != 0 {
		near, far = far, near
	}
	lo := (float64(near) - r.Origin.X) * inv.Inv.X
	hi := (float64(far) - r.Origin.X) * inv.Inv.X
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	near, far = n.min[1], n.max[1]
	if inv.Sign[1] != 0 {
		near, far = far, near
	}
	lo = (float64(near) - r.Origin.Y) * inv.Inv.Y
	hi = (float64(far) - r.Origin.Y) * inv.Inv.Y
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	near, far = n.min[2], n.max[2]
	if inv.Sign[2] != 0 {
		near, far = far, near
	}
	lo = (float64(near) - r.Origin.Z) * inv.Inv.Z
	hi = (float64(far) - r.Origin.Z) * inv.Inv.Z
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	return t0 <= t1
}

// entry is the ray parameter where r enters the node's box, or +Inf if it
// misses. Only used to order children, so it need not be exact.
func (n *node) entry(r geom.Ray, inv geom.InvDir) float64 {
	b := n.box()
	t0 := r.TMin
	for a := range 3 {
		o, d := r.Origin.Axis(a), inv.Inv.Axis(a)
		lo := (b.Min.Axis(a) - o) * d
		hi := (b.Max.Axis(a) - o) * d
		if lo > hi {
			lo, hi = hi, lo
		}
		if lo > t0 {
			t0 = lo
		}
		if hi < t0 {
			return math.Inf(1)
		}
	}
	return t0
}

// Len returns the number of triangles.
func (b *BVH) Len() int { return len(b.tris) }

// NodeCount returns the number of nodes, for memory reports.
func (b *BVH) NodeCount() int { return len(b.nodes) }

// Bytes is the memory held by the tree's own slices.
func (b *BVH) Bytes() int {
	return cap(b.nodes)*32 + cap(b.tris)*72 + cap(b.ids)*4
}

// Bounds returns the box around every triangle.
func (b *BVH) Bounds() geom.AABB {
	if len(b.nodes) == 0 {
		return geom.EmptyAABB()
	}
	return b.nodes[0].box()
}
