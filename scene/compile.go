package scene

import (
	"fmt"
	"math"

	"github.com/not0aag/echo-lab/geom"
)

// Surface is one planar face of the model, such as a single facade or a
// roof. Reflections are computed per surface: the image source mirrors in
// Plane, and a reflection is only real if it lands on one of Tris.
type Surface struct {
	Object string // Object.ID it came from
	// Label says which face of the object, for people and for matching
	// the same face across two versions of a scene: "wall 2-3", "roof",
	// "top" of a ground patch, or "face" of a free-standing wall.
	Label    string
	Material string
	Mat      Material
	Plane    geom.Plane
	Tris     []int // indices into Model.Tris
	Area     float64
	// TwoSided surfaces reflect from both faces. A free-standing wall
	// does; a facade or roof only reflects on the side its normal points
	// to, because behind it is the inside of a building.
	TwoSided bool
}

// Edge is a straight edge that sound can bend around: the top of a wall,
// the eaves of a roof, the outside corner of a building, or any edge of a
// free-standing wall except the one it stands on.
type Edge struct {
	A, B   geom.Vec3
	Object string // Object.ID it belongs to
	Label  string // which edge, for people: "roof 2-3", "corner 3"
	// Thin edges belong to a free-standing wall. A path cannot use two
	// edges of the same thin wall: the line between them lies in the
	// wall itself.
	Thin bool
}

// Solid is the inside of a building: its footprint (counter-clockwise)
// between two heights. Surfaces only say where a building's skin is; a
// line between two points on the skin can pass through the inside without
// crossing it, and Inside is how the solver rules that out.
type Solid struct {
	Object string
	Ring   [][2]float64
	Z0, Z1 float64
}

// InsideBuilding is the ID of a building p is inside, or "".
func (m *Model) InsideBuilding(p geom.Vec3) string {
	for i := range m.Solids {
		if m.Solids[i].Inside(p, 1e-6) {
			return m.Solids[i].Object
		}
	}
	return ""
}

// Inside reports whether p is strictly inside the solid, more than eps
// from its skin.
func (s *Solid) Inside(p geom.Vec3, eps float64) bool {
	if p.Z <= s.Z0+eps || p.Z >= s.Z1-eps {
		return false
	}
	in := false
	n := len(s.Ring)
	for i := range n {
		a, b := s.Ring[i], s.Ring[(i+1)%n]
		if segDist2(p.X, p.Y, a, b) <= eps*eps {
			return false
		}
		if (a[1] > p.Y) != (b[1] > p.Y) && p.X < a[0]+(p.Y-a[1])*(b[0]-a[0])/(b[1]-a[1]) {
			in = !in
		}
	}
	return in
}

func segDist2(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := 0.0
	if l2 := dx*dx + dy*dy; l2 > 0 {
		t = min(max(((x-a[0])*dx+(y-a[1])*dy)/l2, 0), 1)
	}
	ex, ey := a[0]+t*dx-x, a[1]+t*dy-y
	return ex*ex + ey*ey
}

// Model is the compiled, solver-ready form of a Scene.
type Model struct {
	Surfaces []Surface
	Edges    []Edge
	Solids   []Solid
	Tris     []geom.Triangle
	// TriSurface[i] is the surface triangle i belongs to.
	TriSurface []int32
	Bounds     geom.AABB
}

// Severity of a Diagnostic.
type Severity int

const (
	Warning Severity = iota // the model was built, but check this
	Error                   // this object could not be built
)

func (s Severity) String() string {
	if s == Error {
		return "error"
	}
	return "warning"
}

// Diagnostic is one finding about the scene. Nothing is dropped silently:
// every object that is skipped or altered gets one.
type Diagnostic struct {
	Severity Severity
	Object   string
	Msg      string
}

func (d Diagnostic) String() string {
	if d.Object == "" {
		return fmt.Sprintf("%s: %s", d.Severity, d.Msg)
	}
	return fmt.Sprintf("%s: %s: %s", d.Severity, d.Object, d.Msg)
}

