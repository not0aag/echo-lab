package experiment

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// Op is one edit to a scene. Which fields it uses depends on Op:
//
//	remove    ID                 leave an object out
//	restore   ID                 put a removed object back
//	add       Object             add a new object
//	material  ID, Material       change what an object is made of
//	height    ID, Height         change a building's height
//	move      ID, Position       move a source or listener
//
// Any other field set on an op is an error, so a misplaced field is
// reported instead of silently doing nothing.
type Op struct {
	Op       string        `json:"op"`
	ID       string        `json:"id,omitempty"`
	Object   *scene.Object `json:"object,omitempty"`
	Material string        `json:"material,omitempty"`
	Height   float64       `json:"height,omitempty"`
	Position *geom.Vec3    `json:"position,omitempty"`
}

// fields lists which fields each op takes.
var fields = map[string][]string{
	"remove":   {"id"},
	"restore":  {"id"},
	"add":      {"object"},
	"material": {"id", "material"},
	"height":   {"id", "height"},
	"move":     {"id", "position"},
}

func (o Op) check() error {
	want, ok := fields[o.Op]
	if !ok {
		return fmt.Errorf("unknown op %q", o.Op)
	}
	set := []struct {
		name string
		has  bool
	}{
		{"id", o.ID != ""},
		{"object", o.Object != nil},
		{"material", o.Material != ""},
		{"height", o.Height != 0},
		{"position", o.Position != nil},
	}
	for _, f := range set {
		if f.has != slices.Contains(want, f.name) {
			if f.has {
				return fmt.Errorf("%q does not take %q", o.Op, f.name)
			}
			return fmt.Errorf("%q needs %q", o.Op, f.name)
		}
	}
	return nil
}

// String describes the edit for people.
func (o Op) String() string {
	switch o.Op {
	case "remove":
		return "remove " + o.ID
	case "restore":
		return "restore " + o.ID
	case "add":
		if o.Object == nil {
			return "add"
		}
		b := o.Object
		tall := b.Height
		if b.Kind == scene.Wall && len(b.Polygon) > 0 {
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, p := range b.Polygon {
				lo, hi = min(lo, p.Z), max(hi, p.Z)
			}
			tall = hi - lo
		}
		if b.Kind == scene.Ground {
			return fmt.Sprintf("add ground %s (%s)", b.ID, b.Material)
		}
		return fmt.Sprintf("add %s %s (%s, %g m tall)", b.Kind, b.ID, b.Material, tall)
	case "material":
		return fmt.Sprintf("make %s %s", o.ID, o.Material)
	case "height":
		return fmt.Sprintf("make %s %g m tall", o.ID, o.Height)
	case "move":
		if o.Position == nil {
			return "move " + o.ID
		}
		p := *o.Position
		return fmt.Sprintf("move %s to (%g, %g, %g)", o.ID, p.X, p.Y, p.Z)
	}
	return o.Op
}

// Apply returns a copy of s with the ops applied in order. s is not
// changed. It checks only what the edits themselves need (that an object
// exists, a material is known); whether the result is good geometry is
// for scene.Compile to say.
func Apply(s *scene.Scene, ops []Op) (*scene.Scene, error) {
	out := s.Clone()
	for i, o := range ops {
		if err := o.check(); err != nil {
			return nil, fmt.Errorf("op %d: %w", i+1, err)
		}
		if err := apply(out, o); err != nil {
			return nil, fmt.Errorf("op %d (%s): %w", i+1, o, err)
		}
	}
	return out, nil
}

func apply(s *scene.Scene, o Op) error {
	obj := func() (*scene.Object, error) {
		for i := range s.Objects {
			if s.Objects[i].ID == o.ID {
				return &s.Objects[i], nil
			}
		}
		return nil, fmt.Errorf("no object called %q", o.ID)
	}
	switch o.Op {
	case "remove", "restore":
		b, err := obj()
		if err != nil {
			return err
		}
		if b.Disabled == (o.Op == "remove") {
			return fmt.Errorf("%s is already %sd", o.ID, o.Op)
		}
		b.Disabled = o.Op == "remove"
	case "add":
		n := *o.Object
		if n.ID == "" {
			return errors.New("the new object has no id")
		}
		for _, b := range s.Objects {
			if b.ID == n.ID {
				return fmt.Errorf("there is already an object called %q", n.ID)
			}
		}
		if _, ok := s.Material(n.Material); !ok {
			return fmt.Errorf("unknown material %q", n.Material)
		}
		n.Footprint = slices.Clone(n.Footprint)
		n.Polygon = slices.Clone(n.Polygon)
		s.Objects = append(s.Objects, n)
	case "material":
		b, err := obj()
		if err != nil {
			return err
		}
		if _, ok := s.Material(o.Material); !ok {
			return fmt.Errorf("unknown material %q", o.Material)
		}
		b.Material = o.Material
	case "height":
		b, err := obj()
		if err != nil {
			return err
		}
		if b.Kind != scene.Building {
			return fmt.Errorf("%s is a %s; only buildings have a height", o.ID, b.Kind)
		}
		if !(o.Height > 0) || math.IsInf(o.Height, 0) {
			return fmt.Errorf("height %v must be positive", o.Height)
		}
		b.Height = o.Height
	case "move":
		p := *o.Position
		if !finite(p) {
			return fmt.Errorf("position %v is not finite", p)
		}
		for _, ps := range [][]scene.Point{s.Sources, s.Listeners} {
			for i := range ps {
				if ps[i].ID == o.ID {
					ps[i].Position = p
					return nil
				}
			}
		}
		return fmt.Errorf("no source or listener called %q", o.ID)
	}
	return nil
}

func finite(p geom.Vec3) bool {
	for _, v := range []float64{p.X, p.Y, p.Z} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
