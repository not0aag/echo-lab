// Package acoustics finds the paths sound takes from a source to a
// listener through a compiled scene, and what each path does to the sound.
//
// The model is geometrical acoustics: sound travels along straight rays,
// reflects off flat surfaces like light off a mirror, and loses energy to
// distance, to the surfaces it hits and to the air. It carries energy per
// octave band and ignores phase between paths, which is accurate when
// paths are many wavelengths long and surfaces many wavelengths wide, and
// wrong for low frequencies near small objects. Where the direct line is
// blocked, paths that bend over or round the edges of the blocking objects
// are added with the ISO 9613-2 screening formula (see diffract.go).
package acoustics

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/internal/bvh"
	"github.com/not0aag/echo-lab/scene"
)

// Options limit the search. The zero value is not useful; start from
// DefaultOptions.
type Options struct {
	// MaxOrder is the most reflections a path may have.
	MaxOrder int
	// MaxLength drops paths longer than this, in metres. It bounds the
	// impulse response's length: at 20 °C, 343 m is one second.
	MaxLength float64
	// MinDistance is the distance below which spreading loss stops
	// growing, so a listener on top of the source gets a finite level.
	MinDistance float64
	// Atmosphere sets the speed of sound and the air absorption.
	Atmosphere Atmosphere
	// Search chooses how candidate reflection sequences are found.
	Search Search
	// Rays is how many rays the guided search traces from each source.
	Rays int
	// MaxDiffraction is the most edges a diffracted path may bend round:
	// 0 turns diffraction off, 1 allows the top of a wall, 2 also allows
	// going over a building's roof or round two of its corners.
	MaxDiffraction int
}

// Search is the strategy for finding reflection sequences.
type Search int

const (
	// Guided traces rays from the source and keeps the sequences of
	// surfaces they bounce off. Every candidate is then checked exactly,
	// so a reported path is always valid, but a path whose reflection
	// beam no ray happened to enter is missed. It scales to city blocks.
	Guided Search = iota
	// Exhaustive tries every sequence of surfaces up to MaxOrder. It is
	// complete, and the reference the guided search is tested against,
	// but its cost grows as surfaces^order.
	Exhaustive
)

func (s Search) String() string {
	switch s {
	case Guided:
		return "guided"
	case Exhaustive:
		return "exhaustive"
	}
	return fmt.Sprintf("Search(%d)", int(s))
}

// DefaultOptions are second-order reflections up to 400 m, guided by
// 20 000 rays, in a standard atmosphere.
func DefaultOptions() Options {
	return Options{
		MaxOrder:    2,
		MaxLength:   400,
		MinDistance: 0.1,
		Atmosphere:  StandardAtmosphere(),
		Search:      Guided,
		Rays:        20000,

		MaxDiffraction: 2,
	}
}

// Validate reports the first option that is out of range.
func (o Options) Validate() error {
	switch {
	case o.MaxOrder < 0 || o.MaxOrder > 8:
		return fmt.Errorf("max order %d is outside 0 to 8", o.MaxOrder)
	case !(o.MaxLength > 0) || math.IsInf(o.MaxLength, 0):
		return fmt.Errorf("max length %v must be a positive number of metres", o.MaxLength)
	case !(o.MinDistance > 0) || o.MinDistance > 10:
		return fmt.Errorf("min distance %v is outside 0 to 10 m", o.MinDistance)
	case o.Search != Guided && o.Search != Exhaustive:
		return fmt.Errorf("unknown search %v", o.Search)
	case o.Search == Guided && (o.Rays < 1 || o.Rays > MaxRays):
		return fmt.Errorf("guided search takes 1 to %d rays, got %d", MaxRays, o.Rays)
	case o.MaxDiffraction < 0 || o.MaxDiffraction > 2:
		return fmt.Errorf("max diffraction %d is outside 0 to 2", o.MaxDiffraction)
	}
	return o.Atmosphere.Validate()
}

// Path is one way sound gets from the source to the listener.
type Path struct {
	// Points runs from the source through each reflection point to the
	// listener, so it has Order()+2 entries.
	Points []geom.Vec3
	// Surfaces are the indices, in the model, of the surfaces reflected
	// off, in order.
	Surfaces []int
	// Edges are the indices, in the model, of the edges the path bends
	// round. A path either reflects or diffracts, not both.
	Edges []int
	// Length is the total distance travelled, in metres.
	Length float64
	// Delay is Length divided by the speed of sound, in seconds.
	Delay float64
	// Gain is the energy that arrives, per band, relative to the energy
	// the same source delivers 1 m away in free air.
	Gain band.Values
}

// Order is the number of reflections.
func (p *Path) Order() int { return len(p.Surfaces) }

// Diffractions is the number of edges the path bends round.
func (p *Path) Diffractions() int { return len(p.Edges) }

