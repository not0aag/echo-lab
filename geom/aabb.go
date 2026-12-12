package geom

import "math"

// AABB is an axis-aligned bounding box. The zero value is not empty; use
// EmptyAABB as the starting point for Union.
type AABB struct{ Min, Max Vec3 }

// EmptyAABB contains nothing and is the identity for Union.
func EmptyAABB() AABB {
	inf := math.Inf(1)
	return AABB{Min: Vec3{inf, inf, inf}, Max: Vec3{-inf, -inf, -inf}}
}

func (b AABB) Union(o AABB) AABB  { return AABB{b.Min.Min(o.Min), b.Max.Max(o.Max)} }
func (b AABB) Extend(p Vec3) AABB { return AABB{b.Min.Min(p), b.Max.Max(p)} }
func (b AABB) Center() Vec3       { return b.Min.Add(b.Max).Scale(0.5) }
func (b AABB) Size() Vec3         { return b.Max.Sub(b.Min) }
func (b AABB) IsEmpty() bool      { return b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z }
func (b AABB) Contains(p Vec3) bool {
	return p.X >= b.Min.X && p.X <= b.Max.X &&
		p.Y >= b.Min.Y && p.Y <= b.Max.Y &&
		p.Z >= b.Min.Z && p.Z <= b.Max.Z
}

// Area is the surface area, the cost measure of the SAH. An empty box has
// area 0.
func (b AABB) Area() float64 {
	if b.IsEmpty() {
		return 0
	}
	d := b.Size()
	return 2 * (d.X*d.Y + d.Y*d.Z + d.Z*d.X)
}

// LongestAxis returns 0, 1 or 2.
func (b AABB) LongestAxis() int {
	d := b.Size()
	switch {
	case d.X >= d.Y && d.X >= d.Z:
		return 0
	case d.Y >= d.Z:
		return 1
	}
	return 2
}

// Hit runs the slab test and reports whether r enters the box within
// [r.TMin, tMax]. tMax is passed separately so traversal can shrink it to
// the nearest hit found so far.
//
// The comparisons are written so that a NaN (from 0·Inf, when the ray
// starts exactly on a slab and runs parallel to it) never shrinks the
// interval: NaN compares false, so that slab is simply ignored.
func (b AABB) Hit(r Ray, inv InvDir, tMax float64) bool {
	bounds := [2]Vec3{b.Min, b.Max}
	t0, t1 := r.TMin, tMax

	lo := (bounds[inv.Sign[0]].X - r.Origin.X) * inv.Inv.X
	hi := (bounds[1-inv.Sign[0]].X - r.Origin.X) * inv.Inv.X
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	lo = (bounds[inv.Sign[1]].Y - r.Origin.Y) * inv.Inv.Y
	hi = (bounds[1-inv.Sign[1]].Y - r.Origin.Y) * inv.Inv.Y
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	lo = (bounds[inv.Sign[2]].Z - r.Origin.Z) * inv.Inv.Z
	hi = (bounds[1-inv.Sign[2]].Z - r.Origin.Z) * inv.Inv.Z
	if lo > t0 {
		t0 = lo
	}
	if hi < t1 {
		t1 = hi
	}
	return t0 <= t1
}
