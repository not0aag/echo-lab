// Package wave solves the two-dimensional acoustic wave equation on a
// grid, by finite differences in time and space (FDTD).
//
// The ray engine in package acoustics treats sound as energy travelling
// along lines. That is fast and good at high frequencies, but it has no
// phase, so it cannot show interference, and diffraction has to be bolted
// on with an engineering formula. This package does neither: it steps
// the pressure and particle velocity of the air forward in time, and
// reflection, diffraction and interference all come out of the equations.
// The price is cost. Resolving a wavelength needs about ten cells, so a
// 170 by 120 m street at 0.1 m spacing is two million cells and only
// holds frequencies up to about 340 Hz, in two dimensions.
//
// The scheme is the standard staggered one (Yee, 1966): pressure lives at
// cell centres, the x velocity on the faces between left and right
// neighbours and the y velocity on the faces between upper and lower ones,
// and the two are updated half a time step apart. It is second order
// accurate in space and time. Velocities are stored as ρc·v, which makes
// both updates the same shape: each field changes by the Courant number
// times a difference of the other.
//
// Solid cells are perfectly rigid: the velocity on every face of a solid
// cell is held at zero. The outer edge of the grid is surrounded by a
// perfectly matched layer, a band of cells where the field is damped in
// a way that, in the continuous equations, reflects nothing back at any
// angle or frequency (Berenger, 1994). The pressure is split into an x
// part and a y part for this, everywhere, so that one loop serves the
// interior and the layer.
package wave

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
)

// Float is the precision the fields are stored in. float32 halves the
// memory traffic, which is what limits the speed of a step.
type Float interface{ ~float32 | ~float64 }

// SpeedOfSound is the default c, in m/s, for air at 20 °C.
const SpeedOfSound = 343.2

// MaxCourant is the stability limit of the 2D scheme, 1/√2. Above it the
// field grows without bound.
var MaxCourant = 1 / math.Sqrt2

// Options sets up a grid. The zero value is valid.
type Options struct {
	// Courant number c·dt/dx. Zero means 0.6. It must be positive and at
	// most MaxCourant.
	Courant float64
	// C is the speed of sound in m/s. Zero means SpeedOfSound.
	C float64
	// PML is the thickness of the absorbing layer in cells, on every side.
	// Zero leaves the outer edge rigid, which reflects everything.
	PML int
	// Reflection is the reflection the layer is designed for at normal
	// incidence, in the continuous limit. Zero means 1e-6. The discrete
	// layer reflects more than this, mostly at grazing angles.
	Reflection float64
	// Workers splits each update over this many goroutines. Zero means
	// GOMAXPROCS.
	Workers int
}

// Grid is a rectangle of NX by NY square cells of side DX metres. Cell
// (i, j) covers x in [i·DX, (i+1)·DX) and y in [j·DX, (j+1)·DX).
type Grid[T Float] struct {
	NX, NY int
	DX     float64 // cell size, m
	Dt     float64 // time step, s
	C      float64 // speed of sound, m/s
	S      float64 // Courant number, C·Dt/DX
	Steps  int     // steps taken so far

	// The pressure is px + py. ux has NX+1 columns of NY faces, uy has NX
	// columns of NY+1 faces, both stored row by row.
	px, py, ux, uy []T
	// Open faces carry 1, faces touching a solid cell or the outer edge
	// carry 0.
	openX, openY []T
	solid        []bool
	dirty        bool // solid changed since the masks were built

	// Damping coefficients for the faces (fa, fb) and cells (ca, cb) of
	// each column (x) and row (y). Outside the layer a = 1, b = S.
	fxa, fxb, fya, fyb []T
	cxa, cxb, cya, cyb []T

	workers int
}

