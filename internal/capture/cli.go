package capture

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/input"
	"github.com/uk63/resomatcha/internal/library"
)

// MetaDecorator adapts capture metadata maps to library.MetadataDecorator.
type MetaDecorator struct{}

func (MetaDecorator) MethodLabel(id int) string {
	if lbl, ok := Methods[id]; ok {
		return lbl
	}
	return fmt.Sprintf("Method %d", id)
}

func (MetaDecorator) InstrumentLabel(id int) string {
	if inst, ok := InstrumentMap[id]; ok {
		return inst.Label
	}
	return fmt.Sprintf("Instrument %d", id)
}

func (MetaDecorator) PickupLabel(id int) string {
	if lbl, ok := PickupMap[id]; ok {
		return lbl
	}
	return fmt.Sprintf("Pickup %d", id)
}

// CaptureParams holds parameters for WAV-based capture.
type CaptureParams struct {
	Mode       string
	Instrument int
	Pickup     int
	Role       string
	Noise      float64
	Channel    int
	Name       string
	Subdir     string
	Reference  bool
	WAVFiles   []*multipart.FileHeader
}

// CaptureResult matches POST /api/capture response.
type CaptureResult struct {
	OK         bool           `json:"ok"`
	Path       string         `json:"path"`
	Capture    map[string]any `json:"capture"`
	AudioStats map[string]any `json:"audio_stats"`
	Stdout     string         `json:"stdout"`
	Stderr     string         `json:"stderr"`
}

var (
	captureErrRe = regexp.MustCompile(`capture error (\d+)`)
	irMetricsRe  = regexp.MustCompile(`taps=(\d+)\s+junction=(-?\d+)\s+max truncation error=([+-]?[0-9.eE+-]+)\s+dB;\s+safety trim=([+-]?[0-9.eE+-]+)\s+dB`)
)

func resolveDSP(lib *library.Service) (string, error) {
	bin, err := lib.ResolveDSP()
	if err != nil {
		return "", library.NewError(500, err.Error())
	}
	return bin, nil
}

func runDSP(ctx context.Context, bin string, timeout time.Duration, args []string) (string, string, int, error) {
	stdout, stderr, rc, err := dsp.Run(ctx, bin, timeout, args)
	if err != nil {
		if errors.Is(err, dsp.ErrTimedOut) {
			return stdout, stderr, -1, library.NewError(504, err.Error())
		}
		return stdout, stderr, -1, library.NewError(500, err.Error())
	}
	return stdout, stderr, rc, nil
}

func lastJSONLine(stdout string) map[string]any {
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) == 0 {
		return map[string]any{}
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(last), &out); err != nil {
		return map[string]any{}
	}
	return out
}

