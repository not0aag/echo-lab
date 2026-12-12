package osm

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/scene"
)

// The fixtures are made up: rectangles near King and John in Toronto,
// placed by metres from an origin and turned into degrees with the
// small-offset formulas the projection test checks.
var origin = LatLon{43.6460, -79.3895}

func at(east, north float64) LatLon {
	lat := origin.Lat * math.Pi / 180
	e2 := flattening * (2 - flattening)
	w := math.Sqrt(1 - e2*math.Sin(lat)*math.Sin(lat))
	m := semiMajor * (1 - e2) / (w * w * w) // meridian radius
	n := semiMajor / w                      // prime vertical radius
	return LatLon{origin.Lat + north/m*180/math.Pi, origin.Lon + east/(n*math.Cos(lat))*180/math.Pi}
}

func rect(x0, y0, x1, y1 float64) []LatLon {
	return []LatLon{at(x0, y0), at(x1, y0), at(x1, y1), at(x0, y1), at(x0, y0)}
}

func way(id int64, g []LatLon, tags ...string) Element {
	t := map[string]string{}
	for i := 0; i+1 < len(tags); i += 2 {
		t[tags[i]] = tags[i+1]
	}
	return Element{Type: "way", ID: id, Tags: t, Geometry: g}
}

func TestProjection(t *testing.T) {
	p := NewProjection(origin)
	if q := p.XY(origin); math.Hypot(q[0], q[1]) > 1e-9 {
		t.Errorf("origin maps to %v", q)
	}
	// Ten metres east and north by the radii of curvature: the plane and
	// the formulas agree to well under a millimetre that close.
	for _, c := range [][2]float64{{10, 0}, {0, 10}, {-7, 3}} {
		q := p.XY(at(c[0], c[1]))
		if math.Abs(q[0]-c[0]) > 1e-4 || math.Abs(q[1]-c[1]) > 1e-4 {
			t.Errorf("%v m maps to %v", c, q)
		}
	}
	// A kilometre north along the meridian: the meridian arc from the
	// series in Snyder (1987), eq. 3-21, against the straight line on the
	// plane, which is shorter by about d³/(24·M²).
	arc := func(lat float64) float64 {
		e2 := flattening * (2 - flattening)
		e4, e6 := e2*e2, e2*e2*e2
		φ := lat * math.Pi / 180
		return semiMajor * ((1-e2/4-3*e4/64-5*e6/256)*φ - (3*e2/8+3*e4/32+45*e6/1024)*math.Sin(2*φ) +
			(15*e4/256+45*e6/1024)*math.Sin(4*φ) - (35*e6/3072)*math.Sin(6*φ))
	}
	far := at(0, 1000)
	want := arc(far.Lat) - arc(origin.Lat)
	q := p.XY(far)
	if got := math.Hypot(q[0], q[1]); math.Abs(got-want) > 1e-3 {
		t.Errorf("1 km north: %.6f m on the plane, %.6f m along the meridian", got, want)
	}
}

