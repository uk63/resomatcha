// Package dsp centralizes internal resomatcha-dsp binary discovery, metadata,
// parameter validation, and argument construction shared by resomatcha and resomatcha-studio.
package dsp

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// EnumItem describes a named CLI option value and its user-facing help description.
type EnumItem struct {
	Value string
	Desc  string
}

// CaptureMethodSpec binds a persistent GTM1 capture method ID to its CLI name and UI label.
type CaptureMethodSpec struct {
	ID    int
	Slug  string
	Label string
	Desc  string
}

// Canonical defaults and valid parameter ranges shared by CLI, Studio, and validation.
const (
	DefaultAlgorithm             = "enhanced"
	DefaultSampleRate            = 48000
	DefaultWeight                = 100.0
	DefaultMaxCorrectionDB       = 12.0
	DefaultRegularizationFloorDB = -40.0
	DefaultGainSafety            = "reject"
	DefaultMixMode               = "blend"
	DefaultCaptureMode           = "classic"
	DefaultRole                  = "Source"
	DefaultInstrumentID          = 0
	DefaultPickupID              = 0
	DefaultNoiseDB               = 0.0
	DefaultChannel               = 0

	WeightMin                = 0.0
	WeightMax                = 100.0
	MaxCorrectionMinDB       = 3.0
	MaxCorrectionMaxDB       = 24.0
	RegularizationFloorMinDB = -60.0
	RegularizationFloorMaxDB = -20.0
	NoiseMinDB               = 18.0
	NoiseMaxDB               = 36.0
	ChannelMin               = 1
	ChannelMax               = 16
)

var (
	Algorithms = []EnumItem{
		{Value: "enhanced", Desc: "Enhanced tone matching (default)"},
		{Value: "reference", Desc: "Reference matching (48000 Hz)"},
		{Value: "regularized", Desc: "Regularized matching with spectral floor"},
	}

	GainSafetyPolicies = []EnumItem{
		{Value: "reject", Desc: "Reject excessive IR gain (default)"},
		{Value: "trim", Desc: "Auto-trim IR gain to safe limit"},
		{Value: "raw", Desc: "Keep raw untrimmed IR gain"},
	}

	// SupportedSampleRates is the single source of truth for accepted IR sample rates.
	SupportedSampleRates = []int{48000, 44100}

	// SampleRates derives CLI/completion enum entries from SupportedSampleRates.
	SampleRates = buildSampleRateEnumItems(SupportedSampleRates)

	// NoiseOptions lists the recommended UI and completion presets (distinct from the
	// continuous accepted range of 0 or NoiseMinDB..NoiseMaxDB).
	NoiseOptions = []int{0, 18, 21, 24, 27, 30, 33, 36}

	// NoiseEnumItems derives CLI/completion enum entries from NoiseOptions.
	NoiseEnumItems = buildNoiseEnumItems(NoiseOptions)

	MixModes = []string{"blend", "spectral_morph"}

	CaptureModes = []string{"classic", "guided"}

	// RoleItems defines valid library profile roles shared by Studio and CLI.
	RoleItems = []EnumItem{
		{Value: "Source", Desc: "Source instrument profile role"},
		{Value: "Target", Desc: "Target instrument profile role"},
	}

	// CaptureMethodSpecs is the single source of truth for capture method IDs, CLI names, and UI labels.
	CaptureMethodSpecs = []CaptureMethodSpec{
		{ID: 1, Slug: "enhanced", Label: "Enhanced", Desc: "Enhanced capture metadata"},
		{ID: 2, Slug: "reference", Label: "Reference (48k)", Desc: "Reference 48000 Hz capture metadata"},
	}

	// Methods maps persistent GTM1 method IDs to UI labels for /api/meta and profile decoration.
	Methods = func() map[int]string {
		m := make(map[int]string, len(CaptureMethodSpecs))
		for _, spec := range CaptureMethodSpecs {
			m[spec.ID] = spec.Label
		}
		return m
	}()

	// CaptureMethodEnumItems derives CLI/completion enum entries from CaptureMethodSpecs.
	CaptureMethodEnumItems = func() []EnumItem {
		out := make([]EnumItem, 0, len(CaptureMethodSpecs))
		for _, spec := range CaptureMethodSpecs {
			out = append(out, EnumItem{Value: spec.Slug, Desc: spec.Desc})
		}
		return out
	}()

	CaptureErrors = map[int]string{
		0: "OK",
		1: "Recording too short",
		2: "Audio clipped (reduce input gain)",
		3: "Insufficient valid notes detected",
		4: "I/O error",
		5: "Internal capture error",
		6: "Pitch mismatch for guided position",
		7: "Multiple simultaneous notes detected",
	}
)

