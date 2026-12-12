package bvh

import (
	"math"

	"github.com/not0aag/echo-lab/geom"
)

// Options tune the build. The zero value gives the defaults.
type Options struct {
	// LeafSize is the most triangles a leaf may hold when splitting would
	// not pay off. Default 4.
	LeafSize int
	// Bins is the number of SAH buckets per axis. Default 16.
	Bins int
	// Median switches the split rule from the surface area heuristic to a
	// plain median split on the longest axis. Kept for comparison: the
	// benchmarks show what SAH buys.
	Median bool
}

func (o Options) withDefaults() Options {
	if o.LeafSize <= 0 {
		o.LeafSize = 4
	}
	if o.Bins <= 1 {
		o.Bins = 16
	}
	return o
}

// Costs of the SAH, relative to one triangle test. Traversing a node costs
// about as much as a triangle test once the float32 box is converted, so
// the two are close.
const (
	costTraverse = 1.0
	costTriangle = 1.0
)

// prim is the per-triangle data the builder sorts.
type prim struct {
	box      geom.AABB
	centroid geom.Vec3
	id       int32
}

type builder struct {
	opt   Options
	prims []prim
	nodes []node
	// Scratch for sahSplit, sized once to opt.Bins and reused at every
	// node.
	bins       []bin
	rightArea  []float64
	rightCount []int
}

type bin struct {
	box   geom.AABB
	count int
}

// Build makes a tree over tris. Degenerate triangles are kept: they can
// still block a ray that hits them edge-on, and dropping geometry silently
// is the scene loader's call, not the index's.
func Build(tris []geom.Triangle, opt Options) *BVH {
	opt = opt.withDefaults()
	b := &builder{opt: opt, prims: make([]prim, len(tris))}
	for i, t := range tris {
		b.prims[i] = prim{box: t.Bounds(), centroid: t.Centroid(), id: int32(i)}
	}
	if len(tris) > 0 {
		// A binary tree with leaves of up to LeafSize triangles needs at
		// most 2·n/1 - 1 nodes; reserve a reasonable guess.
		b.nodes = make([]node, 0, 2*len(tris)/max(1, opt.LeafSize-1)+1)
		b.build(0, len(b.prims), 0)
	}
	out := &BVH{
		nodes: b.nodes,
		tris:  make([]geom.Triangle, len(b.prims)),
		ids:   make([]int32, len(b.prims)),
	}
	for i, p := range b.prims {
		out.tris[i] = tris[p.id]
		out.ids[i] = p.id
	}
	return out
}

// build emits the node for prims[lo:hi] and its subtree, returning the
// node's index.
func (b *builder) build(lo, hi, depth int) uint32 {
	idx := uint32(len(b.nodes))
	bounds, cbounds := geom.EmptyAABB(), geom.EmptyAABB()
	for _, p := range b.prims[lo:hi] {
		bounds = bounds.Union(p.box)
		cbounds = cbounds.Extend(p.centroid)
	}
	b.nodes = append(b.nodes, nodeFromBox(bounds))

	n := hi - lo
	mid, ok := -1, false
	if n > 1 && depth < maxDepth-1 {
		if b.opt.Median {
			mid, ok = b.medianSplit(lo, hi, cbounds)
			ok = ok && n > b.opt.LeafSize
		} else {
			mid, ok = b.sahSplit(lo, hi, bounds, cbounds)
		}
	}
	if !ok {
		b.nodes[idx].first = uint32(lo)
		b.nodes[idx].count = uint32(n)
		return idx
	}
	b.build(lo, mid, depth+1)
	right := b.build(mid, hi, depth+1)
	b.nodes[idx].first = right
	return idx
}

