// Package sim runs the solver over many listener positions at once, to
// draw how loud a source is across a whole area.
package sim

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/geom"
)

// Grid is a horizontal rectangle of listener positions at one height.
type Grid struct {
	Min    [2]float64 `json:"min"`      // corner in plan, metres
	Max    [2]float64 `json:"max"`      // opposite corner
	Step   float64    `json:"step"`     // spacing, metres
	Height float64    `json:"height_m"` // listener height above z = 0
}

// MaxCells caps a grid so a typo in Step cannot ask for a billion cells.
const MaxCells = 4 << 20

// Dims is the number of columns and rows. It is only meaningful for a
// grid that passes Validate.
func (g Grid) Dims() (nx, ny int) {
	fx, fy := g.counts()
	return int(fx), int(fy)
}

// counts is Dims in float64, which cannot overflow on a huge span.
func (g Grid) counts() (nx, ny float64) {
	return math.Floor((g.Max[0]-g.Min[0])/g.Step+1e-9) + 1, math.Floor((g.Max[1]-g.Min[1])/g.Step+1e-9) + 1
}

// Validate checks the grid is a sensible size.
func (g Grid) Validate() error {
	for _, v := range []float64{g.Min[0], g.Min[1], g.Max[0], g.Max[1], g.Step, g.Height} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("sim: grid has a non-finite value")
		}
	}
	if !(g.Step > 0) || g.Max[0] < g.Min[0] || g.Max[1] < g.Min[1] {
		return fmt.Errorf("sim: grid from %v to %v with step %v", g.Min, g.Max, g.Step)
	}
	for _, v := range []float64{g.Min[0], g.Min[1], g.Max[0], g.Max[1], g.Height} {
		if math.Abs(v) > geom.MaxCoord {
			return fmt.Errorf("sim: grid coordinate %v is more than %v m from the origin", v, geom.MaxCoord)
		}
	}
	// Counted in float64: converted to int first, a span of 1e300 would
	// wrap to a negative count and slip under the limit.
	if nx, ny := g.counts(); nx*ny > MaxCells {
		return fmt.Errorf("sim: %.0f×%.0f cells is over the %d limit", nx, ny, MaxCells)
	}
	return nil
}

// At is the listener position of cell (i, j).
func (g Grid) At(i, j int) geom.Vec3 {
	return geom.V(g.Min[0]+float64(i)*g.Step, g.Min[1]+float64(j)*g.Step, g.Height)
}

// Cell is what one listener position hears.
type Cell struct {
	// Energy is the sum over paths of the band gains.
	Energy band.Values
	// Direct reports whether the direct path is unblocked.
	Direct bool
	// Paths is how many paths arrived.
	Paths int
	// First is the earliest arrival in seconds, or +Inf if none.
	First float64
}

// Level is the overall level in dB, averaged over bands on an energy
// basis, relative to the source at 1 m. It is −Inf where nothing arrives.
func (c Cell) Level() float64 { return 10 * math.Log10(c.Energy.Mean()) }

// Field is a computed grid, row-major: Cells[j*nx + i].
type Field struct {
	Grid  Grid
	NX    int
	NY    int
	Cells []Cell
}

// At returns cell (i, j).
func (f *Field) At(i, j int) Cell { return f.Cells[j*f.NX+i] }

// Progress, if not nil, is called from the worker goroutines with the
// number of rows finished so far, one call at a time and in increasing
// order. It should return quickly: the workers wait for it.
type Progress func(done, total int)

// Run computes every cell for one source. It splits the work by rows over
// workers goroutines (GOMAXPROCS when workers < 1), and stops early,
// returning ctx's error, when ctx is cancelled. The result does not depend
// on the number of workers.
func Run(ctx context.Context, s *acoustics.Solver, src geom.Vec3, g Grid, workers int, progress Progress) (*Field, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if workers < 1 {
		workers = runtime.GOMAXPROCS(0)
	}
	nx, ny := g.Dims()
	f := &Field{Grid: g, NX: nx, NY: ny, Cells: make([]Cell, nx*ny)}
	cand, err := s.CandidatesContext(ctx, src)
	if err != nil {
		return nil, err
	}

	rows := make(chan int)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done int
	)
	for range min(workers, ny) {
		wg.Go(func() {
			for j := range rows {
				for i := range nx {
					f.Cells[j*nx+i] = cell(s.Paths(cand, g.At(i, j)))
				}
				if progress != nil {
					// Called under the lock so the counts arrive in order
					// and a progress bar never steps back.
					mu.Lock()
					done++
					progress(done, ny)
					mu.Unlock()
				}
			}
		})
	}
feed:
	for j := range ny {
		select {
		case rows <- j:
		case <-ctx.Done():
			err = ctx.Err()
			break feed
		}
	}
	close(rows)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	return f, nil
}

func cell(paths []acoustics.Path) Cell {
	c := Cell{First: math.Inf(1), Paths: len(paths)}
	for _, p := range paths {
		c.Energy = c.Energy.Add(p.Gain)
		c.First = min(c.First, p.Delay)
		if p.Order() == 0 && p.Diffractions() == 0 {
			c.Direct = true
		}
	}
	return c
}
