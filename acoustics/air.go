package acoustics

import (
	"fmt"
	"math"

	"github.com/not0aag/echo-lab/band"
)

// Atmosphere is the air the sound travels through.
type Atmosphere struct {
	TemperatureC     float64 `json:"temperature_c"`
	RelativeHumidity float64 `json:"relative_humidity"` // percent
	PressureKPa      float64 `json:"pressure_kpa"`
}

// StandardAtmosphere is 20 °C, 50 % relative humidity, sea-level pressure.
func StandardAtmosphere() Atmosphere {
	return Atmosphere{TemperatureC: 20, RelativeHumidity: 50, PressureKPa: 101.325}
}

// Validate checks the ranges ISO 9613-1 states its formula for:
// −20 to 50 °C, 10 to 100 % humidity, pressure below 200 kPa.
func (a Atmosphere) Validate() error {
	switch {
	case !(a.TemperatureC >= -20 && a.TemperatureC <= 50):
		return fmt.Errorf("temperature %v °C is outside −20 to 50 °C", a.TemperatureC)
	case !(a.RelativeHumidity >= 10 && a.RelativeHumidity <= 100):
		return fmt.Errorf("relative humidity %v %% is outside 10 to 100 %%", a.RelativeHumidity)
	case !(a.PressureKPa > 0 && a.PressureKPa < 200):
		return fmt.Errorf("pressure %v kPa is outside 0 to 200 kPa", a.PressureKPa)
	}
	return nil
}

const (
	refTemp     = 293.15  // K, 20 °C
	refPressure = 101.325 // kPa
	triplePoint = 273.16  // K
)

func (a Atmosphere) kelvin() float64 { return a.TemperatureC + 273.15 }

// SpeedOfSound in m/s, from ISO 9613-1: c = 343.2·√(T/293.15).
func (a Atmosphere) SpeedOfSound() float64 {
	return 343.2 * math.Sqrt(a.kelvin()/refTemp)
}

// AbsorptionDB is the pure-tone attenuation of air at frequency f in dB
// per metre, from ISO 9613-1:1993. The standard gives it for 50 Hz to
// 10 kHz; outside that range the formula still evaluates but is
// extrapolation.
func (a Atmosphere) AbsorptionDB(f float64) float64 {
	T := a.kelvin()
	pr := a.PressureKPa / refPressure
	tr := T / refTemp
	// Molar concentration of water vapour, in percent.
	psat := math.Pow(10, -6.8346*math.Pow(triplePoint/T, 1.261)+4.6151)
	h := a.RelativeHumidity * psat / pr
	// Relaxation frequencies of oxygen and nitrogen.
	frO := pr * (24 + 4.04e4*h*(0.02+h)/(0.391+h))
	frN := pr / math.Sqrt(tr) * (9 + 280*h*math.Exp(-4.170*(math.Pow(tr, -1.0/3)-1)))
	f2 := f * f
	return 8.686 * f2 * (1.84e-11/pr*math.Sqrt(tr) +
		math.Pow(tr, -2.5)*(0.01275*math.Exp(-2239.1/T)/(frO+f2/frO)+
			0.1068*math.Exp(-3352.0/T)/(frN+f2/frN)))
}

// BandAbsorptionDB is AbsorptionDB at each octave band's nominal centre.
//
// Using the centre frequency for a whole octave overstates the loss at the
// bottom of the band and understates it at the top. ISO 9613-1 annex D
// gives a better band average for long distances; at the path lengths of
// a city block (under a kilometre) the difference is a fraction of a dB in
// all but the 8 kHz band, and it is recorded as a known limitation.
func (a Atmosphere) BandAbsorptionDB() band.Values {
	var v band.Values
	for i, f := range band.Centers {
		v[i] = a.AbsorptionDB(f)
	}
	return v
}
