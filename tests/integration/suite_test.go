//go:build integration

// Package integration runs black-box CLI, Studio API, live capture, audio-ctl,
// and CMake install tests against built binaries using only the Go standard library.
package integration

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	suiteFlag          = flag.String("case", "all", "CTest case name")
	cmakeBin           = flag.String("cmake", "", "path to cmake")
	buildDirFlag       = flag.String("build", "", "build directory")
	repoDirFlag        = flag.String("repo", "", "repository root directory")
	goBinFlag          = flag.String("go", "", "path to go executable")
	prefixFlag         = flag.String("prefix", "/usr/local", "CMAKE_INSTALL_PREFIX")
	binDirFlag         = flag.String("bindir", "bin", "CMAKE_INSTALL_BINDIR")
	libexecDirFlag     = flag.String("libexecdir", "libexec/resomatcha", "CMAKE_INSTALL_LIBEXECDIR")
	dataDirFlag        = flag.String("datadir", "share", "CMAKE_INSTALL_DATADIR")
	lv2DirFlag         = flag.String("lv2dir", "lib/lv2", "RESOMATCHA_LV2_DIR")
	configFlag         = flag.String("config", "", "CMake build config")
	cliOnFlag          = flag.Bool("cli-enabled", true, "whether Go resomatcha CLI is built")
	pipedalDefaultFlag = flag.Bool("pipedal-default", false, "whether RESOMATCHA_INSTALL_PIPEDAL_HELPER is ON")
	sdkRequiredFlag    = flag.Bool("sdk-required", false, "whether RESOMATCHA_REQUIRE_LV2_SDK is ON")
	cliBin             = flag.String("cli", "", "path to unified resomatcha CLI")
	dspBin             = flag.String("dsp", "", "path to internal resomatcha-dsp executable")
	completionsDirFlag = flag.String("completions", "", "path to generated completions directory")
	studioBin          = flag.String("studio", "", "path to resomatcha-studio")
	audioCtlFlag       = flag.String("audio-ctl", "", "path to tools/resomatcha-audio-ctl")
)

