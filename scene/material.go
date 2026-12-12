package scene

import "github.com/not0aag/echo-lab/band"

// Material is how a surface treats sound that hits it, per octave band.
type Material struct {
	// Absorption is the fraction of incident energy the surface does not
	// reflect, in [0, 1]. The engine is energy-based: a reflection keeps
	// 1 - Absorption of the energy and phase is not modelled.
	Absorption band.Values `json:"absorption"`
	// Source says where the numbers came from. Every preset has one, and
	// a scene file may give its own.
	Source string `json:"source,omitempty"`
}

// Reflection is the per-band energy reflection factor, 1 - Absorption.
func (m Material) Reflection() band.Values {
	var r band.Values
	for i, a := range m.Absorption {
		r[i] = 1 - a
	}
	return r
}

const vorlaender = "Vorländer, Auralization (Springer, 2008), annex, as tabulated in pyroomacoustics' materials.json; the table starts at 125 Hz, so the 63 Hz band repeats the 125 Hz value"

// Presets are the materials a scene can name without defining them. The
// numbers are measured random-incidence absorption coefficients for the
// named constructions, not for any real building in a scene: nobody knows
// what most facades are made of, and the scene format records which preset
// was assumed for each object.
var Presets = map[string]Material{
	// Idealised surfaces for validation and teaching.
	"rigid":     {Absorption: band.Fill(0), Source: "idealised: reflects all energy"},
	"anechoic":  {Absorption: band.Fill(1), Source: "idealised: absorbs all energy"},
	"brickwork": {Absorption: band.Values{0.01, 0.01, 0.02, 0.02, 0.03, 0.03, 0.04, 0.04}, Source: vorlaender + " (walls, rendered brickwork)"},
	"concrete":  {Absorption: band.Values{0.02, 0.02, 0.03, 0.03, 0.03, 0.04, 0.07, 0.07}, Source: vorlaender + " (rough concrete)"},
	"concrete_smooth": {Absorption: band.Values{0.01, 0.01, 0.01, 0.02, 0.02, 0.02, 0.05, 0.05},
		Source: vorlaender + " (smooth unpainted concrete)"},
	"glass":  {Absorption: band.Values{0.10, 0.10, 0.05, 0.04, 0.03, 0.03, 0.03, 0.03}, Source: vorlaender + " (glass window, 0.68 kg/m²)"},
	"wood":   {Absorption: band.Values{0.18, 0.18, 0.12, 0.10, 0.09, 0.08, 0.07, 0.07}, Source: vorlaender + " (16 mm wood on 40 mm studs)"},
	"marble": {Absorption: band.Values{0.01, 0.01, 0.01, 0.01, 0.02, 0.02, 0.02, 0.02}, Source: vorlaender + " (marble floor)"},
	// Outdoor ground is not in the table. Pavement is treated like a
	// concrete floor; soft ground needs an impedance model and is not
	// offered yet rather than guessed.
	"pavement": {Absorption: band.Values{0.01, 0.01, 0.03, 0.05, 0.02, 0.02, 0.02, 0.02},
		Source: vorlaender + " (concrete floor); assumed for asphalt and paving, which the table does not list"},
}
