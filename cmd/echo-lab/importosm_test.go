package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/osm"
	"github.com/not0aag/echo-lab/scene"
)

// An invented Overpass response: two buildings either side of a street
// near 43.646 N, 79.39 W, about 20 m apart.
func overpassFixture(t *testing.T, dir string) string {
	t.Helper()
	box := func(lat0, lon0, lat1, lon1 float64) []osm.LatLon {
		return []osm.LatLon{{Lat: lat0, Lon: lon0}, {Lat: lat0, Lon: lon1}, {Lat: lat1, Lon: lon1}, {Lat: lat1, Lon: lon0}, {Lat: lat0, Lon: lon0}}
	}
	d := osm.Data{Elements: []osm.Element{
		{Type: "way", ID: 101, Tags: map[string]string{"building": "yes", "height": "30"}, Geometry: box(43.64610, -79.39050, 43.64650, -79.38950)},
		{Type: "way", ID: 102, Tags: map[string]string{"building": "yes", "building:levels": "5"}, Geometry: box(43.64540, -79.39050, 43.64580, -79.38950)},
	}}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "overpass.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImportOSM(t *testing.T) {
	dir := t.TempDir()
	in := overpassFixture(t, dir)
	sc := filepath.Join(dir, "street.echo.json")
	code, out := cli(t, "import-osm", in, "-out", sc, "-name", "test street",
		"-source", "a=43.64595,-79.39030", "-listener", "b=43.64595,-79.38970,2")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"2 buildings", "1 from a height tag, 1 from the number of storeys, 0 set to 10 m", "© OpenStreetMap contributors"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	s, err := scene.Load(sc)
	if err != nil {
		t.Fatal(err)
	}
	if s.Origin == nil || s.Origin.CRS != "enu" || len(s.Objects) != 3 || len(s.Sources) != 1 || len(s.Listeners) != 1 {
		t.Errorf("scene: origin %+v, %d objects, %d sources, %d listeners", s.Origin, len(s.Objects), len(s.Sources), len(s.Listeners))
	}
	// The scene works with the rest of the tool: the two buildings face
	// each other across the street, so there are reflections off both.
	code, out = cli(t, "paths", sc, "-order", "1")
	if code != 0 || !strings.Contains(out, "way-101") || !strings.Contains(out, "way-102") {
		t.Errorf("paths: exit %d: %s", code, out)
	}

	for _, c := range []struct {
		args []string
		has  string
	}{
		{[]string{"import-osm", in}, "-out is required"},
		{[]string{"import-osm", in, "-out", sc, "-box", "1,2,3"}, "4 to 4"},
		{[]string{"import-osm", in, "-out", sc, "-box", "3,2,1,4"}, "south below north"},
		{[]string{"import-osm", in, "-out", sc, "-source", "43.6,-79.3"}, "NAME=LAT,LON"},
		{[]string{"import-osm", in, "-out", sc, "-box", "0,0,1,1"}, "no buildings"},
		{[]string{"import-osm", in, "-out", sc, "-listener", "lobby=43.64630,-79.39000"}, "lobby is inside building way-101"},
		{[]string{"import-osm", filepath.Join(dir, "missing.json"), "-out", sc}, "missing.json"},
	} {
		if code, out := cli(t, c.args...); code == 0 || !strings.Contains(out, c.has) {
			t.Errorf("%v: exit %d, want %q in:\n%s", c.args[2:], code, c.has, out)
		}
	}
}
