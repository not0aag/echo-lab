package experiment

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/scene"
)

// Thresholds for calling a change real. Half a decibel is below what a
// listener notices in a level, and a millimetre is far below any
// wavelength the engine models.
const (
	SameDB = 0.5
	SameM  = 1e-3
)

// Comparison is what changed between two variants.
type Comparison struct {
	A, B string
	// OpsA and OpsB are each variant's edits to the base scene, in words.
	OpsA, OpsB []string
	Listeners  []ListenerDiff
	Grid       *GridDiff
}

// ListenerDiff compares what one listener hears.
type ListenerDiff struct {
	ID string
	// Moved is set when the variants put the listener in different places.
	Moved bool
	// LevelA and LevelB are per band in dB, nil when nothing arrives.
	LevelA, LevelB []float64
	// OverallA and OverallB are the band-averaged levels, −Inf when
	// nothing arrives.
	OverallA, OverallB float64
	Lost, New          []PathSummary
	Changed            []PathChange
	Same               int
}

// Change is OverallB − OverallA, which is ±Inf when only one side hears
// anything and NaN when neither does.
func (d ListenerDiff) Change() float64 { return d.OverallB - d.OverallA }

// PathSummary names a path and gives its length and band-averaged level.
type PathSummary struct {
	Route   string  `json:"route"`
	LengthM float64 `json:"length_m"`
	LevelDB float64 `json:"level_db"`
}

// PathChange is a path present in both variants whose level or length
// moved.
type PathChange struct {
	Route          string  `json:"route"`
	LevelA, LevelB float64 `json:"-"`
	LengthA        float64 `json:"length_a_m"`
	LengthB        float64 `json:"length_b_m"`
}

// GridDiff counts how the level map changed, cell by cell.
type GridDiff struct {
	Cells   int `json:"cells"`
	Quieter int `json:"quieter"`
	Louder  int `json:"louder"`
	Same    int `json:"same"`
	// Gained cells hear the source only in B; Lost only in A.
	Gained  int `json:"gained"`
	Lost    int `json:"lost"`
	Neither int `json:"neither"`
	// Delta is B − A per cell in dB, NaN where either side is silent,
	// row-major like the fields.
	Delta []float64 `json:"-"`
}

// Compare lines up two outcomes of the same experiment. Paths are matched
// by route, the sequence of named faces or edges they touch, so adding a
// building does not shuffle the match the way surface numbers would.
func Compare(a, b *Outcome) (*Comparison, error) {
	c := &Comparison{A: a.Variant.Name, B: b.Variant.Name, OpsA: describe(a.Variant.Ops), OpsB: describe(b.Variant.Ops)}
	if len(a.Listeners) != len(b.Listeners) {
		return nil, fmt.Errorf("variants report %d and %d listeners", len(a.Listeners), len(b.Listeners))
	}
	for i := range a.Listeners {
		la, lb := a.Listeners[i], b.Listeners[i]
		if la.ID != lb.ID {
			return nil, fmt.Errorf("listener %d is %q in one variant and %q in the other", i+1, la.ID, lb.ID)
		}
		d := ListenerDiff{ID: la.ID, Moved: la.Position != lb.Position}
		d.LevelA, d.OverallA = levels(a.Paths[i])
		d.LevelB, d.OverallB = levels(b.Paths[i])
		pa, pb := byRoute(a.Model, a.Paths[i]), byRoute(b.Model, b.Paths[i])
		for r, p := range pa {
			q, ok := pb[r]
			if !ok {
				d.Lost = append(d.Lost, summary(r, p))
				continue
			}
			la, lb := meanDB(p), meanDB(q)
			if math.Abs(lb-la) > 0.05 || math.Abs(q.Length-p.Length) > SameM {
				d.Changed = append(d.Changed, PathChange{Route: r, LevelA: la, LevelB: lb, LengthA: p.Length, LengthB: q.Length})
			} else {
				d.Same++
			}
		}
		for r, q := range pb {
			if _, ok := pa[r]; !ok {
				d.New = append(d.New, summary(r, q))
			}
		}
		// Loudest first, so the paths that matter lead.
		loud := func(x, y PathSummary) int {
			return cmp.Or(cmp.Compare(y.LevelDB, x.LevelDB), strings.Compare(x.Route, y.Route))
		}
		slices.SortFunc(d.Lost, loud)
		slices.SortFunc(d.New, loud)
		slices.SortFunc(d.Changed, func(x, y PathChange) int {
			return cmp.Or(cmp.Compare(math.Abs(y.LevelB-y.LevelA), math.Abs(x.LevelB-x.LevelA)), strings.Compare(x.Route, y.Route))
		})
		c.Listeners = append(c.Listeners, d)
	}
	if a.Field != nil && b.Field != nil {
		if a.Field.Grid != b.Field.Grid {
			return nil, fmt.Errorf("variants used different grids")
		}
		g := &GridDiff{Cells: len(a.Field.Cells), Delta: make([]float64, len(a.Field.Cells))}
		for i := range a.Field.Cells {
			x, y := a.Field.Cells[i].Level(), b.Field.Cells[i].Level()
			g.Delta[i] = math.NaN()
			switch hx, hy := !math.IsInf(x, -1), !math.IsInf(y, -1); {
			case !hx && !hy:
				g.Neither++
			case !hx:
				g.Gained++
			case !hy:
				g.Lost++
			default:
				g.Delta[i] = y - x
				switch {
				case y-x < -SameDB:
					g.Quieter++
				case y-x > SameDB:
					g.Louder++
				default:
					g.Same++
				}
			}
		}
		c.Grid = g
	}
	return c, nil
}

