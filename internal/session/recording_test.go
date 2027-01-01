package session

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/uk63/resomatcha/internal/library"
	"github.com/uk63/resomatcha/internal/recovery"
)

func fixture(t *testing.T, mode string, duplex bool) (*Manager, string) {
	t.Helper()
	d := t.TempDir()
	script := func(name, body string) string {
		path := filepath.Join(d, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nset -e\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Setenv("TEST_LOG", d)
	recorder := script("recorder", `touch "$TEST_LOG/started"
 for last do :; done
 printf broken > "$last"
 exit 1`)
	player := script("player", `touch "$TEST_LOG/warming"
 exec sleep 20`)
	m := NewManager(Config{Lib: library.NewService(d, d, d, nil), AudioCtl: &mockController{active: true}, ArecordCmd: recorder, AplayCmd: player, DuplexPlayback: duplex, DuplexWarmup: 10 * time.Second})
	t.Cleanup(m.CleanupOnExit)
	st, err := m.StartSession(map[string]any{"mode": mode})
	if err != nil {
		t.Fatal(err)
	}
	return m, st["session_id"].(string)
}

func TestFailedRetakeKeepsAcceptedTake(t *testing.T) {
	m, id := fixture(t, "guided", false)
	p := filepath.Join(m.sess.tmpDir, "pos_01.wav")
	if err := os.WriteFile(p, []byte("accepted"), 0600); err != nil {
		t.Fatal(err)
	}
	slot := &m.sess.positions[0]
	slot.Status = "ok"
	slot.WAV = &p
	if _, err := m.RetryPrevious(id, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordGuidedNote(id, context.Background(), nil, nil); err == nil {
		t.Fatal("failed take accepted")
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "accepted" || slot.Status != "ok" || slot.WAV == nil || *slot.WAV != p {
		t.Fatal("lost previous take")
	}
}

func TestFailedClassicNeverReady(t *testing.T) {
	m, id := fixture(t, "classic", false)
	if _, err := m.StartClassicRecording(id); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		s := m.GetStatus()
		if s["status"] != "recording" {
			c := s["classic"].(map[string]any)
			if s["ready_to_save"] == true || c["has_take"] == true || c["error"] == "" {
				t.Fatal("invalid Classic result", c)
			}
			if _, err := m.SaveSession(id, context.Background(), map[string]any{"name": "bad"}); err == nil {
				t.Fatal("invalid take saved")
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("recorder timeout")
}

func TestCancelDuringWarmup(t *testing.T) {
	m, id := fixture(t, "guided", true)
	result := make(chan error, 1)
	go func() { _, err := m.RecordGuidedNote(id, context.Background(), nil, nil); result <- err }()
	for until := time.Now().Add(3 * time.Second); ; {
		if _, err := os.Stat(filepath.Join(m.lib.BuildDir, "warming")); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("no warmup")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := m.SelectPosition(id, 2); err == nil {
		t.Error("busy select")
	}
	if _, err := m.SkipPosition(id, nil); err == nil {
		t.Error("busy skip")
	}
	if _, err := m.RetryPrevious(id, nil); err == nil {
		t.Error("busy retry")
	}
	if _, err := m.LevelCheck(context.Background(), nil); err == nil {
		t.Error("busy level check")
	}
	res, err := m.CancelSession(id)
	if err != nil || res["pipedal_resumed"] != true {
		t.Fatal(err, res)
	}
	select {
	case e := <-result:
		if e == nil {
			t.Fatal("canceled job succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("job did not exit")
	}
	if _, err := os.Stat(filepath.Join(m.lib.BuildDir, "started")); !os.IsNotExist(err) {
		t.Fatal("recorder launched")
	}
	if _, err := m.StartSession(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CancelSession(id); err == nil {
		t.Fatal("stale cancellation accepted")
	}
}

func TestIndependentSnapshot(t *testing.T) {
	m, id := fixture(t, "guided", false)
	m.sess.positions[0].Take = map[string]any{"nested": []any{true}}
	st := m.GetStatus()
	slots := st["positions"].([]slotState)
	slots[0].Take["nested"].([]any)[0] = false
	if m.sess.positions[0].Take["nested"].([]any)[0] != true {
		t.Fatal("shared take")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_, _ = json.Marshal(m.GetStatus())
		}
	}()
	for i := 0; i < 50; i++ {
		_, _ = m.RetryPrevious(id, nil)
		_, _ = m.SkipPosition(id, nil)
	}
	<-done
	if slots[0].Status != "pending" {
		t.Fatal("shared slot")
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t0 time.Time) *fakeClock {
	return &fakeClock{now: t0}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

type publishHook struct {
	mu sync.Mutex
	fn func(source, dest string) error
}

func newPublishHook() *publishHook {
	return &publishHook{fn: library.PublishCapture}
}

func (h *publishHook) Set(fn func(source, dest string) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if fn == nil {
		h.fn = library.PublishCapture
	} else {
		h.fn = fn
	}
}

func (h *publishHook) Call(source, dest string) error {
	h.mu.Lock()
	fn := h.fn
	h.mu.Unlock()
	return fn(source, dest)
}

type saveFixtureOpts struct {
	startFail        bool
	timeout          time.Duration
	clock            *fakeClock
	watchdogInterval time.Duration
	publish          *publishHook
}

func saveFixtureWithOpts(t *testing.T, mode string, opts saveFixtureOpts) (*Manager, string, *mockController, *recovery.Store) {
	t.Helper()
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	libDir := filepath.Join(root, "lib")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Stub resomatcha-dsp that writes a valid minimal GTP1 profile to $3 (capture classic/guided OUTPUT ...).
	dspStub := filepath.Join(buildDir, "resomatcha-dsp")
	script := `#!/bin/sh
set -e
if [ "$1" = "capture" ]; then
  out="$3"
  printf 'GTP1 83 1 0.1\n1\n2\n3\n4\n' > "$out"
  printf '{"valid_notes":36,"unique_midi_notes":20,"quality":100,"band_end":10000}\n'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(dspStub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var startErr error
	if opts.startFail {
		startErr = errors.New("mock pipedald start failed")
	}
	ctl := &mockController{active: true, startErr: startErr}
	rec := recovery.NewStore(filepath.Join(root, "paused.json"))
	lib := library.NewService(root, libDir, buildDir, nil)
	lib.DSPBin = dspStub
	cfg := Config{
		Lib:              lib,
		AudioCtl:         ctl,
		RecoveryStore:    rec,
		ArecordCmd:       "/bin/false",
		Timeout:          opts.timeout,
		WatchdogInterval: opts.watchdogInterval,
	}
	if opts.clock != nil {
		cfg.NowFunc = opts.clock.Now
	}
	if opts.publish != nil {
		cfg.PublishCaptureFunc = opts.publish.Call
	}
	m := NewManager(cfg)
	t.Cleanup(m.CleanupOnExit)
	st, err := m.StartSession(map[string]any{"mode": mode, "name": "MyCapture"})
	if err != nil {
		t.Fatal(err)
	}
	sid := st["session_id"].(string)

	m.mu.Lock()
	if mode == "guided" {
		for i := range m.sess.positions {
			p := filepath.Join(m.sess.tmpDir, "pos_"+string(rune('a'+i/26))+string(rune('a'+i%26))+".wav")
			if err := os.WriteFile(p, []byte("WAVDATA"), 0o600); err != nil {
				m.mu.Unlock()
				t.Fatal(err)
			}
			wav := p
			m.sess.positions[i].Status = "ok"
			m.sess.positions[i].WAV = &wav
		}
	} else {
		p := filepath.Join(m.sess.tmpDir, "classic.wav")
		if err := os.WriteFile(p, []byte("CLASSICWAV"), 0o600); err != nil {
			m.mu.Unlock()
			t.Fatal(err)
		}
		m.sess.classicWav = p
		m.sess.classicStats = map[string]any{"peak_dbfs": -6.0}
	}
	m.mu.Unlock()
	return m, sid, ctl, rec
}

func saveFixture(t *testing.T, mode string, startFail bool, timeout time.Duration) (*Manager, string, *mockController, *recovery.Store) {
	return saveFixtureWithOpts(t, mode, saveFixtureOpts{startFail: startFail, timeout: timeout})
}

func TestSaveSessionFailurePreservesRecordingsAndRetries(t *testing.T) {
	for _, mode := range []string{"guided", "classic"} {
		t.Run(mode+"/collision_and_retry", func(t *testing.T) {
			pub := newPublishHook()
			m, sid, ctl, rec := saveFixtureWithOpts(t, mode, saveFixtureOpts{timeout: 15 * time.Minute, publish: pub})
			// Pre-create an existing profile to simulate a collision right before publish.
			existing := filepath.Join(m.lib.LibraryDir, "Source", "Existing.gtprofile")
			if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(existing, []byte("KEEP_EXISTING"), 0o600); err != nil {
				t.Fatal(err)
			}

			// 1. Simulate TOCTOU collision inside PublishCapture (after SafeResolveUnder succeeded).
			pub.Set(func(source, dest string) error {
				return library.NewError(409, "Profile already exists")
			})
			m.mu.Lock()
			tmpDir := m.sess.tmpDir
			// Simulate near-idle-timeout save attempt to verify lastActivity refresh.
			m.sess.lastActivity = time.Now().Add(-14 * time.Minute)
			m.mu.Unlock()

			_, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Take1", "role": "Source"})
			var le *library.Error
			if !errors.As(err, &le) || le.Status != 409 {
				t.Fatalf("expected 409 collision error, got %v", err)
			}
			// Session MUST remain active, PiPedal still paused, recorded WAVs preserved, temp profile cleaned up!
			if m.GetStatus()["active"] != true {
				t.Fatal("session was closed on PublishCapture failure!")
			}
			if ctl.isActiveVal() || !mustPending(t, rec) {
				t.Fatalf("PiPedal unexpectedly resumed on save failure: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
			}
			m.mu.Lock()
			if time.Since(m.sess.lastActivity) > 5*time.Second {
				m.mu.Unlock()
				t.Fatal("lastActivity was not refreshed on save failure")
			}
			m.mu.Unlock()
			entries, err := os.ReadDir(tmpDir)
			if err != nil {
				t.Fatalf("session tmpDir was deleted on save failure: %v", err)
			}
			for _, e := range entries {
				if filepath.Ext(e.Name()) == ".gtprofile" {
					t.Fatalf("failed temporary profile leaked: %s", e.Name())
				}
			}
			if len(entries) == 0 {
				t.Fatal("recorded WAV files disappeared on save failure!")
			}

			// 2. Simulate ENOSPC and EACCES failures via PublishCapture.
			for _, tc := range []struct {
				err    error
				status int
			}{
				{syscall.ENOSPC, 507},
				{os.ErrPermission, 403},
			} {
				pub.Set(func(source, dest string) error {
					if errors.Is(tc.err, syscall.ENOSPC) {
						return library.NewError(507, tc.err.Error())
					}
					return library.NewError(403, tc.err.Error())
				})
				_, err = m.SaveSession(sid, context.Background(), map[string]any{"name": "Take1", "role": "Source"})
				if !errors.As(err, &le) || le.Status != tc.status {
					t.Fatalf("expected %d error, got %v", tc.status, err)
				}
				if m.GetStatus()["active"] != true {
					t.Fatalf("session closed after %v failure", tc.err)
				}
			}

			// 3. Existing profile must remain untouched.
			if raw, err := os.ReadFile(existing); err != nil || string(raw) != "KEEP_EXISTING" {
				t.Fatalf("existing file altered: %v %q", err, string(raw))
			}

			// 4. Restore real PublishCapture and retry save with a new name -> MUST SUCCEED and resume PiPedal!
			pub.Set(nil)
			res, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Take1Renamed", "role": "Source"})
			if err != nil {
				t.Fatalf("retry SaveSession failed: %v", err)
			}
			if res["ok"] != true || res["pipedal_resumed"] != true || res["resume_error"] != nil {
				t.Fatalf("unexpected retry save response: %+v", res)
			}
			if !ctl.isActiveVal() || mustPending(t, rec) {
				t.Fatalf("PiPedal did not resume cleanly after successful retry: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
			}
			if m.GetStatus()["active"] != false {
				t.Fatal("session still active after successful save")
			}
			if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
				t.Fatal("tmpDir not cleaned after successful save")
			}
			saved := filepath.Join(m.lib.LibraryDir, "Source", "Take1Renamed.gtprofile")
			if fi, err := os.Stat(saved); err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("expected private 0600 saved profile, got err=%v info=%v", err, fi)
			}

			// 5. Double save after success MUST fail without calling Start again.
			_, _, startsBefore := ctl.snapshot()
			if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "DoubleSave", "role": "Source"}); err == nil {
				t.Fatal("double SaveSession unexpectedly succeeded")
			}
			if _, _, startsAfter := ctl.snapshot(); startsAfter != startsBefore {
				t.Fatal("double SaveSession triggered duplicate PiPedal Start")
			}
		})

		t.Run(mode+"/cancel_after_failed_save", func(t *testing.T) {
			pub := newPublishHook()
			pub.Set(func(source, dest string) error {
				return library.NewError(500, "disk io error")
			})
			m, sid, ctl, rec := saveFixtureWithOpts(t, mode, saveFixtureOpts{timeout: 15 * time.Minute, publish: pub})
			m.mu.Lock()
			tmpDir := m.sess.tmpDir
			m.mu.Unlock()

			if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Broken", "role": "Source"}); err == nil {
				t.Fatal("expected injected publish failure")
			}
			if _, err := os.Stat(tmpDir); err != nil {
				t.Fatalf("tmpDir missing before Cancel: %v", err)
			}
			cancelRes, err := m.CancelSession(sid)
			if err != nil || cancelRes["pipedal_resumed"] != true {
				t.Fatalf("CancelSession after failed save failed: res=%+v err=%v", cancelRes, err)
			}
			if !ctl.isActiveVal() || mustPending(t, rec) {
				t.Fatal("PiPedal did not resume on CancelSession")
			}
			if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
				t.Fatal("tmpDir not removed by CancelSession")
			}
		})
	}
}

func TestSaveSessionTimeoutWatchdogDeterministic(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("failed_save_near_timeout_refreshes_and_allows_retry", func(t *testing.T) {
		clk := newFakeClock(t0)
		pub := newPublishHook()
		pub.Set(func(source, dest string) error {
			return library.NewError(409, "Profile already exists")
		})
		m, sid, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout: 900 * time.Second,
			clock:   clk,
			publish: pub,
		})
		m.mu.Lock()
		tmpDir := m.sess.tmpDir
		m.mu.Unlock()

		// Fail SaveSession 5 seconds before timeout (at t0 + 895s).
		tFail := t0.Add(895 * time.Second)
		clk.Set(tFail)
		if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Dup", "role": "Source"}); err == nil {
			t.Fatal("expected collision")
		}
		m.mu.Lock()
		if !m.sess.lastActivity.Equal(tFail) {
			got := m.sess.lastActivity
			m.mu.Unlock()
			t.Fatalf("lastActivity=%v, want %v", got, tFail)
		}
		m.mu.Unlock()

		// Advance past original t0+900s deadline (t0 + 905s, only 10s since failed save).
		// Watchdog MUST NOT evict the session or delete recorded WAVs.
		tAfter := t0.Add(905 * time.Second)
		clk.Set(tAfter)
		if evicted := m.watchdogTick(clk.Now()); evicted {
			t.Fatal("watchdog evicted session right after failed save despite lastActivity refresh")
		}
		if m.GetStatus()["active"] != true {
			t.Fatal("session inactive after watchdogTick")
		}
		if _, err := os.Stat(tmpDir); err != nil {
			t.Fatalf("session tmpDir removed prematurely: %v", err)
		}
		if ctl.isActiveVal() || !mustPending(t, rec) {
			t.Fatalf("PiPedal resumed prematurely: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}

		// Retry with a different name succeeds and resumes PiPedal.
		pub.Set(nil)
		res, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Recovered", "role": "Source"})
		if err != nil {
			t.Fatalf("retry save failed: %v", err)
		}
		if res["ok"] != true || res["pipedal_resumed"] != true {
			t.Fatalf("unexpected retry save response: %+v", res)
		}
		if !ctl.isActiveVal() || mustPending(t, rec) {
			t.Fatalf("PiPedal did not resume on retry save: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}
	})

	t.Run("failed_save_then_explicit_cancel", func(t *testing.T) {
		clk := newFakeClock(t0)
		pub := newPublishHook()
		pub.Set(func(source, dest string) error {
			return library.NewError(409, "Profile already exists")
		})
		m, sid, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout: 900 * time.Second,
			clock:   clk,
			publish: pub,
		})
		m.mu.Lock()
		tmpDir := m.sess.tmpDir
		m.mu.Unlock()

		clk.Set(t0.Add(895 * time.Second))
		if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Dup", "role": "Source"}); err == nil {
			t.Fatal("expected collision")
		}
		if m.watchdogTick(t0.Add(910 * time.Second)) {
			t.Fatal("watchdog evicted session prematurely before Cancel")
		}
		if _, err := m.CancelSession(sid); err != nil {
			t.Fatalf("CancelSession failed: %v", err)
		}
		if !ctl.isActiveVal() || mustPending(t, rec) {
			t.Fatalf("PiPedal did not resume on Cancel: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}
		if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
			t.Fatal("tmpDir not removed by Cancel")
		}
	})

	t.Run("genuine_idle_expiration_evicts_and_resumes_pipedal", func(t *testing.T) {
		clk := newFakeClock(t0)
		m, _, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout: 900 * time.Second,
			clock:   clk,
		})
		m.mu.Lock()
		tmpDir := m.sess.tmpDir
		m.mu.Unlock()

		// 1 second before timeout: still preserved.
		if m.watchdogTick(t0.Add(899 * time.Second)) {
			t.Fatal("watchdog evicted session before timeout")
		}
		// At timeout boundary: evicted cleanly and PiPedal resumed.
		if !m.watchdogTick(t0.Add(900 * time.Second)) {
			t.Fatal("watchdog did not evict expired idle session")
		}
		if m.GetStatus()["active"] != false {
			t.Fatal("expired session remained active")
		}
		if !ctl.isActiveVal() || mustPending(t, rec) {
			t.Fatalf("PiPedal not resumed on idle timeout: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}
		if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
			t.Fatal("tmpDir not cleaned on idle timeout")
		}
	})

	t.Run("active_recording_never_evicted_past_timeout", func(t *testing.T) {
		clk := newFakeClock(t0)
		m, _, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout: 900 * time.Second,
			clock:   clk,
		})
		doneCh := make(chan struct{})
		m.mu.Lock()
		m.activeProc = &runningProc{done: doneCh}
		m.mu.Unlock()

		// Even far past timeout, an active recording must NOT be aborted by watchdog.
		if m.watchdogTick(t0.Add(1800 * time.Second)) {
			t.Fatal("watchdog evicted an active recording!")
		}
		if m.GetStatus()["active"] != true || ctl.isActiveVal() || !mustPending(t, rec) {
			t.Fatalf("active recording disturbed by watchdog: status=%v active=%v pending=%v", m.GetStatus()["status"], ctl.isActiveVal(), mustPending(t, rec))
		}

		// Detach synthetic activeProc before CleanupOnExit so terminateProcLocked won't dereference nil cmd.
		m.mu.Lock()
		m.activeProc = nil
		m.mu.Unlock()
	})
}

func TestWatchdogConcurrentFiringRaceFree(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("concurrent_ticks_and_failed_save_refresh", func(t *testing.T) {
		clk := newFakeClock(t0)
		pub := newPublishHook()
		pub.Set(func(source, dest string) error {
			return library.NewError(409, "Profile already exists")
		})
		m, sid, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout:          900 * time.Second,
			clock:            clk,
			watchdogInterval: 5 * time.Millisecond,
			publish:          pub,
		})

		// Advance clock close to timeout and trigger a failing save while the background
		// watchdog goroutine ticks repeatedly under -race.
		clk.Set(t0.Add(895 * time.Second))
		if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Dup", "role": "Source"}); err == nil {
			t.Fatal("expected collision")
		}
		clk.Set(t0.Add(905 * time.Second))
		// Let the background watchdog fire multiple times with the refreshed deadline.
		deadline := time.Now().Add(40 * time.Millisecond)
		for time.Now().Before(deadline) {
			if m.GetStatus()["active"] != true {
				t.Fatal("background watchdog evicted session prematurely after failed save refresh")
			}
			time.Sleep(5 * time.Millisecond)
		}
		if ctl.isActiveVal() || !mustPending(t, rec) {
			t.Fatalf("PiPedal resumed prematurely during active retry window: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}

		// Retry save succeeds cleanly while watchdog ticks concurrently.
		pub.Set(nil)
		res, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "ConcurrentOK", "role": "Source"})
		if err != nil || res["ok"] != true || res["pipedal_resumed"] != true {
			t.Fatalf("retry save failed: res=%+v err=%v", res, err)
		}
	})

	t.Run("concurrent_watchdog_evicts_after_expiry", func(t *testing.T) {
		clk := newFakeClock(t0)
		m, _, ctl, rec := saveFixtureWithOpts(t, "classic", saveFixtureOpts{
			timeout:          900 * time.Second,
			clock:            clk,
			watchdogInterval: 5 * time.Millisecond,
		})
		m.mu.Lock()
		tmpDir := m.sess.tmpDir
		m.mu.Unlock()

		// Advance fake clock past timeout; background watchdogLoop must evict cleanly.
		clk.Set(t0.Add(901 * time.Second))
		evicted := false
		for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
			if m.GetStatus()["active"] == false {
				evicted = true
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !evicted {
			t.Fatal("background watchdog did not evict expired session")
		}
		if !ctl.isActiveVal() || mustPending(t, rec) {
			t.Fatalf("background watchdog did not resume PiPedal: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
		}
		if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
			t.Fatal("background watchdog did not clean tmpDir")
		}
	})
}

func TestSaveSessionResumeFailureReportedCleanly(t *testing.T) {
	m, sid, ctl, rec := saveFixture(t, "classic", true, 15*time.Minute)
	res, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "SavedButResumeFails", "role": "Source"})
	if err != nil {
		t.Fatalf("SaveSession should succeed when profile published even if resume fails: %v", err)
	}
	if res["ok"] != true || res["pipedal_resumed"] != false || res["resume_error"] == nil {
		t.Fatalf("expected resume_error when PiPedal resume fails: %+v", res)
	}
	if ctl.isActiveVal() || !mustPending(t, rec) {
		t.Fatalf("expected paused marker kept when resume fails: active=%v pending=%v", ctl.isActiveVal(), mustPending(t, rec))
	}
	// Profile must exist on disk, and session must be closed to avoid double save.
	if _, err := os.Stat(filepath.Join(m.lib.LibraryDir, "Source", "SavedButResumeFails.gtprofile")); err != nil {
		t.Fatalf("saved profile missing: %v", err)
	}
	if _, err := m.SaveSession(sid, context.Background(), map[string]any{"name": "Again", "role": "Source"}); err == nil {
		t.Fatal("second SaveSession should fail after session closed")
	}
}

func writeValidClassicWAVFixture(t *testing.T, path string, rate, channels, seconds int) {
	t.Helper()
	frames := rate * seconds
	frameBytes := channels * 2
	dataSize := frames * frameBytes
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(rate*frameBytes))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(frameBytes))
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	// Non-silent sample on channel 1.
	binary.LittleEndian.PutUint16(buf[44:46], uint16(int16(8000)))
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClassicStopArecordSigIntExit1DistinguishedFromError(t *testing.T) {
	d := t.TempDir()
	wavFixture := filepath.Join(d, "fixture.wav")
	writeValidClassicWAVFixture(t, wavFixture, 48000, 2, 3)

	makeManager := func(t *testing.T, scriptFn func(ready string) string) (*Manager, string, string) {
		t.Helper()
		sub := t.TempDir()
		rec := filepath.Join(sub, "mock-arecord")
		ready := filepath.Join(sub, "ready")
		if err := os.WriteFile(rec, []byte("#!/bin/sh\n"+scriptFn(ready)+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		m := NewManager(Config{
			Lib:        library.NewService(sub, sub, sub, nil),
			AudioCtl:   &mockController{active: false},
			ArecordCmd: rec,
			Defaults: Defaults{
				Device:       "hw:0,0",
				Rate:         48000,
				Format:       "S16_LE",
				AlsaChannels: 2,
				DIChannel:    1,
			},
		})
		t.Cleanup(m.CleanupOnExit)
		st, err := m.StartSession(map[string]any{"mode": "classic"})
		if err != nil {
			t.Fatal(err)
		}
		return m, st["session_id"].(string), ready
	}

	// 1. Debian 13 arecord 1.2.14 traps SIGINT, writes WAV, prints "Aborted by signal Interrupt...", exits 1.
	t.Run("manual_stop_arecord_sigint_exit1_accepted", func(t *testing.T) {
		m, sid, ready := makeManager(t, func(ready string) string {
			return `
for last do :; done
trap 'cp "` + wavFixture + `" "$last"; echo "Aborted by signal Interrupt..." >&2; exit 1' INT
touch "` + ready + `"
while true; do sleep 0.05; done
`
		})
		if _, err := m.StartClassicRecording(sid); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		st, err := m.StopClassicRecording(sid)
		if err != nil {
			t.Fatalf("expected manual Stop on arecord SIGINT exit 1 to succeed, got %v", err)
		}
		if st["ready_to_save"] != true {
			t.Fatalf("expected ready_to_save=true, got %+v", st)
		}
	})

	// 2. Manual stop where arecord exits 1 with an actual error (no Interrupt message) MUST STILL FAIL!
	t.Run("manual_stop_generic_exit1_rejected", func(t *testing.T) {
		m, sid, ready := makeManager(t, func(ready string) string {
			return `
for last do :; done
trap 'cp "` + wavFixture + `" "$last"; echo "arecord: main:850: audio open error: Device or resource busy" >&2; exit 1' INT
touch "` + ready + `"
while true; do sleep 0.05; done
`
		})
		if _, err := m.StartClassicRecording(sid); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if _, err := m.StopClassicRecording(sid); err == nil {
			t.Fatal("expected generic exit 1 without SIGINT abort message to be rejected")
		}
		if m.GetStatus()["ready_to_save"] == true {
			t.Fatal("failed classic take marked ready_to_save")
		}
	})

	// 3. Unsolicited early exit 1 (manual == false) MUST BE REJECTED even if stderr says Interrupt!
	t.Run("unsolicited_early_exit1_rejected", func(t *testing.T) {
		m, sid, _ := makeManager(t, func(_ string) string {
			return `
for last do :; done
cp "` + wavFixture + `" "$last"
echo "Aborted by signal Interrupt..." >&2
exit 1
`
		})
		if _, err := m.StartClassicRecording(sid); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			st := m.GetStatus()
			if st["status"] != "recording" {
				if st["ready_to_save"] == true {
					t.Fatalf("unsolicited exit 1 unexpectedly marked ready_to_save: %+v", st)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("recorder timeout")
	})
}