// Compile builds the model. It always returns the objects it could build
// together with diagnostics for the ones it could not; callers decide
// whether an Error is fatal (the CLI says it is unless told otherwise).
func Compile(s *Scene) (*Model, []Diagnostic) {
	c := compiler{s: s, m: &Model{Bounds: geom.EmptyAABB()}, ids: map[string]bool{}}
	for i := range s.Objects {
		c.object(&s.Objects[i])
	}
	for _, list := range []struct {
		what   string
		points []Point
	}{{"source", s.Sources}, {"listener", s.Listeners}} {
		seen := map[string]bool{}
		for _, p := range list.points {
			switch {
			case p.ID == "":
				c.errorf("", "a %s at %v has no id", list.what, p.Position)
			case seen[p.ID]:
				c.errorf(p.ID, "duplicate %s id", list.what)
			}
			seen[p.ID] = true
		}
	}
	for _, p := range append(append([]Point(nil), s.Sources...), s.Listeners...) {
		if !p.Position.IsFinite() || outOfRange(p.Position) {
			c.errorf(p.ID, "position %v is not finite or is outside ±%g m", p.Position, geom.MaxCoord)
			continue
		}
		if b := c.m.InsideBuilding(p.Position); b != "" {
			c.warnf(p.ID, "is inside building %s, so no sound reaches it", b)
		}
	}
	return c.m, c.diags
}

type compiler struct {
	s     *Scene
	m     *Model
	ids   map[string]bool
	diags []Diagnostic
}

func (c *compiler) errorf(obj, f string, a ...any) {
	c.diags = append(c.diags, Diagnostic{Error, obj, fmt.Sprintf(f, a...)})
}

func (c *compiler) warnf(obj, f string, a ...any) {
	c.diags = append(c.diags, Diagnostic{Warning, obj, fmt.Sprintf(f, a...)})
}

func (c *compiler) object(o *Object) {
	if o.ID == "" {
		c.errorf("", "object with kind %q has no id", o.Kind)
		return
	}
	if c.ids[o.ID] {
		c.errorf(o.ID, "duplicate id")
		return
	}
	c.ids[o.ID] = true
	if o.Disabled {
		return
	}
	mat, ok := c.s.Material(o.Material)
	if !ok {
		c.errorf(o.ID, "unknown material %q", o.Material)
		return
	}
	for i, a := range mat.Absorption {
		if !(a >= 0 && a <= 1) {
			c.errorf(o.ID, "material %q absorption in band %d is %v, outside [0, 1]", o.Material, i, a)
			return
		}
	}
	switch o.Kind {
	case Building:
		c.building(o, mat)
	case Ground:
		c.ground(o, mat)
	case Wall:
		c.wall(o, mat)
	default:
		c.errorf(o.ID, "unknown kind %q", o.Kind)
	}
}

func (c *compiler) ring(o *Object) ([][2]float64, bool) {
	for _, p := range o.Footprint {
		if !finite(p[0]) || !finite(p[1]) || math.Abs(p[0]) > geom.MaxCoord || math.Abs(p[1]) > geom.MaxCoord {
			c.errorf(o.ID, "footprint point %v is not finite or is outside ±%g m", p, geom.MaxCoord)
			return nil, false
		}
	}
	if len(o.Footprint) > MaxCorners {
		c.errorf(o.ID, "footprint has %d points; the most is %d", len(o.Footprint), MaxCorners)
		return nil, false
	}
	r := cleanRing(o.Footprint)
	if len(r) < 3 {
		c.errorf(o.ID, "footprint has %d distinct corners after removing duplicates and straight-line points; need 3", len(r))
		return nil, false
	}
	if len(r) != len(o.Footprint) {
		c.warnf(o.ID, "footprint had %d points, %d after removing repeats and straight-line points", len(o.Footprint), len(r))
	}
	if selfIntersects(r) {
		c.errorf(o.ID, "footprint crosses itself")
		return nil, false
	}
	if signedArea(r) < 0 {
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
	}
	return r, true
}

// MaxCorners is the most points a footprint may have. Checking that a
// footprint does not cross itself and cutting its roof into triangles
// both take time that grows with the square of the corners; the largest
// building in the Toronto import has a few hundred.
const MaxCorners = 4096

