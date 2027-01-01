package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	MaxProfileBytes      = 64 * 1024 * 1024
	MaxLibraryBytes      = 128 * 1024 * 1024
	MaxLegacyBytes       = 2_000_000
	MaxGTP3Bytes         = 24 * 1024 * 1024
	MaxTokenBytes        = 256
	MaxMetadataLineBytes = 256
	MaxMembers           = 4096
	MaxObservations      = 1_000_000
	MaxVariance          = 1e30
	MaxMagnitude         = 1e12
	MaxVolume            = 1e6
	PositionalSlots      = 36
	guitarStartHz        = 83.0
	bassStartHz          = 42.0
)

var (
	instStartHz = [...]float64{83, 65, 65, 50, 50, 30, 30, 20, 20, 30, 65, 20}
	openMIDI6   = [6]int{40, 45, 50, 55, 59, 64}
)

func isStrictDigits(s string) bool {
	if len(s) == 0 || len(s) > MaxTokenBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isStrictDecimal(s string) bool {
	n := len(s)
	if n == 0 || n > MaxTokenBytes {
		return false
	}
	i := 0
	if i < n && (s[i] == '+' || s[i] == '-') {
		i++
	}
	hasInt, hasFrac := false, false
	for i < n && s[i] >= '0' && s[i] <= '9' {
		hasInt = true
		i++
	}
	if i < n && s[i] == '.' {
		i++
		for i < n && s[i] >= '0' && s[i] <= '9' {
			hasFrac = true
			i++
		}
	}
	if !hasInt && !hasFrac {
		return false
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < n && (s[i] == '+' || s[i] == '-') {
			i++
		}
		hasExp := false
		for i < n && s[i] >= '0' && s[i] <= '9' {
			hasExp = true
			i++
		}
		if !hasExp {
			return false
		}
	}
	return i == n
}

func hasNonZeroSignificand(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 'e' || s[i] == 'E' {
			break
		}
		if s[i] >= '1' && s[i] <= '9' {
			return true
		}
	}
	return false
}

func parseDecimal(s string) (float64, error) {
	if !isStrictDecimal(s) {
		return 0, errors.New("bad numeric token")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("bad numeric token")
	}
	// Reject non-zero values that underflow to 0.0, matching C++ std::from_chars.
	if v == 0 && hasNonZeroSignificand(s) {
		return 0, errors.New("bad numeric token")
	}
	return v, nil
}

func parseUintToken(s string) (int, error) {
	if !isStrictDigits(s) {
		return 0, errors.New("bad integer token")
	}
	return strconv.Atoi(s)
}

// CaptureMetadata represents the optional GTM1 header envelope.
type CaptureMetadata struct {
	Method     int     `json:"method"`
	Instrument int     `json:"instrument"`
	Pickup     int     `json:"pickup"`
	Rate       float64 `json:"rate"`
	Noise      float64 `json:"noise"`
}

func (m *CaptureMetadata) Equal(other *CaptureMetadata) bool {
	if m == nil && other == nil {
		return true
	}
	if m == nil || other == nil {
		return false
	}
	return m.Method == other.Method &&
		m.Instrument == other.Instrument &&
		m.Pickup == other.Pickup &&
		m.Rate == other.Rate &&
		m.Noise == other.Noise
}

// Slot holds one positional profile inside GTP3 or GTP4.
type Slot struct {
	Info *ProfileInfo
	Mag  []float64
}

// ProfileInfo mirrors the JSON metadata returned by resomatcha library inspect.
type ProfileInfo struct {
	Format          string           `json:"format"`
	Start           float64          `json:"start"`
	Step            float64          `json:"step"`
	Volume          float64          `json:"volume"`
	Bins            int              `json:"bins"`
	Observations    int              `json:"observations,omitempty"`
	Positions       int              `json:"positions,omitempty"`
	CaptureMetadata *CaptureMetadata `json:"capture_metadata,omitempty"`

	Hits  []int     `json:"-"`
	M2    []float64 `json:"-"`
	Slots []Slot    `json:"-"`
}

func (p *ProfileInfo) CloneSummary() *ProfileInfo {
	cp := &ProfileInfo{
		Format:       p.Format,
		Start:        p.Start,
		Step:         p.Step,
		Volume:       p.Volume,
		Bins:         p.Bins,
		Observations: p.Observations,
		Positions:    p.Positions,
	}
	if p.CaptureMetadata != nil {
		m := *p.CaptureMetadata
		cp.CaptureMetadata = &m
	}
	return cp
}

