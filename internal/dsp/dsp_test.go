package dsp

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInstrumentsAndPickupsParsing(t *testing.T) {
	if len(Instruments) != 12 {
		t.Fatalf("expected 12 instruments, got %d", len(Instruments))
	}
	for i, inst := range Instruments {
		if inst.ID != i {
			t.Fatalf("instrument[%d].ID = %d", i, inst.ID)
		}
		gotBySlug, err := ParseInstrument(inst.Slug)
		if err != nil || gotBySlug.ID != inst.ID {
			t.Fatalf("ParseInstrument(%q) = %v, %v", inst.Slug, gotBySlug.ID, err)
		}
		gotByID, err := ParseInstrument(strconvItoa(i))
		if err != nil || gotByID.ID != inst.ID {
			t.Fatalf("ParseInstrument(%d) = %v, %v", i, gotByID.ID, err)
		}
	}
	for _, bad := range []string{"", "-1", "12", "guitar-8", "unknown"} {
		if _, err := ParseInstrument(bad); err == nil {
			t.Fatalf("ParseInstrument(%q) unexpectedly succeeded", bad)
		}
	}

	if len(Pickups) != 6 {
		t.Fatalf("expected 6 pickups, got %d", len(Pickups))
	}
	for i, p := range Pickups {
		if p.ID != i {
			t.Fatalf("pickup[%d].ID = %d", i, p.ID)
		}
		if got, err := ParsePickup(p.Slug); err != nil || got.ID != i {
			t.Fatalf("ParsePickup(%q) = %v, %v", p.Slug, got, err)
		}
		if got, err := ParsePickup(p.Label); err != nil || got.ID != i {
			t.Fatalf("ParsePickup(%q) = %v, %v", p.Label, got, err)
		}
		if got, err := ParsePickup(strconvItoa(i)); err != nil || got.ID != i {
			t.Fatalf("ParsePickup(%d) = %v, %v", i, got, err)
		}
	}
	for _, bad := range []string{"", "-1", "6", "piezo"} {
		if _, err := ParsePickup(bad); err == nil {
			t.Fatalf("ParsePickup(%q) unexpectedly succeeded", bad)
		}
	}
}

