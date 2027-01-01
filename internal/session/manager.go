package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/input"
	"github.com/uk63/resomatcha/internal/library"
)

// PiPedal state constants returned in API responses (single source of truth).
const (
	PiPedalStateUnavailable   = "unavailable"
	PiPedalStateActive        = "active"
	PiPedalStateInactive      = "inactive"
	PiPedalStatePaused        = "paused"
	PiPedalStateUnknown       = "unknown"
	PiPedalStateResumeFailed  = "resume_failed"
	PiPedalStateRecoveryError = "recovery_error"
)

const (
	msgHostStatusUnknown               = "Unable to determine PiPedal status. Direct ALSA capture is unavailable until PiPedal status can be verified."
	msgPauseHostFailed                 = "Failed to pause PiPedal for recording. Check PiPedal service and Studio logs."
	msgResumeHostFailed                = "Failed to restart PiPedal. Check PiPedal service and Studio logs."
	msgResumeStatusUnconfirmed         = "PiPedal restart completed, but active status could not be confirmed. Check PiPedal service and Studio logs."
	msgResumeNotActive                 = "PiPedal did not return to active state after restart. Check PiPedal service and Studio logs."
	msgClearMarkerFailed               = "PiPedal is active, but the recovery marker could not be cleared. Check Studio logs."
	msgPersistMarkerFailed             = "Cannot persist audio recovery state; PiPedal was left running. Check Studio logs."
	msgInvalidRecoveryMarker           = "Audio recovery marker is invalid or unreadable. Check Studio logs before recording."
	msgPendingMarkerWithoutIntegration = "An unresolved PiPedal recovery marker exists while PiPedal integration is disabled. Check PiPedal and Studio logs."
	msgPendingMarkerUnresolved         = "An unresolved PiPedal recovery marker is present. Restart Studio or verify PiPedal status before recording."
)

// RecoveryStore persists audio-host pause state across crashes.
type RecoveryStore interface {
	Path() string
	MarkPaused(reason string) error
	Clear() error
	HasPending() (bool, error)
}

// Defaults holds default ALSA capture parameters.
type Defaults struct {
	Device        string `json:"device"`
	Rate          int    `json:"rate"`
	Format        string `json:"format"`
	AlsaChannels  int    `json:"alsa_channels"`
	DIChannel     int    `json:"di_channel"`
	NoteDurationS int    `json:"note_duration_s"`
}

// Config configures the session Manager.
type Config struct {
	Lib                *library.Service
	AudioCtl           audio.HostController // nil when PiPedal integration is disabled
	RecoveryStore      RecoveryStore
	Logger             *slog.Logger
	ArecordCmd         string
	AplayCmd           string
	DuplexPlayback     bool
	DuplexWarmup       time.Duration
	Settle             time.Duration
	Timeout            time.Duration
	Defaults           Defaults
	MkdirTempFunc      func(dir, pattern string) (string, error) // optional override for testing
	NowFunc            func() time.Time                          // optional clock override for testing (defaults to time.Now)
	WatchdogInterval   time.Duration                             // optional watchdog tick interval for testing (defaults to 5s)
	PublishCaptureFunc func(source, dest string) error           // optional publish hook for testing (defaults to library.PublishCapture)
}

type slotState struct {
	Index  int            `json:"index"`
	String int            `json:"string"`
	Fret   int            `json:"fret"`
	MIDI   int            `json:"midi"`
	Note   string         `json:"note"`
	Hz     float64        `json:"hz"`
	Status string         `json:"status"`
	WAV    *string        `json:"wav"`
	Take   map[string]any `json:"take"`
}

type liveSession struct {
	sessionID        string
	mode             string
	instrument       int
	pickup           int
	role             string
	noise            float64
	name             string
	subdir           string
	reference        bool
	alsa             audio.AlsaSettings
	noteDurationS    int
	pipedalWasActive bool
	tmpDir           string
	positionCount    int
	currentPosition  int
	positions        []slotState
	lastTake         map[string]any

	classicWav         string
	classicPending     string
	classicError       string
	classicStartedAt   *float64
	classicStartedMono time.Time
	classicRunning     bool
	classicDurationS   float64
	classicStats       map[string]any

	job          *guidedJob
	lastActivity time.Time
}

