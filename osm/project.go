package osm

import "math"

// WGS84 ellipsoid.
const (
	semiMajor  = 6378137.0
	flattening = 1 / 298.257223563
)

// Projection maps WGS84 positions to metres east and north of an origin,
// on the plane that touches the ellipsoid there (a local east-north-up
// frame with the up part dropped). Within a kilometre of the origin the
// plane departs from the ground by under 8 cm, and distances along it
// differ from distances on the ground by less than a part in ten million.
type Projection struct {
	origin LatLon
	o      [3]float64 // origin in Earth-centred coordinates
	e, n   [3]float64 // unit east and north at the origin
}

// NewProjection makes a projection about origin.
func NewProjection(origin LatLon) Projection {
	lat, lon := origin.Lat*math.Pi/180, origin.Lon*math.Pi/180
	sl, cl := math.Sincos(lat)
	so, co := math.Sincos(lon)
	return Projection{
		origin: origin,
		o:      ecef(origin),
		e:      [3]float64{-so, co, 0},
		n:      [3]float64{-sl * co, -sl * so, cl},
	}
}

// Origin is the position that maps to (0, 0).
func (p Projection) Origin() LatLon { return p.origin }

// XY is q in metres east and north of the origin.
func (p Projection) XY(q LatLon) [2]float64 {
	v := ecef(q)
	d := [3]float64{v[0] - p.o[0], v[1] - p.o[1], v[2] - p.o[2]}
	return [2]float64{
		d[0]*p.e[0] + d[1]*p.e[1] + d[2]*p.e[2],
		d[0]*p.n[0] + d[1]*p.n[1] + d[2]*p.n[2],
	}
}

// ecef is a position on the ellipsoid's surface in Earth-centred,
// Earth-fixed metres.
func ecef(q LatLon) [3]float64 {
	e2 := flattening * (2 - flattening)
	lat, lon := q.Lat*math.Pi/180, q.Lon*math.Pi/180
	sl, cl := math.Sincos(lat)
	so, co := math.Sincos(lon)
	n := semiMajor / math.Sqrt(1-e2*sl*sl)
	return [3]float64{n * cl * co, n * cl * so, n * (1 - e2) * sl}
}
