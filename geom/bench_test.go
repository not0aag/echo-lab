package geom

import (
	"math"
	"testing"
)

var sinkF float64
var sinkB bool

func BenchmarkTriangleIntersect(b *testing.B) {
	tri := Triangle{V(0, 0, 0), V(1, 0, 0), V(0, 1, 0)}
	r := Ray{Origin: V(0.2, 0.3, 1), Dir: V(0.01, 0.02, -1), TMax: math.Inf(1)}
	for b.Loop() {
		sinkF, sinkB = tri.Intersect(r, r.TMax)
	}
}

func BenchmarkAABBHit(b *testing.B) {
	box := AABB{V(-1, -1, -1), V(1, 1, 1)}
	r := Ray{Origin: V(-5, 0.1, 0.2), Dir: V(1, 0.01, 0.02), TMax: math.Inf(1)}
	inv := NewInvDir(r)
	for b.Loop() {
		sinkB = box.Hit(r, inv, r.TMax)
	}
}
