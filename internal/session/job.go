package session

import (
	"context"
	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/capture"
	"github.com/uk63/resomatcha/internal/library"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type guidedJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	phase  atomic.Value
}

// No Manager lock here. Cancel waits for done with the lock held.
func (m *Manager) runGuided(ctx context.Context, j *guidedJob, a audio.AlsaSettings, dur, inst, pos int, noise float64, path string) (map[string]any, error) {
	defer close(j.done)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	err := func() error {
		dp := m.startDuplexPlayback(a, dur, false)
		if dp != nil {
			defer stopDuplexProc(dp)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(m.duplexWarmup):
			}
		}
		rec, cancel := context.WithTimeout(ctx, time.Duration(dur+15)*time.Second)
		defer cancel()
		cmd := exec.CommandContext(rec, m.arecordCmd, m.buildArecordArgs(a, dur, path)...)
		cmd.WaitDelay = 2 * time.Second
		j.phase.Store("recording")
		out, err := cmd.CombinedOutput()
		if rec.Err() == context.DeadlineExceeded {
			return library.NewError(504, "Recording timed out")
		}
		if err != nil {
			return library.NewError(500, "Recording failed: "+err.Error()+" "+string(out))
		}
		if fi, e := os.Stat(path); e != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return library.NewError(500, "No recorded audio")
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	j.phase.Store("validating")
	dspBin, err := m.lib.ResolveDSP()
	if err != nil {
		return nil, library.NewError(500, err.Error())
	}
	return capture.RunCheckNote(ctx, dspBin, inst, pos, noise, a.DIChannel, path)
}

func (m *Manager) finishClassicLocked(manual bool) error {
	s, rp := m.sess, m.activeProc
	select {
	case <-rp.done:
		manual = false
	default:
	}
	m.terminateProcLocked()
	s.classicRunning = false
	s.lastActivity = m.now()
	path := s.classicPending
	s.classicPending = ""
	fail := func(reason string) error {
		_ = os.Remove(path)
		s.classicError = reason
		s.classicDurationS = 0
		if s.classicStats != nil {
			s.classicDurationS, _ = s.classicStats["duration_s"].(float64)
		}
		return library.NewError(500, reason)
	}
	ps := rp.cmd.ProcessState
	if ps == nil {
		return fail("Recorder did not exit cleanly")
	}
	if !ps.Success() {
		ws, ok := ps.Sys().(syscall.WaitStatus)
		sigIntExit := manual && ok && ws.Signaled() && ws.Signal() == syscall.SIGINT
		// Debian 13 alsa-utils arecord (1.2.14) traps SIGINT, prints
		// "Aborted by signal Interrupt..." to stderr, finalizes the WAV header,
		// and exits with code 1. Only accept exit 1 on an explicit user Stop
		// with that exact SIGINT message; real capture errors remain rejected.
		arecordSigInt := manual && ps.ExitCode() == 1 && strings.Contains(rp.stderr.String(), "Aborted by signal Interrupt")
		if !sigIntExit && !arecordSigInt {
			return fail("Recording failed: " + ps.String())
		}
	}
	stats, err := audio.AnalyzeMultichannelWAV(path)
	if err != nil || stats.Frames < 2*stats.SampleRate || stats.Frames > 80*stats.SampleRate || stats.SampleRate != s.alsa.Rate || stats.Channels != s.alsa.AlsaChannels {
		return fail("Expected a valid 2–80 second WAV matching the session rate and channel count")
	}
	c := stats.PerChannel[s.alsa.DIChannel-1]
	old := s.classicWav
	s.classicWav = path
	s.classicDurationS = stats.DurationS
	s.classicStats = map[string]any{"duration_s": stats.DurationS, "sample_rate": stats.SampleRate, "di_channel": c.Channel, "peak_dbfs": c.PeakDBFS, "clipping": c.Clipping}
	if old != "" {
		_ = os.Remove(old)
	}
	return nil
}
