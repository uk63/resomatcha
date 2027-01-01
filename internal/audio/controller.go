// Package audio handles ALSA device enumeration, WAV telemetry, and minimal-privilege
// pipedald pause/resume control via tools/resomatcha-audio-ctl.
package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/uk63/resomatcha/internal/dsp"
)

// HostController abstracts querying, pausing, and resuming the audio host (pipedald).
type HostController interface {
	IsActive() (bool, error)
	Stop() error
	Start() error
}

// CtlController invokes tools/resomatcha-audio-ctl (or RESOMATCHA_AUDIO_CTL override).
type CtlController struct {
	CtlPath string
	Timeout time.Duration
}

// NewCtlController constructs a CtlController using RESOMATCHA_AUDIO_CTL if set,
// otherwise <repoDir>/tools/resomatcha-audio-ctl.
func NewCtlController(repoDir string) *CtlController {
	ctl := strings.TrimSpace(os.Getenv("RESOMATCHA_AUDIO_CTL"))
	if ctl == "" {
		ctl = filepath.Join(repoDir, "tools", "resomatcha-audio-ctl")
	}
	return &CtlController{
		CtlPath: ctl,
		Timeout: 20 * time.Second,
	}
}

// ValidateCtl checks that path points to an existing regular file executable by the current process.
func ValidateCtl(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("audio control wrapper path is empty")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("audio control wrapper not found: %s", path)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("audio control wrapper is not a regular file: %s", path)
	}
	if fi.Mode().Perm()&0o111 == 0 || !dsp.CanExecute(path) {
		return fmt.Errorf("audio control wrapper is not executable: %s", path)
	}
	return nil
}

func (c *CtlController) invoke(action string) (string, string, error) {
	if err := ValidateCtl(c.CtlPath); err != nil {
		return "", "", err
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.CtlPath, action)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stdout.String(), stderr.String(), fmt.Errorf("audio control helper timed out during %s", action)
	}
	return stdout.String(), stderr.String(), err
}

// IsActive queries pipedald state strictly via the audio control helper.
// It returns (true, nil) only for "active", (false, nil) only for "inactive",
// and an error for any helper failure, timeout, or unrecognized state.
func (c *CtlController) IsActive() (bool, error) {
	out, errOut, err := c.invoke("status")
	if err != nil {
		msg := strings.TrimSpace(errOut)
		if msg == "" {
			msg = strings.TrimSpace(out)
		}
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Errorf("failed to query pipedald status: %s", msg)
	}
	trimmed := strings.TrimSpace(out)
	switch trimmed {
	case "active":
		return true, nil
	case "inactive":
		return false, nil
	case "":
		return false, fmt.Errorf("failed to query pipedald status: empty output from audio control helper")
	default:
		return false, fmt.Errorf("failed to query pipedald status: unexpected output %q", trimmed)
	}
}

func (c *CtlController) Stop() error {
	out, errOut, err := c.invoke("stop")
	if err != nil {
		msg := strings.TrimSpace(errOut)
		if msg == "" {
			msg = strings.TrimSpace(out)
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("failed to stop pipedald (check /etc/sudoers.d/resomatcha-studio): %s", msg)
	}
	return nil
}

func (c *CtlController) Start() error {
	out, errOut, err := c.invoke("start")
	if err != nil {
		msg := strings.TrimSpace(errOut)
		if msg == "" {
			msg = strings.TrimSpace(out)
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("failed to restart pipedald: %s", msg)
	}
	return nil
}