type runningProc struct {
	cmd    *exec.Cmd
	done   chan struct{}
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

// Manager manages ALSA direct capture sessions with crash-safe pipedald recovery.
type Manager struct {
	lib              *library.Service
	audioCtl         audio.HostController
	recovery         RecoveryStore
	logger           *slog.Logger
	arecordCmd       string
	aplayCmd         string
	duplexPlayback   bool
	duplexWarmup     time.Duration
	settle           time.Duration
	timeout          time.Duration
	defaults         Defaults
	mkdirTemp        func(dir, pattern string) (string, error)
	now              func() time.Time
	watchdogInterval time.Duration
	publishCapture   func(source, dest string) error

	mu                sync.Mutex
	sess              *liveSession
	activeProc        *runningProc
	duplexCmd         *exec.Cmd
	lastResumeError   string
	lastRecoveryError string

	stopWatchdog chan struct{}
	watchdogDone chan struct{}
	closeOnce    sync.Once
}

// NewManager constructs a Manager and runs startup stale-pause crash recovery.
func NewManager(cfg Config) *Manager {
	if cfg.ArecordCmd == "" {
		cfg.ArecordCmd = "arecord"
	}
	if cfg.AplayCmd == "" {
		cfg.AplayCmd = "aplay"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 900 * time.Second
	}
	if cfg.Defaults.Device == "" {
		cfg.Defaults.Device = "hw:0,0"
	}
	if cfg.Defaults.Rate == 0 {
		cfg.Defaults.Rate = 48000
	}
	if cfg.Defaults.Format == "" {
		cfg.Defaults.Format = "S32_LE"
	}
	if cfg.Defaults.AlsaChannels == 0 {
		cfg.Defaults.AlsaChannels = 2
	}
	if cfg.Defaults.DIChannel == 0 {
		cfg.Defaults.DIChannel = 1
	}
	if cfg.Defaults.NoteDurationS == 0 {
		cfg.Defaults.NoteDurationS = 3
	}
	mk := cfg.MkdirTempFunc
	if mk == nil {
		mk = os.MkdirTemp
	}
	nowFn := cfg.NowFunc
	if nowFn == nil {
		nowFn = time.Now
	}
	wdInterval := cfg.WatchdogInterval
	if wdInterval <= 0 {
		wdInterval = 5 * time.Second
	}
	pubFn := cfg.PublishCaptureFunc
	if pubFn == nil {
		pubFn = library.PublishCapture
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		lib:              cfg.Lib,
		audioCtl:         cfg.AudioCtl,
		recovery:         cfg.RecoveryStore,
		logger:           logger,
		arecordCmd:       cfg.ArecordCmd,
		aplayCmd:         cfg.AplayCmd,
		duplexPlayback:   cfg.DuplexPlayback,
		duplexWarmup:     cfg.DuplexWarmup,
		settle:           cfg.Settle,
		timeout:          cfg.Timeout,
		defaults:         cfg.Defaults,
		mkdirTemp:        mk,
		now:              nowFn,
		watchdogInterval: wdInterval,
		publishCapture:   pubFn,
		stopWatchdog:     make(chan struct{}),
		watchdogDone:     make(chan struct{}),
	}
	m.mu.Lock()
	_ = m.recoverStalePauseMarkerLocked()
	m.mu.Unlock()
	go m.watchdogLoop()
	return m
}

// Defaults returns the configured ALSA defaults.
func (m *Manager) Defaults() Defaults {
	return m.defaults
}

// PiPedalIntegration reports whether PiPedal host integration mode is enabled.
func (m *Manager) PiPedalIntegration() bool {
	return m.audioCtl != nil
}

func sanitizeHostError(err error, fallback string) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	if s == "" ||
		len(s) > 160 ||
		strings.ContainsAny(s, "\r\n/") ||
		strings.Contains(s, "sudoers") ||
		strings.Contains(s, "audio control wrapper") ||
		strings.HasPrefix(s, "failed to query pipedald") ||
		strings.HasPrefix(s, "failed to stop pipedald") ||
		strings.HasPrefix(s, "failed to restart pipedald") {
		return fallback
	}
	return s
}

func (m *Manager) clearRecoveryMarkerLocked(logMsg string) error {
	if m.recovery == nil {
		m.lastRecoveryError = ""
		return nil
	}
	if err := m.recovery.Clear(); err != nil {
		m.logger.Error(logMsg, "error", err)
		m.lastRecoveryError = msgClearMarkerFailed
		return library.NewError(503, msgClearMarkerFailed)
	}
	m.lastRecoveryError = ""
	return nil
}

// recoverStalePauseMarkerLocked runs startup/shutdown crash recovery only.
// It must NOT be called from pre-capture safety checks (StartSession/LevelCheck).
func (m *Manager) recoverStalePauseMarkerLocked() error {
	if m.recovery == nil {
		return nil
	}
	pending, err := m.recovery.HasPending()
	if err != nil {
		m.logger.Error("invalid or unreadable audio recovery marker", "error", err)
		m.lastRecoveryError = msgInvalidRecoveryMarker
		return library.NewError(503, msgInvalidRecoveryMarker)
	}
	if !pending {
		m.lastRecoveryError = ""
		return nil
	}
	if m.audioCtl == nil {
		m.logger.Error("unresolved PiPedal recovery marker exists while PiPedal integration is disabled")
		m.lastRecoveryError = msgPendingMarkerWithoutIntegration
		return library.NewError(503, msgPendingMarkerWithoutIntegration)
	}
	active, err := m.audioCtl.IsActive()
	if err != nil {
		m.logger.Error("failed to query pipedald status during recovery", "error", err)
		return library.NewError(503, msgHostStatusUnknown)
	}
	if active {
		m.lastResumeError = ""
		return m.clearRecoveryMarkerLocked("failed to clear recovery marker while pipedald is active")
	}
	resumed, msg := m.resumeHostLocked()
	if !resumed || msg != "" {
		if msg == "" {
			msg = msgResumeHostFailed
		}
		return library.NewError(503, msg)
	}
	return nil
}

// ensureReadyForCaptureLocked verifies recovery marker and PiPedal host state
// before starting a new capture session or out-of-session level check.
// It NEVER implicitly starts PiPedal, avoids duplicate IsActive() queries, and
// returns needPause=true when PiPedal is confirmed active and must be paused.
func (m *Manager) ensureReadyForCaptureLocked() (bool, error) {
	var pending bool
	if m.recovery != nil {
		var err error
		pending, err = m.recovery.HasPending()
		if err != nil {
			m.logger.Error("refusing capture: invalid or unreadable audio recovery marker", "error", err)
			m.lastRecoveryError = msgInvalidRecoveryMarker
			return false, library.NewError(503, msgInvalidRecoveryMarker)
		}
	}

	if m.audioCtl == nil {
		if pending {
			m.logger.Error("refusing capture: unresolved PiPedal recovery marker exists while PiPedal integration is disabled")
			m.lastRecoveryError = msgPendingMarkerWithoutIntegration
			return false, library.NewError(503, msgPendingMarkerWithoutIntegration)
		}
		m.lastRecoveryError = ""
		if m.lastResumeError != "" {
			return false, library.NewError(503, m.lastResumeError)
		}
		return false, nil
	}

	active, err := m.audioCtl.IsActive()
	if err != nil {
		m.logger.Error("refusing capture: failed to query pipedald status", "error", err)
		return false, library.NewError(503, msgHostStatusUnknown)
	}

	if pending {
		if !active {
			if m.lastResumeError != "" {
				return false, library.NewError(503, m.lastResumeError)
			}
			m.lastRecoveryError = msgPendingMarkerUnresolved
			return false, library.NewError(503, msgPendingMarkerUnresolved)
		}
		m.lastResumeError = ""
		if err := m.clearRecoveryMarkerLocked("failed to clear recovery marker while pipedald is active"); err != nil {
			return false, err
		}
		return true, nil
	}

	if active {
		m.lastResumeError = ""
		m.lastRecoveryError = ""
		return true, nil
	}

	if m.lastResumeError != "" {
		return false, library.NewError(503, m.lastResumeError)
	}
	if m.recovery == nil && m.lastRecoveryError != "" {
		return false, library.NewError(503, m.lastRecoveryError)
	}
	m.lastRecoveryError = ""
	return false, nil
}

