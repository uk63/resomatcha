package session

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uk63/resomatcha/internal/library"
	"github.com/uk63/resomatcha/internal/recovery"
)

type mockController struct {
	mu               sync.Mutex
	active           bool
	statusErr        error
	stopErr          error
	startErr         error
	activeAfterStart *bool
	statusAfterStart error
	statusHits       int
	stopHits         int
	startHits        int
}

func (m *mockController) IsActive() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusHits++
	if m.statusErr != nil {
		return false, m.statusErr
	}
	return m.active, nil
}
func (m *mockController) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopHits++
	if m.stopErr != nil {
		return m.stopErr
	}
	m.active = false
	return nil
}
func (m *mockController) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startHits++
	if m.startErr != nil {
		return m.startErr
	}
	if m.activeAfterStart != nil {
		m.active = *m.activeAfterStart
	} else {
		m.active = true
	}
	if m.statusAfterStart != nil {
		m.statusErr = m.statusAfterStart
	}
	return nil
}
func (m *mockController) isActiveVal() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}
func (m *mockController) snapshot() (active bool, stopHits, startHits int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active, m.stopHits, m.startHits
}
func (m *mockController) counts() (statusHits, stopHits, startHits int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusHits, m.stopHits, m.startHits
}

type faultRecoveryStore struct {
	inner       *recovery.Store
	mu          sync.Mutex
	clearErr    error
	markErr     error
	hasErr      error
	clearHits   int
	markHits    int
	pendingHits int
}

func (f *faultRecoveryStore) Path() string { return f.inner.Path() }
func (f *faultRecoveryStore) MarkPaused(reason string) error {
	f.mu.Lock()
	f.markHits++
	err := f.markErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.inner.MarkPaused(reason)
}
func (f *faultRecoveryStore) Clear() error {
	f.mu.Lock()
	f.clearHits++
	err := f.clearErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.inner.Clear()
}
func (f *faultRecoveryStore) HasPending() (bool, error) {
	f.mu.Lock()
	f.pendingHits++
	err := f.hasErr
	f.mu.Unlock()
	if err != nil {
		return false, err
	}
	return f.inner.HasPending()
}

func mustPending(t *testing.T, s RecoveryStore) bool {
	t.Helper()
	p, err := s.HasPending()
	if err != nil {
		t.Fatalf("unexpected HasPending error: %v", err)
	}
	return p
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestTempDirFailureLeavesPipedaldRunning(t *testing.T) {
	tmp := t.TempDir()
	ctl := &mockController{active: true}
	store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl,
		RecoveryStore: store,
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
		MkdirTempFunc: func(dir, pattern string) (string, error) {
			return "", errors.New("no space left on device")
		},
	})
	defer mgr.CleanupOnExit()

	if _, err := mgr.StartSession(map[string]any{"mode": "guided"}); err == nil {
		t.Fatalf("expected StartSession failure on mkdir error")
	}
	if !ctl.isActiveVal() || ctl.stopHits != 0 || mustPending(t, store) {
		t.Fatalf("pipedald must not be stopped if temp dir fails: active=%v stopHits=%d pending=%v", ctl.isActiveVal(), ctl.stopHits, mustPending(t, store))
	}

	if _, err := mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1}); err == nil {
		t.Fatalf("expected LevelCheck failure on mkdir error")
	}
	if !ctl.isActiveVal() || ctl.stopHits != 0 {
		t.Fatalf("pipedald must not be stopped on LevelCheck mkdir failure")
	}
}