func strconvItoa(n int) string {
	return string([]byte{'0' + byte(n/10), '0' + byte(n%10)})[boolToInt(n < 10):]
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestIRArgs(t *testing.T) {
	opts := DefaultIROptions()
	opts.Source = "s.gtprofile"
	opts.Target = "t.gtprofile"
	opts.Output = "out.wav"
	opts.Algorithm = "regularized"
	opts.Weight = 75
	opts.ProfileGain = true
	opts.Confidence = true
	opts.EqualPositions = true
	opts.RegularizationFloor = -35.5
	opts.GainSafety = "trim"
	opts.MaxCorrection = 18

	args, err := opts.Args()
	if err != nil {
		t.Fatalf("Args: %v", err)
	}
	want := []string{
		"ir", "s.gtprofile", "t.gtprofile", "out.wav",
		"regularized", "48000", "1", "0.75", "1", "1", "-35.5", "trim", "18",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("got %v want %v", args, want)
	}

	// Cross-field and range rejections
	badCases := []func(*IROptions){
		func(o *IROptions) { o.Source = "" },
		func(o *IROptions) { o.Target = "" },
		func(o *IROptions) { o.Output = "" },
		func(o *IROptions) { o.Algorithm = "bogus" },
		func(o *IROptions) { o.Rate = 96000 },
		func(o *IROptions) { o.Algorithm = "reference"; o.Rate = 44100 },
		func(o *IROptions) { o.Weight = -1 },
		func(o *IROptions) { o.Weight = 100.1 },
		func(o *IROptions) { o.Weight = math.NaN() },
		func(o *IROptions) { o.MaxCorrection = 2.9 },
		func(o *IROptions) { o.MaxCorrection = 24.1 },
		func(o *IROptions) { o.RegularizationFloor = -61 },
		func(o *IROptions) { o.RegularizationFloor = -19 },
		func(o *IROptions) { o.GainSafety = "ignore" },
	}
	for i, mutate := range badCases {
		bad := DefaultIROptions()
		bad.Source, bad.Target, bad.Output = "s", "t", "o"
		mutate(&bad)
		if _, err := bad.Args(); err == nil {
			t.Fatalf("badCase[%d] unexpectedly passed", i)
		}
	}
}

func TestCaptureAndCheckNoteArgs(t *testing.T) {
	capOpts := CaptureOptions{
		Mode:       "classic",
		Output:     "out.gtprofile",
		Instrument: 10,
		Pickup:     3,
		Noise:      24,
		Channel:    5,
		WAVs:       []string{"-leading.wav"},
	}
	args, err := capOpts.Args()
	if err != nil {
		t.Fatalf("CaptureOptions.Args: %v", err)
	}
	want := []string{
		"capture", "classic", "out.gtprofile",
		"--instrument", "10", "--pickup", "3", "--noise", "24",
		"--channel", "5", "--", "-leading.wav",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("got %v want %v", args, want)
	}

	// Reference mode constraint
	refBad := CaptureOptions{Mode: "classic", Output: "o", Instrument: 1, Reference: true, WAVs: []string{"a.wav"}}
	if _, err := refBad.Args(); err == nil {
		t.Fatal("expected reference + non-standard guitar to fail")
	}

	// Guided count mismatch
	guidedBad := CaptureOptions{Mode: "guided", Output: "o", Instrument: 0, WAVs: []string{"a.wav"}}
	if _, err := guidedBad.Args(); err == nil {
		t.Fatal("expected guided with 1 wav to fail")
	}

	// Check-note valid & out-of-range
	cn := CheckNoteOptions{Instrument: 8, Position: 45, Noise: 0, Channel: 2, WAV: "take.wav"}
	cnArgs, err := cn.Args()
	if err != nil {
		t.Fatalf("CheckNoteOptions.Args: %v", err)
	}
	wantCN := []string{"capture", "check-note", "--instrument", "8", "--position", "45", "--noise", "0", "--channel", "2", "--", "take.wav"}
	if !slices.Equal(cnArgs, wantCN) {
		t.Fatalf("got %v want %v", cnArgs, wantCN)
	}
	cn.Position = 46
	if _, err := cn.Args(); err == nil {
		t.Fatal("expected position 46 out of range for bass-5")
	}
}

func TestResolveBinaryNoPathFallback(t *testing.T) {
	root := t.TempDir()
	pathDir := filepath.Join(root, "path-decoy")
	if err := os.MkdirAll(pathDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pathDir, BinaryName), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir)

	// Missing in exe-relative locations MUST fail even though resomatcha-dsp is on PATH!
	fakeExe := filepath.Join(root, "prefix", "bin", "resomatcha")
	if err := os.MkdirAll(filepath.Dir(fakeExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveBinaryFromExe(fakeExe, ""); err == nil {
		t.Fatalf("unexpectedly fell back to PATH: %s", got)
	}

	// Build-tree sibling works when libexec copy absent.
	sibling := filepath.Join(filepath.Dir(fakeExe), BinaryName)
	if err := os.WriteFile(sibling, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveBinaryFromExe(fakeExe, ""); err != nil || got != sibling {
		t.Fatalf("expected sibling %s, got %s (%v)", sibling, got, err)
	}

	// Installed libexec copy takes precedence over sibling.
	libexecBin := filepath.Join(root, "prefix", "libexec", "resomatcha", BinaryName)
	if err := os.MkdirAll(filepath.Dir(libexecBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(libexecBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveBinaryFromExe(fakeExe, ""); err != nil || got != libexecBin {
		t.Fatalf("expected libexec %s, got %s (%v)", libexecBin, got, err)
	}

	// Explicit dir checks ONLY explicit dir.
	if got, err := ResolveBinaryFromExe(fakeExe, filepath.Join(root, "empty")); err == nil {
		t.Fatalf("explicit empty dir unexpectedly resolved %s", got)
	}
}

func TestResolveBinaryRelativePathsUnicodeAndRuntimeLoss(t *testing.T) {
	root := t.TempDir()
	// Include spaces and Japanese characters in directory path.
	dspDir := filepath.Join(root, "ビルド テスト", "sub dir")
	if err := os.MkdirAll(dspDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dspBin := filepath.Join(dspDir, BinaryName)
	if err := os.WriteFile(dspBin, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Empty PATH must not break explicit or relative resolution.
	t.Setenv("PATH", "")

	// Relative "." resolution must normalize to an absolute path (never bare "resomatcha-dsp").
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dspDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	resolvedDot, err := ResolveBinary(".")
	if err != nil {
		t.Fatalf("ResolveBinary(\".\") failed: %v", err)
	}
	if !filepath.IsAbs(resolvedDot) {
		t.Fatalf("ResolveBinary(\".\") returned non-absolute path %q", resolvedDot)
	}
	wantReal, _ := filepath.EvalSymlinks(dspBin)
	gotReal, _ := filepath.EvalSymlinks(resolvedDot)
	if gotReal != wantReal {
		t.Fatalf("ResolveBinary(\".\") = %q, want %q", gotReal, wantReal)
	}

	// ValidateBinary must reject a directory path rather than treating it as a search dir.
	if _, err := ValidateBinary(dspDir); err == nil {
		t.Fatal("ValidateBinary accepted a directory path")
	}

	// ResolveConfigured with pinned executable detects runtime permission loss and removal
	// without falling back to explicitDir or PATH.
	fallbackDir := filepath.Join(root, "fallback")
	if err := os.MkdirAll(fallbackDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fallbackDir, BinaryName), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fallbackDir)

	if err := os.Chmod(dspBin, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveConfigured(resolvedDot, fallbackDir); err == nil {
		t.Fatal("ResolveConfigured unexpectedly succeeded for non-executable pinned binary")
	}
	if err := os.Remove(dspBin); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveConfigured(resolvedDot, fallbackDir); err == nil {
		t.Fatal("ResolveConfigured unexpectedly fell back after pinned binary removal")
	}
}

func TestSingleSourceMetadataAndPureCaptureSettings(t *testing.T) {
	// NoiseEnumItems must be derived directly from NoiseOptions without restricting continuous values.
	if len(NoiseEnumItems) != len(NoiseOptions) {
		t.Fatalf("NoiseEnumItems (%d) != NoiseOptions (%d)", len(NoiseEnumItems), len(NoiseOptions))
	}
	if err := ValidateNoise(22.5); err != nil {
		t.Fatalf("continuous noise 22.5 dB should remain accepted: %v", err)
	}
	for _, bad := range []float64{-1, 17.9, 36.1, math.NaN()} {
		if err := ValidateNoise(bad); err == nil {
			t.Fatalf("ValidateNoise(%v) unexpectedly passed", bad)
		}
	}

	// SampleRates enum matches SupportedSampleRates and ValidateSampleRate.
	if len(SampleRates) != len(SupportedSampleRates) {
		t.Fatalf("SampleRates (%d) != SupportedSampleRates (%d)", len(SampleRates), len(SupportedSampleRates))
	}
	for _, r := range SupportedSampleRates {
		if err := ValidateSampleRate(r); err != nil {
			t.Fatalf("SupportedSampleRates entry %d failed validation: %v", r, err)
		}
	}

	// CaptureMethodSpecs matches Methods and ParseCaptureMethod.
	for _, spec := range CaptureMethodSpecs {
		if Methods[spec.ID] != spec.Label {
			t.Fatalf("Methods[%d] = %q, want %q", spec.ID, Methods[spec.ID], spec.Label)
		}
		if id, err := ParseCaptureMethod(spec.Slug); err != nil || id != spec.ID {
			t.Fatalf("ParseCaptureMethod(%q) = %d, %v", spec.Slug, id, err)
		}
	}

	// Pure CaptureSettings validation works without dummy WAVs or output filenames.
	s := DefaultCaptureSettings()
	spec, err := s.Validate()
	if err != nil || spec.ID != DefaultInstrumentID {
		t.Fatalf("DefaultCaptureSettings.Validate() = %v, %v", spec, err)
	}
	if err := s.ValidateWAVCount(1); err != nil {
		t.Fatalf("classic 1 WAV rejected: %v", err)
	}
	if err := s.ValidateWAVCount(2); err == nil {
		t.Fatal("classic 2 WAVs unexpectedly accepted")
	}
	s.Reference = true
	s.SampleRate = 44100
	if _, err := s.Validate(); err == nil {
		t.Fatal("reference mode with 44100 Hz unexpectedly accepted")
	}
	s.SampleRate = 48000
	if _, err := s.Validate(); err != nil {
		t.Fatalf("reference mode with 48000 Hz failed: %v", err)
	}
	s.Mode = "guided"
	s.Reference = false
	s.Instrument = 11 // bass-4-drop-c-sharp (36 positions)
	if n, err := s.ExpectedWAVCount(); err != nil || n != 36 {
		t.Fatalf("guided bass-4-drop-c-sharp ExpectedWAVCount = %d, %v", n, err)
	}
}