// SHA256Hex returns the lowercase hex SHA-256 digest of b.
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c == 0 || c >= 0x80 {
			return false
		}
	}
	return true
}

// Parse parses GTM1 envelope + GTP1-4 or plaintext XT guitar/bass profiles.
// Studio, Go CLI, and C++ DSP enforce identical ASCII token and numeric rules.
func Parse(b []byte) (*ProfileInfo, []float64, error) {
	trimmed := bytes.TrimLeft(b, " \t\r\n\v\f")
	if bytes.HasPrefix(trimmed, []byte("GTM1 ")) || bytes.HasPrefix(trimmed, []byte("GTM1\t")) {
		nl := bytes.IndexByte(trimmed, '\n')
		if nl < 0 {
			return nil, nil, errors.New("invalid metadata header")
		}
		header := trimmed[:nl]
		if len(header) > 0 && header[len(header)-1] == '\r' {
			header = header[:len(header)-1]
		}
		if len(header) > MaxMetadataLineBytes {
			return nil, nil, errors.New("invalid metadata header")
		}
		body := trimmed[nl+1:]
		if !isASCII(header) {
			return nil, nil, errors.New("invalid metadata header encoding")
		}
		tokens := strings.Fields(string(header))
		if len(tokens) != 6 {
			return nil, nil, errors.New("invalid metadata fields")
		}
		method, err1 := parseUintToken(tokens[1])
		inst, err2 := parseUintToken(tokens[2])
		pickup, err3 := parseUintToken(tokens[3])
		rate, err4 := parseDecimal(tokens[4])
		noise, err5 := parseDecimal(tokens[5])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
			return nil, nil, errors.New("invalid metadata fields")
		}
		validMethod := method == 1 || method == 2
		validInst := inst >= 0 && inst < len(instStartHz)
		validPickup := pickup >= 0 && pickup <= 5
		validRate := rate >= 44100 && rate <= 48000
		validNoise := noise == 0 || (noise >= 18 && noise <= 36)
		validRef := method == 1 || (inst == 0 && noise == 0 && rate == 48000)
		if !validMethod || !validInst || !validPickup || !validRate || !validNoise || !validRef {
			return nil, nil, errors.New("invalid capture metadata")
		}
		if len(trimmed) > MaxProfileBytes {
			return nil, nil, errors.New("oversized profile")
		}
		firstTok := firstToken(body)
		if firstTok != "GTP1" && firstTok != "GTP2" && firstTok != "GTP3" && firstTok != "GTP4" {
			return nil, nil, errors.New("metadata requires native profile")
		}
		if (firstTok == "GTP1" || firstTok == "GTP2") && len(trimmed) > MaxLegacyBytes {
			return nil, nil, errors.New("oversized aggregate profile")
		}
		if firstTok == "GTP3" && len(trimmed) > MaxGTP3Bytes {
			return nil, nil, errors.New("oversized GTP3")
		}
		info, mag, err := parseBody(body)
		if err != nil {
			return nil, nil, err
		}
		if info.Start != instStartHz[inst] || info.Step != 1 || (method == 1) != (info.Observations > 0) || (info.Positions > 0 && inst != 0) {
			return nil, nil, errors.New("metadata/profile mismatch")
		}
		info.CaptureMetadata = &CaptureMetadata{
			Method:     method,
			Instrument: inst,
			Pickup:     pickup,
			Rate:       rate,
			Noise:      noise,
		}
		return info, mag, nil
	}
	return parseBody(b)
}

func firstToken(b []byte) string {
	b = bytes.TrimLeft(b, " \t\r\n\v\f")
	if len(b) == 0 {
		return ""
	}
	end := bytes.IndexAny(b, " \t\r\n\v\f")
	if end < 0 {
		return string(b)
	}
	return string(b[:end])
}

