// Package band holds per-octave-band quantities.
//
// Absorption, scattering, air attenuation and path gains all depend on
// frequency. The engine carries them as one value per octave band, from
// 63 Hz to 8 kHz, which is how material tables in the literature are
// published and how room-acoustics software exchanges them.
package band

import "math"

// N is the number of octave bands.
const N = 8

// Centers are the nominal octave-band centre frequencies in Hz.
var Centers = [N]float64{63, 125, 250, 500, 1000, 2000, 4000, 8000}

// Edges returns the lower and upper edge of band i, a factor of √2 either
// side of the exact (base-2) centre.
func Edges(i int) (lo, hi float64) {
	c := 1000 * math.Pow(2, float64(i-4))
	return c / math.Sqrt2, c * math.Sqrt2
}

// Values is one number per band.
type Values [N]float64

// Fill returns Values with every band set to v.
func Fill(v float64) Values {
	var b Values
	for i := range b {
		b[i] = v
	}
	return b
}

// Mul multiplies band by band.
func (a Values) Mul(b Values) Values {
	for i := range a {
		a[i] *= b[i]
	}
	return a
}

// Scale multiplies every band by s.
func (a Values) Scale(s float64) Values {
	for i := range a {
		a[i] *= s
	}
	return a
}

// Add adds band by band.
func (a Values) Add(b Values) Values {
	for i := range a {
		a[i] += b[i]
	}
	return a
}

// Max is the largest band value.
func (a Values) Max() float64 {
	m := a[0]
	for _, v := range a[1:] {
		m = max(m, v)
	}
	return m
}

// Mean is the plain average over bands.
func (a Values) Mean() float64 {
	s := 0.0
	for _, v := range a {
		s += v
	}
	return s / N
}

// FloorDB is the lowest level reported, in dB. A band that no sound
// reaches, such as one a material absorbs completely, has an energy gain
// of 0 and a level of minus infinity, which JSON cannot carry; it is
// reported as FloorDB instead, 300 dB below the reference and far below
// anything audible.
const FloorDB = -300.0

// DB converts an energy gain to dB, never below FloorDB.
func DB(g float64) float64 {
	return max(10*math.Log10(g), FloorDB)
}