// sahSplit buckets centroids along each axis, prices every bucket boundary
// with the surface area heuristic, and partitions at the cheapest one. It
// declines to split when a leaf would be cheaper and small enough.
func (b *builder) sahSplit(lo, hi int, bounds, cbounds geom.AABB) (int, bool) {
	n := hi - lo
	nb := b.opt.Bins
	if len(b.bins) != nb {
		b.bins = make([]bin, nb)
		b.rightArea = make([]float64, nb)
		b.rightCount = make([]int, nb)
	}
	bins, rightArea, rightCount := b.bins, b.rightArea, b.rightCount

	bestCost, bestAxis, bestSplit := math.Inf(1), -1, 0
	size := cbounds.Size()
	for axis := range 3 {
		extent := size.Axis(axis)
		if extent < geom.Eps {
			continue // every centroid in the same plane along this axis
		}
		for i := range bins {
			bins[i] = bin{box: geom.EmptyAABB()}
		}
		base, scale := cbounds.Min.Axis(axis), float64(nb)/extent
		for _, p := range b.prims[lo:hi] {
			k := min(int((p.centroid.Axis(axis)-base)*scale), nb-1)
			bins[k].box = bins[k].box.Union(p.box)
			bins[k].count++
		}
		// Sweep from the right to get the cost of each right side.
		acc, cnt := geom.EmptyAABB(), 0
		for i := nb - 1; i > 0; i-- {
			acc = acc.Union(bins[i].box)
			cnt += bins[i].count
			rightArea[i], rightCount[i] = acc.Area(), cnt
		}
		// Then from the left, pricing the split before bin i.
		acc, cnt = geom.EmptyAABB(), 0
		for i := 1; i < nb; i++ {
			acc = acc.Union(bins[i-1].box)
			cnt += bins[i-1].count
			if cnt == 0 || rightCount[i] == 0 {
				continue
			}
			cost := acc.Area()*float64(cnt) + rightArea[i]*float64(rightCount[i])
			if cost < bestCost {
				bestCost, bestAxis, bestSplit = cost, axis, i
			}
		}
	}

	leafCost := costTriangle * float64(n)
	if bestAxis < 0 {
		// Centroids coincide: no split can separate them. Fall back to an
		// even split by index if the node is too big for a leaf.
		if n > b.opt.LeafSize {
			return lo + n/2, true
		}
		return 0, false
	}
	splitCost := costTraverse + costTriangle*bestCost/bounds.Area()
	if splitCost >= leafCost && n <= b.opt.LeafSize {
		return 0, false
	}

	base, scale := cbounds.Min.Axis(bestAxis), float64(nb)/size.Axis(bestAxis)
	mid := partition(b.prims[lo:hi], func(p prim) bool {
		return min(int((p.centroid.Axis(bestAxis)-base)*scale), nb-1) < bestSplit
	})
	return lo + mid, true
}

// medianSplit partitions at the median centroid on the longest axis.
func (b *builder) medianSplit(lo, hi int, cbounds geom.AABB) (int, bool) {
	axis := cbounds.LongestAxis()
	if cbounds.Size().Axis(axis) < geom.Eps {
		return lo + (hi-lo)/2, true
	}
	ps := b.prims[lo:hi]
	k := len(ps) / 2
	selectNth(ps, k, func(a, c prim) bool { return a.centroid.Axis(axis) < c.centroid.Axis(axis) })
	return lo + k, true
}

// partition moves elements for which keep is true to the front and returns
// how many there are.
func partition(ps []prim, keep func(prim) bool) int {
	i := 0
	for j := range ps {
		if keep(ps[j]) {
			ps[i], ps[j] = ps[j], ps[i]
			i++
		}
	}
	return i
}

// selectNth reorders ps so ps[k] is the element a full sort would put
// there, with smaller elements before it (Hoare's quickselect).
func selectNth(ps []prim, k int, less func(a, b prim) bool) {
	lo, hi := 0, len(ps)-1
	for lo < hi {
		p := ps[(lo+hi)/2]
		i, j := lo, hi
		for i <= j {
			for less(ps[i], p) {
				i++
			}
			for less(p, ps[j]) {
				j--
			}
			if i <= j {
				ps[i], ps[j] = ps[j], ps[i]
				i++
				j--
			}
		}
		switch {
		case k <= j:
			hi = j
		case k >= i:
			lo = i
		default:
			return
		}
	}
}

// nodeFromBox rounds the box outward to float32 so the node never claims
// less space than its triangles occupy.
func nodeFromBox(b geom.AABB) node {
	var n node
	for a := range 3 {
		n.min[a] = math.Nextafter32(float32(b.Min.Axis(a)), float32(math.Inf(-1)))
		n.max[a] = math.Nextafter32(float32(b.Max.Axis(a)), float32(math.Inf(1)))
	}
	return n
}