func TestOriginallyStoppedNeverStarted(t *testing.T) {
	tmp := t.TempDir()
	ctl := &mockController{active: false}
	store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl,
		RecoveryStore: store,
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
	})
	defer mgr.CleanupOnExit()

	st, err := mgr.StartSession(map[string]any{"mode": "classic"})
	if err != nil {
		t.Fatalf("StartSession failed: %v", err)
	}
	if st["pipedal_state"] != PiPedalStateInactive || st["pipedal_paused"] != false {
		t.Fatalf("unexpected state for originally stopped PiPedal: %+v", st)
	}
	res, _ := mgr.CancelSession(mgr.sess.sessionID)
	if ctl.startHits != 0 || ctl.isActiveVal() || res["pipedal_was_paused"] != false {
		t.Fatalf("originally stopped pipedald must never be started: startHits=%d active=%v res=%+v", ctl.startHits, ctl.isActiveVal(), res)
	}
}

func TestLevelCheckSurfacesResumeErrorAndRecoversOnStartup(t *testing.T) {
	tmp := t.TempDir()
	ctl := &mockController{active: true, startErr: errors.New("systemd down")}
	statePath := filepath.Join(tmp, "paused.json")
	store := recovery.NewStore(statePath)
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl,
		RecoveryStore: store,
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
	})

	_, err := mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1})
	if err == nil || !strings.Contains(err.Error(), "systemd down") {
		t.Fatalf("expected resume error surfaced in LevelCheck error, got %v", err)
	}
	if !mustPending(t, store) {
		t.Fatalf("expected pending recovery marker after failed restart")
	}
	st := mgr.GetStatus()
	if re, _ := st["resume_error"].(string); !strings.Contains(re, "systemd down") || st["pipedal_state"] != PiPedalStateResumeFailed {
		t.Fatalf("expected resume_failed + resume_error in status, got %+v", st)
	}
	// GET /api/live/status must NOT delete marker or clear resume_error even if pipedald later becomes active.
	ctl.mu.Lock()
	ctl.active = true
	ctl.mu.Unlock()
	st2 := mgr.GetStatus()
	if st2["pipedal_state"] != PiPedalStateResumeFailed || !mustPending(t, store) {
		t.Fatalf("GetStatus unexpectedly cleared resume_failed or deleted marker: %+v", st2)
	}
	ctl.mu.Lock()
	ctl.active = false
	ctl.mu.Unlock()
	mgr.CleanupOnExit()

	// Simulate fresh restart after systemd recovers: stale pause marker must auto-start pipedald.
	ctl2 := &mockController{active: false}
	mgr2 := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl2,
		RecoveryStore: recovery.NewStore(statePath),
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
	})
	defer mgr2.CleanupOnExit()
	if !ctl2.isActiveVal() || ctl2.startHits != 1 || mustPending(t, store) {
		t.Fatalf("startup recovery failed: active=%v startHits=%d pending=%v", ctl2.isActiveVal(), ctl2.startHits, mustPending(t, store))
	}
}

