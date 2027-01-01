package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/uk63/resomatcha/internal/api"
	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/capture"
	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/library"
	"github.com/uk63/resomatcha/internal/recovery"
	"github.com/uk63/resomatcha/internal/session"
	studio "github.com/uk63/resomatcha/studio"
)

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

// Relative to the executable. CMake overrides this for custom install directories.
var ctlDir = "../libexec/resomatcha"

func parsePiPedalIntegrationEnv(raw string) (set bool, enabled bool, err error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "":
		return false, false, nil
	case "1", "true":
		return true, true, nil
	case "0", "false":
		return true, false, nil
	default:
		return true, false, fmt.Errorf("invalid RESOMATCHA_PIPEDAL_INTEGRATION=%q (expected 0 or 1)", raw)
	}
}

// resolveAudioController determines whether PiPedal host integration is enabled
// and resolves the audio control helper path. When integration is disabled, it
// returns (nil, nil) so Studio runs standalone without invoking systemctl/helpers.
// When integration is enabled and the helper is missing/broken (unless explicitly
// overridden via RESOMATCHA_AUDIO_CTL, which fails fast), it returns a non-nil
// CtlController so Studio surfaces an integration error instead of silently
// falling back to non-integrated mode.
func resolveAudioController(binDir, repoDir string, explicitRepo bool, logger *slog.Logger) (audio.HostController, error) {
	modeSet, modeEnabled, err := parsePiPedalIntegrationEnv(os.Getenv("RESOMATCHA_PIPEDAL_INTEGRATION"))
	if err != nil {
		return nil, err
	}
	explicitCtlPath := strings.TrimSpace(os.Getenv("RESOMATCHA_AUDIO_CTL"))
	explicitCtl := explicitCtlPath != ""

	if modeSet && !modeEnabled {
		if explicitCtl {
			logger.Warn("RESOMATCHA_PIPEDAL_INTEGRATION=0 overrides RESOMATCHA_AUDIO_CTL; running without PiPedal integration")
		} else {
			logger.Info("PiPedal integration disabled; running in standalone Studio mode")
		}
		return nil, nil
	}

	if explicitCtl {
		ctl := &audio.CtlController{CtlPath: explicitCtlPath, Timeout: 20 * time.Second}
		if err := audio.ValidateCtl(ctl.CtlPath); err != nil {
			return nil, fmt.Errorf("invalid or non-executable configured Studio audio control helper (%s): %w", ctl.CtlPath, err)
		}
		return ctl, nil
	}

	installedCtl := filepath.Join(binDir, ctlDir, "resomatcha-audio-ctl")
	if modeSet && modeEnabled {
		candidates := []string{installedCtl}
		if explicitRepo {
			candidates = []string{
				filepath.Join(repoDir, "tools", "resomatcha-audio-ctl"),
				installedCtl,
			}
		} else {
			candidates = append(candidates,
				filepath.Join(binDir, "resomatcha-audio-ctl"),
				filepath.Join(repoDir, "tools", "resomatcha-audio-ctl"),
			)
		}
		chosen := candidates[0]
		for _, candidate := range candidates {
			if audio.ValidateCtl(candidate) == nil {
				chosen = candidate
				break
			}
		}
		ctl := &audio.CtlController{CtlPath: chosen, Timeout: 20 * time.Second}
		if err := audio.ValidateCtl(ctl.CtlPath); err != nil {
			logger.Error("PiPedal integration is enabled, but audio control helper is missing or unusable; refusing standalone fallback", "path", ctl.CtlPath, "error", err)
		}
		return ctl, nil
	}

	// Unset RESOMATCHA_PIPEDAL_INTEGRATION and unset RESOMATCHA_AUDIO_CTL:
	// Enable PiPedal integration only when the installed helper path is present
	// alongside the executable (e.g. resomatcha-pipedal or --component PiPedal).
	if _, statErr := os.Lstat(installedCtl); statErr == nil {
		ctl := &audio.CtlController{CtlPath: installedCtl, Timeout: 20 * time.Second}
		if err := audio.ValidateCtl(ctl.CtlPath); err != nil {
			logger.Error("installed PiPedal audio control helper is invalid or not executable; refusing standalone fallback", "path", ctl.CtlPath, "error", err)
		}
		return ctl, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		ctl := &audio.CtlController{CtlPath: installedCtl, Timeout: 20 * time.Second}
		logger.Error("cannot inspect installed PiPedal audio control helper; refusing standalone fallback", "path", ctl.CtlPath, "error", statErr)
		return ctl, nil
	}

	logger.Info("PiPedal audio control helper not installed; running without PiPedal host integration", "path", installedCtl)
	return nil, nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	var (
		host       string
		port       int
		libraryDir string
		buildDir   string
		repoDir    string
	)
	fsFlags := flag.NewFlagSet("resomatcha-studio", flag.ContinueOnError)
	fsFlags.StringVar(&host, "host", envStr("RESOMATCHA_STUDIO_HOST", "0.0.0.0"), "Bind host")
	fsFlags.IntVar(&port, "port", envInt("RESOMATCHA_STUDIO_PORT", 8085), "Bind port")
	fsFlags.StringVar(&libraryDir, "library-dir", envStr("RESOMATCHA_LIBRARY_DIR", library.PiPedalLibrary), "Shared ResoMatcha profile directory")
	fsFlags.StringVar(&buildDir, "build-dir", envStr("RESOMATCHA_BUILD_DIR", ""), "Directory containing resomatcha-dsp")
	fsFlags.StringVar(&repoDir, "repo-dir", envStr("RESOMATCHA_REPO_DIR", ""), "Repository root directory (for build/resomatcha-dsp when --build-dir is unset, and tools/resomatcha-audio-ctl when RESOMATCHA_PIPEDAL_INTEGRATION=1)")
	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	// A manual launch must not provision the PiPedal service directory.
	if filepath.Clean(libraryDir) == library.PiPedalLibrary {
		if st, err := os.Lstat(libraryDir); err != nil || !st.IsDir() {
			slog.Error("PiPedal library unavailable. For manual use, specify --library-dir with a local directory.")
			return 1
		}
	}

	logLevel := slog.LevelInfo
	if os.Getenv("RESOMATCHA_STUDIO_QUIET") == "1" {
		logLevel = slog.LevelError
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel}))

	exe, err := os.Executable()
	if err != nil {
		logger.Error("cannot locate Studio executable", "error", err)
		return 1
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	binDir := filepath.Dir(exe)
	explicitRepo := repoDir != ""
	explicitBuild := buildDir != ""
	if !explicitRepo {
		repoDir = filepath.Dir(binDir)
	}
	dspSearchDir := buildDir
	if !explicitBuild && explicitRepo {
		dspSearchDir = filepath.Join(repoDir, "build")
	}
	dspBin, err := dsp.ResolveBinaryFromExe(exe, dspSearchDir)
	if err != nil {
		logger.Error("missing or non-executable Studio DSP dependency (install both CLI and Studio components into the same prefix, or set --build-dir)", "dependency", dsp.BinaryName, "error", err)
		return 1
	}
	buildDir = filepath.Dir(dspBin)
	ctl, err := resolveAudioController(binDir, repoDir, explicitRepo, logger)
	if err != nil {
		logger.Error("invalid PiPedal audio control configuration", "error", err)
		return 1
	}

	staticSub, err := fs.Sub(studio.StaticFS, "static")
	if err != nil {
		logger.Error("failed to open embedded static assets", "error", err)
		return 1
	}

	stateFile := envStr("RESOMATCHA_STATE_FILE", "")
	if stateFile == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			stateFile = filepath.Join(home, ".local", "state", "resomatcha-studio", "paused.json")
		}
	}
	arecordCmd := envStr("RESOMATCHA_ARECORD_CMD", "arecord")
	aplayCmd := envStr("RESOMATCHA_APLAY_CMD", "aplay")
	defaultDuplex := "0"
	if arecordCmd == "arecord" {
		defaultDuplex = "1"
	}

	// Acquire before stale-marker recovery, even when two state paths differ.
	lock, err := studioLock(libraryDir)
	if err != nil {
		logger.Error("cannot acquire Studio instance lock", "error", err)
		return 1
	}
	defer lock.Close()
	libSvc := library.NewService(repoDir, libraryDir, buildDir, capture.MetaDecorator{})
	libSvc.DSPBin = dspBin
	liveMgr := session.NewManager(session.Config{
		Lib:            libSvc,
		AudioCtl:       ctl,
		RecoveryStore:  recovery.NewStore(stateFile),
		Logger:         logger,
		ArecordCmd:     arecordCmd,
		AplayCmd:       aplayCmd,
		DuplexPlayback: envStr("RESOMATCHA_ALSA_DUPLEX_PLAYBACK", defaultDuplex) == "1",
		DuplexWarmup:   time.Duration(envFloat("RESOMATCHA_ALSA_DUPLEX_WARMUP_S", 0.15) * float64(time.Second)),
		Settle:         time.Duration(envFloat("RESOMATCHA_ALSA_SETTLE_S", 0.4) * float64(time.Second)),
		Timeout:        time.Duration(envFloat("RESOMATCHA_SESSION_TIMEOUT_S", 900) * float64(time.Second)),
		Defaults: session.Defaults{
			Device:        envStr("RESOMATCHA_ALSA_DEVICE", "hw:0,0"),
			Rate:          envInt("RESOMATCHA_ALSA_RATE", 48000),
			Format:        envStr("RESOMATCHA_ALSA_FORMAT", "S32_LE"),
			AlsaChannels:  envInt("RESOMATCHA_ALSA_CHANNELS", 2),
			DIChannel:     envInt("RESOMATCHA_ALSA_DI_CHANNEL", 1),
			NoteDurationS: 3,
		},
	})
	defer liveMgr.CleanupOnExit()

	handler := api.NewServer(libSvc, liveMgr, staticSub, logger)
	addr := fmt.Sprintf("%s:%d", host, port)
	srv := &http.Server{
		Addr:        addr,
		Handler:     handler,
		ReadTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, WriteTimeout: 7 * time.Minute,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		logger.Info("shutting down resomatcha-studio")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			_ = srv.Close()
		}
	}()

	fmt.Printf("resomatcha-studio listening on http://%s (library: %s)\n", addr, libraryDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server exited with error", "error", err)
		stop()
		<-drained
		return 1
	}
	stop()
	<-drained
	return 0
}
