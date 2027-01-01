package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
)

// ChannelStats holds peak/RMS telemetry for a single channel.
type ChannelStats struct {
	Channel  int     `json:"channel"`
	PeakDBFS float64 `json:"peak_dbfs"`
	RMSDBFS  float64 `json:"rms_dbfs"`
	Clipping bool    `json:"clipping"`
}

// MultichannelStats summarizes an ALSA level-check recording.
type MultichannelStats struct {
	Frames           int            `json:"-"`
	SampleRate       int            `json:"sample_rate"`
	Channels         int            `json:"channels"`
	Bits             int            `json:"bits"`
	DurationS        float64        `json:"duration_s"`
	SuggestedChannel *int           `json:"suggested_channel"`
	PerChannel       []ChannelStats `json:"per_channel"`
}

// WavStats summarizes an uploaded WAV file for the Capture UI.
type WavStats struct {
	SampleRate     int      `json:"sample_rate"`
	Channels       int      `json:"channels"`
	Bits           int      `json:"bits"`
	DurationS      float64  `json:"duration_s"`
	PeakDBFS       *float64 `json:"peak_dbfs,omitempty"`
	EstimatedSNRDB *float64 `json:"estimated_snr_db,omitempty"`
}

const (
	MinWAVSampleRate     = 8000
	MaxWAVSampleRate     = 384000
	MinCaptureSampleRate = 44100
	MaxCaptureSampleRate = 48000
	MaxWAVChannels       = 16
	MaxWAVFileBytes      = 512 * 1024 * 1024
	MaxSNRBlocks         = 4096
)

var extensibleGUIDTail = [14]byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}

// WavConstraints defines mode-specific validation rules enforced before allocating statistics buffers.
type WavConstraints struct {
	AllowedRates             []int
	MinSeconds               int
	MaxSeconds               int
	RequireMonoIfZeroChannel bool
}

type wavHeader struct {
	fmtCode    uint16
	channels   int
	rate       int
	bits       int
	frameBytes int
	dataOffset int64
	dataSize   int64
	nFrames    int
}

func supportedWAVFormat(fmtCode uint16, bits int) bool {
	switch fmtCode {
	case 1:
		return bits == 8 || bits == 16 || bits == 24 || bits == 32
	case 3:
		return bits == 32 || bits == 64
	default:
		return false
	}
}

