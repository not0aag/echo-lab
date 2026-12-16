package wave

import (
	"fmt"
	"math"
	"slices"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// Plan is a horizontal slice through a scene at height Z, laid on a grid
// whose cell (0, 0) has its lower left corner at Origin.
//
// A plan treats every building and wall that the slice cuts as an
// infinitely tall rigid column, and ignores the ground and roofs. It is a
// 2D world: sound spreads in circles rather than spheres, so levels fall
// off as 1/√r instead of 1/r, and nothing goes over the top of anything.
// Arrival times, reflection routes and the way sound bends round
// vertical corners carry over to 3D; absolute levels do not.
type Plan struct {
	Origin [2]float64
	Z      float64
}

// World is the position in the scene of the centre of cell (i, j).
func (p Plan) World(dx float64, i, j int) [2]float64 {
	return [2]float64{p.Origin[0] + (float64(i)+0.5)*dx, p.Origin[1] + (float64(j)+0.5)*dx}
}

// Cell is the cell holding the scene point q, and false if it is outside
// a grid of nx by ny cells of size dx.
func (p Plan) Cell(dx float64, nx, ny int, q [2]float64) (i, j int, ok bool) {
	fi, fj := math.Floor((q[0]-p.Origin[0])/dx), math.Floor((q[1]-p.Origin[1])/dx)
	if !(fi >= 0 && fj >= 0 && fi < float64(nx) && fj < float64(ny)) {
		return 0, 0, false
	}
	return int(fi), int(fj), true
}

// Rasterise marks as solid every cell whose centre lies inside a building
// that the slice cuts, and every cell that a wall's slice passes through,
// and returns how many cells it marked. Thin walls come out at least one
// cell thick and their cells touch at least at corners, which on this
// grid is enough to stop sound leaking through.
func Rasterise[T Float](g *Grid[T], s *scene.Scene, p Plan) (int, error) {
	marked := 0
	mark := func(i, j int) {
		if i >= 0 && j >= 0 && i < g.NX && j < g.NY && !g.Solid(i, j) {
			g.SetSolid(i, j, true)
			marked++
		}
	}
	for _, o := range s.Objects {
		if o.Disabled {
			continue
		}
		switch o.Kind {
		case scene.Building:
			if p.Z < o.Base || p.Z > o.Base+o.Height || len(o.Footprint) < 3 {
				continue
			}
			lo, hi := bounds(o.Footprint)
			i0, j0 := cellFloor(p, g.DX, lo)
			i1, j1 := cellFloor(p, g.DX, hi)
			for j := max(j0, 0); j <= min(j1, g.NY-1); j++ {
				for i := max(i0, 0); i <= min(i1, g.NX-1); i++ {
					if inside(o.Footprint, p.World(g.DX, i, j)) {
						mark(i, j)
					}
				}
			}
		case scene.Wall:
			segs, err := slice(o.Polygon, p.Z)
			if err != nil {
				return marked, fmt.Errorf("wall %q: %w", o.ID, err)
			}
			for _, sg := range segs {
				a, b := sg[0], sg[1]
				n := int(math.Ceil(math.Hypot(b[0]-a[0], b[1]-a[1])/(g.DX/4))) + 1
				for k := range n + 1 {
					t := float64(k) / float64(n)
					q := [2]float64{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1])}
					i, j := cellFloor(p, g.DX, q)
					mark(i, j)
				}
			}
		}
	}
	return marked, nil
}

func cellFloor(p Plan, dx float64, q [2]float64) (int, int) {
	return int(math.Floor((q[0] - p.Origin[0]) / dx)), int(math.Floor((q[1] - p.Origin[1]) / dx))
}

func bounds(poly [][2]float64) (lo, hi [2]float64) {
	lo, hi = poly[0], poly[0]
	for _, q := range poly[1:] {
		lo = [2]float64{min(lo[0], q[0]), min(lo[1], q[1])}
		hi = [2]float64{max(hi[0], q[0]), max(hi[1], q[1])}
	}
	return lo, hi
}

// inside is the even-odd test: a ray from q to +x crosses the outline an
// odd number of times exactly when q is inside.
func inside(poly [][2]float64, q [2]float64) bool {
	in := false
	for k := range poly {
		a, b := poly[k], poly[(k+1)%len(poly)]
		if (a[1] > q[1]) != (b[1] > q[1]) {
			x := a[0] + (q[1]-a[1])*(b[0]-a[0])/(b[1]-a[1])
			if q[0] < x {
				in = !in
			}
		}
	}
	return in
}

// slice cuts a planar polygon with the plane z = h and returns the pieces
// of the cut in plan. A horizontal polygon gives nothing.
func slice(poly []geom.Vec3, h float64) ([][2][2]float64, error) {
	if len(poly) < 3 {
		return nil, fmt.Errorf("a wall needs at least 3 corners, it has %d", len(poly))
	}
	var pts [][2]float64
	for k := range poly {
		a, b := poly[k], poly[(k+1)%len(poly)]
		da, db := a.Z-h, b.Z-h
		switch {
		case da == 0 && db == 0:
			// An edge lying in the plane: both ends count.
			pts = append(pts, [2]float64{a.X, a.Y}, [2]float64{b.X, b.Y})
		case da == 0:
			// A corner that only touches the plane, with the edges on
			// either side of it on the same side of the plane, is not
			// where the cut starts or ends; counting it once would pair
			// the rest of the crossings up wrongly.
			if dp := poly[(k+len(poly)-1)%len(poly)].Z - h; dp != 0 && (dp < 0) == (db < 0) {
				continue
			}
			pts = append(pts, [2]float64{a.X, a.Y})
		case (da < 0) != (db < 0) && db != 0:
			t := da / (da - db)
			pts = append(pts, [2]float64{a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)})
		}
	}
	if len(pts) < 2 {
		return nil, nil
	}
	// The crossings lie on one line. Order them along it and pair them up:
	// for a convex wall there are two, for a notched one more.
	d := [2]float64{pts[len(pts)-1][0] - pts[0][0], pts[len(pts)-1][1] - pts[0][1]}
	for _, q := range pts {
		if e := [2]float64{q[0] - pts[0][0], q[1] - pts[0][1]}; e[0]*e[0]+e[1]*e[1] > d[0]*d[0]+d[1]*d[1] {
			d = e
		}
	}
	slices.SortFunc(pts, func(a, b [2]float64) int {
		pa, pb := a[0]*d[0]+a[1]*d[1], b[0]*d[0]+b[1]*d[1]
		switch {
		case pa < pb:
			return -1
		case pa > pb:
			return 1
		}
		return 0
	})
	pts = slices.Compact(pts)
	if len(pts) == 1 {
		return [][2][2]float64{{pts[0], pts[0]}}, nil
	}
	var segs [][2][2]float64
	for k := 0; k+1 < len(pts); k += 2 {
		segs = append(segs, [2][2]float64{pts[k], pts[k+1]})
	}
	return segs, nil
}