func TestMain(m *testing.M) {
	switch os.Getenv("RESOMATCHA_TEST_HELPER") {
	case "mock-audio-ctl":
		os.Exit(runMockAudioCtl(os.Args[1:]))
	case "mock-arecord":
		os.Exit(runMockArecord(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestIntegration(t *testing.T) {
	cases := map[string]func(*testing.T){
		"cli_help":            testCLIHelpAndArgs,
		"cli_gain_safety":     testCLIGainSafety,
		"ir_output_integrity": testIROutputIntegrity,
		"wav_capture_cli":     testWAVCaptureCLI,
		"check_note_cli":      testCheckNoteCLI,
		"cli_completion":      testCLICompletion,
		"audio_ctl":           testAudioCtl,
		"studio_api":          testStudioAPI,
		"live_capture_api":    testLiveCaptureAPI,
		"studio_install":      testStudioInstall,
	}
	if *suiteFlag != "all" && cases[*suiteFlag] == nil {
		t.Fatalf("unknown integration case %q", *suiteFlag)
	}
	for name, fn := range cases {
		if *suiteFlag != "all" && *suiteFlag != name {
			continue
		}
		t.Run(name, fn)
	}
}

func resolveBin(flagVal, fallbackName string) string {
	if flagVal != "" {
		return flagVal
	}
	if *buildDirFlag != "" {
		return filepath.Join(*buildDirFlag, fallbackName)
	}
	return fallbackName
}

func findFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("findFreePort: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func startStudio(t *testing.T, studioExe, libDir, stateFile, cwd string, extraArgs []string, extraEnv map[string]string, stripResomatchaEnv bool) (*exec.Cmd, int, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	port := findFreePort(t)
	args := []string{
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--library-dir", libDir,
	}
	args = append(args, extraArgs...)

	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if stripResomatchaEnv && strings.HasPrefix(k, "RESOMATCHA_") {
			continue
		}
		if k == "RESOMATCHA_REPO_DIR" || k == "RESOMATCHA_BUILD_DIR" || k == "RESOMATCHA_AUDIO_CTL" {
			continue
		}
		env = append(env, kv)
	}
	if _, hasQuiet := extraEnv["RESOMATCHA_STUDIO_QUIET"]; !hasQuiet {
		env = append(env, "RESOMATCHA_STUDIO_QUIET=1")
	}
	env = append(env,
		"RESOMATCHA_STATE_FILE="+stateFile,
		"RESOMATCHA_STUDIO_LOCK_FILE="+stateFile+".lock",
	)
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}

	cmd := exec.Command(studioExe, args...)
	cmd.Dir = cwd
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", studioExe, err)
	}

	client := &http.Client{Timeout: time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/health", port)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return cmd, port, &stdout, &stderr
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	t.Fatalf("resomatcha-studio did not become healthy on port %d; stdout=%q stderr=%q", port, stdout.String(), stderr.String())
	return nil, 0, nil, nil
}

func stopStudio(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

// makeGuitarWAVBytes synthesizes a 12-note 25s mono 16-bit PCM WAV accepted by resomatcha-dsp capture.
func makeGuitarWAVBytes(rate int, tilt, amplitude float64) []byte {
	n := rate * 25
	pcm := make([]byte, n*2)
	for i := range 12 {
		f := 82.406889 * math.Pow(2.0, float64(i)/12.0)
		base := i*2*rate + rate/2
		for j := range rate {
			t := float64(j) / float64(rate)
			env := math.Exp(-3.0*t) * math.Min(t/0.005, 1.0)
			var s float64
			for k := 1; k < 18; k++ {
				s += math.Sin(2.0*math.Pi*f*float64(k)*t) / math.Pow(float64(k), tilt)
			}
			v := amplitude * s * env
			iv := int(math.Round(v * 32767.0))
			if iv < -32767 {
				iv = -32767
			} else if iv > 32767 {
				iv = 32767
			}
			binary.LittleEndian.PutUint16(pcm[(base+j)*2:], uint16(int16(iv)))
		}
	}
	return encodeSimpleWAV(1, 1, rate, 16, pcm)
}

func encodeSimpleWAV(audioFmt, channels uint16, rate int, bits uint16, data []byte) []byte {
	align := channels * (bits / 8)
	var fmtChunk [16]byte
	binary.LittleEndian.PutUint16(fmtChunk[0:], audioFmt)
	binary.LittleEndian.PutUint16(fmtChunk[2:], channels)
	binary.LittleEndian.PutUint32(fmtChunk[4:], uint32(rate))
	binary.LittleEndian.PutUint32(fmtChunk[8:], uint32(rate)*uint32(align))
	binary.LittleEndian.PutUint16(fmtChunk[12:], align)
	binary.LittleEndian.PutUint16(fmtChunk[14:], bits)

	var buf bytes.Buffer
	buf.Grow(44 + len(data))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	buf.Write(fmtChunk[:])
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

// makeNoteS32WAV generates an S32_LE multi-channel single-note WAV.
func makeNoteS32WAV(midi, rate int, durationS, amplitude float64, channels, activeCh int, clip bool) []byte {
	freq := 440.0 * math.Pow(2.0, float64(midi-69)/12.0)
	n := int(float64(rate) * durationS)
	onset := int(float64(rate) * 0.4)
	samples := make([]float64, n)
	for i := onset; i < n; i++ {
		t := float64(i-onset) / float64(rate)
		env := math.Exp(-2.8*t) * math.Min(t/0.004, 1.0)
		var s float64
		for k := 1; k < 18; k++ {
			s += math.Sin(2.0*math.Pi*freq*float64(k)*t) / math.Pow(float64(k), 1.25)
		}
		samples[i] = amplitude * s * env
	}
	if clip && onset+200 < n {
		samples[onset+200] = 1.0
	}
	frames := make([]byte, n*channels*4)
	act := activeCh - 1
	pos := 0
	for _, v := range samples {
		iv := int64(math.Round(v * 2147483647.0))
		if iv < -2147483647 {
			iv = -2147483647
		} else if iv > 2147483647 {
			iv = 2147483647
		}
		for ch := range channels {
			var sample int32
			if ch == act {
				sample = int32(iv)
			}
			binary.LittleEndian.PutUint32(frames[pos:], uint32(sample))
			pos += 4
		}
	}
	return encodeSimpleWAV(1, uint16(channels), rate, 32, frames)
}

func runMockAudioCtl(args []string) int {
	baseDir := os.Getenv("RESOMATCHA_MOCK_DIR")
	if baseDir == "" || len(args) != 1 {
		return 2
	}
	stateFile := filepath.Join(baseDir, "pipedal_state.txt")
	logFile := filepath.Join(baseDir, "pipedal_log.txt")
	switch args[0] {
	case "status":
		raw, err := os.ReadFile(stateFile)
		if err != nil {
			fmt.Println("inactive")
			return 0
		}
		st := strings.TrimSpace(string(raw))
		if st == "error" {
			fmt.Fprintln(os.Stderr, "mock systemctl dbus failure")
			return 1
		}
		fmt.Println(st)
		return 0
	case "stop":
		_ = os.WriteFile(stateFile, []byte("inactive\n"), 0o644)
		appendLine(logFile, "stop\n")
		return 0
	case "start":
		_ = os.WriteFile(stateFile, []byte("active\n"), 0o644)
		appendLine(logFile, "start\n")
		return 0
	default:
		return 2
	}
}

func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

func runMockArecord(args []string) int {
	baseDir := os.Getenv("RESOMATCHA_MOCK_DIR")
	if baseDir == "" || len(args) == 0 {
		return 2
	}
	rate := 48000
	channels := 8
	outPath := args[len(args)-1]
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-r" {
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				rate = v
			}
		} else if args[i] == "-c" {
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				channels = v
			}
		}
	}
	rawMode, _ := os.ReadFile(filepath.Join(baseDir, "arecord_mode.txt"))
	mode := strings.TrimSpace(string(rawMode))
	if mode == "" {
		mode = "note:40:5"
	}
	if mode == "classic" {
		fixture, err := os.ReadFile(filepath.Join(baseDir, "classic_fixture.wav"))
		if err != nil {
			return 1
		}
		if err := os.WriteFile(outPath, fixture, 0o644); err != nil {
			return 1
		}
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		select {
		case <-sigCh:
		case <-time.After(5 * time.Second):
		}
		return 0
	}
	midi, activeCh := 40, 5
	if strings.HasPrefix(mode, "note:") {
		parts := strings.Split(mode, ":")
		if len(parts) >= 2 {
			if v, err := strconv.Atoi(parts[1]); err == nil {
				midi = v
			}
		}
		if len(parts) >= 3 {
			if v, err := strconv.Atoi(parts[2]); err == nil {
				activeCh = v
			}
		}
	}
	wav := makeNoteS32WAV(midi, rate, 2.4, 0.2, channels, activeCh, false)
	if err := os.WriteFile(outPath, wav, 0o644); err != nil {
		return 1
	}
	return 0
}
