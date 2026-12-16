package wave

import (
	"context"
	"fmt"
	"math"
)

// Radial is the free-field response of the grid scheme to a source: the
// pressure at every whole number of cells from it, along a grid axis, at
// every step.
type Radial struct {
	DX, Dt float64
	// Traces[k][n] is the pressure k cells from the source after step n+1.
	Traces [][]float64
}

// FreeField runs src as a soft source in open space and records the
// pressure out to rmax metres for the given number of steps. The space
// is a strip just wide enough for the recording line, closed by an
// absorbing layer on every side, which behaves like open space as long
// as the layer reflects little (see TestFreeFieldStrip).
func FreeField(ctx context.Context, dx float64, o Options, src func(t float64) float64, rmax float64, steps int) (*Radial, error) {
	if o.PML == 0 {
		o.PML = 20
	}
	if err := freeFieldFits(dx, rmax, steps); err != nil {
		return nil, err
	}
	k := int(math.Ceil(rmax/dx)) + 2
	// Open cells between the line and the layer. The layer is weakest at
	// grazing incidence, which is how the far end of the line sees it, so
	// it is kept a quarter of the line's length away.
	margin := max(60, k/4)
	nx, ny := 2*o.PML+2*8+k, 2*o.PML+2*margin+1
	g, err := New[float64](nx, ny, dx, o)
	if err != nil {
		return nil, err
	}
	i0, j0 := o.PML+8, ny/2
	r := &Radial{DX: dx, Dt: g.Dt, Traces: make([][]float64, k)}
	for i := range r.Traces {
		r.Traces[i] = make([]float64, steps)
	}
	for n := range steps {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		g.Inject(i0, j0, src(g.Time()))
		g.Step()
		for i := range k {
			r.Traces[i][n] = g.P(i0+i, j0)
		}
	}
	return r, nil
}

// maxTrace is the most samples FreeField records: one trace per cell of
// distance, one sample per step, a gigabyte of float64s.
const maxTrace = 1 << 27

// freeFieldFits reports whether a free-field run to rmax over steps is
// small enough to record.
func freeFieldFits(dx, rmax float64, steps int) error {
	if n := (math.Ceil(rmax/dx) + 2) * float64(steps); !(n <= maxTrace) {
		return fmt.Errorf("a free-field run to %g m over %d steps is too big to record", rmax, steps)
	}
	return nil
}

// At is the response at distance d metres after step n+1, interpolated
// linearly between the nearest recorded distances. Past the end it is 0.
func (r *Radial) At(d float64, n int) float64 {
	f := d / r.DX
	k := int(math.Floor(f))
	if k < 0 || k+1 >= len(r.Traces) || n < 0 || n >= len(r.Traces[0]) {
		return 0
	}
	t := f - float64(k)
	return (1-t)*r.Traces[k][n] + t*r.Traces[k+1][n]
}
