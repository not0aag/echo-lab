package bvh

import "github.com/not0aag/echo-lab/geom"

// Brute tests every triangle. It is the reference the tree is checked
// against, and on very small scenes it is also the faster of the two.
type Brute []geom.Triangle

// Closest returns the nearest triangle r hits in [r.TMin, r.TMax].
func (b Brute) Closest(r geom.Ray) (Hit, bool) {
	best := Hit{T: r.TMax, Prim: -1}
	for i, t := range b {
		if tt, ok := t.Intersect(r, best.T); ok {
			best = Hit{T: tt, Prim: i}
		}
	}
	return best, best.Prim >= 0
}

// Occluded reports whether any triangle lies on r.
func (b Brute) Occluded(r geom.Ray) bool {
	for _, t := range b {
		if _, ok := t.Intersect(r, r.TMax); ok {
			return true
		}
	}
	return false
}