func (m *Manager) pauseHostLocked(reason string) error {
	if m.recovery != nil {
		if err := m.recovery.MarkPaused(reason); err != nil {
			m.logger.Error("cannot persist recovery marker; leaving pipedald running", "reason", reason, "error", err)
			return library.NewError(500, msgPersistMarkerFailed)
		}
	}
	if err := m.audioCtl.Stop(); err != nil {
		m.logger.Error("failed to stop pipedald; attempting safe recovery", "reason", reason, "error", err)
		// A timed-out stop may still finish asynchronously in systemd; attempt restart.
		if rerr := m.audioCtl.Start(); rerr != nil {
			m.logger.Error("failed to restart pipedald after stop failure", "error", rerr)
			m.lastResumeError = sanitizeHostError(rerr, msgResumeHostFailed)
		} else {
			active, serr := m.audioCtl.IsActive()
			if serr != nil {
				m.logger.Error("failed to confirm pipedald status after stop-failure recovery", "error", serr)
				m.lastResumeError = msgResumeStatusUnconfirmed
			} else if !active {
				m.logger.Error("pipedald did not return to active state after stop-failure recovery")
				m.lastResumeError = msgResumeNotActive
			} else {
				m.lastResumeError = ""
				_ = m.clearRecoveryMarkerLocked("failed to clear recovery marker after stop-failure recovery")
			}
		}
		return library.NewError(503, sanitizeHostError(err, msgPauseHostFailed))
	}
	return nil
}

func (m *Manager) resumeHostLocked() (bool, string) {
	if m.audioCtl == nil {
		return false, ""
	}
	if err := m.audioCtl.Start(); err != nil {
		m.logger.Error("failed to restart pipedald", "error", err)
		msg := sanitizeHostError(err, msgResumeHostFailed)
		m.lastResumeError = msg
		return false, msg
	}
	active, err := m.audioCtl.IsActive()
	if err != nil {
		m.logger.Error("failed to confirm pipedald status after restart", "error", err)
		m.lastResumeError = msgResumeStatusUnconfirmed
		return false, msgResumeStatusUnconfirmed
	}
	if !active {
		m.logger.Error("pipedald remained inactive after restart")
		m.lastResumeError = msgResumeNotActive
		return false, msgResumeNotActive
	}
	m.lastResumeError = ""
	if err := m.clearRecoveryMarkerLocked("pipedald resumed, but failed to clear recovery marker"); err != nil {
		return true, msgClearMarkerFailed
	}
	return true, ""
}

func (m *Manager) watchdogTick(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess == nil {
		return false
	}
	m.reapFinishedClassicLocked()
	if m.sess.job == nil && m.activeProc == nil && now.Sub(m.sess.lastActivity) >= m.timeout {
		m.closeSessionLocked(true)
		return true
	}
	return false
}

func (m *Manager) watchdogLoop() {
	defer close(m.watchdogDone)
	ticker := time.NewTicker(m.watchdogInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopWatchdog:
			return
		case <-ticker.C:
			m.watchdogTick(m.now())
		}
	}
}

// CleanupOnExit stops the watchdog and ensures pipedald is resumed if paused.
func (m *Manager) CleanupOnExit() {
	m.closeOnce.Do(func() {
		close(m.stopWatchdog)
	})
	<-m.watchdogDone

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != nil {
		m.closeSessionLocked(true)
		return
	}
	_ = m.recoverStalePauseMarkerLocked()
}

func (m *Manager) buildArecordArgs(alsa audio.AlsaSettings, durS int, outWav string) []string {
	return []string{
		"-D", alsa.Device,
		"-f", alsa.Format,
		"-r", strconv.Itoa(alsa.Rate),
		"-c", strconv.Itoa(alsa.AlsaChannels),
		"-d", strconv.Itoa(durS),
		"-t", "wav",
		outWav,
	}
}

func (m *Manager) startDuplexPlayback(alsa audio.AlsaSettings, durS int, warmup bool) *exec.Cmd {
	if !m.duplexPlayback {
		return nil
	}
	args := []string{
		"-D", alsa.Device,
		"-f", alsa.Format,
		"-r", strconv.Itoa(alsa.Rate),
		"-c", strconv.Itoa(alsa.AlsaChannels),
	}
	if durS > 0 {
		args = append(args, "-d", strconv.Itoa(durS+2))
	}
	args = append(args, "-t", "raw", "/dev/zero")
	cmd := exec.Command(m.aplayCmd, args...)
	if err := cmd.Start(); err != nil {
		return nil
	}
	if warmup && m.duplexWarmup > 0 {
		time.Sleep(m.duplexWarmup)
	}
	return cmd
}

func stopDuplexProc(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

func (m *Manager) terminateProcLocked() {
	rp := m.activeProc
	m.activeProc = nil
	dp := m.duplexCmd
	m.duplexCmd = nil
	defer stopDuplexProc(dp)
	if rp == nil {
		return
	}
	select {
	case <-rp.done:
		return
	default:
	}
	if rp.cmd.Process != nil {
		_ = rp.cmd.Process.Signal(syscall.SIGINT)
		select {
		case <-rp.done:
			return
		case <-time.After(3 * time.Second):
		}
		_ = rp.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-rp.done:
			return
		case <-time.After(2 * time.Second):
		}
		_ = rp.cmd.Process.Kill()
		<-rp.done
	}
}

func (m *Manager) reapFinishedClassicLocked() {
	if m.sess == nil || m.sess.mode != "classic" || m.activeProc == nil {
		return
	}
	select {
	case <-m.activeProc.done:
	default:
		return
	}
	_ = m.finishClassicLocked(false)
}