func TestLength(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"12", 12, true}, {"12.5", 12.5, true}, {"12 m", 12, true}, {"12m", 12, true},
		{"40'", 12.192, true}, {"40 ft", 12.192, true}, {"12'6\"", 3.81, true},
		{"", 0, false}, {"12,5", 0, false}, {"tall", 0, false}, {"-3", 0, false},
		{"12'13\"", 0, false}, {"1e9", 0, false}, {"NaN", 0, false},
	}
	for _, c := range cases {
		got, ok := length(c.in)
		if ok != c.ok || (ok && math.Abs(got-c.want) > 1e-9) {
			t.Errorf("length(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestVertical(t *testing.T) {
	cases := []struct {
		tags      map[string]string
		base, top float64
		src       Source
	}{
		{map[string]string{"height": "25"}, 0, 25, FromHeight},
		{map[string]string{"height": "25", "building:levels": "3"}, 0, 25, FromHeight},
		{map[string]string{"building:levels": "4"}, 0, 12, FromLevels},
		{map[string]string{}, 0, 10, Guessed},
		{map[string]string{"min_height": "6", "height": "15"}, 6, 15, FromHeight},
		// A bridge between two towers: levels 3 to 5.
		{map[string]string{"building:min_level": "3", "building:levels": "5"}, 9, 15, FromLevels},
		// A height below the base is ignored rather than turned inside out.
		{map[string]string{"min_height": "20", "height": "8"}, 20, 23, Guessed},
	}
	for _, c := range cases {
		base, top, src := vertical(c.tags, 10)
		if base != c.base || top != c.top || src != c.src {
			t.Errorf("%v: %v to %v from %v, want %v to %v from %v", c.tags, base, top, src, c.base, c.top, c.src)
		}
	}
}

func TestRings(t *testing.T) {
	a, b, c, d := at(0, 0), at(30, 0), at(30, 20), at(0, 20)
	// One ring split into three ways, one of them backwards, given out of
	// order, and a way that goes nowhere.
	members := []Member{
		{Type: "way", Role: "outer", Geometry: []LatLon{c, d, a}},
		{Type: "way", Role: "outer", Geometry: []LatLon{b, a}},
		{Type: "way", Role: "outer", Geometry: []LatLon{b, c}},
		{Type: "way", Role: "inner", Geometry: []LatLon{at(5, 5), at(6, 5), at(6, 6), at(5, 5)}},
		{Type: "way", Role: "outer", Geometry: []LatLon{at(100, 0), at(110, 0)}},
	}
	closed, open := rings(members, "outer")
	if len(closed) != 1 || open != 1 {
		t.Fatalf("%d closed, %d open; want 1 and 1", len(closed), open)
	}
	if r := closed[0]; len(r) != 5 || r[0] != r[4] {
		t.Errorf("ring %v", r)
	}
}

func TestImport(t *testing.T) {
	tower := rect(-20, -15, 20, 15)
	d := &Data{Elements: []Element{
		way(1, rect(30, 0, 50, 12), "building", "yes", "height", "18", "building:material", "brick"),
		way(2, rect(30, 20, 45, 30), "building", "retail", "building:levels", "2"),
		way(3, rect(-60, 0, -40, 10), "building", "house"),
		// A tower drawn as an outline and two parts: the outline goes.
		way(4, tower, "building", "office", "height", "120"),
		way(5, rect(-20, -15, 0, 15), "building:part", "yes", "height", "120"),
		way(6, rect(0, -15, 20, 15), "building:part", "yes", "height", "40", "building:facade:material", "glass"),
		// Not buildings, or not closed, or too small.
		way(7, rect(60, 0, 70, 10), "amenity", "parking"),
		way(8, rect(60, 20, 70, 30)[:4], "building", "yes"),
		way(9, rect(80, 0, 80.5, 0.5), "building", "shed"),
		way(10, rect(90, 0, 100, 10), "building", "no"),
		{Type: "relation", ID: 20, Tags: map[string]string{"type": "multipolygon", "building": "yes", "height": "9"},
			Members: []Member{
				{Type: "way", Role: "outer", Geometry: rect(-60, 30, -30, 60)},
				{Type: "way", Role: "inner", Geometry: rect(-50, 40, -40, 50)},
			}},
		// A bow tie.
		way(11, []LatLon{at(0, 40), at(10, 50), at(10, 40), at(0, 46), at(0, 40)}, "building", "yes"),
		// Far outside the box.
		way(30, rect(2000, 2000, 2010, 2010), "building", "yes"),
	}}
	box := [4]float64{at(0, -500).Lat, at(-500, 0).Lon, at(0, 500).Lat, at(500, 0).Lon}
	s, st, err := Import(d, Options{Name: "test", Origin: &origin, Box: &box, Ground: "pavement", Retrieved: "2026-12-12",
		Sources: []Place{{ID: "busker", At: at(10, 20)}}, Listeners: []Place{{ID: "corner", At: at(-30, -20), Height: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	want := Stats{Buildings: 6, Parts: 2, Outlines: 1, FromHeight: 4, FromLevels: 1, Guessed: 1,
		Courtyards: 1, Outside: 1, Degenerate: 2, Broken: 1}
	if st != want {
		t.Errorf("stats %+v\nwant  %+v", st, want)
	}
	byID := map[string]scene.Object{}
	for _, o := range s.Objects {
		byID[o.ID] = o
	}
	if _, ok := byID["way-4"]; ok {
		t.Error("the tower's outline is still there")
	}
	for id, w := range map[string]struct {
		mat          string
		base, height float64
	}{
		"way-1": {"brickwork", 0, 18}, "way-2": {"concrete", 0, 6}, "way-3": {"concrete", 0, 10},
		"way-5": {"concrete", 0, 120}, "way-6": {"glass", 0, 40}, "relation-20": {"concrete", 0, 9},
	} {
		o, ok := byID[id]
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if o.Material != w.mat || o.Base != w.base || o.Height != w.height {
			t.Errorf("%s: %s from %v, %v high; want %s from %v, %v high", id, o.Material, o.Base, o.Height, w.mat, w.base, w.height)
		}
	}
	// Corners land where they were put, to the centimetre.
	fp := byID["way-1"].Footprint
	if len(fp) != 4 || fp[0] != [2]float64{30, 0} || fp[2] != [2]float64{50, 12} {
		t.Errorf("way-1 footprint %v", fp)
	}
	if g, ok := byID["ground"]; !ok || g.Kind != scene.Ground {
		t.Error("no ground")
	}
	if s.Sources[0].Position.X != 10 || s.Sources[0].Position.Y != 20 || s.Sources[0].Position.Z != 1.5 ||
		s.Listeners[0].Position.Z != 4 {
		t.Errorf("source %v, listener %v", s.Sources[0].Position, s.Listeners[0].Position)
	}
	if !strings.Contains(strings.Join(s.Provenance, " "), "© OpenStreetMap contributors") {
		t.Errorf("provenance %q lacks the attribution", s.Provenance)
	}
	// The result is a valid scene the solver accepts.
	if _, diags := scene.Compile(s); len(diags) > 0 {
		t.Errorf("compile: %v", diags)
	}
}

func TestDecode(t *testing.T) {
	good := `{"version":0.6,"generator":"Overpass API","elements":[{"type":"way","id":1,"tags":{"building":"yes"},"geometry":[{"lat":43.6,"lon":-79.4}]}]}`
	d, err := Decode(strings.NewReader(good))
	if err != nil || len(d.Elements) != 1 || d.Elements[0].Tags["building"] != "yes" {
		t.Fatalf("%v %+v", err, d)
	}
	for name, in := range map[string]string{
		"not JSON":    `<osm/>`,
		"no elements": `{"version":0.6}`,
		"bad node":    `{"elements":[{"type":"way","id":1,"geometry":[{"lat":91,"lon":0}]}]}`,
	} {
		if _, err := Decode(strings.NewReader(in)); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	cut := `{"elements":[],"remark":"runtime error: Query timed out"}`
	if _, err := Decode(strings.NewReader(cut)); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("a cut-short response gave %v", err)
	}
	far := Data{Elements: []Element{way(1, rect(0, 0, 10, 10), "building", "yes"), way(2, rect(20000, 0, 20010, 10), "building", "yes")}}
	if _, st, err := Import(&far, Options{Origin: &origin}); err != nil || st.TooFar != 1 || st.Buildings != 1 {
		t.Errorf("a building 20 km off: %+v, %v", st, err)
	}
	if _, _, err := Import(&far, Options{Origin: &origin, Sources: []Place{{ID: "x", At: at(0, 30000)}}}); err == nil {
		t.Error("a source 30 km off was accepted")
	}
	if _, _, err := Import(&Data{}, Options{}); !errors.Is(err, ErrNothing) {
		t.Errorf("empty import: %v", err)
	}
	b, _ := json.Marshal(Data{Elements: []Element{way(1, rect(0, 0, 10, 10), "building", "yes")}})
	if _, err := Decode(strings.NewReader(string(b))); err != nil {
		t.Errorf("round trip: %v", err)
	}
}

// FuzzImport feeds arbitrary responses through the decoder, the importer
// and the scene compiler, none of which may panic, and checks that a
// scene the importer accepts compiles without errors.
func FuzzImport(f *testing.F) {
	b, _ := json.Marshal(Data{Elements: []Element{
		way(1, rect(0, 0, 10, 10), "building", "yes", "height", "12'6\""),
		{Type: "relation", ID: 2, Tags: map[string]string{"type": "multipolygon", "building": "yes"},
			Members: []Member{{Type: "way", Role: "outer", Geometry: rect(20, 0, 30, 10)[:3]},
				{Type: "way", Role: "outer", Geometry: rect(20, 0, 30, 10)[2:]}}},
	}})
	f.Add(b)
	f.Add([]byte(`{"elements":[{"type":"way","id":1,"tags":{"building:part":"yes","min_height":"5"},"geometry":[{"lat":0,"lon":0},{"lat":0,"lon":0.0001},{"lat":0.0001,"lon":0},{"lat":0,"lon":0}]}]}`))
	f.Fuzz(func(t *testing.T, in []byte) {
		d, err := Decode(strings.NewReader(string(in)))
		if err != nil {
			return
		}
		s, _, err := Import(d, Options{Ground: "pavement"})
		if err != nil {
			return
		}
		_, diags := scene.Compile(s)
		for _, dg := range diags {
			if dg.Severity == scene.Error {
				t.Fatalf("imported scene does not compile: %v", dg)
			}
		}
	})
}
