package acoustics

import (
	"fmt"
	"testing"

	"github.com/not0aag/echo-lab/geom"
)

var sinkPaths []Path

func BenchmarkPaths(b *testing.B) {
	m := street(b)
	src, rcv := geom.V(-15, 0, 1.5), geom.V(20, 3, 1.5)
	for _, search := range []Search{Guided, Exhaustive} {
		for _, order := range []int{1, 2, 3} {
			s := solver(b, m, func(o *Options) { o.Search = search; o.MaxOrder = order })
			c := s.Candidates(src)
			b.Run(fmt.Sprintf("%v/order=%d", search, order), func(b *testing.B) {
				b.ReportMetric(float64(c.Len()), "candidates")
				for b.Loop() {
					sinkPaths = s.Paths(c, rcv)
				}
			})
		}
	}
}

func BenchmarkCandidates(b *testing.B) {
	m := street(b)
	for _, order := range []int{2, 3} {
		s := solver(b, m, func(o *Options) { o.MaxOrder = order })
		b.Run(fmt.Sprintf("guided/order=%d/rays=%d", order, s.opt.Rays), func(b *testing.B) {
			for b.Loop() {
				s.Candidates(geom.V(-15, 0, 1.5))
			}
		})
	}
}

// BenchmarkDiffraction times a listener in the shadow of a building, where
// the solver tries every edge and pair of edges of what blocks the line.
func BenchmarkDiffraction(b *testing.B) {
	m := compile(b, box("b", "brickwork", 10, -20, 20, 20, 15), longWall("w", 28, 4))
	src, rcv := geom.V(0, 3, 1.5), geom.V(35, -2, 1.5)
	for _, n := range []int{1, 2} {
		s := solver(b, m, func(o *Options) { o.MaxOrder = 0; o.MaxDiffraction = n })
		c := s.Candidates(src)
		b.Run(fmt.Sprintf("edges=%d", n), func(b *testing.B) {
			for b.Loop() {
				sinkPaths = s.Paths(c, rcv)
			}
		})
	}
}
