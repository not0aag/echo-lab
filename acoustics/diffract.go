package acoustics

import (
	"math"
	"slices"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/geom"
)

// Edge diffraction follows ISO 9613-2:1996, section 7.4. A path that bends
// over or round one or two edges is found geometrically (it is the
// shortest path through points on those edges, which is Keller's law of
// diffraction), and its extra length z over the straight line decides how
// much it loses in each band:
//
//	Dz = 10 lg(3 + (C2/λ) C3 z)
//
// C2 is 20, which the standard says folds in the ground reflections that
// this solver does not combine with diffraction separately. C3 is 1 for
// one edge and grows with the edge spacing for two. Dz is capped at 20 dB
// for one edge and 25 dB for two, as the standard does.
//
// The model is an engineering method for outdoor noise, not a wave
// solution: it has no phase and treats every edge as a thin screen. Where
// the direct line is blocked, diffracted paths are added. Where it clears
// an edge by less than a fraction of a wavelength, the standard gives z a
// negative sign, and the direct path loses a little; that makes the level
// continuous across the edge of the shadow instead of dropping by 4.8 dB
// (10 lg 3) the moment the line is cut.

const (
	isoC2       = 20.0
	capSingleDB = 20.0
	capDoubleDB = 25.0
)

// isoDz is the ISO 9613-2 screening attenuation in dB for path difference
// z (m) at wavelength lambda (m). e is the distance between the two edges
// for double diffraction and 0 for a single edge; c2 is 20 when ground
// reflections are folded in and 40 when they are handled separately.
func isoDz(z, lambda, e, c2 float64) float64 {
	c3, limit := 1.0, capSingleDB
	if e > 0 {
		r := 5 * lambda / e
		c3 = (1 + r*r) / (1.0/3 + r*r)
		limit = capDoubleDB
	}
	arg := 3 + c2/lambda*c3*z
	if !(arg > 1) {
		// Negative z (the line passes above the edge) shrinks the
		// screening to nothing once the line clears it by λ/(c2/2).
		return 0
	}
	return min(10*math.Log10(arg), limit)
}

// edgePoint returns the distance along the edge that starts at a and runs
// in unit direction u of the point that makes x→P→y shortest, found by
// unfolding y round the edge's line into the plane of x. It is not
// clamped to the edge.
func edgePoint(x, y, a, u geom.Vec3) float64 {
	tx, ty := x.Sub(a).Dot(u), y.Sub(a).Dot(u)
	rx := x.Sub(a).Sub(u.Scale(tx)).Len()
	ry := y.Sub(a).Sub(u.Scale(ty)).Len()
	if rx+ry == 0 {
		return (tx + ty) / 2
	}
	return tx + (ty-tx)*rx/(rx+ry)
}

// twoEdgePoints finds the points on edges i and j that make
// src→P1→P2→rcv shortest. The length is convex in the two positions along
// the edges' lines, so the minimum on the lines is unique; if it falls off
// either edge, the path's true bend is at a corner and is found through a
// neighbouring edge instead. Two sweeps of the one-edge closed form give a
// start, then Newton's method finishes in a few steps.
func (s *Solver) twoEdgePoints(src, rcv geom.Vec3, i, j int, ts []float64, pts []geom.Vec3) bool {
	a1, a2 := s.model.Edges[i].A, s.model.Edges[j].A
	u1, u2 := s.edgeDir[i], s.edgeDir[j]
	t1, t2 := s.edgeLen[i]/2, s.edgeLen[j]/2
	at := func() (geom.Vec3, geom.Vec3) { return a1.Add(u1.Scale(t1)), a2.Add(u2.Scale(t2)) }
	for range 2 {
		_, p2 := at()
		t1 = edgePoint(src, p2, a1, u1)
		p1, _ := at()
		t2 = edgePoint(p1, rcv, a2, u2)
	}
	for range 50 {
		p1, p2 := at()
		d0, d1, d2 := p1.Sub(src), p2.Sub(p1), rcv.Sub(p2)
		n0, n1, n2 := d0.Len(), d1.Len(), d2.Len()
		if n0 == 0 || n1 == 0 || n2 == 0 {
			return false
		}
		a0, b1, a1, b2 := u1.Dot(d0)/n0, u1.Dot(d1)/n1, u2.Dot(d1)/n1, u2.Dot(d2)/n2
		g1, g2 := a0-b1, a1-b2
		h11 := (1-a0*a0)/n0 + (1-b1*b1)/n1
		h22 := (1-a1*a1)/n1 + (1-b2*b2)/n2
		h12 := (-u1.Dot(u2) + b1*a1) / n1
		det := h11*h22 - h12*h12
		if !(det > 1e-300) {
			return false
		}
		s1 := (h22*g1 - h12*g2) / det
		s2 := (h11*g2 - h12*g1) / det
		t1, t2 = t1-s1, t2-s2
		if math.Abs(s1)+math.Abs(s2) < 1e-11 {
			break
		}
	}
	ts[0], ts[1] = t1, t2
	pts[1], pts[2] = at()
	return !math.IsNaN(t1) && !math.IsNaN(t2)
}

