package bvh

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/not0aag/echo-lab/geom"
)

var sinkHit Hit
var sinkBool bool

// The query benchmarks reuse one set of 1024 rays so the tree and brute
// force answer the same questions.
func benchRays(w float64) []geom.Ray {
	rng := rand.New(rand.NewPCG(7, 8))
	rays := make([]geom.Ray, 1024)
	for i := range rays {
		rays[i] = randRay(rng, w)
	}
	return rays
}

func BenchmarkClosest(b *testing.B) {
	for _, n := range []int{100, 1000, 10000, 100000} {
		tris := soup(rand.New(rand.NewPCG(1, uint64(n))), n, 100, 2)
		rays := benchRays(100)
		for _, kind := range []string{"sah", "median", "brute"} {
			if kind == "brute" && n > 10000 {
				continue // minutes per run, and the trend is already clear
			}
			b.Run(fmt.Sprintf("%s/n=%d", kind, n), func(b *testing.B) {
				var q func(geom.Ray) (Hit, bool)
				switch kind {
				case "brute":
					q = Brute(tris).Closest
				default:
					q = Build(tris, Options{Median: kind == "median"}).Closest
				}
				i := 0
				for b.Loop() {
					sinkHit, sinkBool = q(rays[i&1023])
					i++
				}
			})
		}
	}
}

func BenchmarkBuild(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		tris := soup(rand.New(rand.NewPCG(1, uint64(n))), n, 100, 2)
		for _, median := range []bool{false, true} {
			name := "sah"
			if median {
				name = "median"
			}
			b.Run(fmt.Sprintf("%s/n=%d", name, n), func(b *testing.B) {
				for b.Loop() {
					Build(tris, Options{Median: median})
				}
			})
		}
	}
}
