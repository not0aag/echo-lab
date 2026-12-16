package wave

import (
	"math"
	"testing"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// TestThinWallSeals draws a thin wall across a grid at awkward angles
// and checks that no open cell on one side shares a face with one on the
// other: sound cannot leak through.
func TestThinWallSeals(t *testing.T) {
	for _, ang := range []float64{0, 7, 30, 45, 61, 90, 133} {
		g, _ := New[float32](80, 80, 0.1, Options{})
		a := ang * math.Pi / 180
		dx, dy := math.Cos(a)*10, math.Sin(a)*10
		s := &scene.Scene{Objects: []scene.Object{{ID: "w", Kind: scene.Wall, Material: "wood", Polygon: []geom.Vec3{
			geom.V(4-dx, 4-dy, 0), geom.V(4+dx, 4+dy, 0), geom.V(4+dx, 4+dy, 3), geom.V(4-dx, 4-dy, 3)}}}}
		if _, err := Rasterise(g, s, Plan{Z: 1}); err != nil {
			t.Fatal(err)
		}
		// Flood the open cells from one corner side of the line.
		side := func(i, j int) float64 {
			x, y := g.Centre(i, j)
			return (x-4)*dy - (y-4)*dx
		}
		seen := make([]bool, 80*80)
		var stack [][2]int
		for j := range 80 {
			for i := range 80 {
				if !g.Solid(i, j) && side(i, j) > 0 {
					stack = append(stack, [2]int{i, j})
					seen[j*80+i] = true
					break
				}
			}
			if len(stack) > 0 {
				break
			}
		}
		for len(stack) > 0 {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if side(c[0], c[1]) < 0 {
				t.Fatalf("%g°: open cell %v on the far side is reachable", ang, c)
			}
			for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				i, j := c[0]+d[0], c[1]+d[1]
				if i >= 0 && j >= 0 && i < 80 && j < 80 && !seen[j*80+i] && !g.Solid(i, j) {
					seen[j*80+i] = true
					stack = append(stack, [2]int{i, j})
				}
			}
		}
	}
}

func TestRasteriseBuildings(t *testing.T) {
	g, _ := New[float64](100, 100, 0.1, Options{})
	s := &scene.Scene{Objects: []scene.Object{
		{ID: "l", Kind: scene.Building, Material: "concrete", Height: 5,
			Footprint: [][2]float64{{1, 1}, {6, 1}, {6, 3}, {3, 3}, {3, 6}, {1, 6}}},
		{ID: "above", Kind: scene.Building, Material: "concrete", Base: 2, Height: 5,
			Footprint: [][2]float64{{7, 7}, {9, 7}, {9, 9}, {7, 9}}},
	}}
	n, err := Rasterise(g, s, Plan{Origin: [2]float64{0, 0}, Z: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	// The L is 5·2 + 2·3 = 16 m², 1600 cells; the raised block is above the
	// slice.
	if n != 1600 {
		t.Errorf("marked %d cells, want 1600", n)
	}
	if !g.Solid(20, 50) || g.Solid(40, 50) || g.Solid(80, 80) {
		t.Error("wrong cells marked")
	}
}

func TestSlice(t *testing.T) {
	tri := []geom.Vec3{geom.V(0, 0, 0), geom.V(4, 0, 0), geom.V(0, 0, 4)}
	segs, err := slice(tri, 1)
	if err != nil || len(segs) != 1 {
		t.Fatalf("%v %v", segs, err)
	}
	if a, b := segs[0][0], segs[0][1]; math.Abs(min(a[0], b[0])) > 1e-12 || math.Abs(max(a[0], b[0])-3) > 1e-12 || a[1] != 0 || b[1] != 0 {
		t.Errorf("cut from %v to %v, want x from 0 to 3", a, b)
	}
	if segs, _ := slice(tri, 5); len(segs) != 0 {
		t.Errorf("a cut above the wall gave %v", segs)
	}
	if _, err := slice(tri[:2], 1); err == nil {
		t.Error("a two-corner wall was accepted")
	}
	// A wall whose top dips to a point that just touches the cut. The cut
	// is still the wall's whole width.
	notched := []geom.Vec3{geom.V(0, 0, 0), geom.V(10, 0, 0), geom.V(10, 0, 4), geom.V(5, 0, 1.5), geom.V(0, 0, 4)}
	segs, err = slice(notched, 1.5)
	if err != nil || len(segs) != 1 {
		t.Fatalf("notched wall: %v %v", segs, err)
	}
	if a, b := segs[0][0], segs[0][1]; min(a[0], b[0]) != 0 || max(a[0], b[0]) != 10 {
		t.Errorf("notched wall cut from %v to %v, want x from 0 to 10", a, b)
	}
}
