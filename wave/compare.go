package wave

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/scene"
)

// MaxSteps is the most time steps a Study runs, about seven minutes of
// sound at the usual 0.2 m cells.
const MaxSteps = 1 << 20

// Study sets up a comparison of the ray engine with the wave solver in
// the plan of a scene.
type Study struct {
	// DX is the cell size in metres. Ten cells per wavelength at three
	// times Freq keeps the source's spectrum clean.
	DX float64
	// Freq is the peak frequency of the Ricker pulse the source plays, Hz.
	Freq float64
	// Duration is how long to simulate, in seconds.
	Duration float64
	// MaxOrder is the most reflections the ray engine looks for.
	MaxOrder int
	// PML is the absorbing layer's thickness in cells; zero means 20.
	PML int
	// Margin is open space left round the scene's outline, in metres.
	Margin float64
	// Rays switches the ray engine to its guided search with this many
	// rays, for orders the exhaustive search cannot reach. Zero means
	// exhaustive.
	Rays int
	// Workers for the wave solver; zero means GOMAXPROCS.
	Workers int
	// Snapshot, if set, is called with the pressure field, nx by ny
	// cells row by row from the south, every SnapshotEvery steps, for
	// pictures. The slice is reused.
	Snapshot      func(step, nx, ny int, p []float64)
	SnapshotEvery int
}

// Result is what came out of a Study.
type Result struct {
	Plan     Plan
	NX, NY   int
	DX, Dt   float64
	Solid    []bool // row by row, for drawing
	Source   [2]float64
	Listener [2]float64
	// Wave is the pressure at the listener from the wave solver, Rays the
	// sum of the ray engine's reflection paths, each played through the
	// same scheme in open space. One value per step.
	Wave, Rays []float64
	// Reflections and Diffracted are the ray engine's paths in the plan
	// world: every building and wall a rigid column of the same outline.
	Reflections, Diffracted []acoustics.Path
	Steps                   int
}

// Columns turns s into the 2D world a plan slice at height z describes:
// every building and wall the slice cuts becomes a column far taller than
// any path is long, the ground and anything the slice misses are dropped,
// and the cut is moved to height Mid. Paths in it stay level, so the ray
// engine sees what the wave solver sees.
func Columns(s *scene.Scene, z float64) (*scene.Scene, error) {
	out := &scene.Scene{Name: s.Name + " (plan)", Materials: s.Materials}
	for _, o := range s.Objects {
		if o.Disabled {
			continue
		}
		switch o.Kind {
		case scene.Building:
			if z < o.Base || z > o.Base+o.Height {
				continue
			}
			c := o
			c.Base, c.Height = 0, 2*Mid
			c.Footprint = append([][2]float64(nil), o.Footprint...)
			out.Objects = append(out.Objects, c)
		case scene.Wall:
			segs, err := slice(o.Polygon, z)
			if err != nil {
				return nil, fmt.Errorf("wall %q: %w", o.ID, err)
			}
			for k, sg := range segs {
				a, b := sg[0], sg[1]
				if a == b {
					continue
				}
				c := scene.Object{ID: o.ID, Kind: scene.Wall, Material: o.Material, Polygon: []geom.Vec3{
					geom.V(a[0], a[1], 0), geom.V(b[0], b[1], 0), geom.V(b[0], b[1], 2*Mid), geom.V(a[0], a[1], 2*Mid),
				}}
				if len(segs) > 1 {
					c.ID = fmt.Sprintf("%s#%d", o.ID, k+1)
				}
				out.Objects = append(out.Objects, c)
			}
		}
	}
	return out, nil
}

// Mid is the height the plan world's paths run at. The columns go from 0
// to 2·Mid, so going over the top is thousands of metres longer than any
// path that matters.
const Mid = 5000

