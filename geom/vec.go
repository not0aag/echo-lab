// Package geom holds the small amount of 3D geometry the acoustic engine
// needs: vectors, rays, triangles, planes and axis-aligned boxes.
//
// Everything is float64 and passed by value. A Vec3 is 24 bytes, which the
// compiler keeps in registers for the arithmetic below, so none of these
// functions allocate.
//
// Coordinates are metres in a local, right-handed frame with Z up. Scene
// importers convert geographic coordinates into this frame before anything
// here sees them; keeping the origin near the scene keeps magnitudes small
// enough that float64 round-off stays well under a millimetre.
package geom

import "math"

// Vec3 is a point or direction in metres.
type Vec3 struct{ X, Y, Z float64 }

// V is shorthand for Vec3{x, y, z}.
func V(x, y, z float64) Vec3 { return Vec3{x, y, z} }

func (a Vec3) Add(b Vec3) Vec3      { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3      { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec3) Scale(s float64) Vec3 { return Vec3{a.X * s, a.Y * s, a.Z * s} }
func (a Vec3) Dot(b Vec3) float64   { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) Neg() Vec3            { return Vec3{-a.X, -a.Y, -a.Z} }
func (a Vec3) Len() float64         { return math.Sqrt(a.Dot(a)) }
func (a Vec3) Len2() float64        { return a.Dot(a) }
func (a Vec3) Dist(b Vec3) float64  { return a.Sub(b).Len() }
func (a Vec3) Mul(b Vec3) Vec3      { return Vec3{a.X * b.X, a.Y * b.Y, a.Z * b.Z} }
func (a Vec3) Lerp(b Vec3, t float64) Vec3 {
	return Vec3{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t, a.Z + (b.Z-a.Z)*t}
}

// Cross returns a × b.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{
		a.Y*b.Z - a.Z*b.Y,
		a.Z*b.X - a.X*b.Z,
		a.X*b.Y - a.Y*b.X,
	}
}

// Unit returns a scaled to length 1. The second result is false when a is
// too short to have a direction (shorter than Eps), in which case the zero
// vector is returned instead of a vector full of NaNs.
func (a Vec3) Unit() (Vec3, bool) {
	l := a.Len()
	if l < Eps {
		return Vec3{}, false
	}
	return a.Scale(1 / l), true
}

// Axis returns component i (0 = X, 1 = Y, 2 = Z).
func (a Vec3) Axis(i int) float64 {
	switch i {
	case 0:
		return a.X
	case 1:
		return a.Y
	}
	return a.Z
}

// Min and Max are component-wise.
func (a Vec3) Min(b Vec3) Vec3 { return Vec3{min(a.X, b.X), min(a.Y, b.Y), min(a.Z, b.Z)} }
func (a Vec3) Max(b Vec3) Vec3 { return Vec3{max(a.X, b.X), max(a.Y, b.Y), max(a.Z, b.Z)} }

// IsFinite reports whether no component is NaN or infinite.
func (a Vec3) IsFinite() bool { return finite(a.X) && finite(a.Y) && finite(a.Z) }

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// Reflect mirrors direction d about a plane with unit normal n.
func Reflect(d, n Vec3) Vec3 { return d.Sub(n.Scale(2 * d.Dot(n))) }
