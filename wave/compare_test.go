package wave

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// room is a 6 by 4 m room closed by four solid blocks, whose inner faces
// fall exactly on cell boundaries for a 0.05 m grid.
func room() *scene.Scene {
	b := func(id string, x0, y0, x1, y1 float64) scene.Object {
		return scene.Object{ID: id, Kind: scene.Building, Material: "concrete", Height: 10,
			Footprint: [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}}
	}
	return &scene.Scene{Objects: []scene.Object{
		b("west", -1, -1, 0, 5), b("east", 6, -1, 7, 5), b("south", 0, -1, 6, 0), b("north", 0, 4, 6, 5),
	}}
}

// energy is the sum of squares of a, and of a - b.
func energy(a, b []float64) (ea, ed float64) {
	for n := range a {
		ea += a[n] * a[n]
		ed += (a[n] - b[n]) * (a[n] - b[n])
	}
	return ea, ed
}

// TestRaysAreExactInARoom checks the whole comparison where the image
// source method is exact: a rectangular room with rigid walls, where
// every echo is an image source and nothing diffracts. The wave solver
// and the sum of the ray engine's paths must agree, and agree better on a
// finer grid at the rate a second order scheme should: four times less
// error, 12 dB, for half the cell size.
func TestRaysAreExactInARoom(t *testing.T) {
	var last float64
	for _, dx := range []float64{0.05, 0.025} {
		st := Study{DX: dx, Freq: 200, Duration: 0.035, MaxOrder: 6}
		src, rcv := [2]float64{1.31, 1.11}, [2]float64{4.61, 2.71}
		r, err := st.Run(context.Background(), room(), src, rcv, 1.5)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range [][2][2]float64{{src, r.Source}, {rcv, r.Listener}} {
			if math.Abs(q[0][0]-q[1][0]) > dx/2 || math.Abs(q[0][1]-q[1][1]) > dx/2 {
				t.Errorf("%v moved to %v, more than half a cell", q[0], q[1])
			}
		}
		// The 19 image sources within reach of the listener, counted by hand
		// from the room's mirror images.
		if len(r.Reflections) != 19 {
			t.Errorf("%d paths, want 19", len(r.Reflections))
		}
		ew, ed := energy(r.Wave, r.Rays)
		db := 10 * math.Log10(ed/ew)
		t.Logf("cell %g m: waves minus rays is %.1f dB below the waves", dx, db)
		if db > -27 {
			t.Errorf("cell %g m: waves and rays differ by %.1f dB of the total", dx, db)
		}
		if last != 0 && last-db < 10 {
			t.Errorf("halving the cell only gained %.1f dB", last-db)
		}
		last = db
	}
}

func TestColumns(t *testing.T) {
	s := &scene.Scene{Objects: []scene.Object{
		{ID: "low", Kind: scene.Building, Material: "concrete", Height: 1, Footprint: [][2]float64{{0, 0}, {1, 0}, {1, 1}}},
		{ID: "tall", Kind: scene.Building, Material: "concrete", Height: 9, Footprint: [][2]float64{{0, 0}, {1, 0}, {1, 1}}},
		{ID: "off", Kind: scene.Building, Material: "concrete", Height: 9, Disabled: true, Footprint: [][2]float64{{0, 0}, {1, 0}, {1, 1}}},
		{ID: "ground", Kind: scene.Ground, Material: "pavement", Footprint: [][2]float64{{0, 0}, {1, 0}, {1, 1}}},
		{ID: "screen", Kind: scene.Wall, Material: "wood", Polygon: []geom.Vec3{geom.V(5, 0, 0), geom.V(5, 4, 0), geom.V(5, 4, 3), geom.V(5, 0, 3)}},
	}}
	c, err := Columns(s, 1.5)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Objects) != 2 || c.Objects[0].ID != "tall" || c.Objects[1].ID != "screen" {
		t.Fatalf("got %+v", c.Objects)
	}
	if o := c.Objects[0]; o.Base != 0 || o.Height != 2*Mid {
		t.Errorf("tall goes from %g to %g", o.Base, o.Base+o.Height)
	}
	w := c.Objects[1].Polygon
	if lo, hi := min(w[0].Y, w[1].Y), max(w[0].Y, w[1].Y); w[0].X != 5 || w[1].X != 5 || lo != 0 || hi != 4 || w[0].Z != 0 || w[2].Z != 2*Mid {
		t.Errorf("screen became %v", w)
	}
}