func describe(ops []Op) []string {
	out := []string{}
	for _, o := range ops {
		out = append(out, o.String())
	}
	return out
}

func levels(paths []acoustics.Path) ([]float64, float64) {
	if len(paths) == 0 {
		return nil, math.Inf(-1)
	}
	var g band.Values
	for _, p := range paths {
		g = g.Add(p.Gain)
	}
	out := make([]float64, band.N)
	for b, v := range g {
		out[b] = 10 * math.Log10(v)
	}
	return out, 10 * math.Log10(g.Mean())
}

func meanDB(p acoustics.Path) float64 { return 10 * math.Log10(p.Gain.Mean()) }

func summary(route string, p acoustics.Path) PathSummary {
	return PathSummary{Route: route, LengthM: p.Length, LevelDB: meanDB(p)}
}

// Route names a path by what it touches: "direct", "office wall 2-3 →
// street top", or "round barrier top 3-4".
func Route(m *scene.Model, p acoustics.Path) string {
	switch {
	case p.Diffractions() > 0:
		parts := make([]string, len(p.Edges))
		for i, e := range p.Edges {
			parts[i] = m.Edges[e].Object + " " + m.Edges[e].Label
		}
		return "round " + strings.Join(parts, " → ")
	case p.Order() > 0:
		parts := make([]string, len(p.Surfaces))
		for i, s := range p.Surfaces {
			parts[i] = m.Surfaces[s].Object + " " + m.Surfaces[s].Label
		}
		return strings.Join(parts, " → ")
	}
	return "direct"
}

func byRoute(m *scene.Model, paths []acoustics.Path) map[string]acoustics.Path {
	out := make(map[string]acoustics.Path, len(paths))
	for _, p := range paths {
		out[Route(m, p)] = p
	}
	return out
}

// Pair picks two variants to compare by name. An empty name means the
// first variant for a and the second for b.
func (e *Experiment) Pair(a, b string) (Variant, Variant, error) {
	var none Variant
	if a == "" && b == "" && len(e.Variants) < 2 {
		return none, none, errors.New("the experiment has one variant; add another to compare against")
	}
	get := func(name string, def int) (Variant, error) {
		if name == "" {
			return e.Variants[def], nil
		}
		if v, ok := e.Variant(name); ok {
			return v, nil
		}
		var names []string
		for _, v := range e.Variants {
			names = append(names, strconv.Quote(v.Name))
		}
		return none, fmt.Errorf("no variant %q (have %s)", name, strings.Join(names, ", "))
	}
	va, err := get(a, 0)
	if err != nil {
		return none, none, err
	}
	vb, err := get(b, min(1, len(e.Variants)-1))
	if err != nil {
		return none, none, err
	}
	if va.Name == vb.Name {
		return none, none, fmt.Errorf("comparing %q with itself", va.Name)
	}
	return va, vb, nil
}

// Comparing simulates just variants a and b, as Pair picks them, and
// compares them.
func Comparing(ctx context.Context, e *Experiment, a, b string, progress Progress) (*Comparison, [2]*Outcome, error) {
	var out [2]*Outcome
	va, vb, err := e.Pair(a, b)
	if err != nil {
		return nil, out, err
	}
	pair := *e
	pair.Variants = []Variant{va, vb}
	res, err := Simulate(ctx, &pair, progress)
	if err != nil {
		return nil, out, err
	}
	out = [2]*Outcome{res[0], res[1]}
	c, err := Compare(out[0], out[1])
	return c, out, err
}
