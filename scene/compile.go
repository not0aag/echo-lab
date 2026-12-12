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
	Object   string // Object.ID it came from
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

// Model is the compiled, solver-ready form of a Scene.
type Model struct {
	Surfaces []Surface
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
	for _, p := range append(append([]Point(nil), s.Sources...), s.Listeners...) {
		if !p.Position.IsFinite() || outOfRange(p.Position) {
			c.errorf(p.ID, "position %v is not finite or is outside ±%g m", p.Position, geom.MaxCoord)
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

func (c *compiler) building(o *Object, mat Material) {
	if !(o.Height > 0) || !finite(o.Base) || o.Height > geom.MaxCoord {
		c.errorf(o.ID, "height %v must be positive (base %v)", o.Height, o.Base)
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
		c.surface(o, mat, []geom.Triangle{geom.Tri(p0, p1, p2), geom.Tri(p0, p2, p3)})
	}
	c.cap(o, mat, r, z1)
	// No floor: buildings stand on the ground, and a floor would only
	// ever be hit from inside the building.
}

func (c *compiler) ground(o *Object, mat Material) {
	r, ok := c.ring(o)
	if !ok {
		return
	}
	c.cap(o, mat, r, o.Base)
}

// cap triangulates a horizontal polygon at height z, facing up.
func (c *compiler) cap(o *Object, mat Material, r [][2]float64, z float64) {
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
	c.surface(o, mat, tris)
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
	// Project to the plane's dominant 2D axes, triangulate there.
	u, v := planeAxes(pl.N)
	ring := make([][2]float64, len(o.Polygon))
	for i, p := range o.Polygon {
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
	n := len(o.Polygon)
	at := func(k int) geom.Vec3 { // map back through the reversal
		if !ccw {
			k = n - 1 - k
		}
		return o.Polygon[k]
	}
	tris := make([]geom.Triangle, 0, len(idx))
	for _, t := range idx {
		tris = append(tris, geom.Tri(at(t[0]), at(t[1]), at(t[2])))
	}
	c.surface(o, mat, tris)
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

func (c *compiler) surface(o *Object, mat Material, tris []geom.Triangle) {
	s := Surface{Object: o.ID, Material: o.Material, Mat: mat, TwoSided: o.Kind == Wall}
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

func outOfRange(p geom.Vec3) bool {
	return math.Abs(p.X) > geom.MaxCoord || math.Abs(p.Y) > geom.MaxCoord || math.Abs(p.Z) > geom.MaxCoord
}
