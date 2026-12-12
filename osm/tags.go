package osm

import (
	"strconv"
	"strings"
)

// LevelHeight is the height of one storey, in metres, used when a
// building gives its number of levels and not its height. OpenStreetMap's
// Simple 3D Buildings scheme suggests about 3 m.
const LevelHeight = 3.0

// length parses an OpenStreetMap length: metres by default ("12", "12.5",
// "12 m", "12m"), or feet and inches ("40'", "40 ft", "12'6\""). It
// rejects anything else, including a comma as the decimal mark.
func length(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	num := func(t string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return v, err == nil && v >= 0 && v < 1e4
	}
	if v, ok := num(strings.TrimSuffix(strings.TrimSuffix(s, "m"), " ")); ok {
		return v, true
	}
	if t, ok := strings.CutSuffix(s, "ft"); ok {
		v, ok := num(t)
		return v * 0.3048, ok
	}
	if ft, rest, ok := strings.Cut(s, "'"); ok {
		f, ok := num(ft)
		if !ok {
			return 0, false
		}
		in := 0.0
		if rest = strings.TrimSpace(rest); rest != "" {
			r, ok := strings.CutSuffix(rest, "\"")
			if !ok {
				return 0, false
			}
			if in, ok = num(r); !ok || in >= 12 {
				return 0, false
			}
		}
		return f*0.3048 + in*0.0254, true
	}
	return 0, false
}

// levels parses a level count such as "4" or "4.5". Some mappers count
// half storeys, so fractions are allowed.
func levels(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil && v >= 0 && v < 300
}

// Source says where a building's height came from.
type Source int

const (
	FromHeight Source = iota // a height tag
	FromLevels               // building:levels times LevelHeight
	Guessed                  // neither, so the importer's default
)

// vertical works out the base and top of a building or part from its
// tags, in metres above the ground.
func vertical(tags map[string]string, guess float64) (base, top float64, src Source) {
	if v, ok := length(tags["min_height"]); ok {
		base = v
	} else if v, ok := levels(tags["building:min_level"]); ok {
		base = v * LevelHeight
	}
	if v, ok := length(tags["height"]); ok && v > base {
		return base, v, FromHeight
	}
	if v, ok := levels(tags["building:levels"]); ok && v > 0 {
		// building:levels counts the storeys above the ground, including
		// the ones below min_level, so the top does not move with base.
		return base, max(v*LevelHeight, base+LevelHeight), FromLevels
	}
	return base, max(guess, base+LevelHeight), Guessed
}

// material picks a scene material from the building's tags.
func material(tags map[string]string, fallback string) string {
	for _, k := range []string{"building:facade:material", "building:material"} {
		switch tags[k] {
		case "brick":
			return "brickwork"
		case "concrete", "cement_block", "stone", "sandstone", "limestone", "granite":
			return "concrete"
		case "glass", "mirror":
			return "glass"
		case "wood", "timber_framing":
			return "wood"
		case "marble":
			return "marble"
		}
	}
	return fallback
}
