package acoustics

import (
	"math"
	"testing"
)

// Values from ISO 9613-1:1993 Table 1 (10 °C, 101.325 kPa), in dB/km, as
// printed in the standard's public preview. Only the rows that are legible
// there are used. They check the formula in air.go against the standard's
// own tabulation, which was computed from the same equations, so agreement
// should be at the table's rounding (three significant figures).
var iso9613Table10C = []struct {
	rh, f, dBkm float64
}{
	{10, 50, 0.262}, {10, 63, 0.342}, {10, 80, 0.445},
	{10, 250, 2.29}, {10, 500, 7.52}, {10, 1000, 21.6},
	{50, 50, 0.105}, {50, 63, 0.160}, {50, 80, 0.239},
	{50, 250, 1.05}, {50, 500, 1.90},
	{80, 50, 0.0696}, {80, 63, 0.108}, {80, 80, 0.167},
	{80, 250, 1.02}, {80, 500, 1.97},
}

func TestAirAbsorptionMatchesISOTable(t *testing.T) {
	for _, row := range iso9613Table10C {
		a := Atmosphere{TemperatureC: 10, RelativeHumidity: row.rh, PressureKPa: 101.325}
		got := a.AbsorptionDB(row.f) * 1e3
		if rel := math.Abs(got-row.dBkm) / row.dBkm; rel > 0.015 {
			t.Errorf("10 °C %v %% %v Hz: %.4g dB/km, ISO table says %.3g (%.1f %% off)", row.rh, row.f, got, row.dBkm, rel*100)
		}
	}
}

func TestAirAbsorptionShape(t *testing.T) {
	a := StandardAtmosphere()
	prev := 0.0
	for _, f := range []float64{50, 100, 500, 1000, 5000, 10000} {
		v := a.AbsorptionDB(f)
		if !(v > prev) {
			t.Fatalf("absorption does not rise with frequency at %v Hz: %v after %v", f, v, prev)
		}
		prev = v
	}
}

func TestSpeedOfSound(t *testing.T) {
	if c := StandardAtmosphere().SpeedOfSound(); math.Abs(c-343.2) > 1e-9 {
		t.Fatalf("c at 20 °C = %v", c)
	}
	cold := Atmosphere{TemperatureC: 0, RelativeHumidity: 50, PressureKPa: 101.325}
	if c := cold.SpeedOfSound(); math.Abs(c-331.3) > 0.1 {
		t.Fatalf("c at 0 °C = %v, want about 331.3", c)
	}
}

func TestAtmosphereValidate(t *testing.T) {
	bad := []Atmosphere{
		{TemperatureC: 60, RelativeHumidity: 50, PressureKPa: 101},
		{TemperatureC: 20, RelativeHumidity: 5, PressureKPa: 101},
		{TemperatureC: 20, RelativeHumidity: 50, PressureKPa: 0},
		{TemperatureC: math.NaN(), RelativeHumidity: 50, PressureKPa: 101},
	}
	for _, a := range bad {
		if a.Validate() == nil {
			t.Errorf("%+v accepted", a)
		}
	}
	if err := StandardAtmosphere().Validate(); err != nil {
		t.Fatal(err)
	}
}