// New makes a grid with every cell open and the air at rest.
func New[T Float](nx, ny int, dx float64, o Options) (*Grid[T], error) {
	if nx < 1 || ny < 1 || nx > 1<<15 || ny > 1<<15 || nx*ny > 1<<26 {
		return nil, fmt.Errorf("a %d by %d grid is too big or empty (at most 2^26 cells)", nx, ny)
	}
	if !(dx > 0) || math.IsInf(dx, 0) {
		return nil, fmt.Errorf("cell size %g m is not positive", dx)
	}
	s := o.Courant
	if s == 0 {
		s = 0.6
	}
	if !(s > 0 && s <= MaxCourant) {
		return nil, fmt.Errorf("time step too long: Courant number %g is outside (0, 1/√2]; the scheme would blow up", s)
	}
	c := o.C
	if c == 0 {
		c = SpeedOfSound
	}
	if !(c > 0) || math.IsInf(c, 0) {
		return nil, fmt.Errorf("speed of sound %g m/s is not positive", c)
	}
	if o.PML < 0 || 2*o.PML >= min(nx, ny) {
		return nil, fmt.Errorf("a %d-cell absorbing layer does not fit a %d by %d grid", o.PML, nx, ny)
	}
	r := o.Reflection
	if r == 0 {
		r = 1e-6
	}
	if !(r > 0 && r < 1) {
		return nil, fmt.Errorf("design reflection %g is not between 0 and 1", r)
	}
	w := o.Workers
	if w <= 0 {
		w = runtime.GOMAXPROCS(0)
	}
	g := &Grid[T]{
		NX: nx, NY: ny, DX: dx, C: c, S: s, Dt: s * dx / c,
		px: make([]T, nx*ny), py: make([]T, nx*ny),
		ux: make([]T, (nx+1)*ny), uy: make([]T, nx*(ny+1)),
		openX: make([]T, (nx+1)*ny), openY: make([]T, nx*(ny+1)),
		solid:   make([]bool, nx*ny),
		dirty:   true,
		workers: min(w, ny),
	}
	g.fxa, g.fxb, g.cxa, g.cxb = layer[T](nx, o.PML, s, r)
	g.fya, g.fyb, g.cya, g.cyb = layer[T](ny, o.PML, s, r)
	return g, nil
}

// layer returns the update coefficients along one axis of n cells, with a
// graded absorbing layer of m cells at each end. σ rises as the square of
// the depth into the layer; the peak is chosen so a wave crossing the
// layer and back is reduced by the factor r. Depth is measured in cells,
// and σ is in units of 1/dt, so the coefficients only depend on S.
func layer[T Float](n, m int, s, r float64) (fa, fb, ca, cb []T) {
	fa, fb = make([]T, n+1), make([]T, n+1)
	ca, cb = make([]T, n), make([]T, n)
	// A wave crosses one cell in 1/S steps, so for σ(d) = σmax (d/m)² the
	// amplitude falls by exp(-σmax·m/(3S)) across the layer, and by the
	// square of that there and back.
	sigmaMax := 0.0
	if m > 0 {
		sigmaMax = 3 * s * math.Log(1/r) / (2 * float64(m))
	}
	sigma := func(pos float64) float64 { // pos in cells from the low edge
		d := 0.0
		switch {
		case pos < float64(m):
			d = float64(m) - pos
		case pos > float64(n-m):
			d = pos - float64(n-m)
		}
		if d <= 0 {
			return 0
		}
		return sigmaMax * (d / float64(m)) * (d / float64(m))
	}
	coef := func(sg float64) (T, T) {
		h := sg / 2 // σ·dt/2, with dt = 1 in these units
		return T((1 - h) / (1 + h)), T(s / (1 + h))
	}
	for i := range n + 1 {
		fa[i], fb[i] = coef(sigma(float64(i)))
	}
	for i := range n {
		ca[i], cb[i] = coef(sigma(float64(i) + 0.5))
	}
	return fa, fb, ca, cb
}

// Time is the simulated time of the pressure field, in seconds.
func (g *Grid[T]) Time() float64 { return float64(g.Steps) * g.Dt }

// Index is the cell holding the point (x, y), and false if it is outside.
func (g *Grid[T]) Index(x, y float64) (i, j int, ok bool) {
	fi, fj := math.Floor(x/g.DX), math.Floor(y/g.DX)
	if !(fi >= 0 && fj >= 0 && fi < float64(g.NX) && fj < float64(g.NY)) {
		return 0, 0, false
	}
	return int(fi), int(fj), true
}

// Centre is the position of the centre of cell (i, j).
func (g *Grid[T]) Centre(i, j int) (x, y float64) {
	return (float64(i) + 0.5) * g.DX, (float64(j) + 0.5) * g.DX
}

