package geom

import "math"

// Triangle is three corners. Its front side is the one its normal points
// to, with the corners counter-clockwise seen from the front.
type Triangle struct{ A, B, C Vec3 }

// Tri is shorthand for Triangle{A: a, B: b, C: c}.
func Tri(a, b, c Vec3) Triangle { return Triangle{A: a, B: b, C: c} }

// Normal returns the unit normal, or false for a degenerate triangle.
func (t Triangle) Normal() (Vec3, bool) {
	return t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Unit()
}

// Area is half the length of the edge cross product.
func (t Triangle) Area() float64 {
	return 0.5 * t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Len()
}

// Bounds returns the triangle's box.
func (t Triangle) Bounds() AABB {
	return AABB{Min: t.A.Min(t.B).Min(t.C), Max: t.A.Max(t.B).Max(t.C)}
}

// Centroid is the mean of the corners.
func (t Triangle) Centroid() Vec3 { return t.A.Add(t.B).Add(t.C).Scale(1.0 / 3) }

// Degenerate reports a triangle whose area is too small for its normal to
// be trusted. The test is relative to the longest edge, so a long sliver is
// caught as well as a tiny triangle.
func (t Triangle) Degenerate() bool {
	e := max(t.B.Sub(t.A).Len2(), t.C.Sub(t.B).Len2(), t.A.Sub(t.C).Len2())
	if e < Eps*Eps {
		return true
	}
	a2 := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Len2() // (2·area)²
	return a2 < 1e-12*e*e
}

// Intersect is the Möller–Trumbore ray/triangle test. It returns the ray
// parameter of the hit, or false. Both sides of the triangle count: walls
// reflect sound whichever way they face, and callers that care about
// facing check the normal themselves.
func (t Triangle) Intersect(r Ray, tMax float64) (float64, bool) {
	e1 := t.B.Sub(t.A)
	e2 := t.C.Sub(t.A)
	p := r.Dir.Cross(e2)
	det := e1.Dot(p)
	// The determinant is |Dir|·|e1×e2|·cos(angle). Compare it against
	// the same product scaled by a tiny factor so the parallel-ray cutoff
	// does not depend on how big the triangle or the ray direction is.
	// Written as !(…>…) so a NaN anywhere (zero or non-finite input)
	// is rejected rather than slipping through every comparison.
	scale := r.Dir.Len() * e1.Cross(e2).Len()
	if !(math.Abs(det) > 1e-12*scale) {
		return 0, false
	}
	inv := 1 / det
	s := r.Origin.Sub(t.A)
	u := s.Dot(p) * inv
	if !(u >= -SurfaceEps && u <= 1+SurfaceEps) {
		return 0, false
	}
	q := s.Cross(e1)
	v := r.Dir.Dot(q) * inv
	if !(v >= -SurfaceEps && u+v <= 1+SurfaceEps) {
		return 0, false
	}
	tt := e2.Dot(q) * inv
	if !(tt >= r.TMin && tt <= tMax) {
		return 0, false
	}
	return tt, true
}

// ContainsCoplanar reports whether p, assumed to lie in the triangle's
// plane, is inside the triangle or within SurfaceEps of its edges in
// barycentric terms. It is the "did the reflection land on the wall" test.
func (t Triangle) ContainsCoplanar(p Vec3) bool {
	e1, e2, d := t.B.Sub(t.A), t.C.Sub(t.A), p.Sub(t.A)
	d11, d12, d22 := e1.Dot(e1), e1.Dot(e2), e2.Dot(e2)
	d1, d2 := d.Dot(e1), d.Dot(e2)
	den := d11*d22 - d12*d12
	if !(den > 0) {
		return false
	}
	u := (d22*d1 - d12*d2) / den
	v := (d11*d2 - d12*d1) / den
	return u >= -SurfaceEps && v >= -SurfaceEps && u+v <= 1+SurfaceEps
}
