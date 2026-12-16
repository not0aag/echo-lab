package experiment

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// Results is what running an experiment produced, saved with it so a
// later run can be checked against it.
type Results struct {
	Engine   Engine          `json:"engine"`
	Variants []VariantResult `json:"variants"`
}

// Engine identifies the build that produced a set of results.
type Engine struct {
	Version  string `json:"version"`
	Revision string `json:"revision,omitempty"`
	Modified bool   `json:"modified,omitempty"`
	Go       string `json:"go"`
}

// ThisEngine describes the running binary, from what the Go toolchain
// stamped into it.
func ThisEngine() Engine {
	e := Engine{Version: "unknown", Go: runtime.Version()}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return e
	}
	if v := bi.Main.Version; v != "" {
		e.Version = v
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			e.Revision = s.Value
		case "vcs.modified":
			e.Modified = s.Value == "true"
		}
	}
	return e
}

// VariantResult summarises one variant.
type VariantResult struct {
	Name        string           `json:"name"`
	SceneSHA256 string           `json:"scene_sha256"`
	Listeners   []ListenerResult `json:"listeners"`
	Grid        *GridResult      `json:"grid,omitempty"`
}

// ListenerResult is what one listener hears. Levels are relative to the
// source 1 m away in free air; they are absent when nothing arrives.
type ListenerResult struct {
	ID         string    `json:"id"`
	Paths      int       `json:"paths"`
	Reflected  int       `json:"reflected"`
	Diffracted int       `json:"diffracted"`
	LevelDB    []float64 `json:"level_db,omitempty"` // per band
	OverallDB  *float64  `json:"overall_db,omitempty"`
	FirstMS    *float64  `json:"first_ms,omitempty"`
}

// GridResult summarises a level map.
type GridResult struct {
	Cells   int `json:"cells"`
	Reached int `json:"reached"`
	Direct  int `json:"direct"`
	// MedianDB is the median overall level over the cells that hear the
	// source.
	MedianDB *float64 `json:"median_db,omitempty"`
}

// Outcome is everything one variant produced, including what is too big
// to save: every path and the full grid.
type Outcome struct {
	Variant Variant
	Scene   *scene.Scene
	Model   *scene.Model
	Source  scene.Point
	// Listeners and Paths line up: Paths[i] reaches Listeners[i].
	Listeners []scene.Point
	Paths     [][]acoustics.Path
	Field     *sim.Field
}

// Progress reports grid rows done for the named variant.
type Progress func(variant string, done, total int)

// Simulate runs every variant. Cancelling ctx stops a grid part way and
// returns ctx's error.
func Simulate(ctx context.Context, e *Experiment, progress Progress) ([]*Outcome, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	opts, _ := e.Settings.Options()
	var out []*Outcome
	for _, v := range e.Variants {
		o, err := simulate(ctx, e, v, opts, progress)
		if err != nil {
			return nil, fmt.Errorf("variant %q: %w", v.Name, err)
		}
		out = append(out, o)
	}
	return out, nil
}

func simulate(ctx context.Context, e *Experiment, v Variant, opts acoustics.Options, progress Progress) (*Outcome, error) {
	s, err := Apply(e.Scene, v.Ops)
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
	sv, err := acoustics.NewSolver(m, opts)
	if err != nil {
		return nil, err
	}
	o := &Outcome{Variant: v, Scene: s, Model: m}
	o.Source, _ = pointByID(s.Sources, e.Settings.Source, "source")
	o.Listeners = s.Listeners
	if len(e.Settings.Listeners) > 0 {
		o.Listeners = nil
		for _, id := range e.Settings.Listeners {
			p, _ := pointByID(s.Listeners, id, "listener")
			o.Listeners = append(o.Listeners, p)
		}
	}
	cands, err := sv.CandidatesContext(ctx, o.Source.Position)
	if err != nil {
		return nil, err
	}
	for _, l := range o.Listeners {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o.Paths = append(o.Paths, sv.Paths(cands, l.Position))
	}
	if g := e.Settings.Grid; g != nil {
		var p sim.Progress
		if progress != nil {
			p = func(done, total int) { progress(v.Name, done, total) }
		}
		if o.Field, err = sim.Run(ctx, sv, o.Source.Position, *g, 0, p); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// Summarize turns outcomes into the results that are saved.
func Summarize(outcomes []*Outcome) *Results {
	r := &Results{Engine: ThisEngine()}
	for _, o := range outcomes {
		vr := VariantResult{Name: o.Variant.Name, SceneSHA256: SceneHash(o.Scene), Listeners: []ListenerResult{}}
		for i, l := range o.Listeners {
			vr.Listeners = append(vr.Listeners, summarizePaths(l.ID, o.Paths[i]))
		}
		if o.Field != nil {
			vr.Grid = summarizeField(o.Field)
		}
		r.Variants = append(r.Variants, vr)
	}
	return r
}

func summarizePaths(id string, paths []acoustics.Path) ListenerResult {
	lr := ListenerResult{ID: id, Paths: len(paths)}
	var g band.Values
	first := math.Inf(1)
	for _, p := range paths {
		g = g.Add(p.Gain)
		first = min(first, p.Delay)
		switch {
		case p.Order() > 0:
			lr.Reflected++
		case p.Diffractions() > 0:
			lr.Diffracted++
		}
	}
	if len(paths) == 0 {
		return lr
	}
	for _, v := range g {
		lr.LevelDB = append(lr.LevelDB, band.DB(v))
	}
	overall := 10 * math.Log10(g.Mean())
	ms := first * 1e3
	lr.OverallDB, lr.FirstMS = &overall, &ms
	return lr
}

func summarizeField(f *sim.Field) *GridResult {
	gr := &GridResult{Cells: len(f.Cells)}
	var levels []float64
	for _, c := range f.Cells {
		if c.Direct {
			gr.Direct++
		}
		if l := c.Level(); !math.IsInf(l, 0) && !math.IsNaN(l) {
			levels = append(levels, l)
		}
	}
	gr.Reached = len(levels)
	if len(levels) > 0 {
		slices.Sort(levels)
		m := levels[len(levels)/2]
		if len(levels)%2 == 0 {
			m = (levels[len(levels)/2-1] + m) / 2
		}
		gr.MedianDB = &m
	}
	return gr
}

// Run simulates the experiment and stores its results in it.
func Run(ctx context.Context, e *Experiment, progress Progress) ([]*Outcome, error) {
	out, err := Simulate(ctx, e, progress)
	if err != nil {
		return nil, err
	}
	e.Results = Summarize(out)
	return out, nil
}