func TestStatusFailureRejectsCaptureWithoutSideEffects(t *testing.T) {
	tmp := t.TempDir()
	arecordLog := filepath.Join(tmp, "arecord.log")
	aplayLog := filepath.Join(tmp, "aplay.log")
	arecordBin := filepath.Join(tmp, "arecord")
	aplayBin := filepath.Join(tmp, "aplay")
	if err := os.WriteFile(arecordBin, []byte("#!/bin/sh\necho ran >> '"+arecordLog+"'\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aplayBin, []byte("#!/bin/sh\necho ran >> '"+aplayLog+"'\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	tmpBase := filepath.Join(tmp, "tmp-captures")
	if err := os.MkdirAll(tmpBase, 0o700); err != nil {
		t.Fatal(err)
	}
	ctl := &mockController{statusErr: errors.New("Failed to connect to bus: /run/dbus/system_bus_socket")}
	store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
	mgr := NewManager(Config{
		Lib:            library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:       ctl,
		RecoveryStore:  store,
		Logger:         discardLogger(),
		ArecordCmd:     arecordBin,
		AplayCmd:       aplayBin,
		DuplexPlayback: true,
		MkdirTempFunc:  func(_, pattern string) (string, error) { return os.MkdirTemp(tmpBase, pattern) },
	})
	defer mgr.CleanupOnExit()

	st := mgr.GetStatus()
	if st["pipedal_integration"] != true || st["pipedal_state"] != PiPedalStateUnknown || st["pipedal_active"] != false {
		t.Fatalf("unexpected status on IsActive error: %+v", st)
	}
	if errMsg, _ := st["pipedal_error"].(string); strings.Contains(errMsg, "/run/dbus") {
		t.Fatalf("internal path leaked in pipedal_error: %q", errMsg)
	}

	// StartSession must return 503 with zero side effects.
	_, err := mgr.StartSession(map[string]any{"mode": "guided"})
	var le *library.Error
	if !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("StartSession on status error: got %v, want HTTP 503", err)
	}
	// LevelCheck outside session must return 503 with zero side effects.
	_, err = mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1})
	if !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("LevelCheck on status error: got %v, want HTTP 503", err)
	}
	if _, stopHits, startHits := ctl.snapshot(); stopHits != 0 || startHits != 0 {
		t.Fatalf("Stop/Start called on status error: stop=%d start=%d", stopHits, startHits)
	}
	if _, err := os.Stat(arecordLog); !os.IsNotExist(err) {
		t.Fatal("arecord was invoked despite status error")
	}
	if _, err := os.Stat(aplayLog); !os.IsNotExist(err) {
		t.Fatal("aplay was invoked despite status error")
	}
	if _, err := os.Lstat(store.Path()); !os.IsNotExist(err) {
		t.Fatal("recovery marker created despite status error")
	}
	if entries, _ := os.ReadDir(tmpBase); len(entries) != 0 {
		t.Fatalf("temp directories left behind: %v", entries)
	}

	// Once status error resolves, status returns to Active and StartSession succeeds.
	ctl.mu.Lock()
	ctl.statusErr = nil
	ctl.active = true
	ctl.mu.Unlock()
	stOK := mgr.GetStatus()
	if stOK["pipedal_state"] != PiPedalStateActive || stOK["pipedal_active"] != true {
		t.Fatalf("expected active after status error resolved, got %+v", stOK)
	}
	sess, err := mgr.StartSession(map[string]any{"mode": "guided"})
	if err != nil {
		t.Fatalf("StartSession after recovery failed: %v", err)
	}
	// Inside an active session that paused PiPedal, a transient status error must NOT block LevelCheck.
	ctl.mu.Lock()
	ctl.statusErr = errors.New("dbus transient")
	ctl.mu.Unlock()
	_, _ = mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1})
	if _, err := os.Stat(arecordLog); err != nil {
		t.Fatalf("LevelCheck inside active session should have invoked arecord: %v", err)
	}
	ctl.mu.Lock()
	ctl.statusErr = nil
	ctl.mu.Unlock()
	if _, err := mgr.CancelSession(sess["session_id"].(string)); err != nil {
		t.Fatalf("CancelSession failed: %v", err)
	}
}