func (m *Manager) closeSessionLocked(resume bool) (bool, string) {
	sess := m.sess
	if sess != nil && sess.job != nil {
		sess.job.cancel()
		// The worker releases both audio devices before signalling, without taking mu.
		<-sess.job.done
	}
	m.terminateProcLocked()
	if sess == nil {
		return false, ""
	}
	tmpDir := sess.tmpDir
	wasActive := sess.pipedalWasActive
	m.sess = nil
	if tmpDir != "" {
		_ = os.RemoveAll(tmpDir)
	}
	if resume && wasActive {
		return m.resumeHostLocked()
	}
	return false, ""
}

type pipedalSnapshot struct {
	Integration     bool
	State           string
	Active          bool
	Paused          bool
	RecoveryPending bool
	ResumeError     any
	RecoveryError   any
	Error           any
}

// pipedalStateLocked computes the authoritative PiPedal state snapshot without side effects.
// It never modifies recovery markers, starts/stops pipedald, or clears sticky recovery errors.
func (m *Manager) pipedalStateLocked() pipedalSnapshot {
	integrated := m.audioCtl != nil
	if m.sess != nil {
		if m.sess.pipedalWasActive {
			return pipedalSnapshot{
				Integration:     true,
				State:           PiPedalStatePaused,
				Active:          false,
				Paused:          true,
				RecoveryPending: true,
			}
		}
		if !integrated {
			return pipedalSnapshot{
				Integration: false,
				State:       PiPedalStateUnavailable,
			}
		}
		return pipedalSnapshot{
			Integration: true,
			State:       PiPedalStateInactive,
		}
	}

	var (
		pending   bool
		markerErr error
	)
	if m.recovery != nil {
		pending, markerErr = m.recovery.HasPending()
	}
	if markerErr != nil {
		m.logger.Error("invalid or unreadable audio recovery marker", "error", markerErr)
		snap := pipedalSnapshot{
			Integration:     integrated,
			State:           PiPedalStateRecoveryError,
			Active:          false,
			Paused:          false,
			RecoveryPending: false,
			RecoveryError:   msgInvalidRecoveryMarker,
			Error:           msgInvalidRecoveryMarker,
		}
		if m.lastResumeError != "" {
			snap.ResumeError = m.lastResumeError
		}
		return snap
	}

	if !integrated {
		if pending {
			return pipedalSnapshot{
				Integration:     false,
				State:           PiPedalStateRecoveryError,
				RecoveryPending: true,
				RecoveryError:   msgPendingMarkerWithoutIntegration,
				Error:           msgPendingMarkerWithoutIntegration,
			}
		}
		return pipedalSnapshot{
			Integration: false,
			State:       PiPedalStateUnavailable,
		}
	}

	active, statusErr := m.audioCtl.IsActive()
	if statusErr != nil {
		m.logger.Error("failed to query pipedald status", "error", statusErr)
	}
	hostActive := statusErr == nil && active

	if m.lastResumeError != "" {
		return pipedalSnapshot{
			Integration:     true,
			State:           PiPedalStateResumeFailed,
			Active:          hostActive,
			RecoveryPending: pending,
			ResumeError:     m.lastResumeError,
			Error:           m.lastResumeError,
		}
	}
	if pending && m.lastRecoveryError != "" {
		return pipedalSnapshot{
			Integration:     true,
			State:           PiPedalStateRecoveryError,
			Active:          hostActive,
			RecoveryPending: true,
			RecoveryError:   m.lastRecoveryError,
			Error:           m.lastRecoveryError,
		}
	}
	if statusErr != nil {
		return pipedalSnapshot{
			Integration:     true,
			State:           PiPedalStateUnknown,
			Active:          false,
			RecoveryPending: pending,
			Error:           msgHostStatusUnknown,
		}
	}
	if pending {
		return pipedalSnapshot{
			Integration:     true,
			State:           PiPedalStateRecoveryError,
			Active:          hostActive,
			RecoveryPending: true,
			RecoveryError:   msgPendingMarkerUnresolved,
			Error:           msgPendingMarkerUnresolved,
		}
	}
	if m.recovery == nil && m.lastRecoveryError != "" {
		return pipedalSnapshot{
			Integration:   true,
			State:         PiPedalStateRecoveryError,
			Active:        hostActive,
			RecoveryError: m.lastRecoveryError,
			Error:         m.lastRecoveryError,
		}
	}
	if hostActive {
		return pipedalSnapshot{
			Integration: true,
			State:       PiPedalStateActive,
			Active:      true,
		}
	}
	return pipedalSnapshot{
		Integration: true,
		State:       PiPedalStateInactive,
		Active:      false,
	}
}

func (m *Manager) publicStateLocked() map[string]any {
	m.reapFinishedClassicLocked()
	pp := m.pipedalStateLocked()
	if m.sess == nil {
		return map[string]any{
			"active":              false,
			"status":              "idle",
			"defaults":            m.defaults,
			"pipedal_integration": pp.Integration,
			"pipedal_state":       pp.State,
			"pipedal_active":      pp.Active,
			"pipedal_paused":      pp.Paused,
			"recovery_pending":    pp.RecoveryPending,
			"resume_error":        pp.ResumeError,
			"recovery_error":      pp.RecoveryError,
			"pipedal_error":       pp.Error,
		}
	}
	s := m.sess
	status := "ready"
	if m.activeProc != nil {
		status = "recording"
	} else if s.job != nil {
		status = s.job.phase.Load().(string)
	}
	hasTake := false
	if s.classicWav != "" {
		if fi, err := os.Stat(s.classicWav); err == nil && fi.Mode().IsRegular() {
			hasTake = true
		}
	}
	elapsed := s.classicDurationS
	classicRec := m.activeProc != nil && s.mode == "classic"
	if classicRec && s.classicRunning {
		elapsed = float64(int(time.Since(s.classicStartedMono).Seconds()*10)) / 10
	}
	completed := 0
	readyToSave := false
	if s.mode == "guided" {
		for _, p := range s.positions {
			if p.Status == "ok" {
				completed++
			}
		}
		readyToSave = completed == s.positionCount && s.job == nil
	} else if hasTake && !classicRec {
		completed = 1
		readyToSave = true
	}

	return map[string]any{
		"active":              true,
		"session_id":          s.sessionID,
		"status":              status,
		"mode":                s.mode,
		"instrument":          s.instrument,
		"pickup":              s.pickup,
		"role":                s.role,
		"noise":               s.noise,
		"name":                s.name,
		"subdir":              s.subdir,
		"reference":           s.reference,
		"alsa":                s.alsa,
		"note_duration_s":     s.noteDurationS,
		"pipedal_integration": pp.Integration,
		"pipedal_state":       pp.State,
		"pipedal_active":      pp.Active,
		"pipedal_was_active":  s.pipedalWasActive,
		"pipedal_paused":      pp.Paused,
		"recovery_pending":    pp.RecoveryPending,
		"resume_error":        pp.ResumeError,
		"recovery_error":      pp.RecoveryError,
		"pipedal_error":       pp.Error,
		"current_position":    s.currentPosition,
		"position_count":      s.positionCount,
		"positions":           snapshotSlots(s.positions),
		"last_take":           snapshotMap(s.lastTake),
		"classic": map[string]any{
			"recording":  classicRec,
			"started_at": copyPtr(s.classicStartedAt),
			"elapsed_s":  elapsed,
			"max_s":      80,
			"has_take":   hasTake,
			"stats":      snapshotMap(s.classicStats), "error": s.classicError,
		},
		"defaults":        m.defaults,
		"completed_count": completed,
		"ready_to_save":   readyToSave,
	}
}