// SetSolid makes cell (i, j) rigid or open. A solid cell holds no sound.
func (g *Grid[T]) SetSolid(i, j int, solid bool) {
	k := j*g.NX + i
	if g.solid[k] != solid {
		g.solid[k] = solid
		g.dirty = true
	}
	if solid {
		g.px[k], g.py[k] = 0, 0
	}
}

// Solid reports whether cell (i, j) is rigid.
func (g *Grid[T]) Solid(i, j int) bool { return g.solid[j*g.NX+i] }

// P is the pressure in cell (i, j).
func (g *Grid[T]) P(i, j int) T { k := j*g.NX + i; return g.px[k] + g.py[k] }

// Pressure copies the pressure field into dst, row by row, growing it if
// needed, and returns it.
func (g *Grid[T]) Pressure(dst []T) []T {
	if cap(dst) < len(g.px) {
		dst = make([]T, len(g.px))
	}
	dst = dst[:len(g.px)]
	for k := range dst {
		dst[k] = g.px[k] + g.py[k]
	}
	return dst
}

// Inject adds v to the pressure in cell (i, j): a soft source, which the
// field passes through unhindered.
func (g *Grid[T]) Inject(i, j int, v T) {
	k := j*g.NX + i
	if g.solid[k] {
		return
	}
	g.px[k] += v / 2
	g.py[k] += v / 2
}

// SetInitial sets the pressure at time zero to f at each cell centre with
// the air at rest, and resets the clock. The velocities half a step
// before are set to match, so the start is second order accurate too
// rather than a jolt.
func (g *Grid[T]) SetInitial(f func(x, y float64) float64) {
	g.rebuild()
	for j := range g.NY {
		for i := range g.NX {
			k := j*g.NX + i
			v := 0.0
			if !g.solid[k] {
				x, y := g.Centre(i, j)
				v = f(x, y)
			}
			g.px[k], g.py[k] = T(v/2), T(v/2)
		}
	}
	// With the air at rest at t = 0, u(-dt/2) = -u(dt/2), and one update
	// from u(-dt/2) to u(dt/2) gives u(-dt/2) = S/2 · (difference of p).
	h := T(g.S / 2)
	nx := g.NX
	for j := range g.NY {
		for i := 0; i <= nx; i++ {
			f := j*(nx+1) + i
			if i == 0 || i == nx {
				g.ux[f] = 0
				continue
			}
			k := j*nx + i
			g.ux[f] = h * (g.px[k] + g.py[k] - g.px[k-1] - g.py[k-1]) * g.openX[f]
		}
	}
	for j := 0; j <= g.NY; j++ {
		for i := range nx {
			f := j*nx + i
			if j == 0 || j == g.NY {
				g.uy[f] = 0
				continue
			}
			k := j*nx + i
			g.uy[f] = h * (g.px[k] + g.py[k] - g.px[k-nx] - g.py[k-nx]) * g.openY[f]
		}
	}
	g.Steps = 0
}

// rebuild recomputes which faces are open after the solid cells changed.
func (g *Grid[T]) rebuild() {
	if !g.dirty {
		return
	}
	nx, ny := g.NX, g.NY
	for j := range ny {
		for i := 0; i <= nx; i++ {
			open := i > 0 && i < nx && !g.solid[j*nx+i-1] && !g.solid[j*nx+i]
			g.openX[j*(nx+1)+i] = b2f[T](open)
			if !open {
				g.ux[j*(nx+1)+i] = 0
			}
		}
	}
	for j := 0; j <= ny; j++ {
		for i := range nx {
			open := j > 0 && j < ny && !g.solid[(j-1)*nx+i] && !g.solid[j*nx+i]
			g.openY[j*nx+i] = b2f[T](open)
			if !open {
				g.uy[j*nx+i] = 0
			}
		}
	}
	g.dirty = false
}

func b2f[T Float](b bool) T {
	if b {
		return 1
	}
	return 0
}

// Step advances the field by one time step: the velocities from t-dt/2 to
// t+dt/2, then the pressure from t to t+dt.
func (g *Grid[T]) Step() {
	g.rebuild()
	g.rows(false)
	g.rows(true)
	g.Steps++
}