func TestCorruptAndUnresolvedMarkerHandling(t *testing.T) {
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "paused.json")
	corruptContent := `{"pipedal_was_active":true`
	if err := os.WriteFile(statePath, []byte(corruptContent), 0o600); err != nil {
		t.Fatal(err)
	}
	arecordLog := filepath.Join(tmp, "arecord.log")
	arecordBin := filepath.Join(tmp, "arecord")
	if err := os.WriteFile(arecordBin, []byte("#!/bin/sh\necho ran >> '"+arecordLog+"'\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctl := &mockController{active: true}
	store := recovery.NewStore(statePath)
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl,
		RecoveryStore: store,
		Logger:        discardLogger(),
		ArecordCmd:    arecordBin,
	})
	defer mgr.CleanupOnExit()

	// Startup must NOT delete corrupt marker and must NOT call Start/Stop.
	if _, stopHits, startHits := ctl.snapshot(); stopHits != 0 || startHits != 0 {
		t.Fatalf("corrupt marker triggered host control: stop=%d start=%d", stopHits, startHits)
	}
	st := mgr.GetStatus()
	if st["pipedal_state"] != PiPedalStateRecoveryError || st["recovery_error"] == nil {
		t.Fatalf("expected recovery_error for corrupt marker, got %+v", st)
	}
	if raw, err := os.ReadFile(statePath); err != nil || string(raw) != corruptContent {
		t.Fatalf("corrupt marker was altered or deleted: err=%v content=%q", err, string(raw))
	}
	// StartSession and LevelCheck must return 503 without overwriting marker or invoking arecord.
	var le *library.Error
	if _, err := mgr.StartSession(map[string]any{"mode": "guided"}); !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("expected 503 on StartSession with corrupt marker, got %v", err)
	}
	if _, err := mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1}); !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("expected 503 on LevelCheck with corrupt marker, got %v", err)
	}
	if _, err := os.Stat(arecordLog); !os.IsNotExist(err) {
		t.Fatal("arecord invoked with corrupt marker")
	}
	if raw, err := os.ReadFile(statePath); err != nil || string(raw) != corruptContent {
		t.Fatalf("corrupt marker overwritten: err=%v content=%q", err, string(raw))
	}

	// After administrator removes corrupt marker, Studio returns cleanly to active and allows capture.
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	stFixed := mgr.GetStatus()
	if stFixed["pipedal_state"] != PiPedalStateActive || stFixed["recovery_error"] != nil {
		t.Fatalf("expected active after removing corrupt marker, got %+v", stFixed)
	}
	sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
	if err != nil {
		t.Fatalf("StartSession after marker fix failed: %v", err)
	}
	if _, err := mgr.CancelSession(sess["session_id"].(string)); err != nil {
		t.Fatalf("CancelSession failed: %v", err)
	}
}

func TestClearFailurePropagatedAndDistinguishedFromHostActive(t *testing.T) {
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "paused.json")
	inner := recovery.NewStore(statePath)
	if err := inner.MarkPaused("session"); err != nil {
		t.Fatal(err)
	}
	faultStore := &faultRecoveryStore{inner: inner, clearErr: errors.New("read-only filesystem")}
	ctl := &mockController{active: true}

	// Startup recovery: host already active -> must NOT restart, attempts Clear() -> fails -> recovery_error!
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      ctl,
		RecoveryStore: faultStore,
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
	})
	defer mgr.CleanupOnExit()

	if _, _, startHits := ctl.snapshot(); startHits != 0 {
		t.Fatalf("must not restart already-active pipedald, startHits=%d", startHits)
	}
	st := mgr.GetStatus()
	if st["pipedal_state"] != PiPedalStateRecoveryError || st["pipedal_active"] != true || st["recovery_pending"] != true {
		t.Fatalf("expected recovery_error with pipedal_active=true & recovery_pending=true, got %+v", st)
	}
	// GetStatus must not invoke Clear() as a side effect.
	faultStore.mu.Lock()
	clearsBefore := faultStore.clearHits
	faultStore.mu.Unlock()
	_ = mgr.GetStatus()
	faultStore.mu.Lock()
	clearsAfter := faultStore.clearHits
	faultStore.mu.Unlock()
	if clearsAfter != clearsBefore {
		t.Fatalf("GetStatus unexpectedly invoked Clear(): %d -> %d", clearsBefore, clearsAfter)
	}

	// Retry while Clear() still fails -> 503.
	var le *library.Error
	if _, err := mgr.StartSession(map[string]any{"mode": "classic"}); !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("expected 503 while Clear fails, got %v", err)
	}
	// Once Clear() fault is fixed, retry clears marker without restarting active pipedald and starts session cleanly.
	faultStore.mu.Lock()
	faultStore.clearErr = nil
	faultStore.mu.Unlock()
	sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
	if err != nil {
		t.Fatalf("StartSession failed after Clear fault resolved: %v", err)
	}
	if _, err := mgr.CancelSession(sess["session_id"].(string)); err != nil {
		t.Fatalf("CancelSession failed: %v", err)
	}
	if stFinal := mgr.GetStatus(); stFinal["pipedal_state"] != PiPedalStateActive || mustPending(t, inner) {
		t.Fatalf("unexpected final state: %+v", stFinal)
	}
}