// Run compares the two models between a source and a listener at height
// z. Every surface is treated as rigid in both, because the wave solver's
// walls reflect everything; the scene's materials are not used.
func (st Study) Run(ctx context.Context, s *scene.Scene, src, rcv [2]float64, z float64) (*Result, error) {
	if !(st.DX > 0) || !(st.Freq > 0) || !(st.Duration > 0) {
		return nil, errors.New("the study needs a cell size, a frequency and a duration")
	}
	if !(st.Margin >= 0 && st.Margin <= geom.MaxCoord) || !(math.Abs(z) <= geom.MaxCoord) {
		return nil, errors.New("the margin and the slice height must be finite, and the margin not negative")
	}
	if st.PML == 0 {
		st.PML = 20
	}
	lo, hi, ok := outline(s)
	if !ok {
		return nil, errors.New("the scene has no buildings, walls or ground to take the size from")
	}
	for _, q := range [][2]float64{src, rcv} {
		lo = [2]float64{min(lo[0], q[0]), min(lo[1], q[1])}
		hi = [2]float64{max(hi[0], q[0]), max(hi[1], q[1])}
	}
	// The ray engine first, in the same plan world, because its speed of
	// sound sets the wave solver's.
	cols, err := Columns(s, z)
	if err != nil {
		return nil, err
	}
	model, diags := scene.Compile(cols)
	for _, d := range diags {
		if d.Severity == scene.Error {
			return nil, fmt.Errorf("the plan world does not compile: %v", d)
		}
	}
	opt := acoustics.DefaultOptions()
	opt.MaxOrder = st.MaxOrder
	opt.Search = acoustics.Exhaustive
	if st.Rays > 0 {
		opt.Search, opt.Rays = acoustics.Guided, st.Rays
	}
	opt.MaxLength = st.Duration * acoustics.StandardAtmosphere().SpeedOfSound()
	solver, err := acoustics.NewSolver(model, opt)
	if err != nil {
		return nil, err
	}

	pad := st.Margin + float64(st.PML)*st.DX
	plan := Plan{Origin: [2]float64{lo[0] - pad, lo[1] - pad}, Z: z}
	nx := int(math.Ceil((hi[0]-lo[0]+2*pad)/st.DX)) + 1
	ny := int(math.Ceil((hi[1]-lo[1]+2*pad)/st.DX)) + 1
	g, err := New[float64](nx, ny, st.DX, Options{PML: st.PML, Workers: st.Workers, C: solver.SpeedOfSound()})
	if err != nil {
		return nil, err
	}
	if _, err := Rasterise(g, s, plan); err != nil {
		return nil, err
	}
	si, sj, ok1 := plan.Cell(st.DX, nx, ny, src)
	ri, rj, ok2 := plan.Cell(st.DX, nx, ny, rcv)
	if !ok1 || !ok2 || g.Solid(si, sj) || g.Solid(ri, rj) {
		return nil, ErrNoOpenCell
	}
	// Both models use the cell centres, so they agree on where the source
	// and listener are.
	res := &Result{Plan: plan, NX: nx, NY: ny, DX: st.DX, Dt: g.Dt,
		Source: plan.World(st.DX, si, sj), Listener: plan.World(st.DX, ri, rj)}
	steps := math.Ceil(st.Duration / g.Dt)
	if steps > MaxSteps {
		return nil, fmt.Errorf("%g s is %.0f steps at this cell size; the most is %d", st.Duration, steps, MaxSteps)
	}
	res.Steps = int(steps)
	res.Solid = make([]bool, nx*ny)
	for j := range ny {
		for i := range nx {
			res.Solid[j*nx+i] = g.Solid(i, j)
		}
	}
	a := geom.V(res.Source[0], res.Source[1], Mid)
	b := geom.V(res.Listener[0], res.Listener[1], Mid)
	cands, err := solver.CandidatesContext(ctx, a)
	if err != nil {
		return nil, err
	}
	for _, p := range solver.Paths(cands, b) {
		if p.Diffractions() > 0 {
			res.Diffracted = append(res.Diffracted, p)
		} else {
			res.Reflections = append(res.Reflections, p)
		}
	}

	// The rays need a free-field run as long as the longest path. Check
	// it fits before spending time on the waves.
	rmax := 0.0
	for _, p := range res.Reflections {
		rmax = max(rmax, p.Length)
	}
	if err := freeFieldFits(st.DX, rmax+2*st.DX, res.Steps); err != nil {
		return nil, err
	}

	// The waves.
	pulse := Ricker(st.Freq, 1.2/st.Freq)
	res.Wave = make([]float64, res.Steps)
	var snap []float64
	for n := range res.Steps {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		g.Inject(si, sj, pulse(g.Time()))
		g.Step()
		res.Wave[n] = float64(g.P(ri, rj))
		if st.Snapshot != nil && st.SnapshotEvery > 0 && (n+1)%st.SnapshotEvery == 0 {
			snap = g.Pressure(snap)
			st.Snapshot(n+1, g.NX, g.NY, snap)
		}
	}

	// The rays: each reflection path is the free-field response at its
	// unfolded length, which for a rigid wall is exact in 2D.
	ff, err := FreeField(ctx, st.DX, Options{PML: st.PML, Workers: st.Workers, C: g.C}, pulse, rmax+2*st.DX, res.Steps)
	if err != nil {
		return nil, err
	}
	res.Rays = make([]float64, res.Steps)
	for _, p := range res.Reflections {
		for n := range res.Steps {
			res.Rays[n] += ff.At(p.Length, n)
		}
	}
	return res, nil
}

// outline is the plan bounding box of every building, wall and ground.
func outline(s *scene.Scene) (lo, hi [2]float64, ok bool) {
	lo = [2]float64{math.Inf(1), math.Inf(1)}
	hi = [2]float64{math.Inf(-1), math.Inf(-1)}
	add := func(x, y float64) {
		lo = [2]float64{min(lo[0], x), min(lo[1], y)}
		hi = [2]float64{max(hi[0], x), max(hi[1], y)}
		ok = true
	}
	for _, o := range s.Objects {
		if o.Disabled {
			continue
		}
		for _, q := range o.Footprint {
			add(q[0], q[1])
		}
		for _, q := range o.Polygon {
			add(q.X, q.Y)
		}
	}
	return lo, hi, ok
}