func parseBody(b []byte) (*ProfileInfo, []float64, error) {
	if len(b) > MaxProfileBytes {
		return nil, nil, errors.New("oversized profile")
	}
	if !isASCII(b) {
		return nil, nil, errors.New("profile is not ASCII")
	}
	// Bound the field count and token length before allocating token slices.
	maxFields := 1 + 4 + 3*24000
	switch firstToken(b) {
	case "GTP3":
		if len(b) > MaxGTP3Bytes {
			return nil, nil, errors.New("oversized GTP3")
		}
		maxFields = 2 + PositionalSlots*(5+23918)
	case "GTP4":
		maxFields = 2 + PositionalSlots*(6+3*23918)
	default:
		if len(b) > MaxLegacyBytes {
			return nil, nil, errors.New("oversized legacy profile")
		}
	}
	for tok := range bytes.FieldsSeq(b) {
		if len(tok) > MaxTokenBytes {
			return nil, nil, errors.New("oversized token")
		}
		maxFields--
		if maxFields < 0 {
			return nil, nil, errors.New("too many profile fields")
		}
	}
	tokens := strings.Fields(string(b))
	if len(tokens) == 0 {
		return nil, nil, errors.New("empty profile")
	}
	kind := tokens[0]
	if kind == "GTP3" || kind == "GTP4" {
		rich := kind == "GTP4"
		if len(tokens) < 2 || tokens[1] != "36" {
			return nil, nil, errors.New("invalid GTP3 header")
		}
		slots := make([]Slot, 0, PositionalSlots)
		offset := 2
		for i := 0; i < PositionalSlots; i++ {
			midi := openMIDI6[i/6] + i%6
			if offset+5 > len(tokens) ||
				tokens[offset] != "NOTE" ||
				tokens[offset+1] != strconv.Itoa(i+1) ||
				tokens[offset+2] != strconv.Itoa(midi) {
				return nil, nil, errors.New("invalid GTP3 position")
			}
			vol, err := parseDecimal(tokens[offset+3])
			if err != nil {
				return nil, nil, errors.New("invalid GTP3 volume")
			}
			bins, err := parseUintToken(tokens[offset+4])
			if err != nil {
				return nil, nil, errors.New("invalid GTP3 count")
			}
			offset += 5
			obs := 1
			if rich {
				if offset >= len(tokens) {
					return nil, nil, errors.New("invalid slot observation count")
				}
				obs, err = parseUintToken(tokens[offset])
				if err != nil {
					return nil, nil, errors.New("invalid slot observation count")
				}
				offset++
			}
			if obs < 1 || obs > MaxObservations {
				return nil, nil, errors.New("invalid slot observations")
			}
			width := 1
			if rich {
				width = 3
			}
			if bins < 918 || bins > 23918 || vol <= 0 || vol > MaxVolume || offset+bins*width > len(tokens) {
				return nil, nil, errors.New("invalid GTP3 dimensions")
			}
			mag := make([]float64, bins)
			hits := make([]int, bins)
			m2 := make([]float64, bins)
			anyPos := false
			for j := 0; j < bins; j++ {
				v, verr := parseDecimal(tokens[offset+j*width])
				if verr != nil || v < 0 || v > MaxMagnitude {
					return nil, nil, errors.New("invalid GTP3 magnitude")
				}
				mag[j] = v
				if v > 0 {
					anyPos = true
				}
				if rich {
					c, cerr := parseUintToken(tokens[offset+j*width+1])
					w, werr := parseDecimal(tokens[offset+j*width+2])
					if cerr != nil || werr != nil {
						return nil, nil, errors.New("invalid slot statistics")
					}
					if c < 0 || c > obs || w < 0 || w > MaxVariance || (c <= 1 && w != 0) || (c == 0 && v != 0) {
						return nil, nil, errors.New("invalid slot statistics")
					}
					hits[j] = c
					m2[j] = w
				} else {
					hits[j] = 1
					m2[j] = 0
				}
			}
			offset += bins * width
			if !anyPos {
				return nil, nil, errors.New("invalid GTP3 magnitude")
			}
			slots = append(slots, Slot{
				Info: &ProfileInfo{
					Format:       "GTP2",
					Start:        guitarStartHz,
					Step:         1.0,
					Volume:       vol,
					Bins:         bins,
					Observations: obs,
					Hits:         hits,
					M2:           m2,
				},
				Mag: mag,
			})
		}
		if offset != len(tokens) {
			return nil, nil, errors.New("unexpected GTP3 data")
		}
		mergedInfo, mergedMag, err := MergeProfiles(slots)
		if err != nil {
			return nil, nil, err
		}
		mergedInfo.Format = kind
		mergedInfo.Positions = PositionalSlots
		mergedInfo.Slots = slots
		return mergedInfo, mergedMag, nil
	}

	rich := kind == "GTP2"
	native := kind == "GTP1" || kind == "GTP2"
	n := tokens
	if native {
		n = tokens[1:]
	}

	var (
		start, step, vol float64
		obs              int
		mag              []float64
		hits             []int
		m2               []float64
		err              error
	)
	if rich {
		if len(n) < 16 || (len(n)-4)%3 != 0 {
			return nil, nil, errors.New("bad GTP2 length")
		}
		start, err = parseDecimal(n[0])
		if err != nil {
			return nil, nil, errors.New("invalid GTP2 start")
		}
		step, err = parseDecimal(n[1])
		if err != nil {
			return nil, nil, errors.New("invalid GTP2 step")
		}
		vol, err = parseDecimal(n[2])
		if err != nil {
			return nil, nil, errors.New("invalid GTP2 volume")
		}
		obs, err = parseUintToken(n[3])
		if err != nil || obs < 1 || obs > MaxObservations {
			return nil, nil, errors.New("invalid GTP2 statistics")
		}
		bins := (len(n) - 4) / 3
		mag = make([]float64, bins)
		hits = make([]int, bins)
		m2 = make([]float64, bins)
		for j := 0; j < bins; j++ {
			a, errA := parseDecimal(n[4+j*3])
			c, errC := parseUintToken(n[4+j*3+1])
			w, errW := parseDecimal(n[4+j*3+2])
			if errA != nil || errC != nil || errW != nil {
				return nil, nil, errors.New("invalid GTP2 statistics")
			}
			if c < 0 || c > obs || w < 0 || w > MaxVariance || (c <= 1 && w != 0) || (c == 0 && a != 0) {
				return nil, nil, errors.New("invalid GTP2 statistics")
			}
			mag[j] = a
			hits[j] = c
			m2[j] = w
		}
	} else if native {
		if len(n) < 7 {
			return nil, nil, errors.New("short GTP1")
		}
		start, err = parseDecimal(n[0])
		if err != nil {
			return nil, nil, errors.New("invalid GTP1 start")
		}
		step, err = parseDecimal(n[1])
		if err != nil {
			return nil, nil, errors.New("invalid GTP1 step")
		}
		vol, err = parseDecimal(n[2])
		if err != nil {
			return nil, nil, errors.New("invalid GTP1 volume")
		}
		bins := len(n) - 3
		mag = make([]float64, bins)
		for j := 0; j < bins; j++ {
			v, verr := parseDecimal(n[3+j])
			if verr != nil {
				return nil, nil, errors.New("invalid GTP1 magnitude")
			}
			mag[j] = v
		}
	} else {
		if len(n) < 5 {
			return nil, nil, errors.New("short XT profile")
		}
		start, step = guitarStartHz, 1.0
		vol, err = parseDecimal(n[0])
		if err != nil {
			return nil, nil, errors.New("invalid XT volume")
		}
		bins := len(n) - 1
		mag = make([]float64, bins)
		for j := 0; j < bins; j++ {
			v, verr := parseDecimal(n[1+j])
			if verr != nil {
				return nil, nil, errors.New("invalid XT magnitude")
			}
			mag[j] = v
		}
		switch len(mag) {
		case 23957, 23959:
			start = bassStartHz
		case 23916, 23918:
		default:
			return nil, nil, fmt.Errorf("unsupported XT profile length: %d bins", len(mag))
		}
	}

	anyPos := false
	for _, v := range mag {
		if v < 0 || v > MaxMagnitude || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, nil, errors.New("invalid axis, volume or magnitude")
		}
		if v > 0 {
			anyPos = true
		}
	}
	if len(mag) < 4 || len(mag) > 24000 ||
		start < 0 || start > 1000 ||
		step <= 0 || step > 100 ||
		start+step*float64(len(mag)-1) > 24001 ||
		vol <= 0 || vol > MaxVolume ||
		!anyPos {
		return nil, nil, errors.New("invalid axis, volume or magnitude")
	}

	format := "XT-Guitar-plain"
	if rich {
		format = "GTP2"
	} else if native {
		format = "GTP1"
	} else if start == bassStartHz {
		format = "XT-Bass-plain"
	}
	info := &ProfileInfo{
		Format:       format,
		Start:        start,
		Step:         step,
		Volume:       vol,
		Bins:         len(mag),
		Observations: obs,
		Hits:         hits,
		M2:           m2,
	}
	return info, mag, nil
}

