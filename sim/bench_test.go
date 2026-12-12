package sim

import (
	"context"
	"fmt"
	"testing"

	"github.com/not0aag/echo-lab/geom"
)

func BenchmarkRun(b *testing.B) {
	s := streetSolver(b)
	g := Grid{Min: [2]float64{-60, -60}, Max: [2]float64{60, 60}, Step: 1, Height: 1.5}
	for _, w := range []int{1, 2, 4} {
		b.Run(fmt.Sprintf("workers=%d", w), func(b *testing.B) {
			for b.Loop() {
				if _, err := Run(context.Background(), s, geom.V(0, 0, 1.5), g, w, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
