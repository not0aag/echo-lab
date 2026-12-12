package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/not0aag/echo-lab/osm"
	"github.com/not0aag/echo-lab/scene"
)

// places collects repeated -source and -listener flags of the form
// NAME=LAT,LON or NAME=LAT,LON,HEIGHT.
type places []osm.Place

func (p *places) String() string { return "" }

func (p *places) Set(v string) error {
	id, rest, ok := strings.Cut(v, "=")
	if !ok || id == "" {
		return fmt.Errorf("want NAME=LAT,LON[,HEIGHT], got %q", v)
	}
	n, err := numbers(rest, 2, 3)
	if err != nil {
		return err
	}
	q := osm.Place{ID: id, At: osm.LatLon{Lat: n[0], Lon: n[1]}}
	if len(n) == 3 {
		q.Height = n[2]
	}
	*p = append(*p, q)
	return nil
}

// numbers parses a comma-separated list of lo to hi numbers.
func numbers(s string, lo, hi int) ([]float64, error) {
	parts := strings.Split(s, ",")
	if len(parts) < lo || len(parts) > hi {
		return nil, fmt.Errorf("want %d to %d comma-separated numbers, got %q", lo, hi, s)
	}
	out := make([]float64, len(parts))
	for i, t := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", t)
		}
		out[i] = v
	}
	return out, nil
}

func cmdImportOSM(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("import-osm", out, true, false)
	dst := f.String("out", "", "scene file to write (required)")
	box := f.String("box", "", "keep buildings whose centre is in SOUTH,WEST,NORTH,EAST (degrees)")
	origin := f.String("origin", "", "LAT,LON that becomes (0, 0) (default: the middle of the buildings)")
	height := f.Float64("height", 10, "height in metres for buildings with no height or level count")
	mat := f.String("material", "concrete", "material for buildings whose tags name none")
	ground := f.String("ground", "pavement", "material for a ground plane under the area, or empty for none")
	name := f.String("name", "", "scene name")
	retrieved := f.String("retrieved", "", "when the data was downloaded, for the provenance")
	var srcs, lsts places
	f.Var(&srcs, "source", "add a source NAME=LAT,LON[,HEIGHT] (repeatable)")
	f.Var(&lsts, "listener", "add a listener NAME=LAT,LON[,HEIGHT] (repeatable)")
	if err := f.parse(args); err != nil {
		return err
	}
	if *dst == "" {
		fmt.Fprintln(out, "import-osm: -out is required")
		return errUsage
	}
	o := osm.Options{Name: *name, DefaultHeight: *height, Material: *mat, Ground: *ground,
		Retrieved: *retrieved, Sources: srcs, Listeners: lsts}
	if *box != "" {
		n, err := numbers(*box, 4, 4)
		if err != nil {
			return fmt.Errorf("-box: %w", err)
		}
		if !(n[0] < n[2] && n[1] < n[3]) {
			return fmt.Errorf("-box: want SOUTH,WEST,NORTH,EAST with south below north and west below east")
		}
		o.Box = &[4]float64{n[0], n[1], n[2], n[3]}
	}
	if *origin != "" {
		n, err := numbers(*origin, 2, 2)
		if err != nil {
			return fmt.Errorf("-origin: %w", err)
		}
		o.Origin = &osm.LatLon{Lat: n[0], Lon: n[1]}
	}
	in, err := os.Open(f.scenePath)
	if err != nil {
		return err
	}
	d, err := osm.Decode(in)
	in.Close()
	if err != nil {
		return err
	}
	s, st, err := osm.Import(d, o)
	if err != nil {
		return err
	}
	m, diags := scene.Compile(s)
	for _, p := range append(append([]scene.Point(nil), s.Sources...), s.Listeners...) {
		if b := m.InsideBuilding(p.Position); b != "" {
			return fmt.Errorf("%s is inside building %s; pick a point on the street", p.ID, b)
		}
	}
	if len(diags) > 0 {
		for _, dg := range diags {
			if dg.Severity == scene.Error {
				return fmt.Errorf("the imported scene does not compile: %v", dg)
			}
		}
		fmt.Fprintf(out, "%d warnings from the scene compiler; run echo-lab validate to see them\n", len(diags))
	}
	fh, err := os.Create(*dst)
	if err != nil {
		return err
	}
	if err := scene.Encode(fh, s); err != nil {
		fh.Close()
		return err
	}
	if err := fh.Close(); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: %d buildings (%d of them parts of larger buildings)\n", *dst, st.Buildings, st.Parts)
	fmt.Fprintf(out, "heights: %d from a height tag, %d from the number of storeys, %d set to %g m\n",
		st.FromHeight, st.FromLevels, st.Guessed, *height)
	for _, l := range []struct {
		n    int
		what string
	}{
		{st.Outlines, "outlines left out because their parts are drawn instead"},
		{st.Courtyards, "courtyards filled in"},
		{st.Outside, "buildings outside the box"},
		{st.TooFar, "buildings too far from the origin"},
		{st.Open, "relation outlines that do not close"},
		{st.Degenerate, "outlines with no area"},
		{st.Broken, "outlines the scene compiler refused, such as ones that cross themselves"},
	} {
		if l.n > 0 {
			fmt.Fprintf(out, "%d %s\n", l.n, l.what)
		}
	}
	fmt.Fprintln(out, "Building data © OpenStreetMap contributors (ODbL 1.0). The scene is a derived database under the same licence.")
	return nil
}