// openWAV parses RIFF/WAVE chunk headers sequentially without loading audio data
// into memory, leaving f positioned at the start of the data chunk.
func openWAV(path string) (*os.File, wavHeader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, wavHeader{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
		}
	}()
	fi, err := f.Stat()
	if err != nil {
		return nil, wavHeader{}, err
	}
	fileSize := fi.Size()
	if !fi.Mode().IsRegular() || fileSize < 44 || fileSize > MaxWAVFileBytes {
		return nil, wavHeader{}, fmt.Errorf("WAV file size out of bounds")
	}

	var riff [12]byte
	if _, err := io.ReadFull(f, riff[:]); err != nil {
		return nil, wavHeader{}, fmt.Errorf("WAV is empty or malformed")
	}
	if !bytes.Equal(riff[:4], []byte("RIFF")) || !bytes.Equal(riff[8:12], []byte("WAVE")) {
		return nil, wavHeader{}, fmt.Errorf("WAV is empty or malformed")
	}
	if int64(binary.LittleEndian.Uint32(riff[4:8]))+8 != fileSize {
		return nil, wavHeader{}, fmt.Errorf("RIFF size mismatch")
	}

	var h wavHeader
	hasData := false
	pos := int64(12)
	var chdr [8]byte
	var fmtBuf [64]byte
	for pos+8 <= fileSize {
		if _, err := io.ReadFull(f, chdr[:]); err != nil {
			return nil, wavHeader{}, fmt.Errorf("truncated WAV chunk")
		}
		tag := string(chdr[:4])
		size := int64(binary.LittleEndian.Uint32(chdr[4:8]))
		bodyStart := pos + 8
		bodyEnd := bodyStart + size
		pad := size & 1
		if bodyEnd+pad > fileSize {
			return nil, wavHeader{}, fmt.Errorf("truncated WAV chunk")
		}
		if tag == "fmt " {
			if size < 16 || size > 64 || h.channels != 0 {
				return nil, wavHeader{}, fmt.Errorf("invalid fmt chunk")
			}
			if _, err := io.ReadFull(f, fmtBuf[:size]); err != nil {
				return nil, wavHeader{}, fmt.Errorf("truncated WAV chunk")
			}
			if pad != 0 {
				if _, err := f.Seek(pad, io.SeekCurrent); err != nil {
					return nil, wavHeader{}, err
				}
			}
			h.fmtCode = binary.LittleEndian.Uint16(fmtBuf[0:2])
			h.channels = int(binary.LittleEndian.Uint16(fmtBuf[2:4]))
			rateU := binary.LittleEndian.Uint32(fmtBuf[4:8])
			byteRateU := binary.LittleEndian.Uint32(fmtBuf[8:12])
			align := int(binary.LittleEndian.Uint16(fmtBuf[12:14]))
			h.bits = int(binary.LittleEndian.Uint16(fmtBuf[14:16]))
			if h.fmtCode == 0xFFFE {
				if size < 40 || binary.LittleEndian.Uint16(fmtBuf[16:18]) < 22 ||
					int(binary.LittleEndian.Uint16(fmtBuf[18:20])) != h.bits ||
					!bytes.Equal(fmtBuf[26:40], extensibleGUIDTail[:]) {
					return nil, wavHeader{}, fmt.Errorf("unsupported extensible WAV")
				}
				h.fmtCode = binary.LittleEndian.Uint16(fmtBuf[24:26])
			}
			if !supportedWAVFormat(h.fmtCode, h.bits) {
				return nil, wavHeader{}, fmt.Errorf("unsupported WAV encoding")
			}
			if h.channels < 1 || h.channels > MaxWAVChannels ||
				rateU < MinWAVSampleRate || rateU > MaxWAVSampleRate ||
				align != h.channels*(h.bits/8) ||
				int64(byteRateU) != int64(align)*int64(rateU) {
				return nil, wavHeader{}, fmt.Errorf("unsupported WAV channels, sample rate, or alignment")
			}
			h.rate = int(rateU)
			h.frameBytes = align
		} else if tag == "data" {
			if hasData {
				return nil, wavHeader{}, fmt.Errorf("duplicate WAV data")
			}
			hasData = true
			h.dataOffset = bodyStart
			h.dataSize = size
			if _, err := f.Seek(size+pad, io.SeekCurrent); err != nil {
				return nil, wavHeader{}, err
			}
		} else {
			if _, err := f.Seek(size+pad, io.SeekCurrent); err != nil {
				return nil, wavHeader{}, err
			}
		}
		pos = bodyEnd + pad
	}
	if pos != fileSize || h.rate <= 0 || h.channels <= 0 || h.bits <= 0 || !hasData || h.dataSize == 0 {
		return nil, wavHeader{}, fmt.Errorf("WAV contains no audio frames")
	}
	if h.frameBytes <= 0 || h.dataSize%int64(h.frameBytes) != 0 {
		return nil, wavHeader{}, fmt.Errorf("invalid WAV frame size")
	}
	nFrames64 := h.dataSize / int64(h.frameBytes)
	if nFrames64 <= 0 || nFrames64 > math.MaxInt {
		return nil, wavHeader{}, fmt.Errorf("WAV has 0 frames")
	}
	h.nFrames = int(nFrames64)
	if _, err := f.Seek(h.dataOffset, io.SeekStart); err != nil {
		return nil, wavHeader{}, err
	}
	ok = true
	return f, h, nil
}

func readSample(pcm []byte, off int, fmtCode uint16, bits int) (float64, bool) {
	switch fmtCode {
	case 1:
		switch bits {
		case 8:
			return (float64(pcm[off]) - 128.0) / 128.0, true
		case 16:
			return float64(int16(binary.LittleEndian.Uint16(pcm[off:off+2]))) / 32768.0, true
		case 24:
			v := int32(pcm[off]) | int32(pcm[off+1])<<8 | int32(pcm[off+2])<<16
			if v&0x800000 != 0 {
				v |= ^0xFFFFFF
			}
			return float64(v) / 8388608.0, true
		case 32:
			return float64(int32(binary.LittleEndian.Uint32(pcm[off:off+4]))) / 2147483648.0, true
		}
	case 3:
		switch bits {
		case 32:
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(pcm[off : off+4]))), true
		case 64:
			return math.Float64frombits(binary.LittleEndian.Uint64(pcm[off : off+8])), true
		}
	}
	return 0, false
}

