// Package recovery persists audio-host pause state atomically so resomatcha-studio
// can automatically restart pipedald after crashes or forced termination.
package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// MaxMarkerBytes caps the recovery marker file size to prevent unbounded reads.
const MaxMarkerBytes = 64 * 1024

// Marker records that resomatcha-studio stopped an active pipedald instance.
type Marker struct {
	PipedalWasActive bool    `json:"pipedal_was_active"`
	Reason           string  `json:"reason"`
	PID              int     `json:"pid"`
	Timestamp        float64 `json:"ts"`
}

type rawMarker struct {
	PipedalWasActive *bool    `json:"pipedal_was_active"`
	Reason           *string  `json:"reason"`
	PID              *int     `json:"pid"`
	Timestamp        *float64 `json:"ts"`
}

// Store manages a single atomic JSON marker file on disk.
type Store struct {
	path        string
	linkFunc    func(oldname, newname string) error
	removeFunc  func(name string) error
	syncDirFunc func(dir string) error
}

func defaultStatePath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "resomatcha-studio", "paused.json")
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return filepath.Join(home, ".local", "state", "resomatcha-studio", "paused.json")
	}
	if runDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); filepath.IsAbs(runDir) {
		return filepath.Join(runDir, "resomatcha-studio", "paused.json")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("resomatcha-studio-%d", os.Getuid()), "paused.json")
}

// NewStore creates a recovery Store at the given path (or a private user state
// path when path is empty, avoiding fixed files directly inside shared /tmp).
func NewStore(path string) *Store {
	if strings.TrimSpace(path) == "" {
		path = defaultStatePath()
	}
	return &Store{path: path}
}

// Path returns the marker file path.
func (s *Store) Path() string { return s.path }

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		if errors.Is(syncErr, syscall.EINVAL) || errors.Is(syncErr, syscall.EROFS) {
			return closeErr
		}
		return syncErr
	}
	return closeErr
}

func checkParentDir(dir string, allowAbsent bool) (bool, error) {
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && allowAbsent {
			return false, nil
		}
		return false, fmt.Errorf("cannot inspect recovery directory: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false, fmt.Errorf("unsafe recovery directory: %s", dir)
	}
	return true, nil
}

