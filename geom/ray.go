package geom

// Ray is the half-line Origin + t·Dir for t in [TMin, TMax].
//
// Dir does not have to be unit length; t is then measured in units of
// |Dir|. Segment uses that to make t run from 0 at one end to 1 at the
// other, which is what visibility tests want.
type Ray struct {
	Origin, Dir Vec3
	TMin, TMax  float64
}

// At returns the point at parameter t.
func (r Ray) At(t float64) Vec3 { return r.Origin.Add(r.Dir.Scale(t)) }

// Segment returns a ray covering the open segment from a to b, trimmed by
// RayEps at both ends so that surfaces a and b sit on are not reported.
func Segment(a, b Vec3) Ray {
	d := b.Sub(a)
	l := d.Len()
	if l < 2*RayEps {
		// Nothing fits between the two points.
		return Ray{Origin: a, Dir: d, TMin: 1, TMax: 0}
	}
	e := RayEps / l
	return Ray{Origin: a, Dir: d, TMin: e, TMax: 1 - e}
}

// InvDir holds 1/Dir per axis, precomputed once per ray for box tests.
// Division by zero yields ±Inf, which the slab test relies on.
type InvDir struct {
	Inv  Vec3
	Sign [3]int
}

// NewInvDir prepares r for repeated AABB tests.
func NewInvDir(r Ray) InvDir {
	inv := Vec3{1 / r.Dir.X, 1 / r.Dir.Y, 1 / r.Dir.Z}
	var s [3]int
	if inv.X < 0 {
		s[0] = 1
	}
	if inv.Y < 0 {
		s[1] = 1
	}
	if inv.Z < 0 {
		s[2] = 1
	}
	return InvDir{Inv: inv, Sign: s}
}