func (c *compiler) building(o *Object, mat Material) {
	if !(o.Height > 0) || !inRange(o.Base) || !inRange(o.Base+o.Height) {
		c.errorf(o.ID, "height %v must be positive, and base %v and top within ±%g m", o.Height, o.Base, geom.MaxCoord)
		return
	}
	r, ok := c.ring(o)
	if !ok {
		return
	}
	z0, z1 := o.Base, o.Base+o.Height
	// One wall per edge. With a counter-clockwise footprint, (a, b, b+up)
	// winds so the normal points out of the building.
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		p0, p1 := geom.V(a[0], a[1], z0), geom.V(b[0], b[1], z0)
		p2, p3 := geom.V(b[0], b[1], z1), geom.V(a[0], a[1], z1)
		c.surface(o, mat, fmt.Sprintf("wall %d-%d", i+1, (i+1)%len(r)+1), []geom.Triangle{geom.Tri(p0, p1, p2), geom.Tri(p0, p2, p3)})
	}
	c.cap(o, mat, "roof", r, z1)
	c.m.Solids = append(c.m.Solids, Solid{Object: o.ID, Ring: r, Z0: z0, Z1: z1})
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		c.edge(o, geom.V(a[0], a[1], z1), geom.V(b[0], b[1], z1), fmt.Sprintf("roof %d-%d", i+1, (i+1)%len(r)+1))
		// A corner is convex, and so sticks out for sound to bend
		// round, when the footprint turns left there. Inside corners
		// are not edges anything can diffract off.
		p := r[(i+len(r)-1)%len(r)]
		if cross2(p, a, b) > 0 {
			c.edge(o, geom.V(a[0], a[1], z0), geom.V(a[0], a[1], z1), fmt.Sprintf("corner %d", i+1))
		}
	}
	// No floor: buildings stand on the ground, and a floor would only
	// ever be hit from inside the building.
}

func (c *compiler) ground(o *Object, mat Material) {
	if !inRange(o.Base) {
		c.errorf(o.ID, "base %v is not finite or is outside ±%g m", o.Base, geom.MaxCoord)
		return
	}
	r, ok := c.ring(o)
	if !ok {
		return
	}
	c.cap(o, mat, "top", r, o.Base)
}

// cap triangulates a horizontal polygon at height z, facing up.
func (c *compiler) cap(o *Object, mat Material, label string, r [][2]float64, z float64) {
	idx, err := triangulate(r)
	if err != nil {
		c.errorf(o.ID, "could not triangulate the footprint: %v", err)
		return
	}
	tris := make([]geom.Triangle, 0, len(idx))
	for _, t := range idx {
		a, b, cc := r[t[0]], r[t[1]], r[t[2]]
		tri := geom.Tri(geom.V(a[0], a[1], z), geom.V(b[0], b[1], z), geom.V(cc[0], cc[1], z))
		tris = append(tris, tri)
	}
	c.surface(o, mat, label, tris)
}

