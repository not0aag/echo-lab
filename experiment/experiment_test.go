package experiment

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// street is a small scene: a source with a listener 30 m east and one 40 m
// west along a street, a building on either side and one far off.
func street() *scene.Scene {
	box := func(id string, x0, y0, x1, y1, h float64) scene.Object {
		return scene.Object{ID: id, Kind: scene.Building, Material: "brickwork", Height: h,
			Footprint: [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}}
	}
	return &scene.Scene{
		Name: "test street",
		Objects: []scene.Object{
			// First, so that removing it renumbers every surface after it.
			box("far", 60, 60, 70, 70, 5),
			{ID: "ground", Kind: scene.Ground, Material: "pavement", Footprint: [][2]float64{{-50, -50}, {80, -50}, {80, 80}, {-50, 80}}},
			box("north", -20, 8, 50, 20, 10),
			box("south", -20, -20, 50, -8, 12),
		},
		Sources:   []scene.Point{{ID: "s", Position: geom.V(0, 0, 1.5)}},
		Listeners: []scene.Point{{ID: "near", Position: geom.V(30, 1, 1.5)}, {ID: "west", Position: geom.V(-40, 2, 1.5)}},
	}
}

func screen(h float64) Op {
	return Op{Op: "add", Object: &scene.Object{ID: "screen", Kind: scene.Wall, Material: "glass",
		Polygon: []geom.Vec3{geom.V(15, -8, 0), geom.V(15, 8, 0), geom.V(15, 8, h), geom.V(15, -8, h)}}}
}

func study() *Experiment {
	return &Experiment{
		Name:     "screen",
		Scene:    street(),
		Settings: DefaultSettings("s"),
		Variants: []Variant{{Name: "as is"}, {Name: "screen", Ops: []Op{screen(3)}}},
	}
}