func buildSampleRateEnumItems(rates []int) []EnumItem {
	out := make([]EnumItem, 0, len(rates))
	for _, r := range rates {
		desc := fmt.Sprintf("%d Hz", r)
		if r == DefaultSampleRate {
			desc += " (default)"
		}
		out = append(out, EnumItem{Value: strconv.Itoa(r), Desc: desc})
	}
	return out
}

func buildNoiseEnumItems(options []int) []EnumItem {
	out := make([]EnumItem, 0, len(options))
	for _, n := range options {
		desc := fmt.Sprintf("%d dB harmonic SNR threshold", n)
		if n == 0 {
			desc = "Noise gate disabled (default)"
		}
		out = append(out, EnumItem{Value: strconv.Itoa(n), Desc: desc})
	}
	return out
}

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

// MIDIToNote converts a MIDI note number to scientific pitch notation.
func MIDIToNote(midi int) string {
	octave := (midi / 12) - 1
	idx := midi % 12
	if idx < 0 {
		idx += 12
	}
	return noteNames[idx] + strconv.Itoa(octave)
}

// MIDIToHz converts a MIDI note number to frequency in Hz (A4 = 440 Hz).
func MIDIToHz(midi int) float64 {
	return math.Round(440.0*math.Pow(2.0, float64(midi-69)/12.0)*100) / 100
}

// Position describes one guided capture string/fret position.
type Position struct {
	Index  int     `json:"index"`
	String int     `json:"string"`
	Fret   int     `json:"fret"`
	MIDI   int     `json:"midi"`
	Note   string  `json:"note"`
	Hz     float64 `json:"hz"`
}

// Instrument describes a supported guitar or bass tuning preset.
// Preset IDs are persistent LV2 values (0..11) and must never be renumbered.
type Instrument struct {
	ID            int        `json:"id"`
	Slug          string     `json:"-"`
	Label         string     `json:"label"`
	Strings       int        `json:"strings"`
	Frets         int        `json:"frets"`
	StartHz       int        `json:"start_hz"`
	OpenMIDI      []int      `json:"open_midi"`
	OpenNotes     []string   `json:"open_notes"`
	PositionCount int        `json:"position_count"`
	Bass          bool       `json:"bass"`
	Positions     []Position `json:"positions"`
}

// Pickup describes a pickup selector ID (0..5).
type Pickup struct {
	ID    int    `json:"id"`
	Slug  string `json:"-"`
	Label string `json:"label"`
}

var (
	// Pickups matches src/capture.cpp pickup IDs.
	Pickups = []Pickup{
		{ID: 0, Slug: "unspecified", Label: "Unspecified"},
		{ID: 1, Slug: "neck", Label: "Neck"},
		{ID: 2, Slug: "middle", Label: "Middle"},
		{ID: 3, Slug: "bridge", Label: "Bridge"},
		{ID: 4, Slug: "neck-middle", Label: "Neck+Middle"},
		{ID: 5, Slug: "middle-bridge", Label: "Middle+Bridge"},
	}

	PickupMap = func() map[int]string {
		m := make(map[int]string, len(Pickups))
		for _, p := range Pickups {
			m[p.ID] = p.Label
		}
		return m
	}()

	Instruments = buildInstruments()

	InstrumentMap = func() map[int]Instrument {
		m := make(map[int]Instrument, len(Instruments))
		for _, inst := range Instruments {
			m[inst.ID] = inst
		}
		return m
	}()

	instrumentBySlug = func() map[string]Instrument {
		m := make(map[string]Instrument, len(Instruments))
		for _, inst := range Instruments {
			m[inst.Slug] = inst
		}
		return m
	}()

	pickupByAlias = func() map[string]Pickup {
		m := make(map[string]Pickup, len(Pickups)*2)
		for _, p := range Pickups {
			m[p.Slug] = p
			m[strings.ToLower(p.Label)] = p
		}
		return m
	}()
)

