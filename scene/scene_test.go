package scene

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/geom"
)

func box(id string, x0, y0, x1, y1, h float64) Object {
	return Object{ID: id, Kind: Building, Material: "brickwork", Height: h,
		Footprint: [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}}
}

func TestBuildingWallsFaceOutward(t *testing.T) {
	for _, name := range []string{"ccw", "cw"} {
		t.Run(name, func(t *testing.T) {
			o := box("b", 0, 0, 10, 20, 15)
			if name == "cw" {
				fp := o.Footprint
				o.Footprint = [][2]float64{fp[0], fp[3], fp[2], fp[1]}
			}
			m, diags := Compile(&Scene{Objects: []Object{o}})
			if len(diags) != 0 {
				t.Fatalf("diagnostics: %v", diags)
			}
			if len(m.Surfaces) != 5 { // four walls and a roof
				t.Fatalf("%d surfaces, want 5", len(m.Surfaces))
			}
			centre := geom.V(5, 10, 7.5)
			for i, s := range m.Surfaces {
				if s.Plane.Dist(centre) >= 0 {
					t.Errorf("surface %d faces into the building (normal %v)", i, s.Plane.N)
				}
			}
			roof := m.Surfaces[4]
			if math.Abs(roof.Area-200) > 1e-9 || roof.Plane.N != geom.V(0, 0, 1) {
				t.Errorf("roof area %v normal %v", roof.Area, roof.Plane.N)
			}
		})
	}
}

func TestConcaveFootprintTriangulatesToItsArea(t *testing.T) {
	// An L-shaped building, plus a repeated closing point and a vertex in
	// the middle of an edge, both of which real exports contain.
	o := Object{ID: "L", Kind: Building, Material: "concrete", Height: 3, Footprint: [][2]float64{
		{0, 0}, {5, 0}, {10, 0}, {10, 4}, {4, 4}, {4, 10}, {0, 10}, {0, 0},
	}}
	m, diags := Compile(&Scene{Objects: []Object{o}})
	if len(diags) != 1 || diags[0].Severity != Warning {
		t.Fatalf("want one warning about removed points, got %v", diags)
	}
	roof := m.Surfaces[len(m.Surfaces)-1]
	if want := 10*4 + 4*6.0; math.Abs(roof.Area-want) > 1e-9 {
		t.Fatalf("roof area %v, want %v", roof.Area, want)
	}
	if got := len(m.Surfaces) - 1; got != 6 {
		t.Fatalf("%d walls, want 6 (the mid-edge vertex must not split a wall)", got)
	}
}

func TestBadObjectsAreReportedNotDropped(t *testing.T) {
	cases := []struct {
		name string
		obj  Object
		want string
	}{
		{"bowtie", Object{ID: "x", Kind: Building, Material: "concrete", Height: 3,
			Footprint: [][2]float64{{0, 0}, {1, 1}, {1, 0}, {0, 1}}}, "crosses itself"},
		{"no height", box("x", 0, 0, 1, 1, 0), "height"},
		{"NaN height", box("x", 0, 0, 1, 1, math.NaN()), "height"},
		{"too few points", Object{ID: "x", Kind: Building, Material: "concrete", Height: 1,
			Footprint: [][2]float64{{0, 0}, {1, 0}, {1, 0}}}, "distinct corners"},
		{"unknown material", Object{ID: "x", Kind: Building, Material: "cheese", Height: 1,
			Footprint: [][2]float64{{0, 0}, {1, 0}, {0, 1}}}, "unknown material"},
		{"far away", box("x", 0, 0, 2e5, 1, 1), "outside"},
		{"non-planar wall", Object{ID: "x", Kind: Wall, Material: "concrete",
			Polygon: []geom.Vec3{geom.V(0, 0, 0), geom.V(1, 0, 0), geom.V(1, 0, 1), geom.V(0, 0.5, 1)}}, "not planar"},
		{"unknown kind", Object{ID: "x", Kind: "tree", Material: "concrete"}, "unknown kind"},
		{"base far up", func() Object { o := box("x", 0, 0, 1, 1, 1); o.Base = 2e5; return o }(), "base"},
		{"top far up", box("x", 0, 0, 1, 1, 1.5e5), "top"},
		{"ground far down", Object{ID: "x", Kind: Ground, Material: "pavement", Base: math.Inf(-1),
			Footprint: [][2]float64{{0, 0}, {1, 0}, {0, 1}}}, "base"},
		{"too many corners", Object{ID: "x", Kind: Building, Material: "concrete", Height: 1,
			Footprint: circle(MaxCorners + 1)}, "the most is"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, diags := Compile(&Scene{Objects: []Object{c.obj}})
			if len(m.Surfaces) != 0 {
				t.Errorf("bad object produced %d surfaces", len(m.Surfaces))
			}
			if len(diags) == 0 || diags[len(diags)-1].Severity != Error || !strings.Contains(diags[len(diags)-1].Msg, c.want) {
				t.Fatalf("diagnostics %v, want an error mentioning %q", diags, c.want)
			}
		})
	}
}

