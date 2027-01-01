package capture

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/library"
)

func TestIRRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ir.wav")
	for _, wet := range []float64{0, .25, .5, .75, 1} {
		taps := []float64{-.3, .2, -.123456789}
		data, err := audio.EncodeIR(taps, 44100, wet)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		rate, read, err := audio.ReadFloat32WAV(path)
		if err != nil || rate != 44100 || !slices.Equal(read, taps) {
			t.Fatalf("round trip %v %v %v", rate, read, err)
		}
	}
	for _, v := range []float64{math.Inf(1), math.Inf(-1), math.NaN(), math.MaxFloat64} {
		if _, err := audio.EncodeIR([]float64{v}, 48000, 1); err == nil {
			t.Fatal("accepted nonfinite sample")
		}
	}
	// Exact cancellation and a notch just above the display floor.
	for _, v := range []float64{0, 1e-8, 1.1e-6} {
		taps := []float64{-1 + 2*v}
		if _, err := audio.EncodeIR(taps, 48000, .5); err != nil {
			t.Fatal(err)
		}
		want := 20 * math.Log10(math.Max(v, 1e-6))
		for _, point := range ComputeFrequencyResponse(taps, 48000, 192) {
			if math.Abs(point.DB-want) > .00051 {
				t.Fatalf("floor %v: %v", v, point)
			}
		}
	}
}

func TestInspectCancellation(t *testing.T) {
	dir := t.TempDir()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	lib := &library.Service{LibraryDir: dir, BuildDir: dir}
	for _, name := range []string{"resomatcha-dsp", "s", "t"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := RunInspectPair(ctx, lib, map[string]any{"source": "s", "target": "t"})
	if err == nil || result != nil {
		t.Fatal("canceled request succeeded")
	}
	if files, err := os.ReadDir(temp); err != nil || len(files) != 0 {
		t.Fatalf("Inspect cleanup: %v %v", files, err)
	}
}
