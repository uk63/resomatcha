package library

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uk63/resomatcha/internal/dsp"
)

const Version = "1.0.0"

// DecoratedMetadata matches the enriched capture_metadata object in /api/profiles.
type DecoratedMetadata struct {
	Method          int     `json:"method"`
	MethodLabel     string  `json:"method_label"`
	Instrument      int     `json:"instrument"`
	InstrumentLabel string  `json:"instrument_label"`
	Pickup          int     `json:"pickup"`
	PickupLabel     string  `json:"pickup_label"`
	Rate            float64 `json:"rate"`
	Noise           float64 `json:"noise"`
}

// ProfileItem matches one entry in /api/profiles response.
type ProfileItem struct {
	Path            string             `json:"path"`
	Name            string             `json:"name"`
	Filename        string             `json:"filename"`
	Role            string             `json:"role"`
	Format          string             `json:"format"`
	Observations    *int               `json:"observations"`
	Positions       *int               `json:"positions"`
	Bins            *int               `json:"bins"`
	Start           *float64           `json:"start"`
	Step            *float64           `json:"step"`
	Volume          *float64           `json:"volume"`
	CaptureMetadata *DecoratedMetadata `json:"capture_metadata"`
	SizeBytes       int64              `json:"size_bytes"`
	Mtime           string             `json:"mtime"`
}

// SkippedItem represents an unreadable or invalid profile skipped during listing.
type SkippedItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// ListResult matches the JSON payload of GET /api/profiles.
type ListResult struct {
	LibraryDir string        `json:"library_dir"`
	Count      int           `json:"count"`
	Profiles   []ProfileItem `json:"profiles"`
	Skipped    []SkippedItem `json:"skipped"`
}

type cacheEntry struct {
	mtimeNS int64
	size    int64
	info    *ProfileInfo
}

// MetadataDecorator enriches raw CaptureMetadata with human-readable labels.
type MetadataDecorator interface {
	MethodLabel(id int) string
	InstrumentLabel(id int) string
	PickupLabel(id int) string
}

// Service manages the ResoMatcha profile library in-process (zero per-file subprocesses).
type Service struct {
	RepoDir    string
	LibraryDir string
	BuildDir   string
	DSPBin     string
	Decorator  MetadataDecorator

	cacheMu      sync.Mutex
	inspectCache map[string]cacheEntry
	renameMu     sync.Mutex
}

// NewService constructs a library Service.
func NewService(repoDir, libraryDir, buildDir string, decorator MetadataDecorator) *Service {
	if buildDir == "" && repoDir != "" {
		buildDir = filepath.Join(repoDir, "build")
	}
	if strings.TrimSpace(buildDir) != "" {
		if abs, err := filepath.Abs(strings.TrimSpace(buildDir)); err == nil {
			buildDir = filepath.Clean(abs)
		}
	}
	return &Service{
		RepoDir:      repoDir,
		LibraryDir:   libraryDir,
		BuildDir:     buildDir,
		Decorator:    decorator,
		inspectCache: make(map[string]cacheEntry),
	}
}

// ResolveDSP returns the validated absolute path to resomatcha-dsp for this service.
// Both Health() and all DSP operations call this single function so readiness matches execution.
func (s *Service) ResolveDSP() (string, error) {
	if s == nil {
		return dsp.ResolveConfigured("", "")
	}
	return dsp.ResolveConfigured(s.DSPBin, s.BuildDir)
}

// EnsureLibraryDir verifies LibraryDir is not a symlink and creates it if missing,
// using private (0700) permissions unless under a configured shared library root.
func (s *Service) EnsureLibraryDir() (string, error) {
	if linfo, err := os.Lstat(s.LibraryDir); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return "", NewError(500, "RESOMATCHA_LIBRARY_DIR must not be a symlink")
		}
		if !linfo.IsDir() {
			return "", NewError(500, "RESOMATCHA_LIBRARY_DIR is not a directory")
		}
		return s.LibraryDir, nil
	} else if !os.IsNotExist(err) {
		return "", NewError(500, err.Error())
	}
	if err := EnsureDirectory(s.LibraryDir); err != nil {
		return "", NewError(500, err.Error())
	}
	return s.LibraryDir, nil
}

func (s *Service) inspectCached(relPosix, fullPath string, info fs.FileInfo) (*ProfileInfo, error) {
	mtimeNS := info.ModTime().UnixNano()
	size := info.Size()

	s.cacheMu.Lock()
	if ce, ok := s.inspectCache[relPosix]; ok && ce.mtimeNS == mtimeNS && ce.size == size {
		s.cacheMu.Unlock()
		return ce.info.CloneSummary(), nil
	}
	s.cacheMu.Unlock()

	raw, err := ReadLocalFile(fullPath, MaxProfileBytes)
	if err != nil {
		return nil, NewError(400, err.Error())
	}
	parsed, _, err := Parse(raw)
	if err != nil {
		return nil, NewError(400, err.Error())
	}
	summary := parsed.CloneSummary()
	s.cacheMu.Lock()
	s.inspectCache[relPosix] = cacheEntry{
		mtimeNS: mtimeNS,
		size:    size,
		info:    summary,
	}
	s.cacheMu.Unlock()
	return summary.CloneSummary(), nil
}