func TestDuplicateAndDisabled(t *testing.T) {
	a, b := box("a", 0, 0, 1, 1, 1), box("a", 5, 5, 6, 6, 1)
	off := box("off", 10, 10, 11, 11, 1)
	off.Disabled = true
	m, diags := Compile(&Scene{Objects: []Object{a, b, off}})
	if len(m.Surfaces) != 5 {
		t.Fatalf("%d surfaces, want 5 (only the first 'a')", len(m.Surfaces))
	}
	if len(diags) != 1 || !strings.Contains(diags[0].Msg, "duplicate") {
		t.Fatalf("diagnostics %v", diags)
	}
}

func TestWallEitherWinding(t *testing.T) {
	for _, rev := range []bool{false, true} {
		poly := []geom.Vec3{geom.V(0, 0, 0), geom.V(4, 0, 0), geom.V(4, 0, 3), geom.V(0, 0, 3)}
		if rev {
			poly = []geom.Vec3{poly[3], poly[2], poly[1], poly[0]}
		}
		m, diags := Compile(&Scene{Objects: []Object{{ID: "w", Kind: Wall, Material: "rigid", Polygon: poly}}})
		if len(diags) != 0 || len(m.Surfaces) != 1 || math.Abs(m.Surfaces[0].Area-12) > 1e-12 {
			t.Fatalf("rev=%v: diags %v, surfaces %d", rev, diags, len(m.Surfaces))
		}
	}
}

