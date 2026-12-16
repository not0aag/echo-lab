// Package report turns engine results into the JSON shapes that the
// command line tool prints and the local server returns, so both speak the
// same format.
package report

import (
	"math"
	"slices"
	"strings"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// Path is one path from source to listener.
type Path struct {
	Order   int         `json:"order"`
	DelayMS float64     `json:"delay_ms"`
	Length  float64     `json:"length_m"`
	LevelDB []float64   `json:"level_db"`
	Via     []string    `json:"via"`
	Edges   []string    `json:"edges"`
	Points  []geom.Vec3 `json:"points"`
}

// PathList is every path to one listener, with the band centres the levels
// refer to.
type PathList struct {
	Bands []float64 `json:"bands_hz"`
	Paths []Path    `json:"paths"`
}

// Paths describes paths found in model m.
func Paths(m *scene.Model, paths []acoustics.Path) PathList {
	res := PathList{Bands: slices.Clone(band.Centers[:]), Paths: []Path{}}
	for _, p := range paths {
		l := p.Level()
		jp := Path{Order: p.Order(), DelayMS: p.Delay * 1e3, Length: p.Length, LevelDB: l[:], Points: p.Points, Via: []string{}, Edges: EdgeNames(m, p)}
		for _, i := range p.Surfaces {
			jp.Via = append(jp.Via, m.Surfaces[i].Object)
		}
		res.Paths = append(res.Paths, jp)
	}
	return res
}

// Via is a short description of a path for a table: "direct", the objects
// it reflects off, or the edges it bends round.
func Via(m *scene.Model, p acoustics.Path) string {
	if p.Diffractions() > 0 {
		return "round " + strings.Join(EdgeNames(m, p), " → ")
	}
	if p.Order() == 0 {
		return "direct"
	}
	var parts []string
	for _, i := range p.Surfaces {
		parts = append(parts, m.Surfaces[i].Object)
	}
	return strings.Join(parts, " → ")
}

// EdgeNames names the edges a path bends round, such as "barrier top 3-4".
func EdgeNames(m *scene.Model, p acoustics.Path) []string {
	out := []string{}
	for _, i := range p.Edges {
		e := m.Edges[i]
		out = append(out, e.Object+" "+e.Label)
	}
	return out
}

// Field is a level map with null where nothing arrives.
type Field struct {
	Source  string     `json:"source"`
	Min     [2]float64 `json:"min"`
	Step    float64    `json:"step"`
	Height  float64    `json:"height"`
	NX      int        `json:"nx"`
	NY      int        `json:"ny"`
	LevelDB []*float64 `json:"level_db"`
	Direct  []bool     `json:"direct"`
}

// Grid describes a computed grid, levels rounded to 0.01 dB.
func Grid(fl *sim.Field, source string) Field {
	o := Field{Source: source, Min: fl.Grid.Min, Step: fl.Grid.Step, Height: fl.Grid.Height, NX: fl.NX, NY: fl.NY,
		LevelDB: make([]*float64, 0, len(fl.Cells)), Direct: make([]bool, 0, len(fl.Cells))}
	for _, c := range fl.Cells {
		var p *float64
		if l := c.Level(); !math.IsInf(l, 0) && !math.IsNaN(l) {
			r := math.Round(l*100) / 100
			p = &r
		}
		o.LevelDB = append(o.LevelDB, p)
		o.Direct = append(o.Direct, c.Direct)
	}
	return o
}

// Listener is how one listener differs between two variants.
type Listener struct {
	ID       string                   `json:"id"`
	Moved    bool                     `json:"moved"`
	LevelA   []float64                `json:"level_a_db"`
	LevelB   []float64                `json:"level_b_db"`
	OverallA *float64                 `json:"overall_a_db"`
	OverallB *float64                 `json:"overall_b_db"`
	OnlyA    []experiment.PathSummary `json:"only_in_a"`
	OnlyB    []experiment.PathSummary `json:"only_in_b"`
	Changed  []experiment.PathChange  `json:"changed"`
	Same     int                      `json:"unchanged"`
}

// Comparison is a comparison of two variants.
type Comparison struct {
	A         string               `json:"a"`
	B         string               `json:"b"`
	ChangesA  []string             `json:"changes_a"`
	ChangesB  []string             `json:"changes_b"`
	Listeners []Listener           `json:"listeners"`
	Grid      *experiment.GridDiff `json:"grid,omitempty"`
}

// Compare describes c. A listener that hears nothing has a null overall
// level, since JSON has no -Inf.
func Compare(c *experiment.Comparison) Comparison {
	res := Comparison{A: c.A, B: c.B, ChangesA: nonNil(c.OpsA), ChangesB: nonNil(c.OpsB), Listeners: []Listener{}, Grid: c.Grid}
	for _, l := range c.Listeners {
		res.Listeners = append(res.Listeners, Listener{
			ID: l.ID, Moved: l.Moved, LevelA: l.LevelA, LevelB: l.LevelB,
			OverallA: finite(l.OverallA), OverallB: finite(l.OverallB),
			OnlyA: nonNil(l.Lost), OnlyB: nonNil(l.New), Changed: nonNil(l.Changed), Same: l.Same,
		})
	}
	return res
}

// Point is a source or listener.
type Point struct {
	ID       string    `json:"id"`
	Position geom.Vec3 `json:"position"`
}

// Material is how much surface is made of one material.
type Material struct {
	Name  string  `json:"name"`
	AreaM float64 `json:"area_m2"`
}

// Scene summarises a compiled scene.
type Scene struct {
	Name      string `json:"name"`
	Objects   int    `json:"objects"`
	Surfaces  int    `json:"surfaces"`
	Edges     int    `json:"edges"`
	Triangles int    `json:"triangles"`
	// Min and Max bound the geometry; both are null for a scene with
	// none.
	Min       *geom.Vec3 `json:"min"`
	Max       *geom.Vec3 `json:"max"`
	Sources   []Point    `json:"sources"`
	Listeners []Point    `json:"listeners"`
	Materials []Material `json:"materials"`
	Warnings  []string   `json:"warnings"`
}

// Summary describes scene s compiled to m with diagnostics diags.
func Summary(s *scene.Scene, m *scene.Model, diags []scene.Diagnostic) Scene {
	r := Scene{Name: s.Name, Objects: len(s.Objects), Surfaces: len(m.Surfaces), Edges: len(m.Edges), Triangles: len(m.Tris),
		Sources: points(s.Sources), Listeners: points(s.Listeners), Materials: []Material{}, Warnings: []string{}}
	if !m.Bounds.IsEmpty() {
		lo, hi := m.Bounds.Min, m.Bounds.Max
		r.Min, r.Max = &lo, &hi
	}
	area := map[string]float64{}
	for _, sf := range m.Surfaces {
		area[sf.Material] += sf.Area
	}
	for name, a := range area {
		r.Materials = append(r.Materials, Material{Name: name, AreaM: a})
	}
	slices.SortFunc(r.Materials, func(a, b Material) int { return strings.Compare(a.Name, b.Name) })
	for _, d := range diags {
		r.Warnings = append(r.Warnings, d.String())
	}
	return r
}

func points(ps []scene.Point) []Point {
	out := []Point{}
	for _, p := range ps {
		out = append(out, Point{ID: p.ID, Position: p.Position})
	}
	return out
}

func finite(v float64) *float64 {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return nil
	}
	return &v
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
