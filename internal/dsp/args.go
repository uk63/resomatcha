package dsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrTimedOut indicates a resomatcha-dsp subprocess exceeded its timeout.
var ErrTimedOut = errors.New("dsp command timed out")

// IROptions holds validated parameters for `resomatcha-dsp ir`.
// Weight is the Spectral Morph weight in percent (0..100, default 100).
// Studio's linear dry/wet Blend is applied separately on export while passing Weight=100 here.
type IROptions struct {
	Source              string
	Target              string
	Output              string
	Algorithm           string
	Rate                int
	ProfileGain         bool
	Weight              float64 // 0..100 (%) -> morph 0..1
	Confidence          bool
	EqualPositions      bool
	RegularizationFloor float64 // -60..-20 dB
	GainSafety          string
	MaxCorrection       float64 // 3..24 dB
}

// DefaultIROptions returns canonical defaults matching Studio and C++ DSP.
func DefaultIROptions() IROptions {
	return IROptions{
		Algorithm:           DefaultAlgorithm,
		Rate:                DefaultSampleRate,
		Weight:              DefaultWeight,
		RegularizationFloor: DefaultRegularizationFloorDB,
		GainSafety:          DefaultGainSafety,
		MaxCorrection:       DefaultMaxCorrectionDB,
	}
}

// Validate checks all required fields, enum values, ranges, and cross-field rules.
func (o IROptions) Validate() error {
	if strings.TrimSpace(o.Source) == "" {
		return fmt.Errorf("source profile path is required")
	}
	if strings.TrimSpace(o.Target) == "" {
		return fmt.Errorf("target profile path is required")
	}
	if strings.TrimSpace(o.Output) == "" {
		return fmt.Errorf("output WAV path is required (--output / -o)")
	}
	alg, err := ParseAlgorithm(o.Algorithm)
	if err != nil {
		return err
	}
	if err := ValidateSampleRate(o.Rate); err != nil {
		return err
	}
	if alg == "reference" && o.Rate != 48000 {
		return fmt.Errorf("reference matching requires 48000 Hz")
	}
	if err := ValidateWeight(o.Weight); err != nil {
		return err
	}
	if err := ValidateMaxCorrection(o.MaxCorrection); err != nil {
		return err
	}
	if err := ValidateRegularizationFloor(o.RegularizationFloor); err != nil {
		return err
	}
	if _, err := ParseGainSafety(o.GainSafety); err != nil {
		return err
	}
	return nil
}

// Args validates IROptions and builds the argument slice for `resomatcha-dsp`.
func (o IROptions) Args() ([]string, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	alg, _ := ParseAlgorithm(o.Algorithm)
	safety, _ := ParseGainSafety(o.GainSafety)
	boolBit := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	morph := o.Weight / 100.0
	return []string{
		"ir",
		o.Source,
		o.Target,
		o.Output,
		alg,
		strconv.Itoa(o.Rate),
		boolBit(o.ProfileGain),
		strconv.FormatFloat(morph, 'g', -1, 64),
		boolBit(o.Confidence),
		boolBit(o.EqualPositions),
		strconv.FormatFloat(o.RegularizationFloor, 'g', -1, 64),
		safety,
		strconv.FormatFloat(o.MaxCorrection, 'g', -1, 64),
	}, nil
}

// CaptureSettings holds pure capture parameters independent of WAV file staging or output paths.
// SampleRate is optional (0 when not yet known); when > 0 and Reference is enabled, 48000 Hz is required.
type CaptureSettings struct {
	Mode       string // "classic" or "guided"
	Instrument int
	Pickup     int
	Noise      float64
	Channel    int
	Reference  bool
	SampleRate int
}

// DefaultCaptureSettings returns canonical capture defaults shared by CLI and Studio.
func DefaultCaptureSettings() CaptureSettings {
	return CaptureSettings{
		Mode:       DefaultCaptureMode,
		Instrument: DefaultInstrumentID,
		Pickup:     DefaultPickupID,
		Noise:      DefaultNoiseDB,
		Channel:    DefaultChannel,
	}
}

// Validate checks pure capture configuration constraints without requiring WAV files or output paths.
func (s CaptureSettings) Validate() (Instrument, error) {
	mode, err := ParseCaptureMode(s.Mode)
	if err != nil {
		return Instrument{}, err
	}
	spec, ok := InstrumentMap[s.Instrument]
	if !ok {
		return Instrument{}, fmt.Errorf("invalid instrument ID: %d", s.Instrument)
	}
	if _, ok := PickupMap[s.Pickup]; !ok {
		return Instrument{}, fmt.Errorf("invalid pickup ID: %d", s.Pickup)
	}
	if err := ValidateNoise(s.Noise); err != nil {
		return Instrument{}, err
	}
	if err := ValidateChannel(s.Channel); err != nil {
		return Instrument{}, err
	}
	if s.Reference {
		if mode == "guided" || s.Instrument != DefaultInstrumentID || s.Noise != 0 {
			return Instrument{}, fmt.Errorf("reference mode requires classic, Guitar 6 Standard (guitar-6), and noise OFF (0)")
		}
		if s.SampleRate > 0 && s.SampleRate != 48000 {
			return Instrument{}, fmt.Errorf("reference capture requires 48000 Hz")
		}
	}
	return spec, nil
}

// ExpectedWAVCount returns the exact number of WAV files required by these capture settings.
func (s CaptureSettings) ExpectedWAVCount() (int, error) {
	spec, err := s.Validate()
	if err != nil {
		return 0, err
	}
	mode, _ := ParseCaptureMode(s.Mode)
	if mode == "guided" {
		return spec.PositionCount, nil
	}
	return 1, nil
}