func fmtFloat(x float64) string {
	if x == 0 {
		return "0"
	}
	return strconv.FormatFloat(x, 'g', 17, 64)
}

// Encode serializes a profile back to canonical GTM1+GTP* or legacy plaintext bytes.
func Encode(info *ProfileInfo, mag []float64, legacy, plain, stripMetadata bool) ([]byte, error) {
	payload, err := encodeBody(info, mag, legacy, plain)
	if err != nil {
		return nil, err
	}
	if info.CaptureMetadata != nil && !legacy && !plain && !stripMetadata {
		m := info.CaptureMetadata
		header := fmt.Sprintf("GTM1 %d %d %d %s %s\n", m.Method, m.Instrument, m.Pickup, fmtFloat(m.Rate), strconv.FormatFloat(m.Noise, 'g', 17, 64))
		out := make([]byte, 0, len(header)+len(payload))
		out = append(out, header...)
		out = append(out, payload...)
		return out, nil
	}
	return payload, nil
}

func encodeBody(info *ProfileInfo, mag []float64, legacy, plain bool) ([]byte, error) {
	if legacy || plain {
		for _, h := range info.Hits {
			if h == 0 {
				return nil, errors.New("export cannot represent missing frequency bins; use GTP2")
			}
		}
	}
	if legacy {
		okGuitar := info.Start == guitarStartHz && (len(mag) == 23916 || len(mag) == 23918)
		okBass := info.Start == bassStartHz && (len(mag) == 23957 || len(mag) == 23959)
		if info.Step != 1 || (!okGuitar && !okBass) {
			return nil, errors.New("XT export requires a full 83 Hz guitar or 42 Hz bass axis")
		}
	}
	var buf bytes.Buffer
	if info.Format == "GTP4" && !legacy && !plain {
		buf.WriteString("GTP4 36\n")
		for k, slot := range info.Slots {
			midi := openMIDI6[k/6] + k%6
			fmt.Fprintf(&buf, "NOTE %d %d %s %d %d\n", k+1, midi, fmtFloat(slot.Info.Volume), len(slot.Mag), slot.Info.Observations)
			for j, v := range slot.Mag {
				fmt.Fprintf(&buf, "%s %d %s\n", fmtFloat(v), slot.Info.Hits[j], fmtFloat(slot.Info.M2[j]))
			}
		}
		return buf.Bytes(), nil
	}
	if info.Format == "GTP3" && !legacy && !plain {
		buf.WriteString("GTP3 36\n")
		for k, slot := range info.Slots {
			midi := openMIDI6[k/6] + k%6
			fmt.Fprintf(&buf, "NOTE %d %d %s %d\n", k+1, midi, fmtFloat(slot.Info.Volume), len(slot.Mag))
			for _, v := range slot.Mag {
				buf.WriteString(fmtFloat(v))
				buf.WriteByte('\n')
			}
		}
		return buf.Bytes(), nil
	}
	if info.Observations > 0 && !legacy && !plain {
		fmt.Fprintf(&buf, "GTP2 %s %s %s %d\n", fmtFloat(info.Start), fmtFloat(info.Step), fmtFloat(info.Volume), info.Observations)
		for j, v := range mag {
			fmt.Fprintf(&buf, "%s %d %s\n", fmtFloat(v), info.Hits[j], fmtFloat(info.M2[j]))
		}
		return buf.Bytes(), nil
	}
	if legacy {
		buf.WriteString(fmtFloat(info.Volume))
		buf.WriteByte('\n')
	} else {
		fmt.Fprintf(&buf, "GTP1 %s %s %s\n", fmtFloat(info.Start), fmtFloat(info.Step), fmtFloat(info.Volume))
	}
	for _, v := range mag {
		buf.WriteString(fmtFloat(v))
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// MeasurementDigest computes canonical numeric identity (GTP3 == singleton GTP4).
func MeasurementDigest(info *ProfileInfo, mag []float64) (string, error) {
	cp := *info
	if cp.Format == "GTP3" {
		// Parse already materializes singleton statistics for each GTP3 slot.
		cp.Format = "GTP4"
	}
	b, err := Encode(&cp, mag, false, false, false)
	if err != nil {
		return "", err
	}
	return SHA256Hex(b), nil
}

// MergeProfiles performs Welford online merging of GTP2 observations.
func MergeProfiles(profiles []Slot) (*ProfileInfo, []float64, error) {
	if len(profiles) == 0 {
		return nil, nil, errors.New("empty merge")
	}
	var (
		a   *ProfileInfo
		mag []float64
	)
	for _, p := range profiles {
		b := p.Info
		values := p.Mag
		if b.Format != "GTP2" {
			return nil, nil, errors.New("merge requires GTP2 measurements")
		}
		if a == nil {
			hits := append([]int(nil), b.Hits...)
			m2 := append([]float64(nil), b.M2...)
			mag = append([]float64(nil), values...)
			a = &ProfileInfo{
				Format:       b.Format,
				Start:        b.Start,
				Step:         b.Step,
				Volume:       b.Volume,
				Bins:         len(mag),
				Observations: b.Observations,
				Hits:         hits,
				M2:           m2,
			}
			if b.CaptureMetadata != nil {
				m := *b.CaptureMetadata
				a.CaptureMetadata = &m
			}
			continue
		}
		if !a.CaptureMetadata.Equal(b.CaptureMetadata) {
			return nil, nil, errors.New("capture metadata differs or is unknown")
		}
		n, m := a.Observations, b.Observations
		total := n + m
		if total > MaxObservations || a.Start != b.Start || a.Step != b.Step {
			return nil, nil, errors.New("incompatible observations or axis")
		}
		a.Volume += (b.Volume - a.Volume) * float64(m) / float64(total)
		a.Observations = total
		if len(values) > len(mag) {
			extra := len(values) - len(mag)
			mag = append(mag, make([]float64, extra)...)
			a.Hits = append(a.Hits, make([]int, extra)...)
			a.M2 = append(a.M2, make([]float64, extra)...)
		}
		for i, v := range values {
			n1, n2 := a.Hits[i], b.Hits[i]
			if n2 == 0 {
				continue
			}
			t := n1 + n2
			d := v - mag[i]
			mag[i] += d * float64(n2) / float64(t)
			// Round before adding the input variance, including on FMA targets.
			a.M2[i] += b.M2[i] + float64(d*d*(float64(n1)*float64(n2)/float64(t)))
			a.Hits[i] = t
		}
		a.Bins = len(mag)
		for _, v := range a.M2 {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > MaxVariance {
				return nil, nil, errors.New("merged variance exceeds limit")
			}
		}
	}
	return a, mag, nil
}

// Publish atomically writes b to path without overwriting an existing different file.
func Publish(path string, b []byte, shared bool) error {
	_, err := publish(path, b, shared, false)
	return err
}

// Return the identity of a newly linked file for multi-file rollback.
// A successful idempotent write has no new file to undo.
func publish(path string, b []byte, shared, exclusive bool) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	inLibrary, err := sharedDestination(dir)
	if err != nil {
		return nil, err
	}
	shared = shared || inLibrary
	if err := makeDirs(dir, shared); err != nil {
		return nil, err
	}
	if linfo, err := os.Lstat(path); err == nil {
		if exclusive {
			return nil, os.ErrExist
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("refusing symlink: %s", path)
		}
		if !linfo.Mode().IsRegular() || linfo.Size() != int64(len(b)) {
			return nil, fmt.Errorf("refusing overwrite: %s", path)
		}
		existing, rerr := ReadLocalFile(path, int64(len(b)))
		if rerr != nil || !bytes.Equal(existing, b) {
			return nil, fmt.Errorf("refusing overwrite: %s", path)
		}
		return nil, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return linkNew(path, b, shared)
}

func linkNew(path string, b []byte, shared bool) (os.FileInfo, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".resomatcha-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	closed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(b); err != nil {
		return nil, err
	}
	if shared {
		if err := tmp.Chmod(0660); err != nil {
			return nil, err
		}
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	created, err := tmp.Stat()
	if err != nil {
		return nil, err
	}
	closed = true
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(tmpName, path); err != nil {
		return nil, err
	}
	return created, nil
}
