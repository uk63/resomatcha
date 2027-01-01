package recovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestStoreLifecyclePermissionsAndDurability(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	markerPath := filepath.Join(stateDir, "paused.json")
	store := NewStore(markerPath)

	if store.Path() != markerPath {
		t.Fatalf("Path() = %q, want %q", store.Path(), markerPath)
	}
	if pending, err := store.HasPending(); pending || err != nil {
		t.Fatalf("expected (false, nil) initially, got (%v, %v)", pending, err)
	}
	// Clear on non-existent marker is idempotent.
	if err := store.Clear(); err != nil {
		t.Fatalf("Clear on missing file failed: %v", err)
	}

	if err := store.MarkPaused("live_capture"); err != nil {
		t.Fatalf("MarkPaused failed: %v", err)
	}
	if pending, err := store.HasPending(); !pending || err != nil {
		t.Fatalf("expected (true, nil) after MarkPaused, got (%v, %v)", pending, err)
	}
	m, err := store.ReadMarker()
	if err != nil || m == nil || !m.PipedalWasActive || m.Reason != "live_capture" || m.PID <= 0 || m.Timestamp <= 0 {
		t.Fatalf("unexpected ReadMarker result: m=%+v err=%v", m, err)
	}
	// MarkPaused must refuse to overwrite an existing marker.
	if err := store.MarkPaused("second"); err == nil {
		t.Fatal("MarkPaused unexpectedly overwrote existing marker")
	}

	dirInfo, err := os.Lstat(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("state dir mode = %04o, want 0700", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Lstat(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("marker file mode = %04o, want 0600", fileInfo.Mode().Perm())
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if pending, err := store.HasPending(); pending || err != nil {
		t.Fatalf("expected (false, nil) after Clear, got (%v, %v)", pending, err)
	}
	if _, err := os.Lstat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("marker file still exists after Clear: %v", err)
	}
}

func TestStoreRejectsSymlinksAndSpecialFiles(t *testing.T) {
	base := t.TempDir()
	validJSON := `{"pipedal_was_active":true,"reason":"session","pid":42,"ts":1700000000.5}`
	target := filepath.Join(base, "victim.json")
	if err := os.WriteFile(target, []byte(validJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlink at marker path must return an error from HasPending, MarkPaused, and Clear.
	linkMarker := filepath.Join(base, "paused.json")
	if err := os.Symlink(target, linkMarker); err != nil {
		t.Fatal(err)
	}
	s1 := NewStore(linkMarker)
	if pending, err := s1.HasPending(); pending || err == nil {
		t.Fatalf("HasPending on symlink = (%v, %v), want (false, error)", pending, err)
	}
	if err := s1.MarkPaused("test"); err == nil {
		t.Fatal("MarkPaused overwrote symlink")
	}
	if err := s1.Clear(); err == nil {
		t.Fatal("Clear removed symlink without error")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != validJSON {
		t.Fatalf("victim file was modified: %v %q", err, string(data))
	}

	// Symlink at parent directory must be refused by HasPending, MarkPaused, and Clear.
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "linkdir")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(filepath.Join(linkDir, "paused.json"))
	if pending, err := s2.HasPending(); pending || err == nil {
		t.Fatalf("HasPending in symlink dir = (%v, %v), want (false, error)", pending, err)
	}
	if err := s2.MarkPaused("test"); err == nil {
		t.Fatal("MarkPaused followed symlink parent directory")
	}
	if err := s2.Clear(); err == nil {
		t.Fatal("Clear followed symlink parent directory")
	}

	// Directory at marker path must return error and never be removed.
	dirMarker := filepath.Join(base, "dir-marker")
	if err := os.Mkdir(dirMarker, 0o700); err != nil {
		t.Fatal(err)
	}
	sDir := NewStore(dirMarker)
	if pending, err := sDir.HasPending(); pending || err == nil {
		t.Fatalf("HasPending on directory = (%v, %v), want (false, error)", pending, err)
	}
	if err := sDir.Clear(); err == nil {
		t.Fatal("Clear unexpectedly accepted directory marker")
	}

	// FIFO at marker path must return error immediately without blocking.
	fifoMarker := filepath.Join(base, "fifo-marker")
	if err := syscall.Mkfifo(fifoMarker, 0o600); err != nil {
		t.Fatal(err)
	}
	sFifo := NewStore(fifoMarker)
	if pending, err := sFifo.HasPending(); pending || err == nil {
		t.Fatalf("HasPending on FIFO = (%v, %v), want (false, error)", pending, err)
	}
	if err := sFifo.MarkPaused("test"); err == nil {
		t.Fatal("MarkPaused unexpectedly accepted FIFO")
	}
	if err := sFifo.Clear(); err == nil {
		t.Fatal("Clear unexpectedly accepted FIFO")
	}
}

func TestStoreValidationErrorsNeverAutoClearOrOverwrite(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"empty", ""},
		{"whitespace_only", "   \n\t  "},
		{"corrupt_json", `{"pipedal_was_active":true`},
		{"trailing_json", `{"pipedal_was_active":true,"reason":"s","pid":1,"ts":1} {}`},
		{"missing_pipedal_was_active", `{"reason":"session","pid":1,"ts":1}`},
		{"pipedal_was_active_false", `{"pipedal_was_active":false,"reason":"session","pid":1,"ts":1}`},
		{"missing_reason", `{"pipedal_was_active":true,"pid":1,"ts":1}`},
		{"empty_reason", `{"pipedal_was_active":true,"reason":"   ","pid":1,"ts":1}`},
		{"missing_pid", `{"pipedal_was_active":true,"reason":"session","ts":1}`},
		{"zero_pid", `{"pipedal_was_active":true,"reason":"session","pid":0,"ts":1}`},
		{"missing_ts", `{"pipedal_was_active":true,"reason":"session","pid":1}`},
		{"zero_ts", `{"pipedal_was_active":true,"reason":"session","pid":1,"ts":0}`},
		{"oversized", `{"pipedal_was_active":true,"reason":"` + strings.Repeat("a", MaxMarkerBytes+128) + `","pid":1,"ts":1}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "paused.json")
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			s := NewStore(p)
			if pending, err := s.HasPending(); pending || err == nil {
				t.Fatalf("%s: HasPending() = (%v, %v), want (false, error)", tc.name, pending, err)
			}
			// Must refuse to overwrite or auto-delete invalid marker.
			if err := s.MarkPaused("session"); err == nil {
				t.Fatalf("%s: MarkPaused overwrote invalid marker", tc.name)
			}
			if err := s.Clear(); err == nil {
				t.Fatalf("%s: Clear deleted invalid marker", tc.name)
			}
			got, err := os.ReadFile(p)
			if err != nil || string(got) != tc.content {
				t.Fatalf("%s: invalid marker was modified or deleted: err=%v len=%d", tc.name, err, len(got))
			}
		})
	}

	// Unreadable marker (non-root): must report error, not absent.
	if os.Geteuid() != 0 {
		t.Run("unreadable_file", func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "paused.json")
			if err := os.WriteFile(p, []byte(`{"pipedal_was_active":true,"reason":"s","pid":1,"ts":1}`), 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
			s := NewStore(p)
			if pending, err := s.HasPending(); pending || err == nil {
				t.Fatalf("unreadable marker: HasPending() = (%v, %v), want (false, error)", pending, err)
			}
			if err := s.Clear(); err == nil {
				t.Fatal("Clear unexpectedly succeeded on unreadable marker")
			}
		})
	}
}

func TestNewStoreDefaultAvoidsSharedTmpFile(t *testing.T) {
	xdg := filepath.Join(t.TempDir(), "xdg-state")
	t.Setenv("XDG_STATE_HOME", xdg)
	s := NewStore("")
	want := filepath.Join(xdg, "resomatcha-studio", "paused.json")
	if s.Path() != want {
		t.Fatalf("NewStore(\"\") with XDG_STATE_HOME = %q, want %q", s.Path(), want)
	}
	if filepath.Dir(s.Path()) == filepath.Clean(os.TempDir()) {
		t.Fatalf("NewStore(\"\") placed marker directly in shared TempDir: %s", s.Path())
	}

	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)
	s2 := NewStore("")
	wantHome := filepath.Join(home, ".local", "state", "resomatcha-studio", "paused.json")
	if s2.Path() != wantHome {
		t.Fatalf("NewStore(\"\") with HOME = %q, want %q", s2.Path(), wantHome)
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".resomatcha-pause-") {
			t.Fatalf("leftover temporary marker file found: %s", e.Name())
		}
	}
}

func TestMarkPausedConcurrentExclusivePublish(t *testing.T) {
	const rounds = 8
	const workers = 6

	for round := range rounds {
		dir := t.TempDir()
		markerPath := filepath.Join(dir, "paused.json")
		store := NewStore(markerPath)

		startGate := make(chan struct{})
		var ready sync.WaitGroup
		var done sync.WaitGroup
		errs := make([]error, workers)
		reasons := make([]string, workers)

		for i := range workers {
			reasons[i] = fmt.Sprintf("worker-%d-round-%d", i, round)
			ready.Add(1)
			done.Add(1)
			go func(idx int) {
				defer done.Done()
				ready.Done()
				<-startGate
				errs[idx] = store.MarkPaused(reasons[idx])
			}(i)
		}
		ready.Wait()
		close(startGate)
		done.Wait()

		winners := 0
		var winnerReason string
		for i, err := range errs {
			if err == nil {
				winners++
				winnerReason = reasons[i]
			}
		}
		if winners != 1 {
			t.Fatalf("round %d: got %d winners, want exactly 1 (errs=%v)", round, winners, errs)
		}
		fi, err := os.Lstat(markerPath)
		if err != nil {
			t.Fatalf("round %d: Lstat failed: %v", round, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("round %d: mode = %04o, want 0600", round, fi.Mode().Perm())
		}
		m, err := store.ReadMarker()
		if err != nil || m == nil || m.Reason != winnerReason {
			t.Fatalf("round %d: marker mismatch: m=%+v err=%v wantReason=%q", round, m, err, winnerReason)
		}
		assertNoTempFiles(t, dir)
	}
}

func TestMarkPausedDeterministicTOCTOURaceAtLink(t *testing.T) {
	dir := t.TempDir()
	markerPath := filepath.Join(dir, "paused.json")

	// Synchronize two goroutines so BOTH pass the initial Lstat check and
	// simultaneously reach os.Link, verifying kernel-level exclusive publish.
	var arrived sync.WaitGroup
	arrived.Add(2)
	release := make(chan struct{})

	store := NewStore(markerPath)
	store.linkFunc = func(oldname, newname string) error {
		arrived.Done()
		<-release
		return os.Link(oldname, newname)
	}

	results := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		results[0] = store.MarkPaused("caller-a")
	}()
	go func() {
		defer wg.Done()
		results[1] = store.MarkPaused("caller-b")
	}()

	arrived.Wait()
	close(release)
	wg.Wait()

	winners := 0
	var wantReason string
	if results[0] == nil {
		winners++
		wantReason = "caller-a"
	}
	if results[1] == nil {
		winners++
		wantReason = "caller-b"
	}
	if winners != 1 {
		t.Fatalf("expected exactly 1 winner in link barrier race, got %d (results=%v)", winners, results)
	}
	m, err := store.ReadMarker()
	if err != nil || m == nil || m.Reason != wantReason {
		t.Fatalf("unexpected winning marker: m=%+v err=%v want=%q", m, err, wantReason)
	}
	fi, err := os.Lstat(markerPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected marker file info: fi=%v err=%v", fi, err)
	}
	assertNoTempFiles(t, dir)
}

func TestMarkPausedLinkProtectsRacedObstacles(t *testing.T) {
	cases := []struct {
		name  string
		plant func(t *testing.T, dir, markerPath string) (verify func(t *testing.T))
	}{
		{
			name: "raced_corrupt_marker",
			plant: func(t *testing.T, _ string, markerPath string) func(t *testing.T) {
				const raw = "{corrupt-raced"
				if err := os.WriteFile(markerPath, []byte(raw), 0o640); err != nil {
					t.Fatal(err)
				}
				// WriteFile applies the caller's umask. Establish the mode we test for preservation.
				if err := os.Chmod(markerPath, 0o640); err != nil {
					t.Fatal(err)
				}
				return func(t *testing.T) {
					got, err := os.ReadFile(markerPath)
					if err != nil || string(got) != raw {
						t.Fatalf("raced corrupt marker modified: err=%v got=%q", err, string(got))
					}
					fi, err := os.Lstat(markerPath)
					if err != nil {
						t.Fatal(err)
					}
					if fi.Mode().Perm() != 0o640 {
						t.Fatalf("raced corrupt marker permissions changed: mode=%04o", fi.Mode().Perm())
					}
				}
			},
		},
		{
			name: "raced_symlink",
			plant: func(t *testing.T, dir, markerPath string) func(t *testing.T) {
				victim := filepath.Join(dir, "victim.txt")
				if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(victim, markerPath); err != nil {
					t.Fatal(err)
				}
				return func(t *testing.T) {
					fi, err := os.Lstat(markerPath)
					if err != nil || fi.Mode()&os.ModeSymlink == 0 {
						t.Fatalf("raced symlink replaced: fi=%v err=%v", fi, err)
					}
					got, err := os.ReadFile(victim)
					if err != nil || string(got) != "untouched" {
						t.Fatalf("symlink victim modified: err=%v got=%q", err, string(got))
					}
				}
			},
		},
		{
			name: "raced_fifo",
			plant: func(t *testing.T, _ string, markerPath string) func(t *testing.T) {
				if err := syscall.Mkfifo(markerPath, 0o600); err != nil {
					t.Fatal(err)
				}
				return func(t *testing.T) {
					fi, err := os.Lstat(markerPath)
					if err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
						t.Fatalf("raced FIFO replaced: fi=%v err=%v", fi, err)
					}
				}
			},
		},
		{
			name: "raced_directory",
			plant: func(t *testing.T, _ string, markerPath string) func(t *testing.T) {
				if err := os.Mkdir(markerPath, 0o700); err != nil {
					t.Fatal(err)
				}
				return func(t *testing.T) {
					fi, err := os.Lstat(markerPath)
					if err != nil || !fi.IsDir() {
						t.Fatalf("raced directory replaced: fi=%v err=%v", fi, err)
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			markerPath := filepath.Join(dir, "paused.json")
			store := NewStore(markerPath)
			var verify func(t *testing.T)
			store.linkFunc = func(oldname, newname string) error {
				verify = tc.plant(t, dir, newname)
				return os.Link(oldname, newname)
			}
			if err := store.MarkPaused("session"); err == nil {
				t.Fatalf("%s: MarkPaused unexpectedly succeeded over raced obstacle", tc.name)
			}
			verify(t)
			assertNoTempFiles(t, dir)
		})
	}
}

func TestMarkPausedPostPublishErrorHandling(t *testing.T) {
	t.Run("link_error_cleans_temp_file", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "paused.json"))
		store.linkFunc = func(oldname, newname string) error {
			return errors.New("injected link failure")
		}
		if err := store.MarkPaused("session"); err == nil || !strings.Contains(err.Error(), "injected link failure") {
			t.Fatalf("expected injected link error, got %v", err)
		}
		if pending, err := store.HasPending(); pending || err != nil {
			t.Fatalf("expected no marker after link failure, got (%v, %v)", pending, err)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("sync_failure_rolls_back_published_marker", func(t *testing.T) {
		dir := t.TempDir()
		store := NewStore(filepath.Join(dir, "paused.json"))
		store.syncDirFunc = func(string) error {
			return errors.New("injected dir sync error")
		}
		if err := store.MarkPaused("session"); err == nil || !strings.Contains(err.Error(), "injected dir sync error") {
			t.Fatalf("expected sync error, got %v", err)
		}
		// Rollback must remove the marker we just linked so disk state matches returned error.
		if pending, err := store.HasPending(); pending || err != nil {
			t.Fatalf("expected published marker rolled back on sync error, got (%v, %v)", pending, err)
		}
		assertNoTempFiles(t, dir)
	})

	t.Run("tmp_remove_failure_rolls_back_published_marker", func(t *testing.T) {
		dir := t.TempDir()
		markerPath := filepath.Join(dir, "paused.json")
		store := NewStore(markerPath)
		var leakedTmp string
		store.removeFunc = func(name string) error {
			if name != markerPath {
				leakedTmp = name
				return errors.New("injected tmp unlink error")
			}
			return os.Remove(name)
		}
		if err := store.MarkPaused("session"); err == nil || !strings.Contains(err.Error(), "injected tmp unlink error") {
			t.Fatalf("expected tmp remove error, got %v", err)
		}
		if pending, err := store.HasPending(); pending || err != nil {
			t.Fatalf("expected published marker rolled back on tmp remove error, got (%v, %v)", pending, err)
		}
		if leakedTmp != "" {
			_ = os.Remove(leakedTmp)
		}
	})

	t.Run("sync_and_rollback_both_fail_surfaces_both", func(t *testing.T) {
		dir := t.TempDir()
		markerPath := filepath.Join(dir, "paused.json")
		store := NewStore(markerPath)
		store.syncDirFunc = func(string) error {
			return errors.New("injected dir sync error")
		}
		store.removeFunc = func(name string) error {
			if name == markerPath {
				return errors.New("injected rollback error")
			}
			return os.Remove(name)
		}
		err := store.MarkPaused("session")
		if err == nil || !strings.Contains(err.Error(), "injected dir sync error") || !strings.Contains(err.Error(), "injected rollback error") {
			t.Fatalf("expected both sync and rollback errors surfaced, got %v", err)
		}
		// Because rollback failed, the marker genuinely remains on disk.
		if pending, perr := store.HasPending(); !pending || perr != nil {
			t.Fatalf("expected marker still present when rollback failed, got (%v, %v)", pending, perr)
		}
		assertNoTempFiles(t, dir)
	})
}