// ValidateWAVCount validates capture settings and checks that count matches ExpectedWAVCount.
func (s CaptureSettings) ValidateWAVCount(count int) error {
	spec, err := s.Validate()
	if err != nil {
		return err
	}
	mode, _ := ParseCaptureMode(s.Mode)
	expected := 1
	if mode == "guided" {
		expected = spec.PositionCount
	}
	if count != expected {
		return fmt.Errorf("%s capture for %s requires %d WAV file(s), got %d", mode, spec.Label, expected, count)
	}
	return nil
}

// CaptureOptions holds validated parameters for `resomatcha-dsp capture classic|guided`.
type CaptureOptions struct {
	Mode       string // "classic" or "guided"
	Output     string
	Instrument int
	Pickup     int
	Noise      float64
	Channel    int
	Reference  bool
	WAVs       []string
}

// Settings extracts the pure configuration view of CaptureOptions.
func (o CaptureOptions) Settings() CaptureSettings {
	return CaptureSettings{
		Mode:       o.Mode,
		Instrument: o.Instrument,
		Pickup:     o.Pickup,
		Noise:      o.Noise,
		Channel:    o.Channel,
		Reference:  o.Reference,
	}
}

// Validate checks pure capture settings, output path, and WAV file count/paths.
func (o CaptureOptions) Validate() error {
	if strings.TrimSpace(o.Output) == "" {
		return fmt.Errorf("output profile path is required (--output / -o)")
	}
	if err := o.Settings().ValidateWAVCount(len(o.WAVs)); err != nil {
		return err
	}
	for i, w := range o.WAVs {
		if strings.TrimSpace(w) == "" {
			return fmt.Errorf("input WAV path at index %d is empty", i+1)
		}
	}
	return nil
}

// Args validates CaptureOptions and builds the argument slice for `resomatcha-dsp`.
func (o CaptureOptions) Args() ([]string, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	mode, _ := ParseCaptureMode(o.Mode)
	args := []string{
		"capture",
		mode,
		o.Output,
		"--instrument", strconv.Itoa(o.Instrument),
		"--pickup", strconv.Itoa(o.Pickup),
		"--noise", strconv.FormatFloat(o.Noise, 'g', -1, 64),
	}
	if o.Reference {
		args = append(args, "--reference")
	}
	if o.Channel > 0 {
		args = append(args, "--channel", strconv.Itoa(o.Channel))
	}
	args = append(args, "--")
	args = append(args, o.WAVs...)
	return args, nil
}

// CheckNoteOptions holds validated parameters for `resomatcha-dsp capture check-note`.
type CheckNoteOptions struct {
	Instrument int
	Position   int
	Noise      float64
	Channel    int
	WAV        string
}

// Validate checks preset, position range, noise, channel, and WAV path.
func (o CheckNoteOptions) Validate() error {
	spec, ok := InstrumentMap[o.Instrument]
	if !ok {
		return fmt.Errorf("invalid instrument ID: %d", o.Instrument)
	}
	if o.Position < 1 || o.Position > spec.PositionCount {
		return fmt.Errorf("position must be between 1 and %d for %s", spec.PositionCount, spec.Label)
	}
	if err := ValidateNoise(o.Noise); err != nil {
		return err
	}
	if err := ValidateChannel(o.Channel); err != nil {
		return err
	}
	if strings.TrimSpace(o.WAV) == "" {
		return fmt.Errorf("input WAV path is required")
	}
	return nil
}

// Args validates CheckNoteOptions and builds the argument slice for `resomatcha-dsp`.
func (o CheckNoteOptions) Args() ([]string, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	args := []string{
		"capture",
		"check-note",
		"--instrument", strconv.Itoa(o.Instrument),
		"--position", strconv.Itoa(o.Position),
		"--noise", strconv.FormatFloat(o.Noise, 'g', -1, 64),
	}
	if o.Channel > 0 {
		args = append(args, "--channel", strconv.Itoa(o.Channel))
	}
	args = append(args, "--", o.WAV)
	return args, nil
}

// QualityOptions holds parameters for `resomatcha-dsp quality`.
type QualityOptions struct {
	Profile string
}

// Validate checks that Profile is non-empty.
func (o QualityOptions) Validate() error {
	if strings.TrimSpace(o.Profile) == "" {
		return fmt.Errorf("positional profile path is required")
	}
	return nil
}

// Args validates QualityOptions and builds the argument slice for `resomatcha-dsp`.
func (o QualityOptions) Args() ([]string, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return []string{"quality", o.Profile}, nil
}

// Run executes resomatcha-dsp with a timeout and captures stdout, stderr, and exit code.
func Run(ctx context.Context, bin string, timeout time.Duration, args []string) (string, string, int, error) {
	validBin, err := ValidateBinary(bin)
	if err != nil {
		return "", "", -1, err
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, validBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if errors.Is(cctx.Err(), context.DeadlineExceeded) {
		return stdout.String(), stderr.String(), -1, fmt.Errorf("%w after %s: %s", ErrTimedOut, timeout, validBin)
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return stdout.String(), stderr.String(), exitErr.ExitCode(), nil
		}
		return stdout.String(), stderr.String(), -1, fmt.Errorf("failed to execute %s: %w", validBin, err)
	}
	return stdout.String(), stderr.String(), 0, nil
}
