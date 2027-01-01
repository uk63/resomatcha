package library

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func readProfile(source string) (*ProfileInfo, []float64, error) {
	raw, err := ReadLocalFile(source, MaxProfileBytes)
	if err != nil {
		return nil, nil, err
	}
	return Parse(raw)
}

// MergeFiles keeps only the running statistics and one input in memory.
// The caller owns destination policy and publication.
func MergeFiles(mode string, paths []string) ([]byte, string, error) {
	return mergeFiles(mode, paths)
}

func mergeFiles(mode string, paths []string) ([]byte, string, error) {
	if mode != "merge" && mode != "merge-positions" {
		return nil, "", errors.New("invalid merge mode")
	}
	if len(paths) < 2 {
		return nil, "", errors.New("need at least two distinct profiles")
	}
	seenPaths := make(map[string]bool)
	seenDigest := make(map[string]bool)
	var merged []Slot
	var metadata *CaptureMetadata
	for _, source := range paths {
		path, err := filepath.EvalSymlinks(source)
		if err != nil {
			return nil, "", err
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return nil, "", err
		}
		if seenPaths[path] {
			return nil, "", errors.New("need distinct profiles")
		}
		seenPaths[path] = true
		info, mag, err := readProfile(source)
		if err != nil {
			return nil, "", err
		}
		digest, err := MeasurementDigest(info, mag)
		if err != nil {
			return nil, "", err
		}
		if seenDigest[digest] {
			return nil, "", errors.New("duplicate numeric measurement")
		}
		seenDigest[digest] = true
		slots := info.Slots
		if mode == "merge" {
			if info.Format != "GTP2" {
				return nil, "", errors.New("merge requires GTP2 measurements")
			}
			slots = []Slot{{info, mag}}
		} else if len(slots) != PositionalSlots {
			return nil, "", errors.New("positional merge requires GTP3/GTP4")
		}
		if merged == nil {
			merged, metadata = slots, info.CaptureMetadata
			continue
		}
		if !metadata.Equal(info.CaptureMetadata) {
			return nil, "", errors.New("capture metadata differs or is unknown")
		}
		for i, slot := range slots {
			mi, mm, err := MergeProfiles([]Slot{merged[i], slot})
			if err != nil {
				return nil, "", err
			}
			merged[i] = Slot{mi, mm}
		}
	}
	result := merged[0]
	kind := ""
	if mode == "merge-positions" {
		info, mag, err := MergeProfiles(merged)
		if err != nil {
			return nil, "", err
		}
		info.Format, info.Positions, info.Slots, info.CaptureMetadata = "GTP4", PositionalSlots, merged, metadata
		result = Slot{info, mag}
		kind = "positional "
	}
	data, err := validatedEncoding(result.Info, result.Mag)
	if err != nil {
		return nil, "", err
	}
	return data, fmt.Sprintf("Merged %d %sobservations", result.Info.Observations, kind), nil
}

func validatedEncoding(info *ProfileInfo, mag []float64) ([]byte, error) {
	data, err := Encode(info, mag, false, false, false)
	if err != nil {
		return nil, err
	}
	if _, _, err = Parse(data); err != nil {
		return nil, err
	}
	return data, nil
}

// ConvertProfile applies the requested export policy to a freshly parsed file.
func ConvertProfile(source, mode string, metadata *CaptureMetadata) ([]byte, error) {
	info, mag, err := readProfile(source)
	if err != nil {
		return nil, err
	}
	switch mode {
	case "annotate":
		if metadata == nil || info.CaptureMetadata != nil || !strings.HasPrefix(info.Format, "GTP") {
			return nil, errors.New("annotate requires untagged native profile")
		}
		info.CaptureMetadata = metadata
		return validatedEncoding(info, mag)
	case "export-gtp2":
		if info.Observations == 0 {
			return nil, errors.New("no observation statistics")
		}
		info.Format = "GTP2"
	case "convert", "export-xt", "export-gtp1", "strip-metadata":
	default:
		return nil, errors.New("invalid conversion mode")
	}
	return Encode(info, mag, mode == "export-xt", mode == "export-gtp1", mode == "strip-metadata")
}
