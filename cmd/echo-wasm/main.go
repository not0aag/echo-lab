//go:build js && wasm

// Command echo-wasm is the engine compiled to WebAssembly, for running
// small jobs in a browser or in Node without the server. It is an
// experiment: the native engine is the reference, and docs/wasm.md
// records how the two compare.
//
// Build it with
//
//	GOOS=js GOARCH=wasm go build -o echo.wasm ./cmd/echo-wasm
//
// and load it with the wasm_exec.js that ships with Go
// ($(go env GOROOT)/lib/wasm). It sets globalThis.echo to an object with
// three functions, each taking and returning JSON text:
//
//	echo.open(scene, solver)       compile a scene once; returns its summary
//	echo.paths(source, [x, y, z])  the paths from a source to a point
//	echo.grid(source, grid)        a level map, as /api/jobs returns it
//
// A function that fails returns {"error": "..."}. There is no threading in
// Go's wasm port, so a grid runs on one core.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall/js"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/internal/report"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// The open scene. JavaScript calls arrive one at a time on the event loop,
// so no lock is needed.
var (
	sc     *scene.Scene
	model  *scene.Model
	solver *acoustics.Solver
)

func main() {
	echo := js.Global().Get("Object").New()
	echo.Set("open", call(open))
	echo.Set("paths", call(paths))
	echo.Set("grid", call(grid))
	js.Global().Set("echo", echo)
	select {} // keep the functions alive
}

// call wraps f so that its result, or its error, comes back as JSON text.
func call(f func(args []js.Value) (any, error)) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) (out any) {
		defer func() {
			if p := recover(); p != nil {
				out = errorJSON(fmt.Errorf("internal error: %v", p))
			}
		}()
		v, err := f(args)
		if err != nil {
			return errorJSON(err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return errorJSON(err)
		}
		return string(b)
	})
}

func errorJSON(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

func text(args []js.Value, i int, what string) (string, error) {
	if i >= len(args) || args[i].Type() != js.TypeString {
		return "", fmt.Errorf("argument %d (%s) must be a string", i+1, what)
	}
	return args[i].String(), nil
}

func open(args []js.Value) (any, error) {
	src, err := text(args, 0, "scene JSON")
	if err != nil {
		return nil, err
	}
	s, err := scene.Decode(strings.NewReader(src))
	if err != nil {
		return nil, err
	}
	settings := experiment.DefaultSettings("")
	if len(args) > 1 && args[1].Type() == js.TypeString {
		dec := json.NewDecoder(strings.NewReader(args[1].String()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&settings.Solver); err != nil {
			return nil, fmt.Errorf("solver settings: %w", err)
		}
	}
	o, err := settings.Options()
	if err != nil {
		return nil, err
	}
	m, diags := scene.Compile(s)
	var bad []string
	for _, d := range diags {
		if d.Severity == scene.Error {
			bad = append(bad, d.String())
		}
	}
	if len(bad) > 0 {
		return nil, errors.New(strings.Join(bad, "; "))
	}
	sv, err := acoustics.NewSolver(m, o)
	if err != nil {
		return nil, err
	}
	sc, model, solver = s, m, sv
	return report.Summary(s, m, diags), nil
}

func source(args []js.Value) (scene.Point, error) {
	if solver == nil {
		return scene.Point{}, errors.New("no scene is open; call echo.open first")
	}
	id, err := text(args, 0, "source ID")
	if err != nil {
		return scene.Point{}, err
	}
	for _, p := range sc.Sources {
		if p.ID == id || id == "" {
			return p, nil
		}
	}
	return scene.Point{}, fmt.Errorf("no source %q", id)
}

func paths(args []js.Value) (any, error) {
	src, err := source(args)
	if err != nil {
		return nil, err
	}
	at, err := text(args, 1, "position JSON")
	if err != nil {
		return nil, err
	}
	var p geom.Vec3
	if err := json.Unmarshal([]byte(at), &p); err != nil {
		return nil, fmt.Errorf("position: %w", err)
	}
	return report.Paths(model, solver.Paths(solver.Candidates(src.Position), p)), nil
}

// maxCells keeps a grid small enough for a page to wait on.
const maxCells = 250_000

func grid(args []js.Value) (any, error) {
	src, err := source(args)
	if err != nil {
		return nil, err
	}
	gt, err := text(args, 1, "grid JSON")
	if err != nil {
		return nil, err
	}
	var g sim.Grid
	dec := json.NewDecoder(bytes.NewReader([]byte(gt)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil {
		return nil, fmt.Errorf("grid: %w", err)
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if nx, ny := g.Dims(); nx*ny > maxCells {
		return nil, fmt.Errorf("a %d×%d grid is over the %d-cell limit here", nx, ny, maxCells)
	}
	f, err := sim.Run(context.Background(), solver, src.Position, g, 1, nil)
	if err != nil {
		return nil, err
	}
	return report.Grid(f, src.ID), nil
}