func TestStartupRecoveryWithStatusFailureAndPostStartUnconfirmed(t *testing.T) {
	t.Run("status_error_retains_marker", func(t *testing.T) {
		tmp := t.TempDir()
		store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
		if err := store.MarkPaused("session"); err != nil {
			t.Fatal(err)
		}
		ctl := &mockController{statusErr: errors.New("dbus unavailable")}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()
		if _, stopHits, startHits := ctl.snapshot(); stopHits != 0 || startHits != 0 {
			t.Fatalf("status error must not call Stop/Start: stop=%d start=%d", stopHits, startHits)
		}
		if !mustPending(t, store) {
			t.Fatal("marker was deleted despite status failure")
		}
		st := mgr.GetStatus()
		if st["pipedal_state"] != PiPedalStateUnknown || st["recovery_pending"] != true {
			t.Fatalf("expected unknown + recovery_pending=true, got %+v", st)
		}
	})

	t.Run("start_succeeds_but_not_active_retains_marker", func(t *testing.T) {
		tmp := t.TempDir()
		store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
		if err := store.MarkPaused("session"); err != nil {
			t.Fatal(err)
		}
		stayInactive := false
		ctl := &mockController{active: false, activeAfterStart: &stayInactive}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()
		if !mustPending(t, store) {
			t.Fatal("marker was cleared even though pipedald remained inactive after Start")
		}
		st := mgr.GetStatus()
		if st["pipedal_state"] != PiPedalStateResumeFailed || st["recovery_pending"] != true {
			t.Fatalf("expected resume_failed + recovery_pending=true, got %+v", st)
		}
	})
}

func TestStandaloneModeZeroHelperCallsAndUnresolvedMarkerGuard(t *testing.T) {
	tmp := t.TempDir()
	store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
	mgr := NewManager(Config{
		Lib:           library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:      nil, // Standalone non-integrated mode
		RecoveryStore: store,
		Logger:        discardLogger(),
		ArecordCmd:    "/bin/false",
	})
	defer mgr.CleanupOnExit()

	if mgr.PiPedalIntegration() {
		t.Fatal("expected PiPedalIntegration() == false")
	}
	st := mgr.GetStatus()
	if st["pipedal_integration"] != false || st["pipedal_state"] != PiPedalStateUnavailable || st["pipedal_active"] != false {
		t.Fatalf("unexpected standalone idle status: %+v", st)
	}
	// Standalone ALSA session start/cancel works without PiPedal and creates no pause marker.
	sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
	if err != nil {
		t.Fatalf("standalone StartSession failed: %v", err)
	}
	if sess["pipedal_integration"] != false || sess["pipedal_state"] != PiPedalStateUnavailable || sess["pipedal_paused"] != false {
		t.Fatalf("unexpected standalone active session status: %+v", sess)
	}
	if mustPending(t, store) {
		t.Fatal("standalone session must not write recovery marker")
	}
	can, err := mgr.CancelSession(sess["session_id"].(string))
	if err != nil || can["pipedal_was_paused"] != false || can["pipedal_resumed"] != false {
		t.Fatalf("unexpected standalone CancelSession result: res=%+v err=%v", can, err)
	}

	// If an unresolved valid marker remains after integration is disabled, do NOT ignore or delete it!
	if err := store.MarkPaused("session"); err != nil {
		t.Fatal(err)
	}
	stWarn := mgr.GetStatus()
	if stWarn["pipedal_integration"] != false || stWarn["pipedal_state"] != PiPedalStateRecoveryError || stWarn["recovery_pending"] != true {
		t.Fatalf("expected recovery_error for leftover marker in standalone mode, got %+v", stWarn)
	}
	var le *library.Error
	if _, err := mgr.StartSession(map[string]any{"mode": "classic"}); !errors.As(err, &le) || le.Status != 503 {
		t.Fatalf("expected 503 in standalone mode with unresolved marker, got %v", err)
	}
	if !mustPending(t, store) {
		t.Fatal("standalone mode deleted unresolved recovery marker")
	}
}

