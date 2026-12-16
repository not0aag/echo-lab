package wave

import (
	"fmt"
	"math"
	"testing"
)

func benchStep[T Float](b *testing.B, workers int) {
	g, err := New[T](1024, 1024, 0.1, Options{PML: 20, Workers: workers})
	if err != nil {
		b.Fatal(err)
	}
	for j := 300; j < 700; j++ {
		g.SetSolid(512, j, true)
	}
	// A field of ordinary numbers in every cell, so the timing is the
	// update itself and not the subnormal slowdown.
	pulse := func(x, y float64) float64 { return math.Sin(0.7*x) * math.Cos(0.9*y) }
	b.SetBytes(int64(g.NX * g.NY))
	b.ReportAllocs()
	// The field restarts every 64 steps. The old version injected one
	// pulse and ran on, so a faster setting ran more steps, reached the
	// subnormal stage sooner (see BenchmarkSpreadingPulse) and looked
	// slower: float32 with 4 workers came out behind 1 worker.
	for b.Loop() {
		if g.Steps%64 == 0 {
			b.StopTimer()
			g.SetInitial(pulse)
			b.StartTimer()
		}
		g.Step()
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(g.NX*g.NY), "ns/cell")
}

// BenchmarkStep times one step of a 1024 by 1024 grid. The bytes per
// second figure is really cells per second.
func BenchmarkStep(b *testing.B) {
	for _, w := range []int{1, 2, 4} {
		b.Run(fmt.Sprintf("float32/workers=%d", w), func(b *testing.B) { benchStep[float32](b, w) })
		b.Run(fmt.Sprintf("float64/workers=%d", w), func(b *testing.B) { benchStep[float64](b, w) })
	}
}

// BenchmarkSpreadingPulse runs a pulse out from the middle of a grid for
// 400 steps. Ahead of the wavefront the scheme leaves a thin numerical
// precursor whose values fall away faster than exponentially, so for
// part of the run a wide ring of cells holds numbers too small for a
// normal float32. x86 processors handle those subnormal numbers in
// microcode, and float32 ends up several times slower than float64,
// whose range goes down to 1e-308.
func BenchmarkSpreadingPulse(b *testing.B) {
	b.Run("float32", func(b *testing.B) { benchSpreading[float32](b) })
	b.Run("float64", func(b *testing.B) { benchSpreading[float64](b) })
}

func benchSpreading[T Float](b *testing.B) {
	src := Ricker(100, 0.012)
	for b.Loop() {
		g, err := New[T](512, 512, 0.1, Options{PML: 20, Workers: 1})
		if err != nil {
			b.Fatal(err)
		}
		g.Run(400, func(g *Grid[T]) { g.Inject(256, 256, T(src(g.Time()))) })
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/(512*512*400), "ns/cell")
}
