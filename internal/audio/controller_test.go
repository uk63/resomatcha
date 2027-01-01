package audio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCtlControllerRequiresExecutableRegularFile(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	body := "#!/bin/sh\necho active\ntouch '" + marker + "'\n"

	// Non-executable script (0644) MUST be rejected — never executed via /bin/bash fallback.
	nonExec := filepath.Join(dir, "ctl-nonexec")
	if err := os.WriteFile(nonExec, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCtl(nonExec); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("expected non-executable error, got %v", err)
	}
	c := &CtlController{CtlPath: nonExec, Timeout: 5 * time.Second}
	if active, err := c.IsActive(); active || err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("non-executable helper IsActive() = (%v, %v), want (false, not executable)", active, err)
	}
	if err := c.Stop(); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("expected Stop error for non-executable helper, got %v", err)
	}
	if err := c.Start(); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("expected Start error for non-executable helper, got %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("non-executable helper was executed via shell fallback!")
	}

	// File with group/other execute bits only (0011) is NOT executable by its non-root owner.
	if os.Geteuid() != 0 {
		nonOwnerExec := filepath.Join(dir, "ctl-group-only-exec")
		if err := os.WriteFile(nonOwnerExec, []byte(body), 0o011); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(nonOwnerExec, 0o011); err != nil {
			t.Fatal(err)
		}
		if err := ValidateCtl(nonOwnerExec); err == nil || !strings.Contains(err.Error(), "not executable") {
			t.Fatalf("expected non-executable error for 0011 owner file, got %v", err)
		}
	}

	// Directory and missing file must be rejected.
	if err := ValidateCtl(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected regular-file error for dir, got %v", err)
	}
	if err := ValidateCtl(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("expected missing error")
	}

	// Executable regular file (0700) succeeds directly.
	execCtl := filepath.Join(dir, "ctl-exec")
	if err := os.WriteFile(execCtl, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCtl(execCtl); err != nil {
		t.Fatalf("ValidateCtl failed on executable helper: %v", err)
	}
	c.CtlPath = execCtl
	if active, err := c.IsActive(); !active || err != nil {
		t.Fatalf("expected executable helper to report active, got (%v, %v)", active, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected executable helper to run: %v", err)
	}
	if err := c.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
}

func TestCtlControllerStrictStatusHandling(t *testing.T) {
	dir := t.TempDir()
	writeCtl := func(name, script string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("active", func(t *testing.T) {
		c := &CtlController{CtlPath: writeCtl("active", "echo active"), Timeout: 5 * time.Second}
		active, err := c.IsActive()
		if !active || err != nil {
			t.Fatalf("got (%v, %v), want (true, nil)", active, err)
		}
	})

	t.Run("inactive", func(t *testing.T) {
		c := &CtlController{CtlPath: writeCtl("inactive", "echo inactive"), Timeout: 5 * time.Second}
		active, err := c.IsActive()
		if active || err != nil {
			t.Fatalf("got (%v, %v), want (false, nil)", active, err)
		}
	})

	for _, tc := range []struct {
		name   string
		script string
	}{
		{"nonzero_exit", "echo 'Failed to connect to bus' >&2; exit 1"},
		{"empty_stdout", "exit 0"},
		{"whitespace_only", "printf '   \\n'; exit 0"},
		{"activating_stdout", "echo activating; exit 0"},
		{"deactivating_stdout", "echo deactivating; exit 0"},
		{"failed_stdout", "echo failed; exit 0"},
		{"unexpected_multiline", "printf 'active\\nextra\\n'; exit 0"},
		{"garbage_stdout", "echo unknown-state; exit 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &CtlController{CtlPath: writeCtl(tc.name, tc.script), Timeout: 5 * time.Second}
			active, err := c.IsActive()
			if active || err == nil {
				t.Fatalf("%s: got (%v, %v), want (false, non-nil error)", tc.name, active, err)
			}
		})
	}

	t.Run("timeout", func(t *testing.T) {
		c := &CtlController{CtlPath: writeCtl("timeout", "sleep 5"), Timeout: 100 * time.Millisecond}
		active, err := c.IsActive()
		if active || err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timeout: got (%v, %v), want (false, timeout error)", active, err)
		}
	})

	t.Run("missing_helper", func(t *testing.T) {
		c := &CtlController{CtlPath: filepath.Join(dir, "missing"), Timeout: 5 * time.Second}
		active, err := c.IsActive()
		if active || err == nil {
			t.Fatalf("missing helper: got (%v, %v), want (false, error)", active, err)
		}
	})
}
