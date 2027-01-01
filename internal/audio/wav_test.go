package audio

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeTestWAV(t *testing.T, path string, fmtCode uint16, rate, channels, bits int, frames int, fill func(frame, ch int) float64) {
	t.Helper()
	bps := bits / 8
	frameBytes := channels * bps
	dataSize := frames * frameBytes
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	le := binary.LittleEndian
	hdr := make([]byte, 0, 44)
	hdr = append(hdr, "RIFF"...)
	hdr = le.AppendUint32(hdr, uint32(36+dataSize))
	hdr = append(hdr, "WAVEfmt "...)
	hdr = le.AppendUint32(hdr, 16)
	hdr = le.AppendUint16(hdr, fmtCode)
	hdr = le.AppendUint16(hdr, uint16(channels))
	hdr = le.AppendUint32(hdr, uint32(rate))
	hdr = le.AppendUint32(hdr, uint32(rate*frameBytes))
	hdr = le.AppendUint16(hdr, uint16(frameBytes))
	hdr = le.AppendUint16(hdr, uint16(bits))
	hdr = append(hdr, "data"...)
	hdr = le.AppendUint32(hdr, uint32(dataSize))
	if _, err := f.Write(hdr); err != nil {
		t.Fatal(err)
	}

	bufFrames := 4096
	buf := make([]byte, bufFrames*frameBytes)
	for base := 0; base < frames; base += bufFrames {
		n := bufFrames
		if base+n > frames {
			n = frames - base
		}
		out := buf[:n*frameBytes]
		for i := 0; i < n; i++ {
			for ch := 0; ch < channels; ch++ {
				v := fill(base+i, ch)
				off := i*frameBytes + ch*bps
				switch fmtCode {
				case 1:
					switch bits {
					case 8:
						s := int(math.Round(v*128.0 + 128.0))
						if s < 0 {
							s = 0
						} else if s > 255 {
							s = 255
						}
						out[off] = byte(s)
					case 16:
						s := int32(math.Round(v * 32767.0))
						if v <= -1.0 {
							s = -32768
						}
						le.PutUint16(out[off:off+2], uint16(int16(s)))
					case 24:
						s := int32(math.Round(v * 8388607.0))
						if v <= -1.0 {
							s = -8388608
						}
						out[off] = byte(s)
						out[off+1] = byte(s >> 8)
						out[off+2] = byte(s >> 16)
					case 32:
						s := int64(math.Round(v * 2147483647.0))
						if v <= -1.0 {
							s = -2147483648
						}
						le.PutUint32(out[off:off+4], uint32(int32(s)))
					}
				case 3:
					switch bits {
					case 32:
						le.PutUint32(out[off:off+4], math.Float32bits(float32(v)))
					case 64:
						le.PutUint64(out[off:off+8], math.Float64bits(v))
					}
				}
			}
		}
		if _, err := f.Write(out); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWAVFullFrameClipDetectionAllFormats(t *testing.T) {
	// 3 seconds at 48 kHz = 144,000 frames (previously decimated by step=3,
	// missing single-sample clips at frame 1, middle non-multiples, and final frame).
	const rate = 48000
	const frames = 144000
	clipPositions := []int{0, 1, 72001, frames - 1}

	formats := []struct {
		name    string
		fmtCode uint16
		bits    int
	}{
		{"pcm8", 1, 8},
		{"pcm16", 1, 16},
		{"pcm24", 1, 24},
		{"pcm32", 1, 32},
		{"float32", 3, 32},
		{"float64", 3, 64},
	}

	dir := t.TempDir()
	for _, fm := range formats {
		for _, pos := range clipPositions {
			t.Run(fm.name, func(t *testing.T) {
				p := filepath.Join(dir, fm.name+".wav")
				writeTestWAV(t, p, fm.fmtCode, rate, 2, fm.bits, frames, func(frame, ch int) float64 {
					if ch == 1 && frame == pos {
						return -1.0
					}
					if ch == 0 {
						return 0.05 * math.Sin(2*math.Pi*440*float64(frame)/rate)
					}
					return 0
				})

				st, err := AnalyzeMultichannelWAV(p)
				if err != nil {
					t.Fatalf("AnalyzeMultichannelWAV failed: %v", err)
				}
				if st.Frames != frames || st.Channels != 2 || st.Bits != fm.bits {
					t.Fatalf("unexpected header stats: %+v", st)
				}
				if st.PerChannel[0].Clipping {
					t.Fatalf("ch1 should not clip: %+v", st.PerChannel[0])
				}
				if !st.PerChannel[1].Clipping || st.PerChannel[1].PeakDBFS < -0.5 {
					t.Fatalf("missed single-sample clip at frame %d (%s): %+v", pos, fm.name, st.PerChannel[1])
				}
				if st.SuggestedChannel == nil || *st.SuggestedChannel != 2 {
					t.Fatalf("expected suggested channel 2, got %v", st.SuggestedChannel)
				}

				ws := InspectWavStats(p, 2)
				if ws.PeakDBFS == nil || *ws.PeakDBFS < -0.5 {
					t.Fatalf("InspectWavStats missed single-sample clip at frame %d (%s): %+v", pos, fm.name, ws)
				}
			})
		}
	}
}

func TestAnalyzeWAVRejectsNonFiniteFloat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nan.wav")
	writeTestWAV(t, p, 3, 48000, 1, 32, 1000, func(frame, _ int) float64 {
		if frame == 777 {
			return math.NaN()
		}
		return 0.1
	})
	if _, err := AnalyzeMultichannelWAV(p); err == nil {
		t.Fatal("expected NaN sample to be rejected")
	}
}

func TestAnalyzeWAVStreamingBoundedHeap80s8ch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 122 MiB streaming test in -short mode")
	}
	// 80s @ 48 kHz, 8 channels, 32-bit PCM = 3,840,000 frames = 122.88 MiB.
	// Place a single full-scale sample on channel 5 (HX Stomp DI channel) at the penultimate frame.
	const rate = 48000
	const channels = 8
	const frames = 80 * rate
	p := filepath.Join(t.TempDir(), "long8ch.wav")

	const frameBytes = channels * 4
	const dataSize = frames * frameBytes
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	hdr := make([]byte, 0, 44)
	hdr = append(hdr, "RIFF"...)
	hdr = le.AppendUint32(hdr, uint32(36+dataSize))
	hdr = append(hdr, "WAVEfmt "...)
	hdr = le.AppendUint32(hdr, 16)
	hdr = le.AppendUint16(hdr, 1)
	hdr = le.AppendUint16(hdr, channels)
	hdr = le.AppendUint32(hdr, rate)
	hdr = le.AppendUint32(hdr, rate*frameBytes)
	hdr = le.AppendUint16(hdr, frameBytes)
	hdr = le.AppendUint16(hdr, 32)
	hdr = append(hdr, "data"...)
	hdr = le.AppendUint32(hdr, uint32(dataSize))
	if _, err := f.Write(hdr); err != nil {
		t.Fatal(err)
	}
	zeroChunk := make([]byte, 1024*1024) // 1 MiB (multiple of 32-byte frame)
	rem := dataSize
	for rem > 0 {
		n := len(zeroChunk)
		if rem < n {
			n = rem
		}
		if rem == n {
			// Inject single full-scale clip at frame (frames-2), channel 5 (index 4).
			clipOff := n - 2*frameBytes + 4*4
			le.PutUint32(zeroChunk[clipOff:clipOff+4], uint32(int32(2147483647)))
		}
		if _, err := f.Write(zeroChunk[:n]); err != nil {
			t.Fatal(err)
		}
		rem -= n
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	st, err := AnalyzeMultichannelWAV(p)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("AnalyzeMultichannelWAV(80s 8ch) failed: %v", err)
	}
	if st.Frames != frames || !st.PerChannel[4].Clipping || st.PerChannel[0].Clipping {
		t.Fatalf("unexpected 80s 8ch stats: %+v", st)
	}
	// Streaming scan must NOT allocate anywhere near the 122.88 MiB file size.
	allocDelta := after.TotalAlloc - before.TotalAlloc
	if allocDelta > 4*1024*1024 {
		t.Fatalf("streaming WAV scan allocated too much memory: %d bytes (expected << 122 MiB)", allocDelta)
	}
}

