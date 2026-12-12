package geom

// Plane is the set of points p with N·p = D, where N is a unit normal.
type Plane struct {
	N Vec3
	D float64
}

// PlaneFromTriangle returns the plane through t, or false if t is
// degenerate.
func PlaneFromTriangle(t Triangle) (Plane, bool) {
	n, ok := t.Normal()
	if !ok {
		return Plane{}, false
	}
	return Plane{N: n, D: n.Dot(t.A)}, true
}

// Dist is the signed distance from p to the plane, positive on the side
// the normal points to.
func (pl Plane) Dist(p Vec3) float64 { return pl.N.Dot(p) - pl.D }

// Mirror reflects p through the plane. This is the image-source step: a
// source mirrored in a wall sits where the wall's reflection appears to
// come from.
func (pl Plane) Mirror(p Vec3) Vec3 { return p.Sub(pl.N.Scale(2 * pl.Dist(p))) }

// SegmentHit returns the point where the segment a→b crosses the plane,
// and false if both ends are on the same side or the segment runs along
// the plane.
func (pl Plane) SegmentHit(a, b Vec3) (Vec3, bool) {
	da, db := pl.Dist(a), pl.Dist(b)
	if (da > 0) == (db > 0) || da == db {
		return Vec3{}, false
	}
	t := da / (da - db)
	return a.Lerp(b, t), true
}
