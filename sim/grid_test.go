package sim

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

func streetSolver(t testing.TB) *acoustics.Solver {
	t.Helper()
	m, diags := scene.Compile(&scene.Scene{Objects: []scene.Object{
		{ID: "ground", Kind: scene.Ground, Material: "pavement",
			Footprint: [][2]float64{{-60, -60}, {60, -60}, {60, 60}, {-60, 60}}},
		{ID: "a", Kind: scene.Building, Material: "brickwork", Height: 15,
			Footprint: [][2]float64{{-10, 5}, {10, 5}, {10, 15}, {-10, 15}}},
		{ID: "b", Kind: scene.Building, Material: "glass", Height: 30,
			Footprint: [][2]float64{{-30, -20}, {0, -20}, {0, -6}, {-30, -6}}},
	}})
	for _, d := range diags {
		if d.Severity == scene.Error {
			t.Fatal(d)
		}
	}
	s, err := acoustics.NewSolver(m, acoustics.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var testGrid = Grid{Min: [2]float64{-40, -40}, Max: [2]float64{40, 40}, Step: 4, Height: 1.5}

func TestResultDoesNotDependOnWorkers(t *testing.T) {
	s := streetSolver(t)
	src := geom.V(0, 0, 1.5)
	one, err := Run(context.Background(), s, src, testGrid, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The callback is called one at a time, so a plain variable will do
	// and the race detector checks it.
	calls, inOrder := 0, true
	many, err := Run(context.Background(), s, src, testGrid, 8, func(done, total int) {
		calls++
		inOrder = inOrder && done == calls
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != many.NY || !inOrder {
		t.Errorf("progress called %d times for %d rows, in order: %v", calls, many.NY, inOrder)
	}
	for k := range one.Cells {
		if one.Cells[k] != many.Cells[k] {
			t.Fatalf("cell %d differs: %+v vs %+v", k, one.Cells[k], many.Cells[k])
		}
	}
	// Behind building a, seen from the source, the direct path is gone.
	if c := one.At(10, 15); c.Direct { // (0, 20)
		t.Errorf("listener at %v should be shadowed by building a", testGrid.At(10, 15))
	}
	if c := one.At(10, 10); !c.Direct || math.IsInf(c.Level(), 0) { // the source cell
		t.Errorf("source cell: %+v", c)
	}
}

func TestCancel(t *testing.T) {
	s := streetSolver(t)
	ctx, cancel := context.WithCancel(context.Background())
	big := testGrid
	big.Step = 0.25
	_, err := Run(ctx, s, geom.V(0, 0, 1.5), big, 2, func(done, total int) {
		if done == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

func TestGridValidate(t *testing.T) {
	bad := []Grid{
		{Max: [2]float64{10, 10}},
		{Min: [2]float64{10, 0}, Max: [2]float64{0, 10}, Step: 1},
		{Max: [2]float64{1e6, 1e6}, Step: 0.1},
		{Max: [2]float64{10, math.NaN()}, Step: 1},
		// Converted to int, these counts wrapped negative and passed.
		{Max: [2]float64{1e300, 0}, Step: 1},
		{Max: [2]float64{1e5, 0}, Step: 1e-300},
	}
	for _, g := range bad {
		if g.Validate() == nil {
			t.Errorf("%+v accepted", g)
		}
	}
	if nx, ny := testGrid.Dims(); nx != 21 || ny != 21 {
		t.Errorf("dims %d×%d", nx, ny)
	}
}
