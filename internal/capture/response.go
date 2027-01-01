package capture

import "math"

// ResponsePoint is a single frequency/magnitude point for the Inspect plot.
type ResponsePoint struct {
	Hz float64 `json:"hz"`
	DB float64 `json:"db"`
}

// ComputeFrequencyResponse evaluates the 20Hz-20kHz log-spaced magnitude response
// using the exact Goertzel DTFT (zero external dependencies).
func ComputeFrequencyResponse(taps []float64, rate int, bins int) []ResponsePoint {
	if bins <= 0 {
		bins = 192
	}
	const fmin = 20.0
	const fmax = 20000.0
	out := make([]ResponsePoint, bins)
	twoPiOverFs := 2.0 * math.Pi / float64(rate)
	for i := 0; i < bins; i++ {
		f := fmin * math.Pow(fmax/fmin, float64(i)/float64(bins))
		w := twoPiOverFs * f
		cw := math.Cos(w)
		sw := math.Sin(w)
		coeff := 2.0 * cw
		var s0, s1, s2 float64
		for _, x := range taps {
			s0 = x + coeff*s1 - s2
			s2 = s1
			s1 = s0
		}
		reG := s1 - s2*cw
		imG := s2 * sw
		// The dry component is already in taps. Phase rotation preserves magnitude.
		mag := math.Hypot(reG, imG)
		if mag < 1e-6 {
			mag = 1e-6
		}
		db := 20.0 * math.Log10(mag)
		out[i] = ResponsePoint{
			Hz: math.Round(f*100) / 100,
			DB: math.Round(db*1000) / 1000,
		}
	}
	return out
}
