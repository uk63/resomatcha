package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The catalog filename hashes the indented JSON, including field order,
// trailing newline and decimal points on integral floating-point values.
func decimal(v float64) json.Number {
	format := byte('f')
	if a := math.Abs(v); a >= 1e16 || (a > 0 && a < 1e-4) {
		format = 'e'
	}
	s := strconv.FormatFloat(v, format, -1, 64)
	if format == 'f' && !strings.Contains(s, ".") {
		s += ".0"
	}
	return json.Number(s)
}

type summary struct {
	Format       string          `json:"format"`
	Start        json.Number     `json:"start"`
	Step         json.Number     `json:"step"`
	Volume       json.Number     `json:"volume"`
	Bins         int             `json:"bins"`
	Observations int             `json:"observations,omitempty"`
	Positions    int             `json:"positions,omitempty"`
	Metadata     *captureSummary `json:"capture_metadata,omitempty"`
}

type captureSummary struct {
	Method     int         `json:"method"`
	Instrument int         `json:"instrument"`
	Pickup     int         `json:"pickup"`
	Rate       json.Number `json:"rate"`
	Noise      json.Number `json:"noise"`
}

func describe(i *ProfileInfo) summary {
	s := summary{i.Format, decimal(i.Start), decimal(i.Step), decimal(i.Volume), i.Bins, i.Observations, i.Positions, nil}
	if m := i.CaptureMetadata; m != nil {
		s.Metadata = &captureSummary{m.Method, m.Instrument, m.Pickup, decimal(m.Rate), decimal(m.Noise)}
	}
	return s
}

func jsonReport(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func InspectFile(source string) ([]byte, error) {
	info, _, err := readProfile(source)
	if err != nil {
		return nil, err
	}
	return jsonReport(describe(info))
}

type catalogEntry struct {
	Role        string            `json:"role"`
	Original    string            `json:"original"`
	Label       string            `json:"label"`
	Metadata    map[string]string `json:"metadata"`
	SourceHash  string            `json:"source_sha256"`
	ProfileHash string            `json:"profile_sha256"`
	File        string            `json:"file"`
	summary
}

var unsafeLabel = regexp.MustCompile(`[^\p{L}\p{N}_ .-]`)

// AddCapture uses the CLI catalog naming convention, independent of Studio's
// interactive rename policy.
func AddCapture(source, dest, role, label, pickup string) (string, error) {
	if role != "Source" && role != "Target" {
		return "", errors.New("role must be Source or Target")
	}
	raw, err := ReadLocalFile(source, MaxProfileBytes)
	if err != nil {
		return "", err
	}
	info, mag, err := Parse(raw)
	if err != nil {
		return "", err
	}
	payload, err := Encode(info, mag, false, false, false)
	if err != nil {
		return "", err
	}
	name := label
	if name == "" {
		name = pickup
	} else if pickup != "" {
		name += " - " + pickup
	}
	safe := strings.Trim(unsafeLabel.ReplaceAllString(name, "_"), " .")
	if safe == "" {
		safe = "Guitar"
	}
	for offset, n := 0, 0; offset < len(safe); n++ {
		_, size := utf8.DecodeRuneInString(safe[offset:])
		if n == 60 || offset+size > 160 {
			safe = safe[:offset]
			break
		}
		offset += size
	}
	h := sha256.New()
	h.Write([]byte(role + "\x00" + name + "\x00"))
	h.Write(payload)
	rel := role + "/" + safe + " -- " + hex.EncodeToString(h.Sum(nil)[:8]) + ".gtprofile"
	shared, err := sharedDestination(dest)
	if err != nil {
		return "", err
	}
	if err := makeDirs(dest, shared); err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return "", err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, rel)
	if parent, err := os.Lstat(filepath.Dir(target)); len(target) >= 1024 || (err == nil && parent.Mode()&os.ModeSymlink != 0) {
		return "", errors.New("unsafe or too long output path")
	}
	entry := catalogEntry{role, filepath.Base(source), name, map[string]string{"name": label, "pickup": pickup}, SHA256Hex(raw), SHA256Hex(payload), rel, describe(info)}
	report, err := jsonReport(struct {
		Version  int            `json:"version"`
		Entries  []catalogEntry `json:"entries"`
		Rejected []string       `json:"rejected"`
	}{1, []catalogEntry{entry}, []string{}})
	if err != nil {
		return "", err
	}
	catalog := filepath.Join(root, "catalog-"+SHA256Hex(report)[:16]+".json")
	created, err := publish(target, payload, false, false)
	if err != nil {
		return "", err
	}
	if err := Publish(catalog, report, false); err != nil {
		if current, statErr := os.Lstat(target); created != nil && statErr == nil && os.SameFile(created, current) {
			err = errors.Join(err, os.Remove(target))
		}
		return "", err
	}
	return target, nil
}
