package osm

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// Options controls Import. The zero value works.
type Options struct {
	// Name is the scene's name.
	Name string
	// Origin is the position that becomes (0, 0). Zero means the middle
	// of the box around everything imported.
	Origin *LatLon
	// Box, if set, keeps only buildings whose centre lies inside it:
	// south, west, north, east in degrees. Overpass returns everything
	// that touches the box it was asked about, so the edges are ragged
	// without it.
	Box *[4]float64
	// DefaultHeight in metres for buildings with no height or level
	// count. Zero means 10.
	DefaultHeight float64
	// Material for buildings whose tags do not name one. Empty means
	// "concrete".
	Material string
	// Ground, if set, adds a ground plane of this material under the box
	// round the buildings.
	Ground string
	// Retrieved is when the data was downloaded, for the provenance.
	Retrieved string
	// Sources and Listeners are placed on the map by position, 1.5 m up
	// unless Height says otherwise.
	Sources, Listeners []Place
}

// Place is a named position for a source or listener.
type Place struct {
	ID     string
	At     LatLon
	Height float64
}

// Stats says what Import did, for the user to check.
type Stats struct {
	Buildings  int // objects written
	Parts      int // of which building:part
	Outlines   int // building outlines left out because parts describe them
	FromHeight int // heights from a height tag
	FromLevels int // heights from building:levels
	Guessed    int // heights from DefaultHeight
	Courtyards int // inner rings filled in
	Open       int // relation outer rings that would not close
	Outside    int // left out by Box
	TooFar     int // left out for having a corner more than MaxDistance from the origin
	Broken     int // left out because the scene compiler rejects the footprint, e.g. it crosses itself
	Degenerate int // fewer than three distinct corners or no area
}

// MaxDistance is how far from the origin, in metres, a corner may be.
// Past it the flat projection starts to bend distances by more than a
// part in a million, and a street study has no use for it anyway.
const MaxDistance = 10e3

// ErrNothing means no building survived the import.
var ErrNothing = errors.New("no buildings in the data")

type shape struct {
	id     string
	tags   map[string]string
	ring   []LatLon
	part   bool
	xy     [][2]float64
	centre [2]float64
}

// Import turns the buildings in d into a scene.
func Import(d *Data, o Options) (*scene.Scene, Stats, error) {
	var st Stats
	if o.DefaultHeight == 0 {
		o.DefaultHeight = 10
	}
	if o.Material == "" {
		o.Material = "concrete"
	}
	var shapes []shape
	for _, e := range d.Elements {
		_, isBuilding := e.Tags["building"]
		_, isPart := e.Tags["building:part"]
		if (!isBuilding && !isPart) || e.Tags["building"] == "no" || e.Tags["building:part"] == "no" {
			continue
		}
		switch e.Type {
		case "way":
			g := e.Geometry
			if len(g) < 4 || g[0] != g[len(g)-1] {
				st.Degenerate++
				continue
			}
			shapes = append(shapes, shape{id: fmt.Sprintf("way-%d", e.ID), tags: e.Tags, ring: g, part: isPart})
		case "relation":
			if e.Tags["type"] != "multipolygon" {
				continue
			}
			outer, open := rings(e.Members, "outer")
			inner, _ := rings(e.Members, "inner")
			st.Open += open
			st.Courtyards += len(inner)
			for k, r := range outer {
				id := fmt.Sprintf("relation-%d", e.ID)
				if len(outer) > 1 {
					id = fmt.Sprintf("%s-%d", id, k+1)
				}
				shapes = append(shapes, shape{id: id, tags: e.Tags, ring: r, part: isPart})
			}
		}
	}
	if len(shapes) == 0 {
		return nil, st, ErrNothing
	}

	origin := centre(shapes)
	if o.Origin != nil {
		origin = *o.Origin
	}
	proj := NewProjection(origin)
	kept := shapes[:0]
	for _, s := range shapes {
		c := ringCentre(s.ring)
		if b := o.Box; b != nil && !(c.Lat >= b[0] && c.Lat <= b[2] && c.Lon >= b[1] && c.Lon <= b[3]) {
			st.Outside++
			continue
		}
		s.xy = clean(proj, s.ring)
		if far(s.xy) {
			st.TooFar++
			continue
		}
		if len(s.xy) < 3 || math.Abs(area(s.xy)) < 1 {
			st.Degenerate++
			continue
		}
		s.centre = proj.XY(c)
		kept = append(kept, s)
	}
	shapes = kept

	// Simple 3D Buildings: when parts describe a building, its outline is
	// only there for 2D maps and is left out.
	var parts []shape
	for _, s := range shapes {
		if s.part {
			parts = append(parts, s)
		}
	}
	out := &scene.Scene{
		Name:   o.Name,
		Origin: &scene.GeoOrigin{Lat: origin.Lat, Lon: origin.Lon, CRS: "enu"},
		Provenance: []string{
			"Buildings from OpenStreetMap. " + Attribution + ".",
			"Heights from the height tag, else building:levels × 3 m, else a default; roofs are flat.",
		},
	}
	if o.Retrieved != "" {
		out.Provenance = append(out.Provenance, "Downloaded "+o.Retrieved+".")
	}
	lo, hi := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	for _, s := range shapes {
		if !s.part && hasPart(s, parts) {
			st.Outlines++
			continue
		}
		base, top, src := vertical(s.tags, o.DefaultHeight)
		obj := scene.Object{
			ID: s.id, Kind: scene.Building, Material: material(s.tags, o.Material),
			Footprint: s.xy, Base: round(base), Height: round(top - base),
		}
		if broken(obj) {
			st.Broken++
			continue
		}
		switch src {
		case FromHeight:
			st.FromHeight++
		case FromLevels:
			st.FromLevels++
		default:
			st.Guessed++
		}
		if s.part {
			st.Parts++
		}
		for _, q := range s.xy {
			lo = [2]float64{min(lo[0], q[0]), min(lo[1], q[1])}
			hi = [2]float64{max(hi[0], q[0]), max(hi[1], q[1])}
		}
		out.Objects = append(out.Objects, obj)
	}
	st.Buildings = len(out.Objects)
	if st.Buildings == 0 {
		return nil, st, ErrNothing
	}
	sort.SliceStable(out.Objects, func(i, j int) bool { return out.Objects[i].ID < out.Objects[j].ID })
	if o.Ground != "" {
		const pad = 20
		out.Objects = append(out.Objects, scene.Object{ID: "ground", Kind: scene.Ground, Material: o.Ground,
			Footprint: [][2]float64{
				{math.Floor(lo[0] - pad), math.Floor(lo[1] - pad)}, {math.Ceil(hi[0] + pad), math.Floor(lo[1] - pad)},
				{math.Ceil(hi[0] + pad), math.Ceil(hi[1] + pad)}, {math.Floor(lo[0] - pad), math.Ceil(hi[1] + pad)},
			}})
	}
	place := func(p Place) (scene.Point, error) {
		h := p.Height
		if h == 0 {
			h = 1.5
		}
		q := proj.XY(p.At)
		if far([][2]float64{q}) {
			return scene.Point{}, fmt.Errorf("%s is %.0f m from the buildings' origin, more than %g", p.ID, math.Hypot(q[0], q[1]), MaxDistance)
		}
		return scene.Point{ID: p.ID, Position: geom.V(round(q[0]), round(q[1]), h)}, nil
	}
	for _, p := range o.Sources {
		q, err := place(p)
		if err != nil {
			return nil, st, err
		}
		out.Sources = append(out.Sources, q)
	}
	for _, p := range o.Listeners {
		q, err := place(p)
		if err != nil {
			return nil, st, err
		}
		out.Listeners = append(out.Listeners, q)
	}
	return out, st, nil
}

