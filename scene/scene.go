// Package scene describes the world a simulation runs in: buildings, walls
// and ground made of named materials, plus where the sound sources and
// listeners are.
//
// A Scene is what a user edits and what the file format stores. Compile
// turns it into a Model, the flat list of planar surfaces and triangles the
// solver works on. Keeping the two apart lets the editable description stay
// small and readable ("a 12 m brick building on this footprint") while the
// solver gets exactly the geometry it needs.
package scene

import "github.com/not0aag/echo-lab/geom"

// Scene is the editable description.
type Scene struct {
	Name string `json:"name,omitempty"`
	// Origin, when set, ties the local frame to the Earth so imported data
	// and exports can be placed on a map. The engine itself only ever sees
	// local metres.
	Origin *GeoOrigin `json:"origin,omitempty"`
	// Materials adds to or overrides Presets for this scene.
	Materials map[string]Material `json:"materials,omitempty"`
	Objects   []Object            `json:"objects"`
	Sources   []Point             `json:"sources,omitempty"`
	Listeners []Point             `json:"listeners,omitempty"`
	// Provenance lists where the geometry came from, for attribution.
	Provenance []string `json:"provenance,omitempty"`
}

// GeoOrigin is the geographic position of the local (0, 0, 0).
type GeoOrigin struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	// CRS names how the importer projected: an EPSG code such as
	// "EPSG:2952" for Toronto's MTM zone 10, or "enu" for metres east and
	// north on the plane touching the Earth at the origin, which is what
	// package osm writes.
	CRS string `json:"crs,omitempty"`
}

// Kind is the type of an Object.
type Kind string

const (
	// Building is a footprint extruded from Base to Base+Height: one wall
	// per footprint edge plus a flat roof.
	Building Kind = "building"
	// Wall is a single planar polygon given in 3D, such as a noise barrier.
	Wall Kind = "wall"
	// Ground is the horizontal polygon Footprint at height Base.
	Ground Kind = "ground"
)

// Object is one thing in the scene.
type Object struct {
	ID       string `json:"id"`
	Kind     Kind   `json:"kind"`
	Material string `json:"material"`
	// Footprint is the outline in plan (X, Y) for buildings and ground,
	// in either winding order.
	Footprint [][2]float64 `json:"footprint,omitempty"`
	Base      float64      `json:"base,omitempty"`
	Height    float64      `json:"height,omitempty"`
	// Polygon is the outline of a Wall in 3D. It must be planar.
	Polygon []geom.Vec3 `json:"polygon,omitempty"`
	// Disabled objects stay in the file but are left out of the model,
	// which is how "what if this building were gone" is expressed.
	Disabled bool `json:"disabled,omitempty"`
}

// Point is a named source or listener position.
type Point struct {
	ID       string    `json:"id"`
	Position geom.Vec3 `json:"position"`
}

// Material looks a name up in the scene's own materials, then the presets.
func (s *Scene) Material(name string) (Material, bool) {
	if m, ok := s.Materials[name]; ok {
		return m, true
	}
	m, ok := Presets[name]
	return m, ok
}

// Clone returns a deep copy, so one scene can be edited into another
// without the two sharing slices.
func (s *Scene) Clone() *Scene {
	c := *s
	if s.Origin != nil {
		o := *s.Origin
		c.Origin = &o
	}
	if s.Materials != nil {
		c.Materials = make(map[string]Material, len(s.Materials))
		for k, v := range s.Materials {
			c.Materials[k] = v
		}
	}
	c.Objects = make([]Object, len(s.Objects))
	for i, o := range s.Objects {
		o.Footprint = append([][2]float64(nil), o.Footprint...)
		o.Polygon = append([]geom.Vec3(nil), o.Polygon...)
		c.Objects[i] = o
	}
	c.Sources = append([]Point(nil), s.Sources...)
	c.Listeners = append([]Point(nil), s.Listeners...)
	c.Provenance = append([]string(nil), s.Provenance...)
	return &c
}