func TestConcurrentStatusWatchdogAndExitRaceFree(t *testing.T) {
	tmp := t.TempDir()
	ctl := &mockController{active: true}
	store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
	mgr := NewManager(Config{
		Lib:              library.NewService(tmp, tmp, tmp, nil),
		AudioCtl:         ctl,
		RecoveryStore:    store,
		Logger:           discardLogger(),
		ArecordCmd:       "/bin/false",
		WatchdogInterval: 5 * time.Millisecond,
		Timeout:          10 * time.Minute,
	})
	sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				_ = mgr.GetStatus()
				time.Sleep(time.Millisecond)
			}
		}()
	}
	time.Sleep(15 * time.Millisecond)
	mgr.CleanupOnExit()
	wg.Wait()
	if !ctl.isActiveVal() || mustPending(t, store) {
		t.Fatalf("expected clean exit recovery: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, store))
	}
}

func TestPreCaptureSafetyMatrixNeverImplicitlyStartsPiPedal(t *testing.T) {
	makeRecorder := func(t *testing.T, dir string) (string, string) {
		t.Helper()
		logPath := filepath.Join(dir, "arecord.log")
		binPath := filepath.Join(dir, "arecord")
		script := "#!/bin/sh\necho ran >> '" + logPath + "'\nexit 1\n"
		if err := os.WriteFile(binPath, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return binPath, logPath
	}

	// Row: Integrated + valid unresolved marker + PiPedal Inactive -> MUST return 503 and NEVER call Start().
	t.Run("integrated_valid_marker_inactive_returns_503_and_forbids_start", func(t *testing.T) {
		tmp := t.TempDir()
		arecordBin, arecordLog := makeRecorder(t, tmp)
		statePath := filepath.Join(tmp, "paused.json")
		store := recovery.NewStore(statePath)

		// Start cleanly with no marker so NewManager startup recovery does not run yet.
		ctl := &mockController{active: false}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    arecordBin,
		})
		defer func() {
			// Clear marker before CleanupOnExit so deferred exit recovery doesn't mutate counts during checks.
			_ = store.Clear()
			mgr.CleanupOnExit()
		}()

		// Now plant a valid unresolved pause marker while PiPedal is Inactive.
		if err := store.MarkPaused("stale_session"); err != nil {
			t.Fatal(err)
		}

		// GET /api/live/status must stay read-only and report recovery_error without calling Start.
		st := mgr.GetStatus()
		if st["pipedal_state"] != PiPedalStateRecoveryError || st["recovery_pending"] != true || st["pipedal_active"] != false {
			t.Fatalf("unexpected status: %+v", st)
		}
		_, stopBefore, startBefore := ctl.counts()
		if stopBefore != 0 || startBefore != 0 {
			t.Fatalf("GetStatus triggered host control: stop=%d start=%d", stopBefore, startBefore)
		}

		// StartSession -> 503, Start NOT called, Stop NOT called, exactly 1 IsActive call, marker preserved.
		ctl.mu.Lock()
		ctl.statusHits = 0
		ctl.mu.Unlock()
		var le *library.Error
		if _, err := mgr.StartSession(map[string]any{"mode": "classic"}); !errors.As(err, &le) || le.Status != 503 {
			t.Fatalf("StartSession: got %v, want 503", err)
		}
		sHits, stopHits, startHits := ctl.counts()
		if sHits != 1 || stopHits != 0 || startHits != 0 {
			t.Fatalf("StartSession counts = (status=%d, stop=%d, start=%d), want (1, 0, 0)", sHits, stopHits, startHits)
		}
		if !mustPending(t, store) {
			t.Fatal("StartSession deleted unresolved marker while host inactive")
		}

		// LevelCheck -> 503, Start NOT called, Stop NOT called, exactly 1 IsActive call, arecord NOT called.
		ctl.mu.Lock()
		ctl.statusHits = 0
		ctl.mu.Unlock()
		if _, err := mgr.LevelCheck(context.Background(), map[string]any{"duration_s": 1}); !errors.As(err, &le) || le.Status != 503 {
			t.Fatalf("LevelCheck: got %v, want 503", err)
		}
		sHits, stopHits, startHits = ctl.counts()
		if sHits != 1 || stopHits != 0 || startHits != 0 {
			t.Fatalf("LevelCheck counts = (status=%d, stop=%d, start=%d), want (1, 0, 0)", sHits, stopHits, startHits)
		}
		if !mustPending(t, store) {
			t.Fatal("LevelCheck deleted unresolved marker while host inactive")
		}
		if _, err := os.Stat(arecordLog); !os.IsNotExist(err) {
			t.Fatal("arecord was invoked despite unresolved marker + inactive host")
		}
	})

	// Row: Integrated + valid unresolved marker + PiPedal Active -> clears marker once, single IsActive call, Start NOT called, proceeds.
	t.Run("integrated_valid_marker_active_clears_once_and_allows_without_duplicate_status", func(t *testing.T) {
		tmp := t.TempDir()
		statePath := filepath.Join(tmp, "paused.json")
		store := recovery.NewStore(statePath)
		ctl := &mockController{active: true}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()

		if err := store.MarkPaused("stale_session"); err != nil {
			t.Fatal(err)
		}
		ctl.mu.Lock()
		ctl.statusHits, ctl.stopHits, ctl.startHits = 0, 0, 0
		ctl.mu.Unlock()

		sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatalf("StartSession failed when host is active with valid marker: %v", err)
		}
		sHits, stopHits, startHits := ctl.counts()
		if sHits != 1 || stopHits != 1 || startHits != 0 {
			t.Fatalf("StartSession counts = (status=%d, stop=%d, start=%d), want (1, 1, 0)", sHits, stopHits, startHits)
		}
		if sess["pipedal_state"] != PiPedalStatePaused || sess["pipedal_paused"] != true {
			t.Fatalf("unexpected session state: %+v", sess)
		}
		if _, err := mgr.CancelSession(sess["session_id"].(string)); err != nil {
			t.Fatalf("CancelSession failed: %v", err)
		}
		if st := mgr.GetStatus(); st["pipedal_state"] != PiPedalStateActive || mustPending(t, store) {
			t.Fatalf("expected clean active state after cancel: %+v", st)
		}
	})

	// Row: Integrated + no marker + Active / Inactive -> single IsActive call each, no redundant queries.
	t.Run("integrated_no_marker_single_status_query", func(t *testing.T) {
		tmp := t.TempDir()
		store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
		ctl := &mockController{active: false}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()

		ctl.mu.Lock()
		ctl.statusHits, ctl.stopHits, ctl.startHits = 0, 0, 0
		ctl.mu.Unlock()
		sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatalf("StartSession (inactive) failed: %v", err)
		}
		if sHits, stopHits, startHits := ctl.counts(); sHits != 1 || stopHits != 0 || startHits != 0 {
			t.Fatalf("inactive StartSession counts = (%d, %d, %d), want (1, 0, 0)", sHits, stopHits, startHits)
		}
		_, _ = mgr.CancelSession(sess["session_id"].(string))

		ctl.mu.Lock()
		ctl.active = true
		ctl.statusHits, ctl.stopHits, ctl.startHits = 0, 0, 0
		ctl.mu.Unlock()
		sess2, err := mgr.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatalf("StartSession (active) failed: %v", err)
		}
		if sHits, stopHits, startHits := ctl.counts(); sHits != 1 || stopHits != 1 || startHits != 0 {
			t.Fatalf("active StartSession counts = (%d, %d, %d), want (1, 1, 0)", sHits, stopHits, startHits)
		}
		_, _ = mgr.CancelSession(sess2["session_id"].(string))
	})

	// Row: Prior resume failure + host still Inactive -> 503 and Start NOT called; once host externally becomes Active -> error cleared & capture allowed.
	t.Run("prior_resume_failure_inactive_forbids_start_then_recovers_when_active", func(t *testing.T) {
		tmp := t.TempDir()
		store := recovery.NewStore(filepath.Join(tmp, "paused.json"))
		ctl := &mockController{active: true, startErr: errors.New("systemd down")}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: store,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()

		sess, err := mgr.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatal(err)
		}
		can, err := mgr.CancelSession(sess["session_id"].(string))
		if err != nil || can["pipedal_resumed"] != false {
			t.Fatalf("expected resume failure on cancel, got res=%+v err=%v", can, err)
		}

		// Even after systemd starts working again, StartSession must NOT implicitly call Start() while host is Inactive.
		ctl.mu.Lock()
		ctl.startErr = nil
		ctl.statusHits, ctl.stopHits, ctl.startHits = 0, 0, 0
		ctl.mu.Unlock()

		var le *library.Error
		if _, err := mgr.StartSession(map[string]any{"mode": "classic"}); !errors.As(err, &le) || le.Status != 503 {
			t.Fatalf("expected 503 while unresolved resume failure + inactive host, got %v", err)
		}
		if sHits, stopHits, startHits := ctl.counts(); sHits != 1 || stopHits != 0 || startHits != 0 {
			t.Fatalf("counts = (%d, %d, %d), want (1, 0, 0)", sHits, stopHits, startHits)
		}

		// Administrator manually restarts PiPedal -> now Active -> next StartSession clears marker & lastResumeError and succeeds.
		ctl.mu.Lock()
		ctl.active = true
		ctl.statusHits, ctl.stopHits, ctl.startHits = 0, 0, 0
		ctl.mu.Unlock()
		sess2, err := mgr.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatalf("expected StartSession to succeed after admin restarted PiPedal: %v", err)
		}
		if sHits, stopHits, startHits := ctl.counts(); sHits != 1 || stopHits != 1 || startHits != 0 {
			t.Fatalf("recovery StartSession counts = (%d, %d, %d), want (1, 1, 0)", sHits, stopHits, startHits)
		}
		if _, err := mgr.CancelSession(sess2["session_id"].(string)); err != nil {
			t.Fatal(err)
		}
		if st := mgr.GetStatus(); st["pipedal_state"] != PiPedalStateActive || st["resume_error"] != nil {
			t.Fatalf("expected clean active status after recovery, got %+v", st)
		}
	})

	// MarkPaused failure must NEVER stop PiPedal.
	t.Run("mark_paused_failure_leaves_pipedald_running", func(t *testing.T) {
		tmp := t.TempDir()
		inner := recovery.NewStore(filepath.Join(tmp, "paused.json"))
		faultStore := &faultRecoveryStore{inner: inner, markErr: errors.New("disk full")}
		ctl := &mockController{active: true}
		mgr := NewManager(Config{
			Lib:           library.NewService(tmp, tmp, tmp, nil),
			AudioCtl:      ctl,
			RecoveryStore: faultStore,
			Logger:        discardLogger(),
			ArecordCmd:    "/bin/false",
		})
		defer mgr.CleanupOnExit()

		var le *library.Error
		if _, err := mgr.StartSession(map[string]any{"mode": "classic"}); !errors.As(err, &le) || le.Status != 500 {
			t.Fatalf("expected 500 when MarkPaused fails, got %v", err)
		}
		if active, stopHits, startHits := ctl.snapshot(); !active || stopHits != 0 || startHits != 0 {
			t.Fatalf("MarkPaused failure must not stop PiPedal: active=%v stop=%d start=%d", active, stopHits, startHits)
		}
	})
}