// Run takes n steps, calling each after every step if it is not nil.
func (g *Grid[T]) Run(n int, each func(*Grid[T])) {
	for range n {
		g.Step()
		if each != nil {
			each(g)
		}
	}
}

// rows runs the velocity or the pressure update over all rows, split
// between the workers. Each half step only reads the other field, so the
// rows are independent.
func (g *Grid[T]) rows(pressure bool) {
	n := g.workers
	if n <= 1 {
		g.half(pressure, 0, g.NY)
		return
	}
	var wg sync.WaitGroup
	for w := range n {
		j0, j1 := w*g.NY/n, (w+1)*g.NY/n
		wg.Go(func() { g.half(pressure, j0, j1) })
	}
	wg.Wait()
}

func (g *Grid[T]) half(pressure bool, j0, j1 int) {
	if pressure {
		g.pressure(j0, j1)
	} else {
		g.velocity(j0, j1)
	}
}

// velocity updates ux for rows [j0, j1) and uy for faces j in [j0, j1);
// the top edge row of uy faces is always rigid and stays zero.
func (g *Grid[T]) velocity(j0, j1 int) {
	nx := g.NX
	fxa, fxb := g.fxa, g.fxb
	for j := j0; j < j1; j++ {
		px, py := g.px[j*nx:(j+1)*nx], g.py[j*nx:(j+1)*nx]
		ux, open := g.ux[j*(nx+1):(j+1)*(nx+1)], g.openX[j*(nx+1):(j+1)*(nx+1)]
		for i := 1; i < nx; i++ {
			dp := px[i] + py[i] - px[i-1] - py[i-1]
			ux[i] = (fxa[i]*ux[i] - fxb[i]*dp) * open[i]
		}
		if j == 0 {
			continue
		}
		a, b := g.fya[j], g.fyb[j]
		lo, hi := (j-1)*nx, j*nx
		uy, openY := g.uy[hi:hi+nx], g.openY[hi:hi+nx]
		pxl, pyl := g.px[lo:lo+nx], g.py[lo:lo+nx]
		for i := range nx {
			dp := px[i] + py[i] - pxl[i] - pyl[i]
			uy[i] = (a*uy[i] - b*dp) * openY[i]
		}
	}
}

// pressure updates both parts of the pressure for rows [j0, j1).
func (g *Grid[T]) pressure(j0, j1 int) {
	nx := g.NX
	cxa, cxb := g.cxa, g.cxb
	for j := j0; j < j1; j++ {
		px, py := g.px[j*nx:(j+1)*nx], g.py[j*nx:(j+1)*nx]
		ux := g.ux[j*(nx+1) : (j+1)*(nx+1)]
		uyLo, uyHi := g.uy[j*nx:(j+1)*nx], g.uy[(j+1)*nx:(j+2)*nx]
		a, b := g.cya[j], g.cyb[j]
		for i := range nx {
			px[i] = cxa[i]*px[i] - cxb[i]*(ux[i+1]-ux[i])
			py[i] = a*py[i] - b*(uyHi[i]-uyLo[i])
		}
	}
}

// Energy is the acoustic energy in the grid, in units where a cell of
// pressure p holds p²/2. At the half step it uses the product of the
// velocities either side, which is what the scheme conserves exactly when
// there is no absorbing layer. It is meant for tests and for checking
// that a run has died away.
func (g *Grid[T]) Energy() float64 {
	e := 0.0
	for k := range g.px {
		p := float64(g.px[k] + g.py[k])
		e += p * p
	}
	// The velocities are at t - dt/2. Take a velocity step on copies to get
	// t + dt/2 and average the product.
	ux := append([]T(nil), g.ux...)
	uy := append([]T(nil), g.uy...)
	g.rebuild()
	g.rows(false)
	for k := range ux {
		e += float64(ux[k]) * float64(g.ux[k])
	}
	for k := range uy {
		e += float64(uy[k]) * float64(g.uy[k])
	}
	copy(g.ux, ux)
	copy(g.uy, uy)
	return e / 2
}

// ErrNoOpenCell is returned when a source or receiver falls in a solid
// cell or outside the grid.
var ErrNoOpenCell = errors.New("the point is not in an open cell of the grid")