// Level is the band gain in dB.
func (p *Path) Level() band.Values {
	var v band.Values
	for i, g := range p.Gain {
		v[i] = band.DB(g)
	}
	return v
}

// Solver holds a compiled model and its acceleration structure. It is
// safe for concurrent use once built.
type Solver struct {
	model  *scene.Model
	tree   *bvh.BVH
	boxes  []geom.AABB // per surface
	refl   []band.Values
	opt    Options
	c      float64     // speed of sound
	airDB  band.Values // dB per metre
	sphere []geom.Vec3 // unit directions for guided search
	// edgesOf lists each object's diffracting edges, solidsOf its solids.
	edgesOf, solidsOf map[string][]int
	// edgeLen and edgeDir are each edge's length and unit direction A→B.
	// The diffraction search reads them for every pair of edges at every
	// listener, so they are worked out once here.
	edgeLen []float64
	edgeDir []geom.Vec3
}

// ErrNoModel is returned when NewSolver is given nil.
var ErrNoModel = errors.New("acoustics: no model")

// NewSolver prepares m for path queries with the given options.
func NewSolver(m *scene.Model, opt Options) (*Solver, error) {
	if m == nil {
		return nil, ErrNoModel
	}
	if err := opt.Validate(); err != nil {
		return nil, err
	}
	s := &Solver{
		model: m,
		tree:  bvh.Build(m.Tris, bvh.Options{}),
		boxes: make([]geom.AABB, len(m.Surfaces)),
		refl:  make([]band.Values, len(m.Surfaces)),
		opt:   opt,
		c:     opt.Atmosphere.SpeedOfSound(),
		airDB: opt.Atmosphere.BandAbsorptionDB(),
	}
	for i, sf := range m.Surfaces {
		b := geom.EmptyAABB()
		for _, t := range sf.Tris {
			b = b.Union(m.Tris[t].Bounds())
		}
		s.boxes[i] = b
		s.refl[i] = sf.Mat.Reflection()
	}
	if opt.Search == Guided {
		s.sphere = fibonacciSphere(opt.Rays)
	}
	s.edgesOf = make(map[string][]int)
	s.edgeLen = make([]float64, len(m.Edges))
	s.edgeDir = make([]geom.Vec3, len(m.Edges))
	for i, e := range m.Edges {
		s.edgesOf[e.Object] = append(s.edgesOf[e.Object], i)
		d := e.B.Sub(e.A)
		s.edgeLen[i] = d.Len()
		s.edgeDir[i] = d.Scale(1 / s.edgeLen[i])
	}
	s.solidsOf = make(map[string][]int)
	for i, sol := range m.Solids {
		s.solidsOf[sol.Object] = append(s.solidsOf[sol.Object], i)
	}
	return s, nil
}

// Options returns the options the solver was built with.
func (s *Solver) Options() Options { return s.opt }

// SpeedOfSound is the speed used for delays, in m/s.
func (s *Solver) SpeedOfSound() float64 { return s.c }

// Model returns the compiled scene.
func (s *Solver) Model() *scene.Model { return s.model }

// Candidates are reflection sequences that may connect a source to some
// listener. They depend only on the source, so a grid of listeners can
// share one set.
type Candidates struct {
	source geom.Vec3
	seqs   [][]int32
}

// Len is the number of sequences, not counting the direct path.
func (c *Candidates) Len() int { return len(c.seqs) }

// MaxRays caps the guided search. Each ray costs 24 bytes of directions
// before it is traced, and a few million already find every path in the
// example scenes.
const MaxRays = 10_000_000

// MaxSequences is the most reflection sequences CandidatesContext will
// collect. An exhaustive search grows as the number of surfaces to the
// power of the order, and on a city block at order 6 or more it would run
// out of memory before it finished. The cap is about 16.8 million, near a
// gigabyte of sequences; the wave comparison's order-8 search of the
// example canyon, the largest in the tests, needs 7 million.
const MaxSequences = 16 << 20

// ErrTooManySequences is returned by CandidatesContext when the search
// would collect more than MaxSequences sequences.
var ErrTooManySequences = fmt.Errorf("acoustics: more than %d reflection sequences; lower the order or use the guided search", MaxSequences)

// Candidates finds the reflection sequences to try from src. It cannot be
// stopped and has no size limit; CandidatesContext has both.
func (s *Solver) Candidates(src geom.Vec3) *Candidates {
	c, _ := s.candidates(context.Background(), src, math.MaxInt)
	return c
}

// CandidatesContext is Candidates that returns ctx's error when ctx is
// cancelled and ErrTooManySequences when the search grows too large.
func (s *Solver) CandidatesContext(ctx context.Context, src geom.Vec3) (*Candidates, error) {
	return s.candidates(ctx, src, MaxSequences)
}

