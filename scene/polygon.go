package scene

import (
	"errors"
	"math"

	"github.com/not0aag/echo-lab/geom"
)

// signedArea is positive for a counter-clockwise ring.
func signedArea(p [][2]float64) float64 {
	a := 0.0
	for i := range p {
		j := (i + 1) % len(p)
		a += p[i][0]*p[j][1] - p[j][0]*p[i][1]
	}
	return a / 2
}

// cleanRing drops a closing point equal to the first and consecutive
// duplicates, which GIS exports often contain.
func cleanRing(p [][2]float64) [][2]float64 {
	out := make([][2]float64, 0, len(p))
	for _, q := range p {
		if n := len(out); n > 0 && near2(out[n-1], q) {
			continue
		}
		out = append(out, q)
	}
	if n := len(out); n > 1 && near2(out[0], out[n-1]) {
		out = out[:n-1]
	}
	// Drop vertices that sit on the straight line between their
	// neighbours. They add nothing to the shape, would split one facade
	// into two coplanar walls, and confuse ear clipping.
	for changed := true; changed && len(out) > 3; {
		changed = false
		for i := range out {
			a, b, c := out[(i+len(out)-1)%len(out)], out[i], out[(i+1)%len(out)]
			scale := math.Hypot(c[0]-a[0], c[1]-a[1])
			if math.Abs(orient(a, b, c)) <= 1e-9*scale*scale {
				out = append(out[:i], out[i+1:]...)
				changed = true
				break
			}
		}
	}
	return out
}

func near2(a, b [2]float64) bool {
	return math.Abs(a[0]-b[0]) < 1e-6 && math.Abs(a[1]-b[1]) < 1e-6
}

// selfIntersects checks every pair of non-adjacent edges. Footprints have
// tens of vertices, so the quadratic loop is cheaper than anything clever.
func selfIntersects(p [][2]float64) bool {
	n := len(p)
	for i := range n {
		a, b := p[i], p[(i+1)%n]
		for j := i + 1; j < n; j++ {
			if j == i+1 || (i == 0 && j == n-1) {
				continue // adjacent edges share a vertex
			}
			if segmentsCross(a, b, p[j], p[(j+1)%n]) {
				return true
			}
		}
	}
	return false
}

func orient(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

// segmentsCross reports a proper or touching intersection of ab and cd.
func segmentsCross(a, b, c, d [2]float64) bool {
	d1, d2 := orient(c, d, a), orient(c, d, b)
	d3, d4 := orient(a, b, c), orient(a, b, d)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	on := func(p, q, r [2]float64) bool { // r on segment pq, given collinear
		return min(p[0], q[0]) <= r[0] && r[0] <= max(p[0], q[0]) &&
			min(p[1], q[1]) <= r[1] && r[1] <= max(p[1], q[1])
	}
	return (d1 == 0 && on(c, d, a)) || (d2 == 0 && on(c, d, b)) ||
		(d3 == 0 && on(a, b, c)) || (d4 == 0 && on(a, b, d))
}

var errNoEar = errors.New("ear clipping found no ear; polygon is not simple")

// triangulate splits a simple counter-clockwise ring into triangles by ear
// clipping and returns vertex index triples. O(n²), fine for footprints.
func triangulate(p [][2]float64) ([][3]int, error) {
	idx := make([]int, len(p))
	for i := range idx {
		idx[i] = i
	}
	var out [][3]int
	for len(idx) > 3 {
		found := false
		for k := range idx {
			i0, i1, i2 := idx[(k+len(idx)-1)%len(idx)], idx[k], idx[(k+1)%len(idx)]
			a, b, c := p[i0], p[i1], p[i2]
			if orient(a, b, c) <= 0 {
				continue // reflex or flat corner
			}
			inside := false
			for _, j := range idx {
				if j == i0 || j == i1 || j == i2 {
					continue
				}
				q := p[j]
				if orient(a, b, q) > 0 && orient(b, c, q) > 0 && orient(c, a, q) > 0 {
					inside = true
					break
				}
			}
			if inside {
				continue
			}
			out = append(out, [3]int{i0, i1, i2})
			idx = append(idx[:k], idx[k+1:]...)
			found = true
			break
		}
		if !found {
			return nil, errNoEar
		}
	}
	return append(out, [3]int{idx[0], idx[1], idx[2]}), nil
}

// planeOf fits the plane through a 3D polygon using Newell's method, which
// is robust to nearly collinear vertices, and reports the largest distance
// of any vertex from it.
func planeOf(poly []geom.Vec3) (geom.Plane, float64, bool) {
	var n, c geom.Vec3
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		n.X += (a.Y - b.Y) * (a.Z + b.Z)
		n.Y += (a.Z - b.Z) * (a.X + b.X)
		n.Z += (a.X - b.X) * (a.Y + b.Y)
		c = c.Add(a)
	}
	u, ok := n.Unit()
	if !ok {
		return geom.Plane{}, 0, false
	}
	c = c.Scale(1 / float64(len(poly)))
	pl := geom.Plane{N: u, D: u.Dot(c)}
	dev := 0.0
	for _, a := range poly {
		dev = max(dev, math.Abs(pl.Dist(a)))
	}
	return pl, dev, true
}
