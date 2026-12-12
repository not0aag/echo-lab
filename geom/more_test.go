package geom

import (
	"encoding/json"
	"testing"
)

func TestAABBOperations(t *testing.T) {
	e := EmptyAABB()
	if !e.IsEmpty() || e.Area() != 0 {
		t.Fatalf("empty box: %+v area %v", e, e.Area())
	}
	b := e.Extend(V(0, 0, 0)).Extend(V(4, 2, 1))
	if b.IsEmpty() || b.Center() != V(2, 1, 0.5) || b.Size() != V(4, 2, 1) {
		t.Errorf("box %+v", b)
	}
	if b.Area() != 2*(8+4+2) {
		t.Errorf("area %v", b.Area())
	}
	if b.LongestAxis() != 0 || (AABB{Max: V(1, 3, 2)}).LongestAxis() != 1 || (AABB{Max: V(1, 2, 3)}).LongestAxis() != 2 {
		t.Error("longest axis")
	}
	if !b.Contains(V(1, 1, 1)) || b.Contains(V(5, 0, 0)) {
		t.Error("contains")
	}
	if u := b.Union(AABB{Min: V(-1, -1, -1), Max: V(0, 0, 0)}); u.Min != V(-1, -1, -1) || u.Max != V(4, 2, 1) {
		t.Errorf("union %+v", u)
	}
	if e.Union(b) != b {
		t.Error("union with empty box")
	}
}

func TestVecHelpers(t *testing.T) {
	a, b := V(1, 2, 3), V(4, 6, 8)
	if a.Neg() != V(-1, -2, -3) || a.Mul(b) != V(4, 12, 24) || a.Lerp(b, 0.5) != V(2.5, 4, 5.5) {
		t.Error("neg, mul or lerp")
	}
	if a.Axis(0) != 1 || a.Axis(1) != 2 || a.Axis(2) != 3 {
		t.Error("axis")
	}
}

func TestTriangleBasics(t *testing.T) {
	tr := Tri(V(0, 0, 0), V(2, 0, 0), V(0, 2, 0))
	if n, ok := tr.Normal(); !ok || n != V(0, 0, 1) {
		t.Errorf("normal %v %v", n, ok)
	}
	if tr.Area() != 2 || tr.Centroid() != V(2.0/3, 2.0/3, 0) {
		t.Errorf("area %v centroid %v", tr.Area(), tr.Centroid())
	}
	if _, ok := Tri(V(0, 0, 0), V(1, 1, 1), V(2, 2, 2)).Normal(); ok {
		t.Error("collinear triangle has a normal")
	}
	for p, want := range map[Vec3]bool{
		V(0.5, 0.5, 0): true, V(0, 0, 0): true, V(1, 1, 0): true, // inside, corner, on the long edge
		V(1.01, 1.01, 0): false, V(-0.01, 0.5, 0): false,
	} {
		if tr.ContainsCoplanar(p) != want {
			t.Errorf("ContainsCoplanar(%v) = %v", p, !want)
		}
	}
	if Tri(V(0, 0, 0), V(1, 0, 0), V(2, 0, 0)).ContainsCoplanar(V(1, 0, 0)) {
		t.Error("degenerate triangle contains a point")
	}
}

func TestPlane(t *testing.T) {
	pl, ok := PlaneFromTriangle(Tri(V(0, 0, 3), V(1, 0, 3), V(0, 1, 3)))
	if !ok || pl.N != V(0, 0, 1) || pl.D != 3 {
		t.Fatalf("plane %+v", pl)
	}
	if _, ok := PlaneFromTriangle(Tri(V(0, 0, 0), V(0, 0, 0), V(1, 1, 1))); ok {
		t.Error("plane from degenerate triangle")
	}
	if p, ok := pl.SegmentHit(V(0, 0, 0), V(4, 0, 6)); !ok || p != V(2, 0, 3) {
		t.Errorf("crossing %v %v", p, ok)
	}
	for _, s := range [][2]Vec3{{V(0, 0, 0), V(1, 1, 1)}, {V(0, 0, 4), V(1, 1, 5)}, {V(0, 0, 3), V(1, 0, 3)}} {
		if _, ok := pl.SegmentHit(s[0], s[1]); ok {
			t.Errorf("segment %v reported a crossing", s)
		}
	}
}

func TestVecJSON(t *testing.T) {
	b, err := json.Marshal(V(1, -2.5, 3))
	if err != nil || string(b) != "[1,-2.5,3]" {
		t.Fatalf("%s %v", b, err)
	}
	var v Vec3
	if err := json.Unmarshal([]byte("[4, 5, 6]"), &v); err != nil || v != V(4, 5, 6) {
		t.Errorf("%v %v", v, err)
	}
	for _, bad := range []string{"[1,2]", "[1,2,3,4]", `{"x":1}`, `[1,"a",3]`} {
		if err := json.Unmarshal([]byte(bad), &v); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