func TestRoundTrip(t *testing.T) {
	e := study()
	e.Settings.Grid = &sim.Grid{Min: [2]float64{-40, -40}, Max: [2]float64{70, 70}, Step: 10, Height: 1.5}
	if _, err := Run(context.Background(), e, nil); err != nil {
		t.Fatal(err)
	}
	var a bytes.Buffer
	if err := Encode(&a, e); err != nil {
		t.Fatal(err)
	}
	back, err := Decode(bytes.NewReader(a.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Encode(&b, back); err != nil {
		t.Fatal(err)
	}
	if a.String() != b.String() {
		t.Error("encoding changed on a round trip")
	}
	if strings.Contains(a.String(), "Infinity") || strings.Contains(a.String(), "NaN") {
		t.Error("non-finite number in the file")
	}
}

func TestDecodeRejects(t *testing.T) {
	var ok bytes.Buffer
	if err := Encode(&ok, study()); err != nil {
		t.Fatal(err)
	}
	good := ok.String()
	cases := map[string]string{
		"unknown field": strings.Replace(good, `"name": "screen"`, `"name": "screen", "colour": "red"`, 1),
		"wrong format":  strings.Replace(good, `"echo-experiment"`, `"echo-scene"`, 1),
		"wrong version": strings.Replace(good, `"version": 1,`+"\n  \"name\"", `"version": 2,`+"\n  \"name\"", 1),
		"no variants":   good[:strings.Index(good, `"variants"`)] + `"variants": []}`,
		"bad search":    strings.Replace(good, `"search": "guided"`, `"search": "psychic"`, 1),
		"no source":     strings.Replace(good, `"source": "s"`, `"source": "nobody"`, 1),
		"trailing":      good + "{}",
		"not json":      "echo",
	}
	for name, in := range cases {
		if in == good {
			t.Fatalf("%s: the replacement did not apply", name)
		}
		if _, err := Decode(strings.NewReader(in)); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: got %v, want ErrFormat", name, err)
		}
	}
}

func TestApply(t *testing.T) {
	base := street()
	pos := geom.V(1, 2, 3)
	good := []Op{
		{Op: "remove", ID: "far"},
		{Op: "restore", ID: "far"},
		{Op: "material", ID: "north", Material: "glass"},
		{Op: "height", ID: "south", Height: 30},
		{Op: "move", ID: "near", Position: &pos},
		screen(2),
	}
	s, err := Apply(base, good)
	if err != nil {
		t.Fatal(err)
	}
	if s.Objects[2].Material != "glass" || s.Objects[3].Height != 30 || s.Listeners[0].Position != pos || len(s.Objects) != 5 || s.Objects[0].Disabled {
		t.Errorf("edits not applied: %+v", s)
	}
	if base.Objects[2].Material != "brickwork" || base.Objects[3].Height != 12 || len(base.Objects) != 4 || base.Listeners[0].Position == pos {
		t.Error("Apply changed the scene it was given")
	}

	bad := map[string]Op{
		"unknown op":         {Op: "explode", ID: "far"},
		"missing field":      {Op: "remove"},
		"extra field":        {Op: "remove", ID: "far", Height: 3},
		"no such object":     {Op: "remove", ID: "nothing"},
		"remove twice":       {Op: "restore", ID: "far"},
		"duplicate add":      {Op: "add", Object: &scene.Object{ID: "north", Kind: scene.Wall, Material: "glass"}},
		"unknown material":   {Op: "material", ID: "north", Material: "cheese"},
		"height of a ground": {Op: "height", ID: "ground", Height: 3},
		"negative height":    {Op: "height", ID: "north", Height: -1},
		"move a building":    {Op: "move", ID: "north", Position: &pos},
	}
	for name, op := range bad {
		if _, err := Apply(base, []Op{op}); err == nil {
			t.Errorf("%s: accepted %s", name, op)
		}
	}
}

func TestCheckFindsChanges(t *testing.T) {
	ctx := context.Background()
	e := study()
	if _, err := Run(ctx, e, nil); err != nil {
		t.Fatal(err)
	}
	r, err := Check(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() || r.WorstDB != 0 {
		t.Fatalf("same build, same machine: %v, worst %g dB", r.Problems, r.WorstDB)
	}

	// A saved level that is off by more than the tolerance.
	*e.Results.Variants[0].Listeners[0].OverallDB += 1e-3
	if r, _ := Check(ctx, e); r.OK() {
		t.Error("a changed level was not noticed")
	}
	*e.Results.Variants[0].Listeners[0].OverallDB -= 1e-3

	// The scene edited after the results were saved.
	e.Scene.Objects[2].Height = 11
	r, _ = Check(ctx, e)
	if r.OK() || !strings.Contains(strings.Join(r.Problems, "\n"), "not the one the results came from") {
		t.Errorf("an edited scene was not noticed: %v", r.Problems)
	}
}

func TestCompare(t *testing.T) {
	e := study()
	e.Settings.Grid = &sim.Grid{Min: [2]float64{-40, -40}, Max: [2]float64{70, 70}, Step: 5, Height: 1.5}
	out, err := Simulate(context.Background(), e, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Compare(out[0], out[1])
	if err != nil {
		t.Fatal(err)
	}
	near := c.Listeners[0]
	if near.ID != "near" || !(near.Change() < -3) {
		t.Errorf("a 3 m screen between them should cost more than 3 dB, got %+v", near.Change())
	}
	lost := map[string]bool{}
	for _, p := range near.Lost {
		lost[p.Route] = true
	}
	if !lost["direct"] {
		t.Errorf("direct path not reported lost: %+v", near.Lost)
	}
	over := false
	for _, p := range near.New {
		over = over || p.Route == "round screen top 3-4"
	}
	if !over {
		t.Errorf("no new path over the screen: %+v", near.New)
	}
	if c.Grid.Quieter == 0 || c.Grid.Cells != c.Grid.Quieter+c.Grid.Louder+c.Grid.Same+c.Grid.Gained+c.Grid.Lost+c.Grid.Neither {
		t.Errorf("grid counts do not add up: %+v", c.Grid)
	}

	// Removing a building nothing reaches must not change any path, even
	// though every surface after it in the model is renumbered.
	e.Variants = []Variant{{Name: "a"}, {Name: "b", Ops: []Op{{Op: "remove", ID: "far"}}}}
	e.Settings.Grid = nil
	out, err = Simulate(context.Background(), e, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err = Compare(out[0], out[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range c.Listeners {
		if len(l.Lost)+len(l.New)+len(l.Changed) > 0 || l.Change() != 0 {
			t.Errorf("%s: removing an unrelated building changed %+v", l.ID, l)
		}
	}
}

func TestCompareSilentAndMoved(t *testing.T) {
	e := study()
	// A tall closed box built round the listener: with reflections and
	// diffraction off, nothing reaches it.
	box := Op{Op: "add", Object: &scene.Object{ID: "box", Kind: scene.Building, Material: "concrete", Height: 50,
		Footprint: [][2]float64{{-45, -5}, {-35, -5}, {-35, 6}, {-45, 6}}}}
	pos := geom.V(-48, 2, 1.5)
	e.Variants = []Variant{{Name: "a"}, {Name: "boxed", Ops: []Op{box}}, {Name: "moved", Ops: []Op{{Op: "move", ID: "west", Position: &pos}}}}
	e.Settings.Solver.MaxDiffraction = 0
	e.Settings.Solver.MaxOrder = 0
	out, err := Simulate(context.Background(), e, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Compare(out[0], out[1])
	if err != nil {
		t.Fatal(err)
	}
	if l := c.Listeners[1]; !math.IsInf(l.Change(), -1) || l.LevelB != nil || len(l.Lost) != 1 {
		t.Errorf("boxed listener should hear nothing in B: %+v", l)
	}
	c, err = Compare(out[0], out[2])
	if err != nil {
		t.Fatal(err)
	}
	if !c.Listeners[1].Moved || c.Listeners[0].Moved {
		t.Errorf("moved flags wrong: %v, %v", c.Listeners[0].Moved, c.Listeners[1].Moved)
	}
	// Moving the listener 8 m further away: the one direct path stays the
	// same route and gets quieter.
	if ch := c.Listeners[1].Changed; len(ch) != 1 || ch[0].Route != "direct" || !(ch[0].LevelB < ch[0].LevelA) {
		t.Errorf("direct path change: %+v", ch)
	}
}

func TestExampleReproduces(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the example's grids")
	}
	e, err := Load("../examples/cafe-screen.experiment.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Check(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Problems {
		t.Error(p)
	}
}

func FuzzDecode(f *testing.F) {
	var b bytes.Buffer
	if err := Encode(&b, study()); err != nil {
		f.Fatal(err)
	}
	f.Add(b.Bytes())
	if ex, err := os.ReadFile("../examples/cafe-screen.experiment.json"); err == nil {
		f.Add(ex)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		e, err := Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		// Whatever decodes must encode and decode again.
		var out bytes.Buffer
		if err := Encode(&out, e); err != nil {
			t.Fatal(err)
		}
		if _, err := Decode(&out); err != nil {
			t.Fatalf("re-decoding failed: %v", err)
		}
	})
}

func TestProgressNamesEachVariant(t *testing.T) {
	e := study()
	e.Settings.Grid = &sim.Grid{Min: [2]float64{-40, -40}, Max: [2]float64{70, 70}, Step: 10, Height: 1.5}
	rows := map[string]int{}
	if _, err := Simulate(context.Background(), e, func(variant string, done, total int) {
		rows[variant] = max(rows[variant], done)
		if done > total {
			t.Errorf("%s: %d of %d rows", variant, done, total)
		}
	}); err != nil {
		t.Fatal(err)
	}
	ny := 12 // (70 - -40) / 10 + 1
	for _, v := range e.Variants {
		if rows[v.Name] != ny {
			t.Errorf("variant %q reported %d of %d rows", v.Name, rows[v.Name], ny)
		}
	}
}