// GetStatus returns the current public state of live capture.
func (m *Manager) GetStatus() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.publicStateLocked()
}

// ListDevices enumerates ALSA capture devices.
func (m *Manager) ListDevices() map[string]any {
	return map[string]any{
		"ok":      true,
		"default": m.defaults.Device,
		"devices": audio.ListCaptureDevices(m.arecordCmd),
	}
}

func randomHex16() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func parseAlsaParams(params map[string]any, base audio.AlsaSettings) (audio.AlsaSettings, error) {
	device, err := input.ParseJSONString(params, "device", base.Device, false)
	if err != nil {
		return audio.AlsaSettings{}, err
	}
	rate, err := input.ParseJSONInt(params, "rate", base.Rate)
	if err != nil {
		return audio.AlsaSettings{}, err
	}
	format, err := input.ParseJSONString(params, "format", base.Format, false)
	if err != nil {
		return audio.AlsaSettings{}, err
	}
	channels, err := input.ParseJSONInt(params, "alsa_channels", base.AlsaChannels)
	if err != nil {
		return audio.AlsaSettings{}, err
	}
	diChannel, err := input.ParseJSONInt(params, "di_channel", base.DIChannel)
	if err != nil {
		return audio.AlsaSettings{}, err
	}
	return audio.ValidateAlsaSettings(device, rate, format, channels, diChannel)
}

// LevelCheck records a short 1..5s clip and reports per-channel peak/RMS stats.
func (m *Manager) LevelCheck(ctx context.Context, params map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reapFinishedClassicLocked()
	if m.activeProc != nil || (m.sess != nil && m.sess.job != nil) {
		return nil, library.NewError(409, "Recording is currently in progress")
	}
	base := audio.AlsaSettings{
		Device:       m.defaults.Device,
		Rate:         m.defaults.Rate,
		Format:       m.defaults.Format,
		AlsaChannels: m.defaults.AlsaChannels,
		DIChannel:    m.defaults.DIChannel,
	}
	if m.sess != nil {
		base = m.sess.alsa
	}
	alsa, err := parseAlsaParams(params, base)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	dur, err := input.ParseJSONInt(params, "duration_s", 2)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if dur < 1 || dur > 5 {
		return nil, library.NewError(400, "Level check duration must be 1..5 seconds")
	}

	var needPause bool
	if m.sess == nil {
		needPause, err = m.ensureReadyForCaptureLocked()
		if err != nil {
			return nil, err
		}
	} else {
		m.sess.lastActivity = m.now()
	}

	// Create temp directory BEFORE pausing pipedald.
	td, err := m.mkdirTemp("", "resomatcha-studio-lvl-*")
	if err != nil {
		return nil, library.NewError(500, fmt.Sprintf("Failed to create temporary directory: %v", err))
	}
	defer func() { _ = os.RemoveAll(td) }()

	tempPaused := false
	if needPause {
		if err := m.pauseHostLocked("level_check"); err != nil {
			return nil, err
		}
		tempPaused = true
	}

	var (
		resPayload     map[string]any
		primaryErr     error
		pipedalResumed bool
		resumeErr      string
	)
	func() {
		defer func() {
			if tempPaused {
				pipedalResumed, resumeErr = m.resumeHostLocked()
			}
		}()
		if tempPaused && m.settle > 0 {
			time.Sleep(m.settle)
		}
		wavPath := filepath.Join(td, "level.wav")
		duplex := m.startDuplexPlayback(alsa, dur, true)
		defer stopDuplexProc(duplex)

		rctx, cancel := context.WithTimeout(ctx, time.Duration(dur+15)*time.Second)
		defer cancel()
		cmd := exec.CommandContext(rctx, m.arecordCmd, m.buildArecordArgs(alsa, dur, wavPath)...)
		out, cerr := cmd.CombinedOutput()
		if cerr != nil {
			primaryErr = library.NewError(500, fmt.Sprintf("arecord failed: %s", strings.TrimSpace(string(out))))
			return
		}
		if fi, serr := os.Stat(wavPath); serr != nil || !fi.Mode().IsRegular() {
			primaryErr = library.NewError(500, fmt.Sprintf("arecord failed: produced no WAV file"))
			return
		}
		stats, serr := audio.AnalyzeMultichannelWAV(wavPath)
		if serr != nil {
			primaryErr = library.NewError(500, serr.Error())
			return
		}
		var diInfo any
		for _, c := range stats.PerChannel {
			if c.Channel == alsa.DIChannel {
				diInfo = c
				break
			}
		}
		resPayload = map[string]any{
			"ok":                true,
			"alsa":              alsa,
			"di_channel_stats":  diInfo,
			"sample_rate":       stats.SampleRate,
			"channels":          stats.Channels,
			"bits":              stats.Bits,
			"duration_s":        stats.DurationS,
			"suggested_channel": stats.SuggestedChannel,
			"per_channel":       stats.PerChannel,
		}
	}()

	if primaryErr != nil {
		if resumeErr != "" {
			suffix := fmt.Sprintf(" (%s)", resumeErr)
			if !pipedalResumed {
				suffix = fmt.Sprintf(" (and failed to restart PiPedal: %s)", resumeErr)
			}
			if le, ok := primaryErr.(*library.Error); ok {
				details := map[string]any{"resume_error": resumeErr, "pipedal_resumed": pipedalResumed}
				for k, v := range le.Details {
					details[k] = v
				}
				return nil, library.NewError(le.Status, le.Message+suffix, details)
			}
			return nil, library.NewError(500, fmt.Sprintf("Level check failed: %v%s", primaryErr, suffix), map[string]any{"resume_error": resumeErr, "pipedal_resumed": pipedalResumed})
		}
		return nil, primaryErr
	}

	resPayload["pipedal_integration"] = m.audioCtl != nil
	resPayload["pipedal_was_paused"] = tempPaused
	resPayload["pipedal_resumed"] = pipedalResumed
	if resumeErr != "" {
		resPayload["resume_error"] = resumeErr
	} else {
		resPayload["resume_error"] = nil
	}
	return resPayload, nil
}