// broken compiles a building on its own and reports whether the compiler
// refused it. Mapping errors such as a footprint that crosses itself are
// rare but real, and one should not stop a whole district loading.
func broken(o scene.Object) bool {
	_, diags := scene.Compile(&scene.Scene{Objects: []scene.Object{o}})
	for _, d := range diags {
		if d.Severity == scene.Error {
			return true
		}
	}
	return false
}

func far(pts [][2]float64) bool {
	for _, q := range pts {
		if !(math.Hypot(q[0], q[1]) <= MaxDistance) {
			return true
		}
	}
	return false
}

// round keeps centimetres: well inside the accuracy of the data, and it
// keeps the scene file readable.
func round(v float64) float64 { return math.Round(v*100) / 100 }

// clean projects a closed ring, drops the repeated last corner and any
// corner within 5 cm of the one before it.
func clean(p Projection, ring []LatLon) [][2]float64 {
	var out [][2]float64
	for _, q := range ring[:len(ring)-1] {
		v := p.XY(q)
		v = [2]float64{round(v[0]), round(v[1])}
		if n := len(out); n > 0 && math.Hypot(v[0]-out[n-1][0], v[1]-out[n-1][1]) < 0.05 {
			continue
		}
		out = append(out, v)
	}
	for len(out) > 1 && math.Hypot(out[0][0]-out[len(out)-1][0], out[0][1]-out[len(out)-1][1]) < 0.05 {
		out = out[:len(out)-1]
	}
	return out
}

// area is the signed area of a polygon, positive counter-clockwise.
func area(p [][2]float64) float64 {
	a := 0.0
	for i, q := range p {
		r := p[(i+1)%len(p)]
		a += q[0]*r[1] - r[0]*q[1]
	}
	return a / 2
}

// inside is the even-odd test for q in polygon p.
func inside(p [][2]float64, q [2]float64) bool {
	in := false
	for i, a := range p {
		b := p[(i+1)%len(p)]
		if (a[1] > q[1]) != (b[1] > q[1]) && q[0] < a[0]+(q[1]-a[1])/(b[1]-a[1])*(b[0]-a[0]) {
			in = !in
		}
	}
	return in
}

func hasPart(s shape, parts []shape) bool {
	for _, p := range parts {
		if inside(s.xy, p.centre) {
			return true
		}
	}
	return false
}

// ringCentre is the mean of a closed ring's corners, without the repeat.
func ringCentre(r []LatLon) LatLon {
	var c LatLon
	for _, q := range r[:len(r)-1] {
		c.Lat += q.Lat
		c.Lon += q.Lon
	}
	n := float64(len(r) - 1)
	return LatLon{c.Lat / n, c.Lon / n}
}

func centre(shapes []shape) LatLon {
	lo, hi := LatLon{90, 180}, LatLon{-90, -180}
	for _, s := range shapes {
		for _, q := range s.ring {
			lo = LatLon{min(lo.Lat, q.Lat), min(lo.Lon, q.Lon)}
			hi = LatLon{max(hi.Lat, q.Lat), max(hi.Lon, q.Lon)}
		}
	}
	return LatLon{(lo.Lat + hi.Lat) / 2, (lo.Lon + hi.Lon) / 2}
}