func buildInstruments() []Instrument {
	type rawInst struct {
		id      int
		slug    string
		label   string
		strings int
		frets   int
		startHz int
		open    []int
	}
	raw := []rawInst{
		{0, "guitar-6", "Guitar 6 Standard", 6, 6, 83, []int{40, 45, 50, 55, 59, 64}},
		{1, "guitar-6-half-down", "Guitar 6 Half Step Down", 6, 6, 65, []int{39, 44, 49, 54, 58, 63}},
		{2, "guitar-6-drop-d", "Guitar 6 Drop D", 6, 6, 65, []int{38, 45, 50, 55, 59, 64}},
		{3, "guitar-7", "Guitar 7 Standard", 7, 6, 50, []int{35, 40, 45, 50, 55, 59, 64}},
		{4, "guitar-7-half-down", "Guitar 7 Half Step Down", 7, 6, 50, []int{34, 39, 44, 49, 54, 58, 63}},
		{5, "bass-4", "Bass 4 Standard", 4, 9, 30, []int{28, 33, 38, 43}},
		{6, "bass-4-half-down", "Bass 4 Half Step Down", 4, 9, 30, []int{27, 32, 37, 42}},
		{7, "bass-5", "Bass 5 Standard", 5, 9, 20, []int{23, 28, 33, 38, 43}},
		{8, "bass-5-half-down", "Bass 5 Half Step Down", 5, 9, 20, []int{22, 27, 32, 37, 42}},
		{9, "bass-4-drop-d", "Bass 4 Drop D", 4, 9, 30, []int{26, 33, 38, 43}},
		{10, "guitar-6-drop-c-sharp", "Guitar 6 Drop C#", 6, 6, 65, []int{37, 44, 49, 54, 58, 63}},
		{11, "bass-4-drop-c-sharp", "Bass 4 Drop C#", 4, 9, 20, []int{25, 32, 37, 42}},
	}
	out := make([]Instrument, 0, len(raw))
	for _, r := range raw {
		positions := make([]Position, 0, r.strings*r.frets)
		idx := 0
		for sIdx := 0; sIdx < r.strings; sIdx++ {
			strNum := r.strings - sIdx
			for fret := 0; fret < r.frets; fret++ {
				midi := r.open[sIdx] + fret
				positions = append(positions, Position{
					Index:  idx + 1,
					String: strNum,
					Fret:   fret,
					MIDI:   midi,
					Note:   MIDIToNote(midi),
					Hz:     MIDIToHz(midi),
				})
				idx++
			}
		}
		openNotes := make([]string, len(r.open))
		for i, m := range r.open {
			openNotes[i] = MIDIToNote(m)
		}
		out = append(out, Instrument{
			ID:            r.id,
			Slug:          r.slug,
			Label:         r.label,
			Strings:       r.strings,
			Frets:         r.frets,
			StartHz:       r.startHz,
			OpenMIDI:      r.open,
			OpenNotes:     openNotes,
			PositionCount: r.strings * r.frets,
			Bass:          r.strings <= 5,
			Positions:     positions,
		})
	}
	return out
}

// DefaultInstrumentSlug returns the canonical CLI slug for DefaultInstrumentID.
func DefaultInstrumentSlug() string {
	return InstrumentMap[DefaultInstrumentID].Slug
}

// DefaultPickupSlug returns the canonical CLI slug for DefaultPickupID.
func DefaultPickupSlug() string {
	return Pickups[DefaultPickupID].Slug
}

// InstrumentEnumItems returns completion/help items for all 12 instrument presets.
func InstrumentEnumItems() []EnumItem {
	items := make([]EnumItem, 0, len(Instruments))
	for _, inst := range Instruments {
		items = append(items, EnumItem{
			Value: inst.Slug,
			Desc:  fmt.Sprintf("%s (id %d, %d positions)", inst.Label, inst.ID, inst.PositionCount),
		})
	}
	return items
}

// PickupEnumItems returns completion/help items for all 6 pickup selectors.
func PickupEnumItems() []EnumItem {
	items := make([]EnumItem, 0, len(Pickups))
	for _, p := range Pickups {
		items = append(items, EnumItem{
			Value: p.Slug,
			Desc:  fmt.Sprintf("%s (id %d)", p.Label, p.ID),
		})
	}
	return items
}

func enumValuesList(items []EnumItem) string {
	vals := make([]string, len(items))
	for i, it := range items {
		vals[i] = it.Value
	}
	return strings.Join(vals, ", ")
}

func parseEnumValue(raw string, items []EnumItem, field string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, it := range items {
		if s == it.Value {
			return it.Value, nil
		}
	}
	return "", fmt.Errorf("%s must be one of %s (got %q)", field, enumValuesList(items), raw)
}

// ParseInstrument resolves either a canonical slug (e.g. "guitar-6-drop-c-sharp")
// or numeric preset ID ("0".."11").
func ParseInstrument(raw string) (Instrument, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if inst, ok := instrumentBySlug[s]; ok {
		return inst, nil
	}
	if id, err := strconv.Atoi(s); err == nil {
		if inst, ok := InstrumentMap[id]; ok {
			return inst, nil
		}
	}
	return Instrument{}, fmt.Errorf("invalid instrument %q (expected preset name such as guitar-6, bass-4-drop-c-sharp, or ID 0..11)", raw)
}

// ParsePickup resolves either a canonical slug ("neck", "neck-middle", etc.),
// label ("Neck+Middle"), or numeric ID ("0".."5").
func ParsePickup(raw string) (Pickup, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if p, ok := pickupByAlias[s]; ok {
		return p, nil
	}
	if id, err := strconv.Atoi(s); err == nil {
		if id >= 0 && id < len(Pickups) {
			return Pickups[id], nil
		}
	}
	return Pickup{}, fmt.Errorf("invalid pickup %q (expected unspecified, neck, middle, bridge, neck-middle, middle-bridge, or ID 0..5)", raw)
}