// StartSession creates a new live capture session.
func (m *Manager) StartSession(params map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sess != nil {
		return nil, library.NewError(409, "A live capture session is already active")
	}
	rawMode, err := input.ParseJSONString(params, "mode", "guided", false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	mode := strings.ToLower(rawMode)
	inst, err := input.ParseJSONInt(params, "instrument", dsp.DefaultInstrumentID)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	pickup, err := input.ParseJSONInt(params, "pickup", dsp.DefaultPickupID)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	role, err := input.ParseJSONString(params, "role", dsp.DefaultRole, false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if err := dsp.ValidateRole(role); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	noise, err := input.ParseJSONFloat(params, "noise", dsp.DefaultNoiseDB)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	reference, err := input.ParseJSONBool(params, "reference", false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	noteDur, err := input.ParseJSONInt(params, "note_duration_s", m.defaults.NoteDurationS)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if noteDur != 2 && noteDur != 3 {
		return nil, library.NewError(400, "note_duration_s must be 2 or 3")
	}
	name, err := input.ParseJSONString(params, "name", "", true)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	subdir, err := input.ParseJSONString(params, "subdir", "", true)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	alsa, err := parseAlsaParams(params, audio.AlsaSettings{
		Device:       m.defaults.Device,
		Rate:         m.defaults.Rate,
		Format:       m.defaults.Format,
		AlsaChannels: m.defaults.AlsaChannels,
		DIChannel:    m.defaults.DIChannel,
	})
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	spec, err := (dsp.CaptureSettings{
		Mode:       mode,
		Instrument: inst,
		Pickup:     pickup,
		Noise:      noise,
		Channel:    alsa.DIChannel,
		Reference:  reference,
		SampleRate: alsa.Rate,
	}).Validate()
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}

	wasActive, err := m.ensureReadyForCaptureLocked()
	if err != nil {
		return nil, err
	}

	// Create temp dir BEFORE stopping pipedald.
	tmpDir, err := m.mkdirTemp("", "resomatcha-studio-live-*")
	if err != nil {
		return nil, library.NewError(500, fmt.Sprintf("Failed to create temporary capture directory: %v", err))
	}
	positions := make([]slotState, len(spec.Positions))
	for i, p := range spec.Positions {
		positions[i] = slotState{
			Index:  p.Index,
			String: p.String,
			Fret:   p.Fret,
			MIDI:   p.MIDI,
			Note:   p.Note,
			Hz:     p.Hz,
			Status: "pending",
		}
	}

	if wasActive {
		if err := m.pauseHostLocked("session"); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		if m.settle > 0 {
			time.Sleep(m.settle)
		}
	}

	m.sess = &liveSession{
		sessionID:        randomHex16(),
		mode:             mode,
		instrument:       inst,
		pickup:           pickup,
		role:             role,
		noise:            noise,
		name:             name,
		subdir:           subdir,
		reference:        reference,
		alsa:             alsa,
		noteDurationS:    noteDur,
		pipedalWasActive: wasActive,
		tmpDir:           tmpDir,
		positionCount:    spec.PositionCount,
		currentPosition:  1,
		positions:        positions,
		lastActivity:     m.now(),
	}
	return m.publicStateLocked(), nil
}

// On success the caller owns mu until the operation commits or a job takes over.
func (m *Manager) lockSession(id string) error {
	m.mu.Lock()
	if m.sess == nil || id == "" || id != m.sess.sessionID {
		m.mu.Unlock()
		return library.NewError(409, "Session changed. Refresh Studio.")
	}
	return nil
}

// SelectPosition changes the active guided position.
func (m *Manager) SelectPosition(id string, pos int) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	if m.sess.job != nil {
		m.mu.Unlock()
		return nil, library.NewError(409, "Recording in progress")
	}
	defer m.mu.Unlock()
	if m.sess == nil || m.sess.mode != "guided" {
		return nil, library.NewError(400, "No active guided session")
	}
	if pos < 1 || pos > m.sess.positionCount {
		return nil, library.NewError(400, "Position out of range")
	}
	m.sess.currentPosition = pos
	m.sess.lastActivity = m.now()
	return m.publicStateLocked(), nil
}

func findNextPending(positions []slotState, afterPos int) int {
	n := len(positions)
	for offset := 1; offset <= n; offset++ {
		idx := (afterPos - 1 + offset) % n
		if positions[idx].Status != "ok" {
			return idx + 1
		}
	}
	return afterPos
}

// RecordGuidedNote records one guided note and validates it via `resomatcha-dsp capture check-note`.
func (m *Manager) RecordGuidedNote(id string, ctx context.Context, position *int, noteDurationS *int) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	if m.sess == nil || m.sess.mode != "guided" {
		m.mu.Unlock()
		return nil, library.NewError(400, "No active guided session")
	}
	if m.sess.job != nil || m.activeProc != nil {
		m.mu.Unlock()
		return nil, library.NewError(409, "Another recording is already in progress")
	}
	pos := m.sess.currentPosition
	if position != nil {
		pos = *position
	}
	if pos < 1 || pos > m.sess.positionCount {
		m.mu.Unlock()
		return nil, library.NewError(400, "Position out of range")
	}
	if noteDurationS != nil {
		if *noteDurationS != 2 && *noteDurationS != 3 {
			m.mu.Unlock()
			return nil, library.NewError(400, "note_duration_s must be 2 or 3")
		}
		m.sess.noteDurationS = *noteDurationS
	}
	sess := m.sess

	sess.currentPosition = pos
	sess.lastActivity = m.now()
	alsa := sess.alsa
	dur := sess.noteDurationS
	inst := sess.instrument
	noise := sess.noise
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	job := &guidedJob{cancel: cancel, done: make(chan struct{})}
	job.phase.Store("preparing")
	sess.job = job
	wavPath := filepath.Join(sess.tmpDir, "take-"+randomHex16()+".wav")
	m.mu.Unlock()

	take, err := m.runGuided(ctx, job, alsa, dur, inst, pos, noise, wavPath)
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(wavPath)
		}
	}()
	if m.sess != sess {
		return nil, library.NewError(409, "Session changed")
	}
	sess.job = nil
	sess.lastActivity = m.now()
	if ctx.Err() != nil {
		return nil, library.NewError(409, "Recording canceled")
	}
	if err != nil {
		return nil, err
	}
	slot := &sess.positions[pos-1]
	if ok, _ := take["ok"].(bool); ok {
		previous := slot.WAV
		slot.WAV = &wavPath
		slot.Status = "ok"
		slot.Take = take
		keep = true
		if previous != nil {
			_ = os.Remove(*previous)
		}
		sess.currentPosition = findNextPending(sess.positions, pos)
	} else if slot.WAV == nil {
		slot.Status = "retry"
		slot.Take = take
	}
	sess.lastTake = take
	return m.publicStateLocked(), nil
}

