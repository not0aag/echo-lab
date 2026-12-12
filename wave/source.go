package wave

import "math"

// Ricker returns the Ricker wavelet with peak frequency f Hz, centred at
// time delay seconds: the second derivative of a Gaussian, negated. Its
// spectrum peaks at f and is small above 3f, so a grid with ten cells per
// wavelength at 3f carries it cleanly. It has no DC part, so a soft
// source driven by it leaves no static pressure behind.
func Ricker(f, delay float64) func(t float64) float64 {
	a := math.Pi * math.Pi * f * f
	return func(t float64) float64 {
		d := t - delay
		x := a * d * d
		return (1 - 2*x) * math.Exp(-x)
	}
}

// MaxFrequency is the highest frequency a grid of cell size dx carries
// with at least the given number of cells per wavelength in air.
func MaxFrequency(dx, cellsPerWavelength float64) float64 {
	return SpeedOfSound / (cellsPerWavelength * dx)
}
