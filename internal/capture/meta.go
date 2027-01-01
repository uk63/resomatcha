// Package capture wraps the shared internal/dsp package for Studio WAV capture,
// pair inspection, positional quality diagnostics, and frequency-response evaluation.
package capture

import "github.com/uk63/resomatcha/internal/dsp"

// Re-export canonical metadata types and tables from internal/dsp so Studio API
// callers and JSON responses remain unchanged without duplicating definitions.
type (
	Position   = dsp.Position
	Instrument = dsp.Instrument
	Pickup     = dsp.Pickup
)

var (
	Pickups       = dsp.Pickups
	PickupMap     = dsp.PickupMap
	Methods       = dsp.Methods
	CaptureErrors = dsp.CaptureErrors
	Instruments   = dsp.Instruments
	InstrumentMap = dsp.InstrumentMap
)

func MIDIToNote(midi int) string { return dsp.MIDIToNote(midi) }
func MIDIToHz(midi int) float64  { return dsp.MIDIToHz(midi) }
