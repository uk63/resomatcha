package main

import (
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestInstanceLock(t *testing.T) {
	path := t.TempDir() + "/studio.lock"
	a, err := instanceLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := instanceLock(path); err == nil {
		b.Close()
		t.Fatal("double acquisition")
	}
	a.Close()
	b, err := instanceLock(path)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
}

func TestStudioLock(t *testing.T) {
	t.Setenv("RESOMATCHA_STUDIO_LOCK_FILE", "")
	dir := t.TempDir() + "/profiles"
	first, err := studioLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if first.Name() != dir+"/.resomatcha-studio.lock" {
		t.Fatal(first.Name())
	}
	t.Setenv("RESOMATCHA_STUDIO_LOCK_FILE", first.Name())
	if second, err := studioLock(t.TempDir()); err == nil {
		second.Close()
		t.Fatal("explicit lock path bypassed the default lock")
	}
}

func TestRunHelpAndDeferCleanupOnBindError(t *testing.T) {
	if rc := run([]string{"--help"}); rc != 0 {
		t.Fatalf("run(--help) = %d, want 0", rc)
	}

	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	libDir := filepath.Join(root, "lib")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dspStub := filepath.Join(buildDir, "resomatcha-dsp")
	if err := os.WriteFile(dspStub, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	nonExecCtl := filepath.Join(root, "ctl-nonexec")
	if err := os.WriteFile(nonExecCtl, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Explicit non-executable RESOMATCHA_AUDIO_CTL must be rejected cleanly with exit code 1.
	t.Setenv("RESOMATCHA_STUDIO_QUIET", "1")
	t.Setenv("RESOMATCHA_AUDIO_CTL", nonExecCtl)
	t.Setenv("RESOMATCHA_STUDIO_LOCK_FILE", filepath.Join(root, "explicit.lock"))
	if rc := run([]string{"--host", "127.0.0.1", "--port", "0", "--library-dir", libDir, "--build-dir", buildDir}); rc != 1 {
		t.Fatalf("expected rc=1 for non-executable explicit RESOMATCHA_AUDIO_CTL, got %d", rc)
	}

	// Occupy a loopback TCP port so ListenAndServe fails; run() must return 1 AND
	// release the instance lock via defer (previously os.Exit skipped defers!).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	lockPath := filepath.Join(root, "bindfail.lock")
	t.Setenv("RESOMATCHA_AUDIO_CTL", "")
	t.Setenv("RESOMATCHA_STUDIO_LOCK_FILE", lockPath)
	t.Setenv("RESOMATCHA_STATE_FILE", filepath.Join(root, "paused.json"))
	rc := run([]string{
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--library-dir", libDir,
		"--build-dir", buildDir,
	})
	if rc != 1 {
		t.Fatalf("expected rc=1 on port-in-use bind failure, got %d", rc)
	}
	// If defer lock.Close() ran properly, acquiring the lock immediately succeeds.
	reacquired, err := instanceLock(lockPath)
	if err != nil {
		t.Fatalf("instance lock was leaked on ListenAndServe failure: %v", err)
	}
	_ = reacquired.Close()
}

func TestResolveAudioControllerModes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	binDir := filepath.Join(root, "usr", "bin")
	libexecDir := filepath.Join(root, "usr", "libexec", "resomatcha")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libexecDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("standalone_no_helper", func(t *testing.T) {
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "")
		t.Setenv("RESOMATCHA_AUDIO_CTL", "")
		ctl, err := resolveAudioController(binDir, root, false, logger)
		if err != nil || ctl != nil {
			t.Fatalf("expected (nil, nil) standalone, got (%v, %v)", ctl, err)
		}
	})

	t.Run("explicit_enabled_missing_helper_no_standalone_fallback", func(t *testing.T) {
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "1")
		t.Setenv("RESOMATCHA_AUDIO_CTL", "")
		ctl, err := resolveAudioController(binDir, root, false, logger)
		if err != nil || ctl == nil {
			t.Fatalf("expected non-nil ctl when integration=1 even if helper missing, got (%v, %v)", ctl, err)
		}
		if active, statusErr := ctl.IsActive(); active || statusErr == nil {
			t.Fatalf("expected status error for missing helper, got (%v, %v)", active, statusErr)
		}
	})

	t.Run("invalid_integration_env_rejected", func(t *testing.T) {
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "maybe")
		t.Setenv("RESOMATCHA_AUDIO_CTL", "")
		if ctl, err := resolveAudioController(binDir, root, false, logger); err == nil || ctl != nil {
			t.Fatalf("expected error for invalid env value, got (%v, %v)", ctl, err)
		}
	})

	t.Run("installed_helper_enables_integration", func(t *testing.T) {
		installed := filepath.Join(libexecDir, "resomatcha-audio-ctl")
		if err := os.WriteFile(installed, []byte("#!/bin/sh\necho active\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "")
		t.Setenv("RESOMATCHA_AUDIO_CTL", "")
		ctl, err := resolveAudioController(binDir, root, false, logger)
		if err != nil || ctl == nil {
			t.Fatalf("expected non-nil ctl for installed helper, got (%v, %v)", ctl, err)
		}
		if active, statusErr := ctl.IsActive(); !active || statusErr != nil {
			t.Fatalf("expected active from installed helper, got (%v, %v)", active, statusErr)
		}

		// Explicit RESOMATCHA_PIPEDAL_INTEGRATION=0 disables integration even if helper exists.
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "0")
		ctlOff, err := resolveAudioController(binDir, root, false, logger)
		if err != nil || ctlOff != nil {
			t.Fatalf("expected (nil, nil) when integration=0, got (%v, %v)", ctlOff, err)
		}

		// Explicit RESOMATCHA_PIPEDAL_INTEGRATION=0 also overrides RESOMATCHA_AUDIO_CTL.
		t.Setenv("RESOMATCHA_AUDIO_CTL", installed)
		ctlOff2, err := resolveAudioController(binDir, root, false, logger)
		if err != nil || ctlOff2 != nil {
			t.Fatalf("expected (nil, nil) when integration=0 overrides RESOMATCHA_AUDIO_CTL, got (%v, %v)", ctlOff2, err)
		}
	})

	t.Run("repo_dir_only_without_integration_env_stays_standalone", func(t *testing.T) {
		repoRoot := t.TempDir()
		toolsDir := filepath.Join(repoRoot, "tools")
		if err := os.MkdirAll(toolsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		repoCtl := filepath.Join(toolsDir, "resomatcha-audio-ctl")
		if err := os.WriteFile(repoCtl, []byte("#!/bin/sh\necho active\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		emptyBin := filepath.Join(t.TempDir(), "bin")
		if err := os.MkdirAll(emptyBin, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "")
		t.Setenv("RESOMATCHA_AUDIO_CTL", "")
		ctl, err := resolveAudioController(emptyBin, repoRoot, true, logger)
		if err != nil || ctl != nil {
			t.Fatalf("expected standalone (nil, nil) with --repo-dir alone and no installed helper, got (%v, %v)", ctl, err)
		}

		// With RESOMATCHA_PIPEDAL_INTEGRATION=1 and explicit --repo-dir, repo helper is selected.
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "1")
		ctlOn, err := resolveAudioController(emptyBin, repoRoot, true, logger)
		if err != nil || ctlOn == nil {
			t.Fatalf("expected non-nil ctl with --repo-dir and integration=1, got (%v, %v)", ctlOn, err)
		}
		if active, statusErr := ctlOn.IsActive(); !active || statusErr != nil {
			t.Fatalf("expected active from repo helper, got (%v, %v)", active, statusErr)
		}
	})

	t.Run("explicit_audio_ctl_validated_and_used", func(t *testing.T) {
		customCtl := filepath.Join(t.TempDir(), "custom-ctl")
		if err := os.WriteFile(customCtl, []byte("#!/bin/sh\necho inactive\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		emptyBin := filepath.Join(t.TempDir(), "bin")
		if err := os.MkdirAll(emptyBin, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RESOMATCHA_PIPEDAL_INTEGRATION", "")
		t.Setenv("RESOMATCHA_AUDIO_CTL", customCtl)
		ctl, err := resolveAudioController(emptyBin, root, false, logger)
		if err != nil || ctl == nil {
			t.Fatalf("expected explicit RESOMATCHA_AUDIO_CTL to succeed, got (%v, %v)", ctl, err)
		}
		if active, statusErr := ctl.IsActive(); active || statusErr != nil {
			t.Fatalf("expected (false, nil) from custom ctl, got (%v, %v)", active, statusErr)
		}
	})
}