func streamBufferSize(frameBytes int) int {
	const target = 64 * 1024
	if frameBytes >= target {
		return frameBytes
	}
	return (target / frameBytes) * frameBytes
}

func roundTo(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}

// AnalyzeMultichannelWAV streams all frames of a WAV file (no decimation, bounded memory)
// to compute exact per-channel peak dBFS, RMS dBFS, and clipping flags.
func AnalyzeMultichannelWAV(path string) (MultichannelStats, error) {
	f, w, err := openWAV(path)
	if err != nil {
		return MultichannelStats{}, err
	}
	defer func() { _ = f.Close() }()
	if !supportedWAVFormat(w.fmtCode, w.bits) {
		return MultichannelStats{}, fmt.Errorf("invalid WAV sample")
	}

	bps := w.bits / 8
	frameBytes := w.frameBytes
	peaks := make([]float64, w.channels)
	sumSq := make([]float64, w.channels)
	buf := make([]byte, streamBufferSize(frameBytes))
	remaining := w.dataSize

	for remaining > 0 {
		toRead := int64(len(buf))
		if remaining < toRead {
			toRead = remaining
		}
		chunk := buf[:toRead]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return MultichannelStats{}, fmt.Errorf("truncated WAV chunk")
		}
		remaining -= toRead
		nBytes := len(chunk)

		switch {
		case w.fmtCode == 1 && w.bits == 32:
			const scale = 1.0 / 2147483648.0
			for base := 0; base < nBytes; base += frameBytes {
				for ch := 0; ch < w.channels; ch++ {
					off := base + ch*4
					v := float64(int32(binary.LittleEndian.Uint32(chunk[off:off+4]))) * scale
					av := math.Abs(v)
					if av > peaks[ch] {
						peaks[ch] = av
					}
					sumSq[ch] += v * v
				}
			}
		case w.fmtCode == 1 && w.bits == 16:
			const scale = 1.0 / 32768.0
			for base := 0; base < nBytes; base += frameBytes {
				for ch := 0; ch < w.channels; ch++ {
					off := base + ch*2
					v := float64(int16(binary.LittleEndian.Uint16(chunk[off:off+2]))) * scale
					av := math.Abs(v)
					if av > peaks[ch] {
						peaks[ch] = av
					}
					sumSq[ch] += v * v
				}
			}
		case w.fmtCode == 1 && w.bits == 24:
			const scale = 1.0 / 8388608.0
			for base := 0; base < nBytes; base += frameBytes {
				for ch := 0; ch < w.channels; ch++ {
					off := base + ch*3
					raw := int32(chunk[off]) | int32(chunk[off+1])<<8 | int32(chunk[off+2])<<16
					if raw&0x800000 != 0 {
						raw |= ^0xFFFFFF
					}
					v := float64(raw) * scale
					av := math.Abs(v)
					if av > peaks[ch] {
						peaks[ch] = av
					}
					sumSq[ch] += v * v
				}
			}
		default:
			for base := 0; base < nBytes; base += frameBytes {
				for ch := 0; ch < w.channels; ch++ {
					v, ok := readSample(chunk, base+ch*bps, w.fmtCode, w.bits)
					if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
						return MultichannelStats{}, fmt.Errorf("invalid WAV sample")
					}
					if av := math.Abs(v); av > peaks[ch] {
						peaks[ch] = av
					}
					sumSq[ch] += v * v
				}
			}
		}
	}

	perCh := make([]ChannelStats, 0, w.channels)
	var suggested *int
	bestPeak := -120.0
	for ch := 0; ch < w.channels; ch++ {
		pk := math.Max(peaks[ch], 1e-6)
		rms := math.Max(math.Sqrt(sumSq[ch]/float64(w.nFrames)), 1e-6)
		pkDB := roundTo(20.0*math.Log10(pk), 2)
		rmsDB := roundTo(20.0*math.Log10(rms), 2)
		clipping := pkDB >= -0.5
		perCh = append(perCh, ChannelStats{
			Channel:  ch + 1,
			PeakDBFS: pkDB,
			RMSDBFS:  rmsDB,
			Clipping: clipping,
		})
		if pkDB > bestPeak && pkDB > -55.0 {
			bestPeak = pkDB
			c := ch + 1
			suggested = &c
		}
	}

	return MultichannelStats{
		Frames:           w.nFrames,
		SampleRate:       w.rate,
		Channels:         w.channels,
		Bits:             w.bits,
		DurationS:        roundTo(float64(w.nFrames)/float64(w.rate), 2),
		SuggestedChannel: suggested,
		PerChannel:       perCh,
	}, nil
}