// TestCornersScatter compares two streets of rigid buildings. In one the
// two rows of buildings run on far past anything the pulse reaches in
// time, so every echo is an image source and the ray engine's paths are
// the whole answer. In the other, the example canyon, the buildings have
// gaps and ends, and their corners scatter sound the image sources do not
// account for. Both use the exhaustive search, so no path is missed.
func TestCornersScatter(t *testing.T) {
	if raceEnabled {
		t.Skip("a long run; the race detector adds nothing to it")
	}
	block := func(id string, y0, y1 float64) scene.Object {
		return scene.Object{ID: id, Kind: scene.Building, Material: "brickwork", Height: 12,
			Footprint: [][2]float64{{-200, y0}, {200, y0}, {200, y1}, {-200, y1}}}
	}
	long := &scene.Scene{Objects: []scene.Object{block("north", 8, 20), block("south", -20, -8)}}
	canyon, err := scene.Load("../examples/canyon.echo.json")
	if err != nil {
		t.Fatal(err)
	}
	st := Study{DX: 0.2, Freq: 40, Duration: 0.35, MaxOrder: 8, Margin: 1}
	missed := func(s *scene.Scene, src, rcv [2]float64) float64 {
		r, err := st.Run(context.Background(), s, src, rcv, 1.5)
		if err != nil {
			t.Fatal(err)
		}
		ew, ed := energy(r.Wave, r.Rays)
		return 10 * math.Log10(ed/ew)
	}
	street := missed(long, [2]float64{-20, 2}, [2]float64{20, 5})
	corners := missed(canyon, [2]float64{-30, 2}, [2]float64{10, 6})
	t.Logf("missed by the paths: %.1f dB in the long street, %.1f dB in the canyon", street, corners)
	if street > -20 {
		t.Errorf("long street: the paths miss %.1f dB of the energy, want less than -20 dB", street)
	}
	if corners < -10 {
		t.Errorf("canyon: the paths miss only %.1f dB of the energy; the corners should scatter more", corners)
	}
}

func TestStudyLimits(t *testing.T) {
	canyon, err := scene.Load("../examples/canyon.echo.json")
	if err != nil {
		t.Fatal(err)
	}
	st := Study{DX: 0.5, Freq: 40, Duration: 1e6, MaxOrder: 1}
	if _, err := st.Run(context.Background(), canyon, [2]float64{-30, 2}, [2]float64{10, 6}, 1.5); err == nil || !strings.Contains(err.Error(), "steps") {
		t.Errorf("a million seconds: got %v", err)
	}
	for _, bad := range []Study{{DX: 0.5, Freq: 40, Duration: 0.1, Margin: math.NaN()}, {DX: 0.5, Freq: 40, Duration: 0.1, Margin: -1}} {
		if _, err := bad.Run(context.Background(), canyon, [2]float64{-30, 2}, [2]float64{10, 6}, 1.5); err == nil {
			t.Errorf("margin %g accepted", bad.Margin)
		}
	}
	if _, err := st.Run(context.Background(), canyon, [2]float64{-30, 2}, [2]float64{10, 6}, math.NaN()); err == nil {
		t.Error("slice height NaN accepted")
	}
	if err := freeFieldFits(0.01, 1000, 100000); err == nil {
		t.Error("a 1 km free-field line over 100,000 steps fits")
	}
	if err := freeFieldFits(0.2, 120, 900); err != nil {
		t.Errorf("the canyon's free-field line: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FreeField(ctx, 0.2, Options{}, Ricker(40, 0.03), 20, 300); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled free-field run: got %v", err)
	}
}