// RetryPrevious marks the previous (or specified) position for retry.
func (m *Manager) RetryPrevious(id string, position *int) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	if m.sess.job != nil {
		m.mu.Unlock()
		return nil, library.NewError(409, "Recording in progress")
	}
	defer m.mu.Unlock()
	if m.sess == nil || m.sess.mode != "guided" {
		return nil, library.NewError(400, "No active guided session")
	}
	target := m.sess.currentPosition - 1
	if target < 1 {
		target = 1
	}
	if position != nil {
		target = *position
	}
	if target < 1 || target > m.sess.positionCount {
		return nil, library.NewError(400, "Position out of range")
	}
	slot := &m.sess.positions[target-1]
	if slot.WAV == nil {
		slot.Status = "retry"
	}
	m.sess.currentPosition = target
	m.sess.lastActivity = m.now()
	return m.publicStateLocked(), nil
}

// SkipPosition skips the current (or specified) guided position.
func (m *Manager) SkipPosition(id string, position *int) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	if m.sess.job != nil {
		m.mu.Unlock()
		return nil, library.NewError(409, "Recording in progress")
	}
	defer m.mu.Unlock()
	if m.sess == nil || m.sess.mode != "guided" {
		return nil, library.NewError(400, "No active guided session")
	}
	pos := m.sess.currentPosition
	if position != nil {
		pos = *position
	}
	if pos < 1 || pos > m.sess.positionCount {
		return nil, library.NewError(400, "Position out of range")
	}
	slot := &m.sess.positions[pos-1]
	if slot.Status != "ok" {
		slot.Status = "skipped"
	}
	m.sess.currentPosition = findNextPending(m.sess.positions, pos)
	m.sess.lastActivity = m.now()
	return m.publicStateLocked(), nil
}

// StartClassicRecording begins up to 80s of direct classic capture.
func (m *Manager) StartClassicRecording(id string) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	defer m.mu.Unlock()
	if m.sess == nil || m.sess.mode != "classic" {
		return nil, library.NewError(400, "No active classic session")
	}
	m.reapFinishedClassicLocked()
	if m.activeProc != nil {
		return nil, library.NewError(409, "Classic recording is already running")
	}
	wavPath := filepath.Join(m.sess.tmpDir, "classic-"+randomHex16()+".wav")
	duplex := m.startDuplexPlayback(m.sess.alsa, 85, true)
	ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	cmd := exec.CommandContext(ctx, m.arecordCmd, m.buildArecordArgs(m.sess.alsa, 80, wavPath)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = 2 * time.Second
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		cancel()
		stopDuplexProc(duplex)
		return nil, library.NewError(500, fmt.Sprintf("Failed to launch arecord: %v", err))
	}
	rp := &runningProc{cmd: cmd, done: make(chan struct{}), stdout: &outBuf, stderr: &errBuf}
	go func() {
		_ = cmd.Wait()
		cancel()
		close(rp.done)
	}()

	now := float64(time.Now().UnixNano()) / 1e9
	m.duplexCmd = duplex
	m.activeProc = rp
	m.sess.classicPending = wavPath
	m.sess.classicStartedAt = &now
	m.sess.classicStartedMono = time.Now()
	m.sess.classicRunning = true
	m.sess.classicDurationS = 0
	m.sess.classicError = ""
	m.sess.lastActivity = m.now()
	return m.publicStateLocked(), nil
}

// StopClassicRecording stops classic capture and analyzes the recorded WAV.
func (m *Manager) StopClassicRecording(id string) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	defer m.mu.Unlock()
	if m.sess == nil || m.sess.mode != "classic" {
		return nil, library.NewError(400, "No active classic session")
	}
	if m.activeProc != nil {
		if err := m.finishClassicLocked(true); err != nil {
			return nil, err
		}
	}
	if m.sess.classicError != "" {
		return nil, library.NewError(500, m.sess.classicError)
	}
	return m.publicStateLocked(), nil
}