// computeSNRBlockLayout returns an overflow-safe (blockSize, blockCap) pair capped at MaxSNRBlocks.
func computeSNRBlockLayout(rate, nFrames int) (int64, int) {
	blockSize := int64(rate) / 20
	if blockSize < 1 {
		blockSize = 1
	}
	nBlocks := (int64(nFrames) + blockSize - 1) / blockSize
	if nBlocks > MaxSNRBlocks {
		blockSize = (int64(nFrames) + MaxSNRBlocks - 1) / MaxSNRBlocks
		if blockSize < 1 {
			blockSize = 1
		}
		nBlocks = (int64(nFrames) + blockSize - 1) / blockSize
	}
	if nBlocks < 1 {
		nBlocks = 1
	}
	if nBlocks > MaxSNRBlocks {
		nBlocks = MaxSNRBlocks
	}
	return blockSize, int(nBlocks)
}

func validateWavConstraints(w wavHeader, channel int, c WavConstraints) error {
	if len(c.AllowedRates) > 0 {
		ok := false
		for _, r := range c.AllowedRates {
			if w.rate == r {
				ok = true
				break
			}
		}
		if !ok {
			if len(c.AllowedRates) == 1 {
				return fmt.Errorf("WAV sample rate %d Hz is unsupported (expected %d Hz)", w.rate, c.AllowedRates[0])
			}
			return fmt.Errorf("WAV sample rate %d Hz is unsupported (expected 44100 or 48000 Hz)", w.rate)
		}
	}
	if channel < 0 || channel > w.channels {
		return fmt.Errorf("selected channel %d exceeds WAV channel count (%d)", channel, w.channels)
	}
	if c.RequireMonoIfZeroChannel && channel == 0 && w.channels != 1 {
		return fmt.Errorf("select a channel for multichannel WAV (%d channels)", w.channels)
	}
	nFrames := int64(w.nFrames)
	if c.MinSeconds > 0 {
		minFrames := int64(w.rate) * int64(c.MinSeconds)
		if nFrames < minFrames {
			return fmt.Errorf("WAV duration is too short (minimum %d seconds)", c.MinSeconds)
		}
	}
	if c.MaxSeconds > 0 {
		maxFrames := int64(w.rate) * int64(c.MaxSeconds)
		if nFrames > maxFrames {
			return fmt.Errorf("WAV duration is too long (maximum %d seconds)", c.MaxSeconds)
		}
	}
	return nil
}

// InspectWavStatsStrict validates header and mode constraints before allocating bounded
// SNR buffers, then streams all frames for exact peak dBFS and estimated SNR.
func InspectWavStatsStrict(path string, channel int, c WavConstraints) (WavStats, error) {
	f, w, err := openWAV(path)
	if err != nil {
		return WavStats{}, err
	}
	defer func() { _ = f.Close() }()

	if err := validateWavConstraints(w, channel, c); err != nil {
		return WavStats{}, err
	}

	out := WavStats{
		SampleRate: w.rate,
		Channels:   w.channels,
		Bits:       w.bits,
		DurationS:  roundTo(float64(w.nFrames)/float64(w.rate), 2),
	}

	chIdx := 0
	if channel > 0 {
		chIdx = channel - 1
	}

	bps := w.bits / 8
	chOff := chIdx * bps
	frameBytes := w.frameBytes
	blockSize, blockCap := computeSNRBlockLayout(w.rate, w.nFrames)

	var peak, acc float64
	var accN int64
	totalBlocks := 0
	nzRMS := make([]float64, 0, blockCap)
	buf := make([]byte, streamBufferSize(frameBytes))
	remaining := w.dataSize

	for remaining > 0 {
		toRead := int64(len(buf))
		if remaining < toRead {
			toRead = remaining
		}
		chunk := buf[:toRead]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return WavStats{}, fmt.Errorf("truncated WAV chunk")
		}
		remaining -= toRead
		nBytes := len(chunk)

		for base := 0; base < nBytes; base += frameBytes {
			v, ok := readSample(chunk, base+chOff, w.fmtCode, w.bits)
			if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				return WavStats{}, fmt.Errorf("invalid WAV sample")
			}
			if av := math.Abs(v); av > peak {
				peak = av
			}
			acc += v * v
			accN++
			if accN >= blockSize {
				totalBlocks++
				if acc > 0 && len(nzRMS) < MaxSNRBlocks {
					nzRMS = append(nzRMS, math.Sqrt(acc/float64(accN)))
				}
				acc = 0
				accN = 0
			}
		}
	}
	if accN > 0 {
		totalBlocks++
		if acc > 0 && len(nzRMS) < MaxSNRBlocks {
			nzRMS = append(nzRMS, math.Sqrt(acc/float64(accN)))
		}
	}

	pkDB := roundTo(20.0*math.Log10(math.Max(peak, 1e-12)), 2)
	out.PeakDBFS = &pkDB

	if totalBlocks >= 4 && len(nzRMS) > 0 {
		sort.Float64s(nzRMS)
		floor := nzRMS[int(float64(len(nzRMS))*0.1)]
		sig := nzRMS[min(len(nzRMS)-1, int(float64(len(nzRMS))*0.9))]
		if floor > 0 && sig > floor {
			snr := roundTo(20.0*math.Log10(sig/floor), 1)
			out.EstimatedSNRDB = &snr
		}
	}
	return out, nil
}

