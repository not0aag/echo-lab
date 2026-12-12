package geom

// Tolerances are absolute and in metres. That is only sound because scenes
// live in a local frame: importers move the origin to the middle of the
// scene and reject coordinates beyond MaxCoord, so every position has at
// least nine significant decimal digits to spare at the millimetre level
// (float64 carries about 15.9).
const (
	// Eps is the length below which a vector has no usable direction and
	// two points are treated as the same point.
	Eps = 1e-9

	// RayEps is how far a ray must travel before a hit counts. It keeps a
	// ray that starts on a wall from hitting that same wall again because
	// of round-off. 10 µm is far below any acoustic wavelength we model
	// (the shortest, at 16 kHz, is about 21 mm).
	RayEps = 1e-5

	// SurfaceEps is the slack used when deciding whether a point found on
	// a plane lies inside a triangle's edges. Paths that graze an edge by
	// less than this are kept, which matters when a reflection lands on
	// the seam between the two triangles of a rectangular facade.
	SurfaceEps = 1e-7

	// MaxCoord bounds every coordinate a scene may contain.
	MaxCoord = 1e5
)