// grazing is the factor, per band, by which the edge the unblocked line
// src→rcv passes closest to screens it. Each band's factor is 1 once the
// line clears every edge by more than λ/10 of extra path.
func (s *Solver) grazing(src, rcv geom.Vec3, d float64) band.Values {
	worst := math.Inf(1) // smallest extra path via any edge
	reach := s.c / band.Centers[0] / isoC2 * 2
	for i := range s.model.Edges {
		e := &s.model.Edges[i]
		l := s.edgeLen[i]
		t := edgePoint(src, rcv, e.A, s.edgeDir[i])
		if t < edgeMargin || t > l-edgeMargin {
			continue
		}
		p := e.A.Lerp(e.B, t/l)
		delta := src.Dist(p) + p.Dist(rcv) - d
		if delta < reach {
			worst = min(worst, delta)
		}
	}
	f := band.Fill(1)
	if math.IsInf(worst, 1) {
		return f
	}
	for b, fc := range band.Centers {
		f[b] = math.Pow(10, -isoDz(-worst, s.c/fc, 0, isoC2)/10)
	}
	return f
}

// edgeMargin keeps diffraction points off the ends of an edge. A point at
// an end is a corner, and the true stationary point lies on a
// neighbouring edge instead.
const edgeMargin = 1e-6

// blockers lists the objects the direct line from src to rcv passes
// through, in the order it meets them.
func (s *Solver) blockers(src, rcv geom.Vec3) []string {
	r := geom.Segment(src, rcv)
	var out []string
	for r.TMin <= r.TMax {
		h, ok := s.tree.Closest(r)
		if !ok {
			break
		}
		obj := s.model.Surfaces[s.model.TriSurface[h.Prim]].Object
		if !slices.Contains(out, obj) {
			out = append(out, obj)
		}
		r.TMin = h.T + geom.RayEps/max(r.Dir.Len(), 1)
	}
	return out
}

// diffracted returns the paths that bend over or round the edges of the
// objects blocking the direct line, with up to MaxDiffraction edges.
func (s *Solver) diffracted(src, rcv geom.Vec3) []Path {
	var edges []int
	for _, obj := range s.blockers(src, rcv) {
		edges = append(edges, s.edgesOf[obj]...)
	}
	if len(edges) == 0 {
		return nil
	}
	d := src.Dist(rcv)
	// Every diffracted path spreads over the direct distance (see the
	// package comment), so the spreading and air loss are the same for
	// all of them.
	g := s.spread(d)
	var out []Path
	for _, i := range edges {
		if p, ok := s.overEdges(src, rcv, d, g, []int{i}); ok {
			out = append(out, p)
		}
	}
	if s.opt.MaxDiffraction >= 2 {
		for _, i := range edges {
			for _, j := range edges {
				ei, ej := &s.model.Edges[i], &s.model.Edges[j]
				if i == j || (ei.Thin && ei.Object == ej.Object) {
					continue
				}
				if p, ok := s.overEdges(src, rcv, d, g, []int{i, j}); ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// overEdges builds the path from src over the given edges, in order, to
// rcv. d is the straight-line distance and g is s.spread(d).
func (s *Solver) overEdges(src, rcv geom.Vec3, d float64, g band.Values, idx []int) (Path, bool) {
	var ptsBuf [4]geom.Vec3
	var tsBuf [2]float64
	pts, ts := ptsBuf[:len(idx)+2], tsBuf[:len(idx)]
	pts[0], pts[len(pts)-1] = src, rcv
	if len(idx) == 1 {
		e := &s.model.Edges[idx[0]]
		ts[0] = edgePoint(src, rcv, e.A, s.edgeDir[idx[0]])
		pts[1] = e.A.Lerp(e.B, ts[0]/s.edgeLen[idx[0]])
	} else if !s.twoEdgePoints(src, rcv, idx[0], idx[1], ts, pts) {
		return Path{}, false
	}
	for k, i := range idx {
		if ts[k] < edgeMargin || ts[k] > s.edgeLen[i]-edgeMargin {
			return Path{}, false
		}
	}
	length := 0.0
	for k := 0; k+1 < len(pts); k++ {
		length += pts[k].Dist(pts[k+1])
	}
	if length > s.opt.MaxLength {
		return Path{}, false
	}
	// Two edges of the same building can be joined by a line through its
	// inside that never crosses a wall. Along a wall or across the roof
	// is fine; through the middle is not. This test is a few
	// comparisons, so it runs before the visibility rays.
	if len(idx) == 2 {
		mid := pts[1].Lerp(pts[2], 0.5)
		for _, sol := range s.solidsOf[s.model.Edges[idx[0]].Object] {
			if s.model.Solids[sol].Inside(mid, 1e-6) {
				return Path{}, false
			}
		}
	}
	for k := 0; k+1 < len(pts); k++ {
		if s.tree.Occluded(geom.Segment(pts[k], pts[k+1])) {
			return Path{}, false
		}
	}
	z := length - d
	e := 0.0
	if len(idx) == 2 {
		e = pts[1].Dist(pts[2])
	}
	var loss band.Values
	for b, f := range band.Centers {
		loss[b] = math.Pow(10, -isoDz(z, s.c/f, e, isoC2)/10)
	}
	return Path{
		Points: slices.Clone(pts),
		Edges:  slices.Clone(idx),
		Length: length,
		Delay:  length / s.c,
		Gain:   g.Mul(loss),
	}, true
}