func TestRoundTrip(t *testing.T) {
	s := &Scene{Name: "two blocks", Objects: []Object{box("a", 0, 0, 1, 1, 1)},
		Sources:   []Point{{ID: "s", Position: geom.V(1, 2, 3)}},
		Materials: map[string]Material{"mine": {Source: "test"}}}
	var buf bytes.Buffer
	if err := Encode(&buf, s); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"position": [`) {
		t.Fatalf("vectors should be written as arrays:\n%s", buf.String())
	}
	got, err := Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != s.Name || got.Sources[0].Position != s.Sources[0].Position || len(got.Objects) != 1 {
		t.Fatalf("round trip changed the scene: %+v", got)
	}
}

func TestDecodeRejects(t *testing.T) {
	cases := map[string]string{
		"wrong format":  `{"format":"other","version":1,"objects":[]}`,
		"wrong version": `{"format":"echo-scene","version":2,"objects":[]}`,
		"unknown field": `{"format":"echo-scene","version":1,"objects":[],"colour":"red"}`,
		"trailing data": `{"format":"echo-scene","version":1,"objects":[]} {}`,
		"bad vector":    `{"format":"echo-scene","version":1,"objects":[],"sources":[{"id":"s","position":[1,2]}]}`,
		"not json":      `hello`,
	}
	for name, in := range cases {
		if _, err := Decode(strings.NewReader(in)); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: err = %v, want ErrFormat", name, err)
		}
	}
}

func TestCloneIsDeep(t *testing.T) {
	s := &Scene{Objects: []Object{box("a", 0, 0, 1, 1, 1)}}
	c := s.Clone()
	c.Objects[0].Footprint[0][0] = 99
	c.Objects[0].Height = 50
	if s.Objects[0].Footprint[0][0] != 0 || s.Objects[0].Height != 1 {
		t.Fatal("editing the clone changed the original")
	}
}

func FuzzDecodeCompile(f *testing.F) {
	f.Add([]byte(`{"format":"echo-scene","version":1,"objects":[{"id":"a","kind":"building","material":"concrete","height":3,"footprint":[[0,0],[1,0],[1,1],[0,1]]}]}`))
	f.Add([]byte(`{"format":"echo-scene","version":1,"objects":[{"id":"w","kind":"wall","material":"rigid","polygon":[[0,0,0],[1,0,0],[0,0,1]]}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		m, _ := Compile(s)
		for _, tri := range m.Tris {
			if !tri.A.IsFinite() || !tri.B.IsFinite() || !tri.C.IsFinite() {
				t.Fatalf("non-finite triangle %v", tri)
			}
		}
	})
}

func TestPointInsideBuilding(t *testing.T) {
	s := &Scene{
		Objects: []Object{{ID: "block", Kind: Building, Material: "concrete", Height: 10,
			Footprint: [][2]float64{{0, 0}, {10, 0}, {10, 10}, {0, 10}}}},
		Sources:   []Point{{ID: "in", Position: geom.V(5, 5, 1.5)}, {ID: "above", Position: geom.V(5, 5, 12)}},
		Listeners: []Point{{ID: "out", Position: geom.V(15, 5, 1.5)}},
	}
	_, diags := Compile(s)
	if len(diags) != 1 || diags[0].Object != "in" || diags[0].Severity != Warning || !strings.Contains(diags[0].Msg, "block") {
		t.Errorf("diagnostics %v", diags)
	}
}

func circle(n int) [][2]float64 {
	out := make([][2]float64, n)
	for i := range out {
		a := 2 * math.Pi * float64(i) / float64(n)
		out[i] = [2]float64{10 * math.Cos(a), 10 * math.Sin(a)}
	}
	return out
}

func TestPointIDs(t *testing.T) {
	at := geom.V(5, 5, 1.5)
	cases := map[string]Scene{
		"no id":        {Sources: []Point{{Position: at}}},
		"two sources":  {Sources: []Point{{ID: "a", Position: at}, {ID: "a", Position: at}}},
		"two listener": {Listeners: []Point{{ID: "b", Position: at}, {ID: "b", Position: at}}},
	}
	for name, s := range cases {
		_, diags := Compile(&s)
		if len(diags) != 1 || diags[0].Severity != Error {
			t.Errorf("%s: diagnostics %v, want one error", name, diags)
		}
	}
	// A source and a listener may share a name; they are picked from
	// different lists.
	s := Scene{Sources: []Point{{ID: "a", Position: at}}, Listeners: []Point{{ID: "a", Position: at}}}
	if _, diags := Compile(&s); len(diags) != 0 {
		t.Errorf("a source and a listener both called a: %v", diags)
	}
}

func TestNearlyFlatWallLiesOnOnePlane(t *testing.T) {
	// The fourth corner is half a millimetre off the plane of the other
	// three: accepted, and flattened.
	w := Object{ID: "w", Kind: Wall, Material: "concrete",
		Polygon: []geom.Vec3{geom.V(0, 0, 0), geom.V(10, 0, 0), geom.V(10, 0, 4), geom.V(0, 0.0005, 4)}}
	m, diags := Compile(&Scene{Objects: []Object{w}})
	if len(diags) != 0 || len(m.Surfaces) != 1 {
		t.Fatalf("diagnostics %v, %d surfaces", diags, len(m.Surfaces))
	}
	s := m.Surfaces[0]
	for _, ti := range s.Tris {
		tr := m.Tris[ti]
		for _, p := range []geom.Vec3{tr.A, tr.B, tr.C} {
			if d := math.Abs(s.Plane.Dist(p)); d > 1e-9 {
				t.Errorf("corner %v is %.2g m off the surface's plane", p, d)
			}
		}
	}
}