// SaveSession invokes resomatcha-dsp capture on the recorded WAV(s), never unlinks destPath on failure, and releases audio.
func (m *Manager) SaveSession(id string, ctx context.Context, params map[string]any) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	defer m.mu.Unlock()
	if m.sess == nil {
		return nil, library.NewError(400, "No active capture session")
	}
	m.reapFinishedClassicLocked()
	if m.sess.job != nil || m.activeProc != nil {
		return nil, library.NewError(409, "Stop active recording before saving")
	}
	s := m.sess
	s.lastActivity = m.now()
	defer func() {
		if m.sess == s {
			s.lastActivity = m.now()
		}
	}()
	name, err := input.ParseJSONString(params, "name", s.name, true)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	role, err := input.ParseJSONString(params, "role", s.role, false)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	pickup, err := input.ParseJSONInt(params, "pickup", s.pickup)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	subdir, err := input.ParseJSONString(params, "subdir", s.subdir, true)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}
	reference, err := input.ParseJSONBool(params, "reference", s.reference)
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}

	if err := dsp.ValidateRole(role); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if _, err := (dsp.CaptureSettings{
		Mode:       s.mode,
		Instrument: s.instrument,
		Pickup:     pickup,
		Noise:      s.noise,
		Channel:    s.alsa.DIChannel,
		Reference:  reference,
		SampleRate: s.alsa.Rate,
	}).Validate(); err != nil {
		return nil, library.NewError(400, err.Error())
	}
	if name == "" {
		return nil, library.NewError(400, "Profile name is required")
	}

	var wavPaths []string
	if s.mode == "guided" {
		for _, p := range s.positions {
			if p.Status != "ok" || p.WAV == nil {
				return nil, library.NewError(400, fmt.Sprintf("Guided capture incomplete: missing position #%d", p.Index))
			}
			wavPaths = append(wavPaths, *p.WAV)
		}
	} else {
		if s.classicWav == "" || s.classicStats == nil {
			return nil, library.NewError(400, "Record audio before saving classic capture")
		}
		if fi, err := os.Stat(s.classicWav); err != nil || !fi.Mode().IsRegular() {
			return nil, library.NewError(400, "Record audio before saving classic capture")
		}
		wavPaths = []string{s.classicWav}
	}

	root, err := m.lib.EnsureLibraryDir()
	if err != nil {
		return nil, err
	}
	safeName := library.SanitizeFilename(name, "Profile")
	if safeName == "" {
		return nil, library.NewError(400, "Invalid profile name.")
	}
	if !strings.HasSuffix(strings.ToLower(safeName), ".gtprofile") {
		safeName += ".gtprofile"
	}
	relDir := subdir
	if relDir == "" {
		relDir = role
	}
	destPath, err := library.SafeResolveUnder(root, relDir+"/"+safeName, library.ResolveOptions{ForbidExists: true})
	if err != nil {
		return nil, err
	}
	captured := filepath.Join(s.tmpDir, "profile-"+randomHex16()+".gtprofile")
	defer os.Remove(captured)

	dspBin, rerr := m.lib.ResolveDSP()
	if rerr != nil {
		return nil, library.NewError(500, rerr.Error())
	}
	args, err := (dsp.CaptureOptions{
		Mode:       s.mode,
		Output:     captured,
		Instrument: s.instrument,
		Pickup:     pickup,
		Noise:      s.noise,
		Channel:    s.alsa.DIChannel,
		Reference:  reference,
		WAVs:       wavPaths,
	}).Args()
	if err != nil {
		return nil, library.NewError(400, err.Error())
	}

	stdoutStr, stderrStr, rc, rerr := dsp.Run(ctx, dspBin, 180*time.Second, args)
	if rerr != nil {
		return nil, library.NewError(500, rerr.Error())
	}
	if rc != 0 {
		// Never unlink destPath on failure.
		msg := strings.TrimSpace(stderrStr)
		if msg == "" {
			msg = strings.TrimSpace(stdoutStr)
		}
		if msg == "" {
			msg = "resomatcha-dsp capture save failed"
		}
		return nil, library.NewError(400, msg)
	}

	cliJSON := map[string]any{}
	lines := strings.Split(strings.TrimSpace(stdoutStr), "\n")
	if len(lines) > 0 {
		_ = json.Unmarshal([]byte(strings.TrimSpace(lines[len(lines)-1])), &cliJSON)
	}

	if shareErr := m.publishCapture(captured, destPath); shareErr != nil {
		return nil, shareErr
	}
	rootReal, _ := filepath.EvalSymlinks(root)
	relSaved, _ := filepath.Rel(rootReal, destPath)
	wasPaused := s.pipedalWasActive
	resumed, resumeErr := m.closeSessionLocked(true)
	var errPtr any
	if resumeErr != "" {
		errPtr = resumeErr
	}
	return map[string]any{
		"ok":                  true,
		"path":                filepath.ToSlash(relSaved),
		"capture":             cliJSON,
		"stdout":              strings.TrimSpace(stdoutStr),
		"stderr":              strings.TrimSpace(stderrStr),
		"pipedal_integration": m.audioCtl != nil,
		"pipedal_was_paused":  wasPaused,
		"pipedal_resumed":     resumed,
		"resume_error":        errPtr,
		"state":               m.publicStateLocked(),
	}, nil
}

// CancelSession terminates any recording and releases pipedald if we paused it.
func (m *Manager) CancelSession(id string) (map[string]any, error) {
	if err := m.lockSession(id); err != nil {
		return nil, err
	}
	defer m.mu.Unlock()
	wasPaused := m.sess.pipedalWasActive
	resumed, resumeErr := m.closeSessionLocked(true)
	var errPtr any
	if resumeErr != "" {
		errPtr = resumeErr
	}
	return map[string]any{
		"ok":                  true,
		"pipedal_integration": m.audioCtl != nil,
		"pipedal_was_paused":  wasPaused,
		"pipedal_resumed":     resumed,
		"resume_error":        errPtr,
		"state":               m.publicStateLocked(),
	}, nil
}