// MarkPaused atomically publishes the pause marker with 0600 permissions using
// exclusive linking (never overwriting rename) and syncs the parent directory
// for crash durability. It refuses to overwrite an existing marker file (valid
// or invalid) or follow symlinks.
func (s *Store) MarkPaused(reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("recovery marker reason is required")
	}
	payload, err := json.Marshal(Marker{
		PipedalWasActive: true,
		Reason:           reason,
		PID:              os.Getpid(),
		Timestamp:        float64(time.Now().UnixNano()) / 1e9,
	})
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	dirExists, err := checkParentDir(dir, true)
	if err != nil {
		return err
	}
	if !dirExists {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if fi, err := os.Lstat(s.path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return fmt.Errorf("unsafe recovery marker path: %s", s.path)
		}
		return fmt.Errorf("refusing to overwrite existing recovery marker: %s", s.path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	linkFn := s.linkFunc
	if linkFn == nil {
		linkFn = os.Link
	}
	removeFn := s.removeFunc
	if removeFn == nil {
		removeFn = os.Remove
	}
	syncDirFn := s.syncDirFunc
	if syncDirFn == nil {
		syncDirFn = syncDir
	}

	tmp, err := os.CreateTemp(dir, ".resomatcha-pause-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	closed := false
	cleanupTmp := func() {
		if !closed {
			_ = tmp.Close()
			closed = true
		}
		_ = removeFn(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanupTmp()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		cleanupTmp()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return err
	}
	tmpInfo, err := tmp.Stat()
	if err != nil {
		cleanupTmp()
		return err
	}
	closed = true
	if err := tmp.Close(); err != nil {
		_ = removeFn(tmpName)
		return err
	}

	// Publish exclusively via hard link: never falls back to overwriting os.Rename.
	if err := linkFn(tmpName, s.path); err != nil {
		_ = removeFn(tmpName)
		if errors.Is(err, os.ErrExist) {
			if fi, lerr := os.Lstat(s.path); lerr == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular()) {
				return fmt.Errorf("unsafe recovery marker path: %s", s.path)
			}
			return fmt.Errorf("refusing to overwrite existing recovery marker: %s", s.path)
		}
		return err
	}

	rollbackPublished := func(postErr error) error {
		if cur, lerr := os.Lstat(s.path); lerr == nil && os.SameFile(tmpInfo, cur) {
			if rbErr := removeFn(s.path); rbErr != nil && !errors.Is(rbErr, os.ErrNotExist) {
				return fmt.Errorf("recovery marker published, but post-publish cleanup failed and rollback failed: %w", errors.Join(postErr, rbErr))
			}
			_ = syncDirFn(dir)
		}
		return postErr
	}

	if err := removeFn(tmpName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return rollbackPublished(fmt.Errorf("failed to remove temporary recovery marker: %w", err))
	}
	if err := syncDirFn(dir); err != nil {
		return rollbackPublished(fmt.Errorf("failed to sync recovery directory: %w", err))
	}
	return nil
}

// Clear removes a valid pause marker if present and syncs the parent directory.
// It refuses to delete symlinks, special files, or invalid/unreadable markers.
func (s *Store) Clear() error {
	dir := filepath.Dir(s.path)
	dirExists, err := checkParentDir(dir, true)
	if err != nil {
		return err
	}
	if !dirExists {
		return nil
	}
	m, err := s.ReadMarker()
	if err != nil {
		return fmt.Errorf("refusing to clear invalid or unsafe recovery marker: %w", err)
	}
	if m == nil {
		return nil
	}
	err = os.Remove(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncDir(dir)
}

// ReadMarker reads and validates the recovery marker on disk.
// Returns (nil, nil) only when the marker is cleanly absent.
// Returns (&Marker, nil) when a valid pending pause marker is present.
// Returns (nil, err) on any OS error, unsafe path/symlink/special file, size limit
// violation, JSON corruption, or missing/invalid required fields.
func (s *Store) ReadMarker() (*Marker, error) {
	dir := filepath.Dir(s.path)
	dirExists, err := checkParentDir(dir, true)
	if err != nil {
		return nil, err
	}
	if !dirExists {
		return nil, nil
	}
	fi, err := os.Lstat(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot stat recovery marker: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing symlink recovery marker: %s", s.path)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("recovery marker is not a regular file: %s", s.path)
	}
	if fi.Size() > MaxMarkerBytes {
		return nil, fmt.Errorf("recovery marker exceeds %d bytes", MaxMarkerBytes)
	}
	// Open without following symlinks and without blocking on a raced FIFO.
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot open recovery marker: %w", err)
	}
	defer func() { _ = f.Close() }()
	openFI, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("cannot stat opened recovery marker: %w", err)
	}
	if !openFI.Mode().IsRegular() {
		return nil, fmt.Errorf("recovery marker is not a regular file: %s", s.path)
	}
	if openFI.Size() > MaxMarkerBytes {
		return nil, fmt.Errorf("recovery marker exceeds %d bytes", MaxMarkerBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxMarkerBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read recovery marker: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("recovery marker is empty")
	}
	if len(data) > MaxMarkerBytes {
		return nil, fmt.Errorf("recovery marker exceeds %d bytes", MaxMarkerBytes)
	}
	return parseMarker(data)
}

func parseMarker(data []byte) (*Marker, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("recovery marker is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var raw rawMarker
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid recovery marker JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid recovery marker JSON: trailing data")
	}
	if raw.PipedalWasActive == nil {
		return nil, fmt.Errorf("recovery marker missing required field pipedal_was_active")
	}
	if !*raw.PipedalWasActive {
		return nil, fmt.Errorf("recovery marker has invalid pipedal_was_active=false")
	}
	if raw.Reason == nil || strings.TrimSpace(*raw.Reason) == "" {
		return nil, fmt.Errorf("recovery marker missing required field reason")
	}
	if raw.PID == nil || *raw.PID <= 0 {
		return nil, fmt.Errorf("recovery marker missing or invalid required field pid")
	}
	if raw.Timestamp == nil || math.IsNaN(*raw.Timestamp) || math.IsInf(*raw.Timestamp, 0) || *raw.Timestamp <= 0 {
		return nil, fmt.Errorf("recovery marker missing or invalid required field ts")
	}
	return &Marker{
		PipedalWasActive: *raw.PipedalWasActive,
		Reason:           strings.TrimSpace(*raw.Reason),
		PID:              *raw.PID,
		Timestamp:        *raw.Timestamp,
	}, nil
}

// HasPending returns (true, nil) when a valid pause marker exists, (false, nil)
// only when cleanly absent, and (false, err) on any read or validation failure.
func (s *Store) HasPending() (bool, error) {
	m, err := s.ReadMarker()
	if err != nil {
		return false, err
	}
	return m != nil, nil
}
