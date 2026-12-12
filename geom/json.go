package geom

import (
	"encoding/json"
	"fmt"
)

// MarshalJSON writes a vector as [x, y, z], which is how every coordinate
// in the scene format and simulation reports is spelled.
func (a Vec3) MarshalJSON() ([]byte, error) {
	return json.Marshal([3]float64{a.X, a.Y, a.Z})
}

// UnmarshalJSON reads [x, y, z]. Exactly three numbers are required.
func (a *Vec3) UnmarshalJSON(b []byte) error {
	var v []float64
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Errorf("vector: %w", err)
	}
	if len(v) != 3 {
		return fmt.Errorf("vector: want 3 numbers, got %d", len(v))
	}
	*a = Vec3{v[0], v[1], v[2]}
	return nil
}