func (s *Solver) candidates(ctx context.Context, src geom.Vec3, limit int) (*Candidates, error) {
	c := &Candidates{source: src}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.opt.MaxOrder == 0 || len(s.model.Surfaces) == 0 {
		return c, nil
	}
	var err error
	switch s.opt.Search {
	case Exhaustive:
		c.seqs, err = s.exhaustive(ctx, src, limit)
	default:
		c.seqs, err = s.guided(ctx, src, limit)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Paths returns every valid path from the candidates' source to rcv,
// sorted by arrival time. The direct path is included when it is not
// blocked.
func (s *Solver) Paths(c *Candidates, rcv geom.Vec3) []Path {
	var out []Path
	if p, ok := s.direct(c.source, rcv); ok {
		out = append(out, p)
	} else if s.opt.MaxDiffraction > 0 && c.source.Dist(rcv) <= s.opt.MaxLength {
		out = append(out, s.diffracted(c.source, rcv)...)
	}
	images := make([]geom.Vec3, s.opt.MaxOrder+1)
	pts := make([]geom.Vec3, s.opt.MaxOrder+2)
	for _, seq := range c.seqs {
		if p, ok := s.reflected(c.source, rcv, seq, images, pts); ok {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b Path) int {
		if d := cmp.Compare(a.Length, b.Length); d != 0 {
			return d
		}
		if d := slices.Compare(a.Surfaces, b.Surfaces); d != 0 {
			return d
		}
		return slices.Compare(a.Edges, b.Edges)
	})
	return out
}

func (s *Solver) direct(src, rcv geom.Vec3) (Path, bool) {
	if s.tree.Occluded(geom.Segment(src, rcv)) {
		return Path{}, false
	}
	l := src.Dist(rcv)
	if l > s.opt.MaxLength {
		return Path{}, false
	}
	g := s.spread(l)
	if s.opt.MaxDiffraction > 0 {
		g = g.Mul(s.grazing(src, rcv, l))
	}
	return Path{
		Points: []geom.Vec3{src, rcv},
		Length: l,
		Delay:  l / s.c,
		Gain:   g,
	}, true
}

// spread is the energy left after spherical spreading and air absorption
// over length l, relative to 1 m.
func (s *Solver) spread(l float64) band.Values {
	d := max(l, s.opt.MinDistance)
	g := 1 / (d * d)
	var v band.Values
	for i, a := range s.airDB {
		v[i] = g * math.Pow(10, -a*l/10)
	}
	return v
}

// reflected checks one sequence exactly with the image-source method.
// images and pts are scratch space.
func (s *Solver) reflected(src, rcv geom.Vec3, seq []int32, images, pts []geom.Vec3) (Path, bool) {
	n := len(seq)
	images[0] = src
	for k, sf := range seq {
		if !s.facing(int(sf), images[k]) {
			return Path{}, false
		}
		images[k+1] = s.model.Surfaces[sf].Plane.Mirror(images[k])
	}
	// The unfolded path is a straight line from the last image to the
	// listener, so its length is known before any point is placed.
	l := images[n].Dist(rcv)
	if l > s.opt.MaxLength {
		return Path{}, false
	}
	// Walk back from the listener: each reflection point is where the
	// line towards the current image crosses that surface's plane, and it
	// has to land on the surface itself.
	pts[n+1] = rcv
	target := rcv
	for k := n - 1; k >= 0; k-- {
		sf := &s.model.Surfaces[seq[k]]
		p, ok := sf.Plane.SegmentHit(target, images[k+1])
		if !ok || !s.onSurface(sf, p) {
			return Path{}, false
		}
		pts[k+1] = p
		target = p
	}
	pts[0] = src
	for k := 0; k <= n; k++ {
		if s.tree.Occluded(geom.Segment(pts[k], pts[k+1])) {
			return Path{}, false
		}
	}
	g := s.spread(l)
	surfaces := make([]int, n)
	for k, sf := range seq {
		g = g.Mul(s.refl[sf])
		surfaces[k] = int(sf)
	}
	if !(g.Max() > 0) {
		// An anechoic surface in the chain: nothing arrives.
		return Path{}, false
	}
	return Path{
		Points:   slices.Clone(pts[:n+2]),
		Surfaces: surfaces,
		Length:   l,
		Delay:    l / s.c,
		Gain:     g,
	}, true
}

// facing reports whether a source or image at p is on a side of surface i
// that reflects. Sound reaching a one-sided surface from behind would have
// come through the inside of a building.
func (s *Solver) facing(i int, p geom.Vec3) bool {
	sf := &s.model.Surfaces[i]
	d := sf.Plane.Dist(p)
	if sf.TwoSided {
		return math.Abs(d) >= geom.SurfaceEps
	}
	return d >= geom.SurfaceEps
}

func (s *Solver) onSurface(sf *scene.Surface, p geom.Vec3) bool {
	for _, t := range sf.Tris {
		if s.model.Tris[t].ContainsCoplanar(p) {
			return true
		}
	}
	return false
}

// exhaustive lists every surface sequence whose image could still be
// within MaxLength, never reflecting off the same surface twice in a row.
//
// The pruning is exact for any listener position: a valid path through
// image I_k reflects next at some point P of the next surface, and the
// unfolded path from I_k through P is at least |I_k − P| long, so a
// surface whose box is farther than MaxLength from the image can be
// skipped together with everything after it.
func (s *Solver) exhaustive(ctx context.Context, src geom.Vec3, limit int) ([][]int32, error) {
	var out [][]int32
	var err error
	seq := make([]int32, 0, s.opt.MaxOrder)
	var walk func(img geom.Vec3, prev int32)
	walk = func(img geom.Vec3, prev int32) {
		for i := range s.model.Surfaces {
			if err != nil {
				return
			}
			if int32(i) == prev {
				continue
			}
			if !s.facing(i, img) {
				continue
			}
			pl := s.model.Surfaces[i].Plane
			if boxDist(s.boxes[i], img) > s.opt.MaxLength {
				continue
			}
			if len(out) >= limit {
				err = ErrTooManySequences
				return
			}
			if len(out)%4096 == 4095 {
				if err = ctx.Err(); err != nil {
					return
				}
			}
			seq = append(seq, int32(i))
			out = append(out, slices.Clone(seq))
			if len(seq) < s.opt.MaxOrder {
				walk(pl.Mirror(img), int32(i))
			}
			seq = seq[:len(seq)-1]
		}
	}
	walk(src, -1)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// guided traces specular rays from src and records every prefix of the
// surface sequence each one follows.
func (s *Solver) guided(ctx context.Context, src geom.Vec3, limit int) ([][]int32, error) {
	seen := make(map[string]struct{})
	var out [][]int32
	seq := make([]int32, 0, s.opt.MaxOrder)
	key := make([]byte, 0, 4*s.opt.MaxOrder)
	for k, d := range s.sphere {
		if k%1024 == 1023 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		r := geom.Ray{Origin: src, Dir: d, TMin: geom.RayEps, TMax: s.opt.MaxLength}
		seq, key = seq[:0], key[:0]
		travelled := 0.0
		for len(seq) < s.opt.MaxOrder {
			h, ok := s.tree.Closest(r)
			if !ok {
				break
			}
			sf := s.model.TriSurface[h.Prim]
			n := s.model.Surfaces[sf].Plane.N
			if !s.model.Surfaces[sf].TwoSided && r.Dir.Dot(n) >= 0 {
				// Hit a one-sided surface from behind: the ray started
				// inside a solid, which only a source placed inside a
				// building can cause. Nothing useful follows.
				break
			}
			p := r.At(h.T)
			travelled += h.T // Dir is unit length
			if travelled > s.opt.MaxLength {
				break
			}
			seq = append(seq, sf)
			key = append(key, byte(sf), byte(sf>>8), byte(sf>>16), byte(sf>>24))
			if _, dup := seen[string(key)]; !dup {
				if len(out) >= limit {
					return nil, ErrTooManySequences
				}
				seen[string(key)] = struct{}{}
				out = append(out, slices.Clone(seq))
			}
			r = geom.Ray{Origin: p, Dir: geom.Reflect(r.Dir, n), TMin: geom.RayEps, TMax: s.opt.MaxLength - travelled}
		}
	}
	// Map iteration is not involved, but sort anyway so the order does
	// not depend on how directions were generated.
	slices.SortFunc(out, func(a, b []int32) int {
		if d := cmp.Compare(len(a), len(b)); d != 0 {
			return d
		}
		return slices.Compare(a, b)
	})
	return out, nil
}

// fibonacciSphere spreads n unit vectors evenly over the sphere.
func fibonacciSphere(n int) []geom.Vec3 {
	out := make([]geom.Vec3, n)
	golden := math.Pi * (3 - math.Sqrt(5))
	for i := range out {
		z := 1 - (2*float64(i)+1)/float64(n)
		r := math.Sqrt(1 - z*z)
		phi := golden * float64(i)
		out[i] = geom.V(r*math.Cos(phi), r*math.Sin(phi), z)
	}
	return out
}

// boxDist is the distance from p to the nearest point of b.
func boxDist(b geom.AABB, p geom.Vec3) float64 {
	c := geom.Vec3{
		X: max(b.Min.X, min(p.X, b.Max.X)),
		Y: max(b.Min.Y, min(p.Y, b.Max.Y)),
		Z: max(b.Min.Z, min(p.Z, b.Max.Z)),
	}
	return c.Dist(p)
}