func (c *compiler) wall(o *Object, mat Material) {
	if len(o.Polygon) < 3 {
		c.errorf(o.ID, "wall polygon has %d points; need 3", len(o.Polygon))
		return
	}
	for _, p := range o.Polygon {
		if !p.IsFinite() || outOfRange(p) {
			c.errorf(o.ID, "wall point %v is not finite or is outside ±%g m", p, geom.MaxCoord)
			return
		}
	}
	pl, dev, ok := planeOf(o.Polygon)
	if !ok {
		c.errorf(o.ID, "wall polygon has no area")
		return
	}
	if dev > 1e-3 {
		c.errorf(o.ID, "wall polygon is not planar: a corner is %.3g m off its best-fit plane", dev)
		return
	}
	poly := o.Polygon
	if dev > 1e-9 {
		// Close enough to accept, but the surface takes its plane from
		// its first triangle, and a reflection that lands on another
		// triangle off that plane would be thrown out. Put the corners
		// on the best-fit plane. A polygon flat to rounding error is
		// left as written.
		poly = make([]geom.Vec3, len(o.Polygon))
		for i, p := range o.Polygon {
			poly[i] = p.Sub(pl.N.Scale(pl.Dist(p)))
		}
	}
	// Project to the plane's dominant 2D axes, triangulate there.
	u, v := planeAxes(pl.N)
	ring := make([][2]float64, len(poly))
	for i, p := range poly {
		ring[i] = [2]float64{p.Dot(u), p.Dot(v)}
	}
	ccw := signedArea(ring) >= 0
	if !ccw {
		for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
			ring[i], ring[j] = ring[j], ring[i]
		}
	}
	if selfIntersects(ring) {
		c.errorf(o.ID, "wall polygon crosses itself")
		return
	}
	idx, err := triangulate(ring)
	if err != nil {
		c.errorf(o.ID, "could not triangulate the wall: %v", err)
		return
	}
	n := len(poly)
	at := func(k int) geom.Vec3 { // map back through the reversal
		if !ccw {
			k = n - 1 - k
		}
		return poly[k]
	}
	tris := make([]geom.Triangle, 0, len(idx))
	for _, t := range idx {
		tris = append(tris, geom.Tri(at(t[0]), at(t[1]), at(t[2])))
	}
	c.surface(o, mat, "face", tris)
	// Every edge of a thin wall diffracts, except a level edge along its
	// lowest point: that is where the wall meets the ground, and a path
	// "under" it would have to go through the ground.
	// Labels say which kind of edge it is, so "round barrier top 3-4" reads
	// as over the wall and "end 2-3" as round one end of it.
	low, high := math.Inf(1), math.Inf(-1)
	for _, p := range poly {
		low, high = min(low, p.Z), max(high, p.Z)
	}
	for i := range poly {
		a, b := poly[i], poly[(i+1)%n]
		level := math.Abs(a.Z-b.Z) < 1e-3
		if level && math.Abs(a.Z-low) < 1e-3 {
			continue
		}
		kind := "edge"
		switch {
		case level && math.Abs(a.Z-high) < 1e-3:
			kind = "top"
		case math.Hypot(a.X-b.X, a.Y-b.Y) < 1e-3:
			kind = "end"
		}
		c.edge(o, a, b, fmt.Sprintf("%s %d-%d", kind, i+1, (i+1)%n+1))
	}
}

func (c *compiler) edge(o *Object, a, b geom.Vec3, label string) {
	if a.Dist(b) < 1e-3 {
		return
	}
	c.m.Edges = append(c.m.Edges, Edge{A: a, B: b, Object: o.ID, Label: label, Thin: o.Kind == Wall})
}

// cross2 is the z component of (b−a)×(c−b): positive when the path a→b→c
// turns left.
func cross2(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-b[1]) - (b[1]-a[1])*(c[0]-b[0])
}

// planeAxes returns two unit vectors spanning the plane with normal n.
func planeAxes(n geom.Vec3) (geom.Vec3, geom.Vec3) {
	ref := geom.V(0, 0, 1)
	if math.Abs(n.Z) > 0.9 {
		ref = geom.V(1, 0, 0)
	}
	u, _ := ref.Cross(n).Unit()
	return u, n.Cross(u)
}

func (c *compiler) surface(o *Object, mat Material, label string, tris []geom.Triangle) {
	s := Surface{Object: o.ID, Label: label, Material: o.Material, Mat: mat, TwoSided: o.Kind == Wall}
	var pl geom.Plane
	havePlane := false
	for _, t := range tris {
		if t.Degenerate() {
			c.warnf(o.ID, "skipped a degenerate triangle %v", t)
			continue
		}
		if !havePlane {
			pl, _ = geom.PlaneFromTriangle(t)
			havePlane = true
		}
		s.Tris = append(s.Tris, len(c.m.Tris))
		c.m.Tris = append(c.m.Tris, t)
		c.m.TriSurface = append(c.m.TriSurface, int32(len(c.m.Surfaces)))
		c.m.Bounds = c.m.Bounds.Union(t.Bounds())
		s.Area += t.Area()
	}
	if !havePlane {
		return
	}
	s.Plane = pl
	c.m.Surfaces = append(c.m.Surfaces, s)
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// inRange reports whether f is a coordinate the solver can work with.
func inRange(f float64) bool { return math.Abs(f) <= geom.MaxCoord }

func outOfRange(p geom.Vec3) bool {
	return math.Abs(p.X) > geom.MaxCoord || math.Abs(p.Y) > geom.MaxCoord || math.Abs(p.Z) > geom.MaxCoord
}
