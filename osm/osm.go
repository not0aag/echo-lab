// Package osm turns OpenStreetMap buildings into an echo scene.
//
// It reads the JSON that the Overpass API returns for a query ending in
// `out geom;`: ways and relations with their tags and the coordinates of
// their nodes inlined. Closed ways tagged building or building:part become
// buildings. Multipolygon relations have their outer rings put back
// together from the ways they are split into.
//
// OpenStreetMap data is © OpenStreetMap contributors and licensed under
// the Open Database License 1.0. A scene made from it is a derived
// database under that licence, so the importer writes the attribution
// into the scene's provenance, and this repository does not ship any.
package osm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

// Attribution is the notice OpenStreetMap asks for wherever its data is
// shown or passed on.
const Attribution = "© OpenStreetMap contributors, available under the Open Database License 1.0 (https://www.openstreetmap.org/copyright)"

// MaxInput is the largest Overpass response Decode reads. A few city
// blocks are a few megabytes.
const MaxInput = 256 << 20

// LatLon is a position on WGS84.
type LatLon struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Element is one way or relation from an Overpass response.
type Element struct {
	Type     string            `json:"type"`
	ID       int64             `json:"id"`
	Tags     map[string]string `json:"tags"`
	Geometry []LatLon          `json:"geometry"`
	Members  []Member          `json:"members"`
}

// Member is a way inside a relation.
type Member struct {
	Type     string   `json:"type"`
	Ref      int64    `json:"ref"`
	Role     string   `json:"role"`
	Geometry []LatLon `json:"geometry"`
}

// Data is a decoded Overpass response.
type Data struct {
	Elements []Element `json:"elements"`
}

// ErrFormat marks input that is not an Overpass JSON response.
var ErrFormat = errors.New("not an Overpass JSON response")

// Decode reads an Overpass JSON response.
func Decode(r io.Reader) (*Data, error) {
	lr := &io.LimitedReader{R: r, N: MaxInput + 1}
	var raw struct {
		Elements *[]Element `json:"elements"`
		Remark   string     `json:"remark"`
	}
	if err := json.NewDecoder(lr).Decode(&raw); err != nil {
		if lr.N <= 0 {
			return nil, fmt.Errorf("%w: larger than %d bytes", ErrFormat, MaxInput)
		}
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if raw.Elements == nil {
		return nil, fmt.Errorf("%w: no elements array", ErrFormat)
	}
	d := &Data{Elements: *raw.Elements}
	// Overpass reports a timeout or memory limit in "remark" alongside a
	// partial result, which would silently leave buildings out.
	if raw.Remark != "" {
		return d, fmt.Errorf("the server cut the response short: %s", raw.Remark)
	}
	for _, e := range d.Elements {
		for _, p := range e.Geometry {
			if !valid(p) {
				return nil, fmt.Errorf("%w: %s %d has a node at %v", ErrFormat, e.Type, e.ID, p)
			}
		}
		for _, m := range e.Members {
			for _, p := range m.Geometry {
				if !valid(p) {
					return nil, fmt.Errorf("%w: relation %d has a node at %v", ErrFormat, e.ID, p)
				}
			}
		}
	}
	return d, nil
}

func valid(p LatLon) bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180 &&
		!math.IsNaN(p.Lat) && !math.IsNaN(p.Lon)
}

// rings joins the ways of a relation with the given role into closed
// rings, by matching their end nodes. Ways that do not close up are
// returned in open, so the caller can report them.
func rings(members []Member, role string) (closed [][]LatLon, open int) {
	var parts [][]LatLon
	for _, m := range members {
		if m.Type == "way" && m.Role == role && len(m.Geometry) >= 2 {
			parts = append(parts, m.Geometry)
		}
	}
	for len(parts) > 0 {
		ring := append([]LatLon(nil), parts[0]...)
		parts = parts[1:]
		for ring[0] != ring[len(ring)-1] {
			end := ring[len(ring)-1]
			found := false
			for k, p := range parts {
				switch end {
				case p[0]:
					ring = append(ring, p[1:]...)
				case p[len(p)-1]:
					for i := len(p) - 2; i >= 0; i-- {
						ring = append(ring, p[i])
					}
				default:
					continue
				}
				parts = append(parts[:k], parts[k+1:]...)
				found = true
				break
			}
			if !found {
				break
			}
		}
		if ring[0] == ring[len(ring)-1] && len(ring) >= 4 {
			closed = append(closed, ring)
		} else {
			open++
		}
	}
	return closed, open
}