// ParseAlgorithm validates and normalizes an IR matching algorithm name from Algorithms.
func ParseAlgorithm(raw string) (string, error) {
	return parseEnumValue(raw, Algorithms, "algorithm")
}

// ParseGainSafety validates and normalizes an IR gain safety policy from GainSafetyPolicies.
func ParseGainSafety(raw string) (string, error) {
	return parseEnumValue(raw, GainSafetyPolicies, "gain-safety")
}

// ParseMixMode validates and normalizes a Studio IR mix mode from MixModes.
func ParseMixMode(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, m := range MixModes {
		if s == m {
			return m, nil
		}
	}
	return "", fmt.Errorf("mix_mode must be %s (got %q)", strings.Join(MixModes, " or "), raw)
}

// ParseCaptureMode validates and normalizes a capture mode from CaptureModes.
func ParseCaptureMode(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, m := range CaptureModes {
		if s == m {
			return m, nil
		}
	}
	return "", fmt.Errorf("mode must be %s (got %q)", strings.Join(CaptureModes, " or "), raw)
}

// ValidateRole verifies that role matches one of RoleItems ("Source" or "Target").
func ValidateRole(role string) error {
	for _, it := range RoleItems {
		if role == it.Value {
			return nil
		}
	}
	return fmt.Errorf("role must be 'Source' or 'Target'")
}

// ParseCaptureMethod resolves a GTM1 capture method CLI slug ("enhanced" or "reference") to its ID.
func ParseCaptureMethod(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, spec := range CaptureMethodSpecs {
		if s == spec.Slug {
			return spec.ID, nil
		}
	}
	return 0, fmt.Errorf("method must be one of %s (got %q)", enumValuesList(CaptureMethodEnumItems), raw)
}

// ValidateSampleRate validates a supported IR sample rate from SupportedSampleRates.
func ValidateSampleRate(rate int) error {
	for _, r := range SupportedSampleRates {
		if rate == r {
			return nil
		}
	}
	return fmt.Errorf("rate must be 44100 or 48000 (got %d)", rate)
}

// ParseSampleRate parses and validates a sample rate string.
func ParseSampleRate(raw string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid integer for rate: %q", raw)
	}
	if err := ValidateSampleRate(v); err != nil {
		return 0, err
	}
	return v, nil
}

// ValidateWeight checks IR weight percentage (WeightMin..WeightMax).
func ValidateWeight(weight float64) error {
	if math.IsNaN(weight) || math.IsInf(weight, 0) || weight < WeightMin || weight > WeightMax {
		return fmt.Errorf("weight must be between %.0f and %.0f", WeightMin, WeightMax)
	}
	return nil
}

// ValidateMaxCorrection checks maximum spectral correction in dB (MaxCorrectionMinDB..MaxCorrectionMaxDB).
func ValidateMaxCorrection(db float64) error {
	if math.IsNaN(db) || math.IsInf(db, 0) || db < MaxCorrectionMinDB || db > MaxCorrectionMaxDB {
		return fmt.Errorf("max-correction must be between %.0f and %.0f dB", MaxCorrectionMinDB, MaxCorrectionMaxDB)
	}
	return nil
}

// ValidateRegularizationFloor checks regularization floor in dB (RegularizationFloorMinDB..RegularizationFloorMaxDB).
func ValidateRegularizationFloor(db float64) error {
	if math.IsNaN(db) || math.IsInf(db, 0) || db < RegularizationFloorMinDB || db > RegularizationFloorMaxDB {
		return fmt.Errorf("regularization-floor must be between %.0f and %.0f dB", RegularizationFloorMinDB, RegularizationFloorMaxDB)
	}
	return nil
}

// ValidateNoise checks harmonic SNR noise gate threshold (0 = off, or NoiseMinDB..NoiseMaxDB dB).
func ValidateNoise(noise float64) error {
	if math.IsNaN(noise) || math.IsInf(noise, 0) || (noise != 0 && (noise < NoiseMinDB || noise > NoiseMaxDB)) {
		return fmt.Errorf("noise must be 0 (off) or between %.0f and %.0f dB", NoiseMinDB, NoiseMaxDB)
	}
	return nil
}

// ValidateChannel checks 1-based channel selection (0 = auto mono, or ChannelMin..ChannelMax).
func ValidateChannel(channel int) error {
	if channel != 0 && (channel < ChannelMin || channel > ChannelMax) {
		return fmt.Errorf("channel must be 0 (auto) or %d..%d", ChannelMin, ChannelMax)
	}
	return nil
}
