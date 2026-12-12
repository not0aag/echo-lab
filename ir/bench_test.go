package ir

import (
	"testing"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
)

func BenchmarkSynthesize(b *testing.B) {
	paths := make([]acoustics.Path, 50)
	for i := range paths {
		paths[i] = acoustics.Path{Delay: 0.01 + 0.004*float64(i), Gain: band.Fill(0.01 / float64(i+1))}
	}
	o := DefaultOptions()
	for b.Loop() {
		if _, err := Synthesize(paths, o); err != nil {
			b.Fatal(err)
		}
	}
}