// RunCaptureWAV stages uploaded WAV files and invokes resomatcha-dsp capture without unlinking destPath on failure.
func RunCaptureWAV(ctx context.Context, lib *library.Service, p CaptureParams) (*CaptureResult, error) {
	if err := dsp.ValidateRole(p.Role); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if strings.TrimSpace(p.Name) == "" {
		return nil, library.NewError(400, "Profile name is required")
	}
	settings := dsp.CaptureSettings{
		Mode:       p.Mode,
		Instrument: p.Instrument,
		Pickup:     p.Pickup,
		Noise:      p.Noise,
		Channel:    p.Channel,
		Reference:  p.Reference,
	}
	if err := settings.ValidateWAVCount(len(p.WAVFiles)); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	root, err := lib.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	dspBin, err := resolveDSP(lib)
	if err != nil {
		return nil, err
	}

	safeName := library.SanitizeFilename(p.Name, "Profile")
	if safeName == "" {
		return nil, library.NewError(400, "Invalid profile name.")
	}
	if !strings.HasSuffix(strings.ToLower(safeName), ".gtprofile") {
		safeName += ".gtprofile"
	}
	relDir := strings.TrimSpace(p.Subdir)
	if relDir == "" {
		relDir = p.Role
	}
	relOut := relDir + "/" + safeName
	destPath, err := library.SafeResolveUnder(root, relOut, library.ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}

	td, err := os.MkdirTemp("", "resomatcha-studio-cap-*")
	if err != nil {
		return nil, library.NewError(500, err.Error())
	}
	defer func() { _ = os.RemoveAll(td) }()

	staged := make([]string, 0, len(p.WAVFiles))
	var (
		hasPeak   bool
		maxPeak   float64
		snrSum    float64
		snrCount  int
		firstRate int
		totalDur  float64
	)
	wavConstraints := audio.WavConstraints{
		AllowedRates:             []int{audio.MinCaptureSampleRate, audio.MaxCaptureSampleRate},
		MinSeconds:               2,
		MaxSeconds:               80,
		RequireMonoIfZeroChannel: true,
	}
	if p.Mode == "guided" {
		wavConstraints.MaxSeconds = 3
	}
	if p.Reference {
		wavConstraints.AllowedRates = []int{audio.MaxCaptureSampleRate}
	}
	for i, up := range p.WAVFiles {
		if up.Size == 0 {
			return nil, library.NewError(400, fmt.Sprintf("Empty WAV file at index %d", i+1))
		}
		wp := filepath.Join(td, fmt.Sprintf("input_%02d.wav", i+1))
		if err := stageWAV(wp, up); err != nil {
			return nil, library.NewError(500, err.Error())
		}
		staged = append(staged, wp)
		st, werr := audio.InspectWavStatsStrict(wp, p.Channel, wavConstraints)
		if werr != nil {
			return nil, library.NewError(400, werr.Error())
		}
		if i == 0 {
			firstRate = st.SampleRate
		} else if p.Mode == "guided" && st.SampleRate != firstRate {
			return nil, library.NewError(400, "Guided WAV files must share the same sample rate")
		}
		if p.Reference {
			rateCheck := settings
			rateCheck.SampleRate = st.SampleRate
			if _, verr := rateCheck.Validate(); verr != nil {
				return nil, library.NewError(400, verr.Error())
			}
		}
		if st.PeakDBFS != nil {
			if !hasPeak || *st.PeakDBFS > maxPeak {
				maxPeak = *st.PeakDBFS
				hasPeak = true
			}
		}
		if st.EstimatedSNRDB != nil {
			snrSum += *st.EstimatedSNRDB
			snrCount++
		}
		totalDur += st.DurationS
	}

	captured := filepath.Join(td, safeName)
	capArgs, err := (dsp.CaptureOptions{
		Mode:       p.Mode,
		Output:     captured,
		Instrument: p.Instrument,
		Pickup:     p.Pickup,
		Noise:      p.Noise,
		Channel:    p.Channel,
		Reference:  p.Reference,
		WAVs:       staged,
	}).Args()
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}

	stdout, stderr, rc, rerr := runDSP(ctx, dspBin, 180*time.Second, capArgs)
	if rerr != nil {
		return nil, rerr
	}
	if rc != 0 {
		// Never unlink destPath on failure: resomatcha-dsp publishes atomically.
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		if msg == "" {
			msg = "resomatcha-dsp capture failed"
		}
		if m := captureErrRe.FindStringSubmatch(msg); m != nil {
			if code, err := strconv.Atoi(m[1]); err == nil {
				if desc, ok := CaptureErrors[code]; ok {
					msg = fmt.Sprintf("%s (%s)", msg, desc)
				}
			}
		}
		return nil, library.NewError(400, msg, map[string]any{"stderr": stderr, "stdout": stdout})
	}

	if err := library.PublishCapture(captured, destPath); err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, library.NewError(500, err.Error())
	}
	relSaved, err := filepath.Rel(rootReal, destPath)
	if err != nil {
		return nil, library.NewError(500, err.Error())
	}

	var peakPtr any
	if hasPeak {
		peakPtr = maxPeak
	}
	var snrPtr any
	if snrCount > 0 {
		snrPtr = math.Round((snrSum/float64(snrCount))*10) / 10
	}
	var ratePtr any
	if firstRate > 0 {
		ratePtr = firstRate
	}
	return &CaptureResult{
		OK:      true,
		Path:    filepath.ToSlash(relSaved),
		Capture: lastJSONLine(stdout),
		AudioStats: map[string]any{
			"peak_dbfs":        peakPtr,
			"estimated_snr_db": snrPtr,
			"sample_rate":      ratePtr,
			"total_duration_s": math.Round(totalDur*100) / 100,
			"files_count":      len(staged),
		},
		Stdout: strings.TrimSpace(stdout),
		Stderr: strings.TrimSpace(stderr),
	}, nil
}