func TestWAVValidationBoundsAndSNRBlockCap(t *testing.T) {
	dir := t.TempDir()

	// 1. Unit-test computeSNRBlockLayout for overflow safety and MaxSNRBlocks cap.
	for _, tc := range []struct {
		rate, frames int
		wantMaxCap   int
	}{
		{48000, 48000 * 80, 1600},
		{44100, 44100 * 80, 1600},
		{48000, 48000 * 3, 60},
		{48000, 48000 * 600, MaxSNRBlocks},
		{8000, 1_000_000_000, MaxSNRBlocks},
	} {
		bs, capN := computeSNRBlockLayout(tc.rate, tc.frames)
		if bs < 1 || capN < 1 || capN > tc.wantMaxCap || capN > MaxSNRBlocks {
			t.Fatalf("computeSNRBlockLayout(%d, %d) = (%d, %d), want cap <= %d", tc.rate, tc.frames, bs, capN, tc.wantMaxCap)
		}
	}

	// 2. Abnormal 1 Hz WAV with 200,000 frames must be rejected immediately with near-zero allocation.
	badRatePath := filepath.Join(dir, "rate1.wav")
	{
		const frames = 200000
		f, err := os.Create(badRatePath)
		if err != nil {
			t.Fatal(err)
		}
		le := binary.LittleEndian
		var hdr []byte
		hdr = append(hdr, "RIFF"...)
		hdr = le.AppendUint32(hdr, uint32(36+frames))
		hdr = append(hdr, "WAVEfmt "...)
		hdr = le.AppendUint32(hdr, 16)
		hdr = le.AppendUint16(hdr, 1)
		hdr = le.AppendUint16(hdr, 1)
		hdr = le.AppendUint32(hdr, 1) // 1 Hz!
		hdr = le.AppendUint32(hdr, 1) // byteRate = 1
		hdr = le.AppendUint16(hdr, 1) // align = 1
		hdr = le.AppendUint16(hdr, 8)
		hdr = append(hdr, "data"...)
		hdr = le.AppendUint32(hdr, uint32(frames))
		_, _ = f.Write(hdr)
		_, _ = f.Write(make([]byte, frames))
		_ = f.Close()
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := InspectWavStatsStrict(badRatePath, 1, WavConstraints{}); err == nil {
		t.Fatal("expected 1 Hz WAV to be rejected")
	}
	runtime.ReadMemStats(&after)
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 256*1024 {
		t.Fatalf("rejected 1 Hz WAV allocated too much memory: %d bytes", delta)
	}
	if ws := InspectWavStats(badRatePath, 1); ws.SampleRate != 0 || ws.PeakDBFS != nil {
		t.Fatalf("expected empty WavStats for 1 Hz WAV, got %+v", ws)
	}

	// 3. Mode-specific constraints: 44100/48000, Reference 48000-only, Guided 2..3s, Classic 2..80s, mono/channel check.
	w48_2s := filepath.Join(dir, "w48_2s.wav")
	writeTestWAV(t, w48_2s, 1, 48000, 1, 16, 48000*2, func(f, _ int) float64 {
		if f < 24000 {
			return 0.001
		}
		return 0.5 * math.Sin(2*math.Pi*440*float64(f)/48000)
	})
	w48_short := filepath.Join(dir, "w48_short.wav")
	writeTestWAV(t, w48_short, 1, 48000, 1, 16, 48000*2-1, func(_, _ int) float64 { return 0.1 })
	w48_3s := filepath.Join(dir, "w48_3s.wav")
	writeTestWAV(t, w48_3s, 1, 48000, 1, 16, 48000*3, func(_, _ int) float64 { return 0.1 })
	w48_3s1 := filepath.Join(dir, "w48_3s1.wav")
	writeTestWAV(t, w48_3s1, 1, 48000, 1, 16, 48000*3+1, func(_, _ int) float64 { return 0.1 })
	w44_2s := filepath.Join(dir, "w44_2s.wav")
	writeTestWAV(t, w44_2s, 1, 44100, 1, 16, 44100*2, func(_, _ int) float64 { return 0.1 })
	w96_2s := filepath.Join(dir, "w96_2s.wav")
	writeTestWAV(t, w96_2s, 1, 96000, 1, 16, 96000*2, func(_, _ int) float64 { return 0.1 })
	wStereo := filepath.Join(dir, "stereo.wav")
	writeTestWAV(t, wStereo, 1, 48000, 2, 16, 48000*2, func(_, _ int) float64 { return 0.1 })

	guidedC := WavConstraints{AllowedRates: []int{44100, 48000}, MinSeconds: 2, MaxSeconds: 3, RequireMonoIfZeroChannel: true}
	classicC := WavConstraints{AllowedRates: []int{44100, 48000}, MinSeconds: 2, MaxSeconds: 80, RequireMonoIfZeroChannel: true}
	refC := WavConstraints{AllowedRates: []int{48000}, MinSeconds: 2, MaxSeconds: 80, RequireMonoIfZeroChannel: true}

	st, err := InspectWavStatsStrict(w48_2s, 0, guidedC)
	if err != nil || st.SampleRate != 48000 || st.PeakDBFS == nil || st.EstimatedSNRDB == nil || *st.EstimatedSNRDB <= 0 {
		t.Fatalf("valid 48k 2s guided WAV failed: st=%+v err=%v", st, err)
	}
	if _, err := InspectWavStatsStrict(w48_3s, 0, guidedC); err != nil {
		t.Fatalf("3.0s boundary guided WAV should succeed: %v", err)
	}
	if _, err := InspectWavStatsStrict(w48_short, 0, guidedC); err == nil {
		t.Fatal("sub-2s WAV should be rejected")
	}
	if _, err := InspectWavStatsStrict(w48_3s1, 0, guidedC); err == nil {
		t.Fatal(">3s guided WAV should be rejected")
	}
	if _, err := InspectWavStatsStrict(w48_3s1, 0, classicC); err != nil {
		t.Fatalf("3s+1 classic WAV should succeed: %v", err)
	}
	if _, err := InspectWavStatsStrict(w44_2s, 0, classicC); err != nil {
		t.Fatalf("44.1k classic WAV should succeed: %v", err)
	}
	if _, err := InspectWavStatsStrict(w44_2s, 0, refC); err == nil {
		t.Fatal("44.1k reference WAV should be rejected")
	}
	if _, err := InspectWavStatsStrict(w96_2s, 0, classicC); err == nil {
		t.Fatal("96k capture WAV should be rejected")
	}
	if _, err := InspectWavStatsStrict(wStereo, 0, classicC); err == nil {
		t.Fatal("stereo WAV with channel=0 should be rejected")
	}
	if _, err := InspectWavStatsStrict(wStereo, 2, classicC); err != nil {
		t.Fatalf("stereo WAV with channel=2 should succeed: %v", err)
	}
	if _, err := InspectWavStatsStrict(wStereo, 3, classicC); err == nil {
		t.Fatal("channel > channels should be rejected")
	}

	// 4. Classic >80s boundary check via validateWavConstraints directly (avoiding >15 MB disk write).
	hdr80 := wavHeader{rate: 48000, channels: 1, bits: 16, nFrames: 48000 * 80}
	if err := validateWavConstraints(hdr80, 0, classicC); err != nil {
		t.Fatalf("80.0s classic WAV should pass: %v", err)
	}
	hdr80Plus := wavHeader{rate: 48000, channels: 1, bits: 16, nFrames: 48000*80 + 1}
	if err := validateWavConstraints(hdr80Plus, 0, classicC); err == nil {
		t.Fatal("80s+1 frame classic WAV should be rejected")
	}
}