// InspectWavStats streams all frames of a WAV file for exact peak dBFS and estimated SNR,
// enforcing safe header and memory bounds.
func InspectWavStats(path string, channel int) WavStats {
	out, err := InspectWavStatsStrict(path, channel, WavConstraints{})
	if err != nil {
		return WavStats{}
	}
	return out
}

// ReadFloat32WAV reads a float32 IR WAV emitted by resomatcha-dsp ir.
func ReadFloat32WAV(path string) (int, []float64, error) {
	f, w, err := openWAV(path)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = f.Close() }()
	if w.fmtCode != 3 || w.channels != 1 || w.bits != 32 || w.dataSize%4 != 0 {
		return 0, nil, fmt.Errorf("expected mono Float32 IR")
	}
	pcm := make([]byte, w.dataSize)
	if _, err := io.ReadFull(f, pcm); err != nil {
		return 0, nil, fmt.Errorf("truncated WAV chunk")
	}
	n := len(pcm) / 4
	taps := make([]float64, n)
	for i := 0; i < n; i++ {
		taps[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(pcm[i*4 : i*4+4])))
	}
	return w.rate, taps, nil
}

// EncodeIR renders the same canonical mono IEEE float header as resomatcha-dsp ir.
// Update taps to the exact exported Float32 values for frequency analysis.
func EncodeIR(taps []float64, rate int, wet float64) ([]byte, error) {
	if len(taps) == 0 || len(taps) > 8192 || (rate != 44100 && rate != 48000) || !(wet >= 0 && wet <= 1) {
		return nil, fmt.Errorf("invalid IR parameters")
	}
	size := uint32(4 * len(taps))
	le := binary.LittleEndian
	data := make([]byte, 0, 44+size)
	data = append(data, "RIFF"...)
	data = le.AppendUint32(data, 36+size)
	data = append(data, "WAVEfmt "...)
	data = le.AppendUint32(data, 16)
	data = le.AppendUint16(data, 3)
	data = le.AppendUint16(data, 1)
	data = le.AppendUint32(data, uint32(rate))
	data = le.AppendUint32(data, uint32(rate*4))
	data = le.AppendUint16(data, 4)
	data = le.AppendUint16(data, 32)
	data = append(data, "data"...)
	data = le.AppendUint32(data, size)
	for i, x := range taps {
		// plugin.cpp pushes x before sampling the FIR and mixes against
		// that same x (zero latency), so the dry impulse is at n=0.
		if wet != 1 {
			x *= wet
			if i == 0 {
				x += 1 - wet
			}
		}
		y := float32(x)
		if math.IsNaN(float64(y)) || math.IsInf(float64(y), 0) {
			return nil, fmt.Errorf("nonfinite IR")
		}
		taps[i] = float64(y)
		data = le.AppendUint32(data, math.Float32bits(y))
	}
	return data, nil
}