// RunCheckNote invokes `resomatcha-dsp capture check-note` for a single guided capture WAV.
// dspBin must be an explicit executable path resolved via library.Service.ResolveDSP or dsp.ResolveBinary.
func RunCheckNote(ctx context.Context, dspBin string, inst, pos int, noise float64, channel int, wavPath string) (map[string]any, error) {
	validBin, err := dsp.ValidateBinary(dspBin)
	if err != nil {
		return nil, library.NewError(500, err.Error())
	}
	args, err := (dsp.CheckNoteOptions{
		Instrument: inst,
		Position:   pos,
		Noise:      noise,
		Channel:    channel,
		WAV:        wavPath,
	}).Args()
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	stdout, stderr, rc, err := runDSP(ctx, validBin, 30*time.Second, args)
	if err != nil {
		return nil, err
	}
	if rc != 0 {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = strings.TrimSpace(stdout)
		}
		return nil, library.NewError(500, fmt.Sprintf("resomatcha-dsp capture check-note failed: %s", msg))
	}
	take := lastJSONLine(stdout)
	if len(take) == 0 {
		return nil, library.NewError(500, "resomatcha-dsp capture check-note returned empty output")
	}
	errCode := 5
	if v, ok := take["error"].(float64); ok {
		errCode = int(v)
	}
	if desc, ok := CaptureErrors[errCode]; ok {
		take["error_label"] = desc
	} else {
		take["error_label"] = fmt.Sprintf("Error %d", errCode)
	}
	if dm, ok := take["detected_midi"].(float64); ok && int(dm) >= 0 {
		take["detected_note"] = MIDIToNote(int(dm))
	} else {
		take["detected_note"] = nil
	}
	if em, ok := take["expected_midi"].(float64); ok {
		take["expected_note"] = MIDIToNote(int(em))
	}
	return take, nil
}

// RunQuality executes `resomatcha-dsp quality` on a positional profile and parses CSV diagnostics.
// dspBin must be an explicit executable path resolved via library.Service.ResolveDSP or dsp.ResolveBinary.
func RunQuality(ctx context.Context, dspBin, profilePath string) map[string]any {
	validBin, err := dsp.ValidateBinary(dspBin)
	if err != nil {
		return nil
	}
	args, err := (dsp.QualityOptions{Profile: profilePath}).Args()
	if err != nil {
		return nil
	}
	stdout, _, rc, err := runDSP(ctx, validBin, 30*time.Second, args)
	if err != nil || rc != 0 {
		return nil
	}
	r := csv.NewReader(strings.NewReader(stdout))
	header, err := r.Read()
	if err != nil || len(header) == 0 {
		return nil
	}
	idxMap := make(map[string]int, len(header))
	for i, h := range header {
		idxMap[h] = i
	}
	get := func(row []string, key string) string {
		i, ok := idxMap[key]
		if !ok || i >= len(row) {
			return ""
		}
		return row[i]
	}

	positions := make([]map[string]any, 0)
	recommended := 0
	covSum := 0.0
	minCov := 1e9
	totalObs := 0
	for {
		row, rerr := r.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil
		}
		pos, _ := strconv.Atoi(get(row, "position"))
		strNum, _ := strconv.Atoi(get(row, "string"))
		fret, _ := strconv.Atoi(get(row, "fret"))
		midi, _ := strconv.Atoi(get(row, "midi"))
		obs, _ := strconv.Atoi(get(row, "observations"))
		repCov, _ := strconv.ParseFloat(get(row, "repeat_coverage"), 64)
		measCov, _ := strconv.ParseFloat(get(row, "measured_coverage_100_8000"), 64)
		rec := get(row, "recommended") == "1"
		if rec {
			recommended = pos
		}
		var relSpread any
		if rs := get(row, "relative_spread"); rs != "" {
			if v, verr := strconv.ParseFloat(rs, 64); verr == nil {
				relSpread = math.Round(v*10000) / 10000
			}
		}
		covSum += measCov
		if measCov < minCov {
			minCov = measCov
		}
		totalObs += obs
		positions = append(positions, map[string]any{
			"position":                   pos,
			"string":                     strNum,
			"fret":                       fret,
			"midi":                       midi,
			"note":                       MIDIToNote(midi),
			"observations":               obs,
			"repeat_coverage":            math.Round(repCov*10000) / 10000,
			"relative_spread":            relSpread,
			"recommended":                rec,
			"measured_coverage_100_8000": math.Round(measCov*10000) / 10000,
		})
	}
	if len(positions) == 0 {
		return nil
	}
	return map[string]any{
		"recommended_position":  recommended,
		"avg_coverage_100_8000": math.Round((covSum/float64(len(positions)))*10000) / 10000,
		"min_coverage_100_8000": math.Round(minCov*10000) / 10000,
		"total_observations":    totalObs,
		"positions":             positions,
	}
}

func irFilename(source, target, algorithm string, rate int) string {
	stem := func(path, fallback string) string {
		base := filepath.Base(path)
		ext := filepath.Ext(base)
		if strings.EqualFold(ext, ".gtprofile") || strings.EqualFold(ext, ".txt") {
			base = strings.TrimSuffix(base, ext)
		}
		if name := library.SanitizeFilename(base, fallback); name != "" {
			return name
		}
		return fallback
	}
	label := "48k"
	if rate == 44100 {
		label = "44k1"
	}
	return fmt.Sprintf("%s_to_%s_%s_%s.wav", stem(source, "Source"), stem(target, "Target"), strings.ToUpper(algorithm[:1])+algorithm[1:], label)
}