func inferRole(relPosix string) string {
	parts := strings.Split(relPosix, "/")
	if len(parts) > 0 {
		switch strings.ToLower(parts[0]) {
		case "source":
			return "Source"
		case "target":
			return "Target"
		}
	}
	baseLow := strings.ToLower(path.Base(relPosix))
	if strings.HasPrefix(baseLow, "source") {
		return "Source"
	}
	if strings.HasPrefix(baseLow, "target") {
		return "Target"
	}
	return "Other"
}

func (s *Service) decorateMetadata(cm *CaptureMetadata) *DecoratedMetadata {
	if cm == nil {
		return nil
	}
	dm := &DecoratedMetadata{
		Method:     cm.Method,
		Instrument: cm.Instrument,
		Pickup:     cm.Pickup,
		Rate:       cm.Rate,
		Noise:      cm.Noise,
	}
	if s.Decorator != nil {
		dm.MethodLabel = s.Decorator.MethodLabel(cm.Method)
		dm.InstrumentLabel = s.Decorator.InstrumentLabel(cm.Instrument)
		dm.PickupLabel = s.Decorator.PickupLabel(cm.Pickup)
	}
	return dm
}

// ListProfiles walks LibraryDir and returns parsed metadata using an in-process mtime/size cache.
func (s *Service) ListProfiles() (*ListResult, error) {
	root, err := s.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, NewError(500, err.Error())
	}

	items := make([]ProfileItem, 0)
	skipped := make([]SkippedItem, 0)

	err = filepath.WalkDir(rootReal, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			rel, _ := filepath.Rel(rootReal, p)
			skipped = append(skipped, SkippedItem{Path: filepath.ToSlash(rel), Reason: walkErr.Error()})
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".gtprofile" && ext != ".txt" {
			return nil
		}
		rel, rerr := filepath.Rel(rootReal, p)
		if rerr != nil {
			return nil
		}
		relPosix := filepath.ToSlash(rel)
		finfo, serr := d.Info()
		if serr != nil {
			skipped = append(skipped, SkippedItem{Path: relPosix, Reason: serr.Error()})
			return nil
		}
		pi, ierr := s.inspectCached(relPosix, p, finfo)
		if ierr != nil {
			skipped = append(skipped, SkippedItem{Path: relPosix, Reason: ierr.Error()})
			return nil
		}
		stem := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		var obsPtr *int
		if pi.Observations > 0 {
			v := pi.Observations
			obsPtr = &v
		}
		var posPtr *int
		if pi.Positions > 0 {
			v := pi.Positions
			posPtr = &v
		}
		bins := pi.Bins
		start := pi.Start
		step := pi.Step
		vol := pi.Volume
		items = append(items, ProfileItem{
			Path:            relPosix,
			Name:            stem,
			Filename:        d.Name(),
			Role:            inferRole(relPosix),
			Format:          pi.Format,
			Observations:    obsPtr,
			Positions:       posPtr,
			Bins:            &bins,
			Start:           &start,
			Step:            &step,
			Volume:          &vol,
			CaptureMetadata: s.decorateMetadata(pi.CaptureMetadata),
			SizeBytes:       finfo.Size(),
			Mtime:           finfo.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	if err != nil {
		return nil, NewError(500, err.Error())
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Role != items[j].Role {
			return items[i].Role < items[j].Role
		}
		return strings.ToLower(items[i].Path) < strings.ToLower(items[j].Path)
	})

	return &ListResult{
		LibraryDir: s.LibraryDir,
		Count:      len(items),
		Profiles:   items,
		Skipped:    skipped,
	}, nil
}

// Health returns service readiness and binary availability.
func (s *Service) Health() map[string]any {
	libInfo, libErr := os.Stat(s.LibraryDir)
	_, dspErr := s.ResolveDSP()
	hasDSP := dspErr == nil
	return map[string]any{
		"status":         "ok",
		"library_dir":    s.LibraryDir,
		"library_exists": libErr == nil && libInfo.IsDir(),
		"binaries": map[string]bool{
			"resomatcha_dsp":     hasDSP,
			"resomatcha_capture": hasDSP,
			"resomatcha_ir":      hasDSP,
			"resomatcha_quality": hasDSP,
			"profile_library":    true, // implemented in-process in Go
		},
	}
}