// RunInspectPair runs `resomatcha-dsp ir` and computes the Goertzel frequency response + optional quality metrics.
func RunInspectPair(ctx context.Context, lib *library.Service, params map[string]any) (map[string]any, error) {
	sourceRel, err := input.ParseJSONString(params, "source", "", false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if sourceRel == "" {
		return nil, library.NewError(400, "source profile is required")
	}
	targetRel, err := input.ParseJSONString(params, "target", "", false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if targetRel == "" {
		return nil, library.NewError(400, "target profile is required")
	}

	rawMixMode, err := input.ParseJSONString(params, "mix_mode", dsp.DefaultMixMode, false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	mixMode, err := dsp.ParseMixMode(rawMixMode)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	weight, err := input.ParseJSONFloat(params, "weight", dsp.DefaultWeight)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if err := dsp.ValidateWeight(weight); err != nil {
		return nil, library.NewError(400, err.Error())
	}

	irOpts := dsp.DefaultIROptions()
	if irOpts.Algorithm, err = input.ParseJSONString(params, "algorithm", irOpts.Algorithm, false); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.Rate, err = input.ParseJSONInt(params, "rate", irOpts.Rate); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.ProfileGain, err = input.ParseJSONBool(params, "profile_gain", irOpts.ProfileGain); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.Confidence, err = input.ParseJSONBool(params, "confidence", irOpts.Confidence); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.EqualPositions, err = input.ParseJSONBool(params, "equal_positions", irOpts.EqualPositions); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.RegularizationFloor, err = input.ParseJSONFloat(params, "regularization_floor", irOpts.RegularizationFloor); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.GainSafety, err = input.ParseJSONString(params, "gain_safety", irOpts.GainSafety, false); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if irOpts.MaxCorrection, err = input.ParseJSONFloat(params, "max_correction", irOpts.MaxCorrection); err != nil {
		return nil, library.NewError(400, err.Error())
	}

	// In Blend mode, generate the full wet IR (Spectral Morph weight=100) and apply linear dry/wet mix on export.
	// In Spectral Morph mode, pass Weight directly into C++ DSP and export wet-only (blendMix=1).
	dspWeight := dsp.DefaultWeight
	blendMix := weight / 100.0
	if mixMode == "spectral_morph" {
		dspWeight = weight
		blendMix = 1.0
	}
	irOpts.Weight = dspWeight

	// Validate all IR parameters before touching filesystem or launching resomatcha-dsp.
	preCheck := irOpts
	preCheck.Source = sourceRel
	preCheck.Target = targetRel
	preCheck.Output = "ir.wav"
	if err := preCheck.Validate(); err != nil {
		return nil, library.NewError(400, err.Error())
	}

	root, err := lib.EnsureLibraryDir()
	if err != nil {
		return nil, library.NewError(500, "Cannot access profile library")
	}
	dspBin, err := resolveDSP(lib)
	if err != nil {
		return nil, library.NewError(500, "resomatcha-dsp binary not found")
	}

	resolve := func(rel, role string) (string, error) {
		path, err := library.SafeResolveUnder(root, rel, library.ResolveOptions{MustExist: true, ExpectFile: true})
		if err == nil {
			return path, nil
		}
		status := 500
		var failure *library.Error
		if errors.As(err, &failure) {
			status = failure.Status
		}
		return "", library.NewError(status, "Cannot access "+role+" profile")
	}
	sourcePath, err := resolve(sourceRel, "Source")
	if err != nil {
		return nil, err
	}
	targetPath, err := resolve(targetRel, "Target")
	if err != nil {
		return nil, err
	}

	td, err := os.MkdirTemp("", "resomatcha-studio-ir-*")
	if err != nil {
		return nil, library.NewError(500, "Cannot create Inspect workspace")
	}
	defer func() { _ = os.RemoveAll(td) }()
	irWav := filepath.Join(td, "ir.wav")

	irOpts.Source = sourcePath
	irOpts.Target = targetPath
	irOpts.Output = irWav
	irArgs, err := irOpts.Args()
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	algorithm, _ := dsp.ParseAlgorithm(irOpts.Algorithm)
	safety, _ := dsp.ParseGainSafety(irOpts.GainSafety)

	stdout, stderr, rc, rerr := runDSP(ctx, dspBin, 60*time.Second, irArgs)
	if rerr != nil {
		var failure *library.Error
		if errors.As(rerr, &failure) && failure.Status == 504 {
			return nil, library.NewError(504, "IR generation timed out")
		}
		return nil, library.NewError(500, "Cannot run resomatcha-dsp")
	}

	rejected := false
	var rejectReason any
	if rc != 0 {
		stderrTxt := strings.NewReplacer(sourcePath, "Source", targetPath, "Target", td, "Inspect").Replace(strings.TrimSpace(stderr))
		if stderrTxt == "" {
			stderrTxt = "resomatcha-dsp ir failed"
		}
		low := strings.ToLower(stderrTxt)
		if safety == "reject" && (strings.Contains(low, "gain") || strings.Contains(low, "safety") || strings.Contains(low, "l1") || strings.Contains(low, "trim")) {
			rejected = true
			rejectReason = stderrTxt
		} else {
			return nil, library.NewError(400, stderrTxt)
		}
	}

	var (
		irMetrics map[string]any
		export    map[string]any
		curve     = []ResponsePoint{}
	)
	if !rejected {
		wavRate, taps, werr := audio.ReadFloat32WAV(irWav)
		if werr != nil || wavRate != irOpts.Rate {
			return nil, library.NewError(500, "Invalid IR WAV")
		}
		var l1, peak float64
		for _, x := range taps {
			ax := math.Abs(x)
			l1 += ax
			if ax > peak {
				peak = ax
			}
		}
		// Keep telemetry on the safety-checked wet IR, before Blend.
		wav, err := audio.EncodeIR(taps, wavRate, blendMix)
		if err != nil {
			return nil, library.NewError(500, "Invalid IR samples")
		}
		export = map[string]any{
			"filename":   irFilename(sourceRel, targetRel, algorithm, irOpts.Rate),
			"mime_type":  "audio/wav",
			"wav_base64": wav, // encoding/json encodes []byte as Base64.
		}
		curve = ComputeFrequencyResponse(taps, wavRate, 192)
		tapsCount := len(taps)
		junction := -1
		var maxTrunc any
		safetyTrim := 0.0
		if m := irMetricsRe.FindStringSubmatch(strings.TrimSpace(stdout)); m != nil {
			if reported, err := strconv.Atoi(m[1]); err != nil || reported != tapsCount {
				return nil, library.NewError(500, "IR tap count mismatch")
			}
			junction, _ = strconv.Atoi(m[2])
			if v, err := strconv.ParseFloat(m[3], 64); err == nil {
				maxTrunc = v
			}
			if v, err := strconv.ParseFloat(m[4], 64); err == nil {
				safetyTrim = v
			}
		}
		irMetrics = map[string]any{
			"taps":                        tapsCount,
			"junction":                    junction,
			"max_truncation_error_db":     maxTrunc,
			"safety_trim_db":              safetyTrim,
			"l1_norm":                     math.Round(l1*1e6) / 1e6,
			"peak_tap":                    math.Round(peak*1e6) / 1e6,
			"sample_rate":                 wavRate,
			"gain_safety_policy":          safety,
			"gain_safety_rejected":        false,
			"effective_max_correction_db": irOpts.MaxCorrection,
			"max_correction_note":         nil,
		}
	} else {
		irMetrics = map[string]any{
			"gain_safety_policy":          safety,
			"gain_safety_rejected":        true,
			"reject_reason":               rejectReason,
			"effective_max_correction_db": irOpts.MaxCorrection,
		}
	}

	result := map[string]any{
		"ok":     true,
		"source": sourceRel,
		"target": targetRel,
		"settings": map[string]any{
			"algorithm":            algorithm,
			"rate":                 irOpts.Rate,
			"profile_gain":         irOpts.ProfileGain,
			"mix_mode":             mixMode,
			"weight":               weight,
			"max_correction":       irOpts.MaxCorrection,
			"confidence":           irOpts.Confidence,
			"equal_positions":      irOpts.EqualPositions,
			"regularization_floor": irOpts.RegularizationFloor,
			"gain_safety":          safety,
		},
		"ir":    irMetrics,
		"curve": curve,
		"quality": map[string]any{
			"source": RunQuality(ctx, dspBin, sourcePath),
			"target": RunQuality(ctx, dspBin, targetPath),
		},
	}
	if export != nil {
		result["export"] = export
	}
	return result, nil
}

func stageWAV(path string, up *multipart.FileHeader) error {
	src, err := up.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dest, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(dest, src)
	closeErr := dest.Close()
	if err != nil {
		return err
	}
	if n != up.Size {
		return io.ErrUnexpectedEOF
	}
	return closeErr
}
