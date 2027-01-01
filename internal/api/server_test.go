package api

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uk63/resomatcha/internal/audio"
	"github.com/uk63/resomatcha/internal/capture"
	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/library"
	"github.com/uk63/resomatcha/internal/recovery"
	"github.com/uk63/resomatcha/internal/session"
	studio "github.com/uk63/resomatcha/studio"
)

type noopCtl struct{}

func (noopCtl) IsActive() (bool, error) { return false, nil }
func (noopCtl) Stop() error             { return nil }
func (noopCtl) Start() error            { return nil }

func newTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	tmp := t.TempDir()
	staticSub, err := fs.Sub(studio.StaticFS, "static")
	if err != nil {
		t.Fatalf("fs.Sub failed: %v", err)
	}
	lib := library.NewService(tmp, tmp, tmp, capture.MetaDecorator{})
	live := session.NewManager(session.Config{
		Lib:           lib,
		AudioCtl:      noopCtl{},
		RecoveryStore: recovery.NewStore(filepath.Join(tmp, "paused.json")),
		ArecordCmd:    "/bin/false",
	})
	t.Cleanup(live.CleanupOnExit)
	srv := httptest.NewServer(NewServer(lib, live, staticSub, nil))
	t.Cleanup(srv.Close)
	return srv, tmp
}

func TestEmbeddedStaticHealthAndMeta(t *testing.T) {
	srv, _ := newTestServer(t)

	for _, ep := range []struct {
		path string
		want string
	}{
		{"/", "text/html"},
		{"/static/app.js", "javascript"},
		{"/static/style.css", "text/css"},
	} {
		resp, err := http.Get(srv.URL + ep.path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", ep.path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), ep.want) {
			t.Fatalf("GET %s: status=%d ctype=%s", ep.path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("missing security header on %s", ep.path)
		}
	}

	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/health failed: %v", err)
	}
	var h map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&h)
	_ = resp.Body.Close()
	if h["status"] != "ok" {
		t.Fatalf("unexpected health: %+v", h)
	}

	resp, err = http.Get(srv.URL + "/api/meta")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/meta failed: %v", err)
	}
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	_ = resp.Body.Close()
	if m["version"] != library.Version {
		t.Fatalf("unexpected meta version: %v", m["version"])
	}
	rawNoise, ok := m["noise_options"].([]any)
	if !ok || len(rawNoise) != len(dsp.NoiseOptions) {
		t.Fatalf("meta noise_options mismatch: got %v want %v", m["noise_options"], dsp.NoiseOptions)
	}
	for i, want := range dsp.NoiseOptions {
		if int(rawNoise[i].(float64)) != want {
			t.Fatalf("meta noise_options[%d] = %v, want %d", i, rawNoise[i], want)
		}
	}
}

func TestRelativeBuildDirDotHealthAndInspectConsistency(t *testing.T) {
	// Regression test for `--build-dir .`: Health and Inspect must both resolve the exact
	// normalized absolute path even with empty PATH and spaces/Japanese characters in CWD.
	root := t.TempDir()
	buildDir := filepath.Join(root, "ビルド テスト")
	libDir := filepath.Join(root, "library")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(libDir, "Source"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(libDir, "Target"), 0o755); err != nil {
		t.Fatal(err)
	}
	prof := "GTP1 83 1 1\n1\n2\n3\n4\n"
	if err := os.WriteFile(filepath.Join(libDir, "Source", "s.gtprofile"), []byte(prof), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "Target", "t.gtprofile"), []byte(prof), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a valid minimal float32 IR WAV fixture emitted by stub resomatcha-dsp.
	irBytes, err := audio.EncodeIR([]float64{1.0, 0.0, 0.0, 0.0}, 48000, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	irFixture := filepath.Join(root, "fixture.wav")
	if err := os.WriteFile(irFixture, irBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	dspBin := filepath.Join(buildDir, "resomatcha-dsp")
	stub := "#!/bin/sh\n" +
		"if [ \"$1\" = \"ir\" ]; then\n" +
		"  /bin/cp '" + irFixture + "' \"$4\"\n" +
		"  echo 'taps=4 junction=0 max truncation error=-120 dB; safety trim=0 dB'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(dspBin, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(buildDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	t.Setenv("PATH", "")

	// Simulate `resomatcha-studio --build-dir .`
	resolved, err := dsp.ResolveBinaryFromExe("", ".")
	if err != nil {
		t.Fatalf("ResolveBinaryFromExe(\".\") failed: %v", err)
	}
	lib := library.NewService("", libDir, ".", capture.MetaDecorator{})
	lib.DSPBin = resolved
	srv := NewServer(lib, nil, nil, nil)

	// 1. Health must report true.
	hw := httptest.NewRecorder()
	srv.ServeHTTP(hw, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if hw.Code != 200 {
		t.Fatalf("health status %d: %s", hw.Code, hw.Body.String())
	}
	var health map[string]any
	_ = json.Unmarshal(hw.Body.Bytes(), &health)
	bins := health["binaries"].(map[string]any)
	if bins["resomatcha_dsp"] != true {
		t.Fatalf("expected resomatcha_dsp=true, got %+v", bins)
	}

	// 2. Inspect must succeed with HTTP 200 (not HTTP 500 due to relative bare binary name).
	iw := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/inspect", bytes.NewBufferString(`{"source":"Source/s.gtprofile","target":"Target/t.gtprofile"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.ServeHTTP(iw, req)
	if iw.Code != 200 {
		t.Fatalf("inspect with --build-dir . returned %d: %s", iw.Code, iw.Body.String())
	}

	// 3. Removing execute permission at runtime must flip BOTH Health and Inspect consistently.
	if err := os.Chmod(dspBin, 0o644); err != nil {
		t.Fatal(err)
	}
	hw2 := httptest.NewRecorder()
	srv.ServeHTTP(hw2, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	var health2 map[string]any
	_ = json.Unmarshal(hw2.Body.Bytes(), &health2)
	if health2["binaries"].(map[string]any)["resomatcha_dsp"] != false {
		t.Fatalf("expected resomatcha_dsp=false after chmod -x, got %+v", health2)
	}
	iw2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/inspect", bytes.NewBufferString(`{"source":"Source/s.gtprofile","target":"Target/t.gtprofile"}`))
	req2.Header.Set("Content-Type", "application/json")
	srv.ServeHTTP(iw2, req2)
	if iw2.Code != 500 {
		t.Fatalf("expected HTTP 500 after chmod -x, got %d", iw2.Code)
	}

	// 4. Passing a directory directly to capture.RunCheckNote must fail cleanly.
	if _, err := capture.RunCheckNote(t.Context(), buildDir, 0, 1, 0, 0, irFixture); err == nil {
		t.Fatal("capture.RunCheckNote unexpectedly accepted a directory path")
	}
}

func TestCSRFFormatsAndRenameConflict(t *testing.T) {
	srv, tmp := newTestServer(t)

	// Cross-site POST must be rejected with 403.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/profiles/rename", bytes.NewBufferString(`{"path":"a","new_name":"b"}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("CSRF req failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for cross-site POST, got %d", resp.StatusCode)
	}

	// Create two valid GTP1 profiles and verify rename conflict returns 409.
	p1 := "GTP1 83 1 1\n1\n2\n3\n4\n"
	_ = os.MkdirAll(filepath.Join(tmp, "Source"), 0o775)
	_ = os.WriteFile(filepath.Join(tmp, "Source", "One.gtprofile"), []byte(p1), 0o664)
	_ = os.WriteFile(filepath.Join(tmp, "Source", "Two.gtprofile"), []byte(p1), 0o664)

	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/profiles/rename", bytes.NewBufferString(`{"path":"Source/One.gtprofile","new_name":"Two"}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("rename req failed: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != 409 {
		t.Fatalf("expected 409 on rename collision, got %d", resp2.StatusCode)
	}
}

func TestConcurrentUploadRejected(t *testing.T) {
	s := NewServer(nil, nil, nil, nil)
	s.upload <- struct{}{}
	for _, path := range []string{"/api/profiles/import", "/api/library/unpack", "/api/capture"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("%s returned %d", path, w.Code)
		}
	}
}

// Call ServeHTTP directly so net/http's end-of-request cleanup cannot
// conceal a missing handler defer. The stored ZIP also exceeds 2 MiB.
func TestMultipartCleanup(t *testing.T) {
	var backup bytes.Buffer
	zw := zip.NewWriter(&backup)
	for _, name := range []string{"a.gtprofile", "b.gtprofile"} {
		member, err := zw.CreateHeader(&zip.FileHeader{Name: "ResoMatcha Library/Source/" + name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(member, strings.Repeat(" ", 1<<20)+"GTP1 83 1 1\n1\n2\n3\n4\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	makePCM32WAV := func(rate, channels, seconds int) []byte {
		frames := rate * seconds
		frameBytes := channels * 4
		dataSize := frames * frameBytes
		buf := make([]byte, 44+dataSize)
		le := binary.LittleEndian
		copy(buf[0:4], "RIFF")
		le.PutUint32(buf[4:8], uint32(36+dataSize))
		copy(buf[8:12], "WAVE")
		copy(buf[12:16], "fmt ")
		le.PutUint32(buf[16:20], 16)
		le.PutUint16(buf[20:22], 1)
		le.PutUint16(buf[22:24], uint16(channels))
		le.PutUint32(buf[24:28], uint32(rate))
		le.PutUint32(buf[28:32], uint32(rate*frameBytes))
		le.PutUint16(buf[32:34], uint16(frameBytes))
		le.PutUint16(buf[34:36], 32)
		copy(buf[36:40], "data")
		le.PutUint32(buf[40:44], uint32(dataSize))
		return buf
	}
	large := make([]byte, (2<<20)+1)
	// 12s @ 48 kHz mono 32-bit PCM = 2,304,044 bytes (>2 MiB multipart spill threshold).
	largeWAV := makePCM32WAV(48000, 1, 12)
	for _, tc := range []struct {
		path, filename, name string
		data                 []byte
		status               int
		message              string
	}{
		{"/api/library/unpack", "backup.zip", "", backup.Bytes(), 200, "Restored"},
		{"/api/library/unpack", "backup.txt", "", large, 400, "Upload exactly one"},
		{"/api/library/unpack", "backup.zip", "", large, 400, "invalid backup archive"},
		{"/api/capture", "input.wav", "Good", largeWAV, 200, "Good.gtprofile"},
		{"/api/capture", "input.wav", "", largeWAV, 400, "Profile name is required"},
		{"/api/capture", "input.wav", "BadWav", large, 400, "WAV is empty or malformed"},
		{"/api/capture", "input.wav", "Fail", largeWAV, 400, "capture failed"},
	} {
		t.Run(tc.path+"/"+tc.message, func(t *testing.T) {
			root, build, tmp := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("TMPDIR", tmp)
			const stub = `#!/bin/sh
case "$3" in
  */Fail.gtprofile) echo 'capture failed' >&2; exit 1 ;;
esac
echo 'GTP1 83 1 1 1 2 3 4' > "$3"
`
			if err := os.WriteFile(filepath.Join(build, "resomatcha-dsp"), []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			s := NewServer(library.NewService("", root, build, nil), nil, nil, nil)
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			if err := form.WriteField("name", tc.name); err != nil {
				t.Fatal(err)
			}
			part, err := form.CreateFormFile("file", tc.filename)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(tc.data); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", tc.path, &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			// A memory-backed upload would still open successfully.
			if f, err := req.MultipartForm.File["file"][0].Open(); !os.IsNotExist(err) {
				if f != nil {
					f.Close()
				}
				t.Fatalf("expected deleted disk-backed upload, got %v", err)
			}
			if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
		})
	}
}

type trackingHostCtl struct {
	active    bool
	statusErr error
	startErr  error
	stops     int
	starts    int
}

func (c *trackingHostCtl) IsActive() (bool, error) {
	if c.statusErr != nil {
		return false, c.statusErr
	}
	return c.active, nil
}
func (c *trackingHostCtl) Stop() error {
	c.stops++
	c.active = false
	return nil
}
func (c *trackingHostCtl) Start() error {
	c.starts++
	if c.startErr != nil {
		return c.startErr
	}
	c.active = true
	return nil
}

func TestStrictInputValidationAndZeroSideEffects(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "build")
	libDir := filepath.Join(root, "library")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(libDir, "Source"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(libDir, "Target"), 0o755); err != nil {
		t.Fatal(err)
	}
	prof := "GTP1 83 1 1\n1\n2\n3\n4\n"
	existingSrc := filepath.Join(libDir, "Source", "s.gtprofile")
	if err := os.WriteFile(existingSrc, []byte(prof), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "Target", "t.gtprofile"), []byte(prof), 0o644); err != nil {
		t.Fatal(err)
	}

	irBytes, err := audio.EncodeIR([]float64{1.0, 0.0, 0.0, 0.0}, 48000, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	irFixture := filepath.Join(root, "fixture.wav")
	if err := os.WriteFile(irFixture, irBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	dspMarker := filepath.Join(root, "dsp_invoked")
	arecordMarker := filepath.Join(root, "arecord_invoked")
	dspStub := "#!/bin/sh\n" +
		"echo \"$@\" >> '" + dspMarker + "'\n" +
		"if [ \"$1\" = \"ir\" ]; then\n" +
		"  /bin/cp '" + irFixture + "' \"$4\"\n" +
		"  echo 'taps=4 junction=0 max truncation error=-120 dB; safety trim=0 dB'\n" +
		"  exit 0\n" +
		"fi\n" +
		"if [ \"$1\" = \"capture\" ]; then\n" +
		"  echo 'GTP1 83 1 1 1 2 3 4' > \"$3\"\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(buildDir, "resomatcha-dsp"), []byte(dspStub), 0o755); err != nil {
		t.Fatal(err)
	}
	arecordStub := "#!/bin/sh\necho \"$@\" >> '" + arecordMarker + "'\nexit 1\n"
	arecordPath := filepath.Join(root, "mock-arecord")
	if err := os.WriteFile(arecordPath, []byte(arecordStub), 0o755); err != nil {
		t.Fatal(err)
	}

	ctl := &trackingHostCtl{active: true}
	lib := library.NewService("", libDir, buildDir, capture.MetaDecorator{})
	live := session.NewManager(session.Config{
		Lib:           lib,
		AudioCtl:      ctl,
		RecoveryStore: recovery.NewStore(filepath.Join(root, "paused.json")),
		ArecordCmd:    arecordPath,
		Settle:        0,
	})
	t.Cleanup(live.CleanupOnExit)
	srv := NewServer(lib, live, nil, nil)

	postJSON := func(path, raw string, sid string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.Header.Set("X-ResoMatcha-Session", sid)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Inspect API: invalid inputs must return 400 with ZERO DSP invocations.
	invalidInspect := []struct {
		name string
		body string
	}{
		{"unsupported_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":96000}`},
		{"decimal_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":48000.9}`},
		{"decimal_zero_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":48000.0}`},
		{"string_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":"oops"}`},
		{"numeric_string_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":"48000"}`},
		{"overflow_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":9999999999999999999999}`},
		{"null_rate", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":null}`},
		{"string_weight", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","weight":"oops"}`},
		{"null_weight", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","weight":null}`},
		{"overflow_weight", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","weight":1e400}`},
		{"string_bool_profile_gain", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","profile_gain":"true"}`},
		{"number_bool_confidence", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","confidence":1}`},
		{"null_bool_equal_positions", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","equal_positions":null}`},
		{"empty_algorithm", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","algorithm":""}`},
		{"bad_algorithm", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","algorithm":"magic"}`},
		{"bad_mix_mode", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","mix_mode":"unknown"}`},
		{"bad_gain_safety", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","gain_safety":"ignore"}`},
		{"string_reg_floor", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","regularization_floor":"-35"}`},
		{"string_max_corr", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","max_correction":"bad"}`},
		{"non_string_source", `{"source":123,"target":"Target/t.gtprofile"}`},
		{"trailing_json", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile"}{"extra":1}`},
	}
	for _, tc := range invalidInspect {
		w := postJSON("/api/inspect", tc.body, "")
		if w.Code != 400 {
			t.Errorf("inspect/%s: expected 400, got %d (%s)", tc.name, w.Code, w.Body.String())
		}
		if _, err := os.Stat(dspMarker); !os.IsNotExist(err) {
			t.Fatalf("inspect/%s invoked resomatcha-dsp despite HTTP 400!", tc.name)
		}
	}

	// Valid inspect (omitted optional defaults and explicit rate=48000) must still return 200.
	if w := postJSON("/api/inspect", `{"source":"Source/s.gtprofile","target":"Target/t.gtprofile","rate":48000}`, ""); w.Code != 200 {
		t.Fatalf("valid inspect rate=48000 failed: %d %s", w.Code, w.Body.String())
	}
	_ = os.Remove(dspMarker)

	// 2. Multipart /api/capture: invalid form params must return 400 with ZERO DSP calls & ZERO file creation.
	invalidCapture := []struct {
		name   string
		fields map[string]string
	}{
		{"bad_instrument_str", map[string]string{"name": "BadInst", "instrument": "oops"}},
		{"bad_instrument_dec", map[string]string{"name": "BadInst", "instrument": "0.5"}},
		{"bad_pickup_str", map[string]string{"name": "BadPick", "pickup": "neck"}},
		{"bad_noise_str", map[string]string{"name": "BadNoise", "noise": "oops"}},
		{"bad_noise_nan", map[string]string{"name": "BadNoise", "noise": "NaN"}},
		{"bad_noise_inf", map[string]string{"name": "BadNoise", "noise": "Inf"}},
		{"bad_channel_dec", map[string]string{"name": "BadCh", "channel": "1.5"}},
		{"bad_reference_str", map[string]string{"name": "BadRef", "reference": "maybe"}},
	}
	for _, tc := range invalidCapture {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range tc.fields {
			_ = mw.WriteField(k, v)
		}
		part, _ := mw.CreateFormFile("files", "in.wav")
		_, _ = part.Write(irBytes)
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/capture", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != 400 {
			t.Errorf("capture/%s: expected 400, got %d (%s)", tc.name, w.Code, w.Body.String())
		}
		if _, err := os.Stat(dspMarker); !os.IsNotExist(err) {
			t.Fatalf("capture/%s invoked resomatcha-dsp despite HTTP 400!", tc.name)
		}
	}
	// Confirm existing profile untouched and no new files created in Source/.
	if got, _ := os.ReadFile(existingSrc); string(got) != prof {
		t.Fatalf("existing profile modified after rejected captures")
	}
	if entries, _ := os.ReadDir(filepath.Join(libDir, "Source")); len(entries) != 1 {
		t.Fatalf("unexpected files created in Source/: %v", entries)
	}

	// 3. Live level-check & session/start: invalid inputs must return 400 with ZERO PiPedal stop & ZERO arecord.
	invalidLevel := []string{
		`{"duration_s":2.5}`,
		`{"duration_s":"2"}`,
		`{"duration_s":null}`,
		`{"rate":48000.9}`,
		`{"rate":"oops"}`,
		`{"alsa_channels":"2"}`,
		`{"di_channel":1.2}`,
		`{"device":123}`,
		`{"format":null}`,
	}
	for _, raw := range invalidLevel {
		w := postJSON("/api/live/level-check", raw, "")
		if w.Code != 400 {
			t.Errorf("level-check %s: expected 400, got %d (%s)", raw, w.Code, w.Body.String())
		}
	}
	invalidStart := []string{
		`{"mode":"guided","instrument":0.5}`,
		`{"mode":"guided","instrument":"oops"}`,
		`{"mode":"guided","pickup":null}`,
		`{"mode":"guided","noise":"oops"}`,
		`{"mode":"guided","reference":"true"}`,
		`{"mode":"guided","note_duration_s":2.5}`,
		`{"mode":"guided","rate":48000.9}`,
		`{"mode":"guided","name":123}`,
		`{"mode":"guided","subdir":false}`,
		`{"mode":"","instrument":0}`,
	}
	for _, raw := range invalidStart {
		w := postJSON("/api/live/session/start", raw, "")
		if w.Code != 400 {
			t.Errorf("session/start %s: expected 400, got %d (%s)", raw, w.Code, w.Body.String())
		}
	}
	if ctl.stops != 0 || !ctl.active {
		t.Fatalf("PiPedal was stopped on invalid live requests! stops=%d active=%v", ctl.stops, ctl.active)
	}
	if _, err := os.Stat(arecordMarker); !os.IsNotExist(err) {
		t.Fatalf("arecord was launched on invalid live requests!")
	}
	if live.GetStatus()["active"] != false {
		t.Fatalf("session state mutated on invalid start requests!")
	}

	// 4. Start a valid guided session (including UI's empty name:"" and subdir:""),
	// then verify invalid select/record/retry-prev/skip/save return 400 with ZERO state change/arecord/DSP.
	sw := postJSON("/api/live/session/start", `{"mode":"guided","instrument":0,"pickup":1,"role":"Source","noise":0,"name":"","subdir":"","reference":false,"note_duration_s":3}`, "")
	if sw.Code != 200 {
		t.Fatalf("valid session/start failed: %d %s", sw.Code, sw.Body.String())
	}
	var sessState map[string]any
	_ = json.Unmarshal(sw.Body.Bytes(), &sessState)
	sid := sessState["session_id"].(string)

	for _, tc := range []struct {
		ep   string
		body string
	}{
		{"/api/live/session/select", `{"position":1.9}`},
		{"/api/live/session/select", `{"position":"2"}`},
		{"/api/live/session/select", `{"position":null}`},
		{"/api/live/guided/record", `{"position":1.5}`},
		{"/api/live/guided/record", `{"note_duration_s":"3"}`},
		{"/api/live/guided/record", `{"note_duration_s":2.9}`},
		{"/api/live/guided/record", `{"position":null}`},
		{"/api/live/guided/retry-prev", `{"position":"oops"}`},
		{"/api/live/guided/retry-prev", `{"position":1.1}`},
		{"/api/live/guided/skip", `{"position":"oops"}`},
		{"/api/live/guided/skip", `{"position":2.5}`},
		{"/api/live/session/save", `{"name":"Test","pickup":"1"}`},
		{"/api/live/session/save", `{"name":"Test","pickup":1.5}`},
		{"/api/live/session/save", `{"name":"Test","reference":"true"}`},
		{"/api/live/session/save", `{"name":123}`},
		{"/api/live/session/save", `{"name":"Test","subdir":null}`},
		{"/api/live/session/save", `{"name":"Test","role":""}`},
	} {
		w := postJSON(tc.ep, tc.body, sid)
		if w.Code != 400 {
			t.Errorf("%s %s: expected 400, got %d (%s)", tc.ep, tc.body, w.Code, w.Body.String())
		}
	}
	after := live.GetStatus()
	if after["active"] != true || after["current_position"] != 1 || after["note_duration_s"] != 3 {
		t.Fatalf("session state mutated after invalid requests: %+v", after)
	}
	if _, err := os.Stat(arecordMarker); !os.IsNotExist(err) {
		t.Fatalf("arecord was launched after invalid guided/record requests!")
	}
	if _, err := os.Stat(dspMarker); !os.IsNotExist(err) {
		t.Fatalf("resomatcha-dsp was invoked after invalid session/save requests!")
	}

	// Cleanly cancel session and confirm PiPedal resumed.
	cw := postJSON("/api/live/session/cancel", `{}`, sid)
	if cw.Code != 200 || !ctl.active {
		t.Fatalf("cancel failed: code=%d active=%v", cw.Code, ctl.active)
	}
}

func TestMultipartTooLargeReturns413AndMalformed400(t *testing.T) {
	origUpload, origImport := maxUploadBytes, maxImportBytes
	maxUploadBytes = 2048
	maxImportBytes = 2048
	t.Cleanup(func() {
		maxUploadBytes = origUpload
		maxImportBytes = origImport
	})

	srv, _ := newTestServer(t)

	buildOversized := func(field, filename string) ([]byte, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(bytes.Repeat([]byte("A"), 4096))
		_ = mw.Close()
		return buf.Bytes(), mw.FormDataContentType()
	}

	for _, tc := range []struct {
		endpoint string
		field    string
		filename string
	}{
		{"/api/profiles/import", "files", "big.gtprofile"},
		{"/api/library/unpack", "file", "big.zip"},
		{"/api/capture", "files", "big.wav"},
	} {
		t.Run(tc.endpoint+"/413", func(t *testing.T) {
			body, ctype := buildOversized(tc.field, tc.filename)
			req, _ := http.NewRequest(http.MethodPost, srv.URL+tc.endpoint, bytes.NewReader(body))
			req.Header.Set("Content-Type", ctype)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST %s failed: %v", tc.endpoint, err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusRequestEntityTooLarge {
				t.Fatalf("POST %s oversized: expected 413, got %d (%s)", tc.endpoint, resp.StatusCode, string(raw))
			}
		})
		t.Run(tc.endpoint+"/400_malformed", func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+tc.endpoint, strings.NewReader("not-multipart-data"))
			req.Header.Set("Content-Type", "multipart/form-data; boundary=broken")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST %s malformed failed: %v", tc.endpoint, err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("POST %s malformed: expected 400, got %d", tc.endpoint, resp.StatusCode)
			}
		})
	}
}

func TestPackLibraryConcurrencyLimit429AndSlotRelease(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "Source"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "Source", "One.gtprofile"), []byte("GTP1 83 1 1\n1\n2\n3\n4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lib := library.NewService(tmp, tmp, tmp, capture.MetaDecorator{})
	s := NewServer(lib, nil, nil, nil)

	// Hold the pack slot to deterministically test HTTP 429 on a concurrent GET /api/library/pack.
	s.pack <- struct{}{}
	wBusy := httptest.NewRecorder()
	s.ServeHTTP(wBusy, httptest.NewRequest(http.MethodGet, "/api/library/pack", nil))
	if wBusy.Code != http.StatusTooManyRequests {
		<-s.pack
		t.Fatalf("expected 429 while pack busy, got %d (%s)", wBusy.Code, wBusy.Body.String())
	}
	<-s.pack

	// After release, GET /api/library/pack succeeds with a valid ZIP and releases the slot again.
	for i := 0; i < 2; i++ {
		wOK := httptest.NewRecorder()
		s.ServeHTTP(wOK, httptest.NewRequest(http.MethodGet, "/api/library/pack", nil))
		if wOK.Code != http.StatusOK {
			t.Fatalf("pack attempt %d failed: %d (%s)", i+1, wOK.Code, wOK.Body.String())
		}
		if _, err := zip.NewReader(bytes.NewReader(wOK.Body.Bytes()), int64(wOK.Body.Len())); err != nil {
			t.Fatalf("pack attempt %d returned invalid zip: %v", i+1, err)
		}
	}
}

func TestCaptureWAVValidationRejectsAbnormalInputHTTP400(t *testing.T) {
	root, build := t.TempDir(), t.TempDir()
	dspLog := filepath.Join(t.TempDir(), "dsp.log")
	stub := "#!/bin/sh\necho called >> '" + dspLog + "'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(build, "resomatcha-dsp"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	s := NewServer(library.NewService("", root, build, nil), nil, nil, nil)

	makeWAV := func(rate, channels, bits, frames int) []byte {
		frameBytes := channels * (bits / 8)
		dataSize := frames * frameBytes
		buf := make([]byte, 44+dataSize)
		le := binary.LittleEndian
		copy(buf[0:4], "RIFF")
		le.PutUint32(buf[4:8], uint32(36+dataSize))
		copy(buf[8:12], "WAVEfmt ")
		le.PutUint32(buf[16:20], 16)
		le.PutUint16(buf[20:22], 1)
		le.PutUint16(buf[22:24], uint16(channels))
		le.PutUint32(buf[24:28], uint32(rate))
		le.PutUint32(buf[28:32], uint32(rate*frameBytes))
		le.PutUint16(buf[32:34], uint16(frameBytes))
		le.PutUint16(buf[34:36], uint16(bits))
		copy(buf[36:40], "data")
		le.PutUint32(buf[40:44], uint32(dataSize))
		return buf
	}

	cases := []struct {
		name   string
		fields map[string]string
		wav    []byte
	}{
		{"rate_1hz", map[string]string{"name": "A", "mode": "classic"}, makeWAV(1, 1, 8, 10000)},
		{"rate_96khz", map[string]string{"name": "A", "mode": "classic"}, makeWAV(96000, 1, 16, 96000*2)},
		{"ref_44k1", map[string]string{"name": "A", "mode": "classic", "reference": "1"}, makeWAV(44100, 1, 16, 44100*2)},
		{"classic_too_short", map[string]string{"name": "A", "mode": "classic"}, makeWAV(48000, 1, 16, 48000)},
		{"stereo_no_channel", map[string]string{"name": "A", "mode": "classic", "channel": "0"}, makeWAV(48000, 2, 16, 48000*2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			for k, v := range tc.fields {
				_ = form.WriteField(k, v)
			}
			part, _ := form.CreateFormFile("files", tc.name+".wav")
			_, _ = part.Write(tc.wav)
			_ = form.Close()
			req := httptest.NewRequest(http.MethodPost, "/api/capture", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("%s: status=%d, want 400: %s", tc.name, w.Code, w.Body.String())
			}
		})
	}
	if _, err := os.Stat(dspLog); !os.IsNotExist(err) {
		t.Fatal("resomatcha-dsp was invoked despite invalid WAV input!")
	}
}

func TestPiPedalStateMatrixAndLibraryUsableOnErrors(t *testing.T) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	doReq := func(s *Server, method, path, body, sid string) (int, map[string]any, string) {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if sid != "" {
			req.Header.Set("X-ResoMatcha-Session", sid)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}

	// 1. Standalone mode (AudioCtl == nil): unavailable, Library & /api/meta work, standalone session works.
	t.Run("standalone_mode", func(t *testing.T) {
		tmp := t.TempDir()
		lib := library.NewService(tmp, tmp, tmp, capture.MetaDecorator{})
		live := session.NewManager(session.Config{
			Lib:           lib,
			AudioCtl:      nil,
			RecoveryStore: recovery.NewStore(filepath.Join(tmp, "paused.json")),
			Logger:        discard,
			ArecordCmd:    "/bin/false",
		})
		t.Cleanup(live.CleanupOnExit)
		s := NewServer(lib, live, nil, discard)

		code, meta, _ := doReq(s, "GET", "/api/meta", "", "")
		if code != 200 || meta["pipedal_integration"] != false {
			t.Fatalf("standalone /api/meta: code=%d meta=%+v", code, meta)
		}
		code, st, _ := doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_integration"] != false || st["pipedal_state"] != session.PiPedalStateUnavailable {
			t.Fatalf("standalone /api/live/status: code=%d st=%+v", code, st)
		}
		code, sess, _ := doReq(s, "POST", "/api/live/session/start", `{"mode":"classic"}`, "")
		if code != 200 || sess["pipedal_state"] != session.PiPedalStateUnavailable || sess["pipedal_paused"] != false {
			t.Fatalf("standalone session start: code=%d sess=%+v", code, sess)
		}
		code, can, _ := doReq(s, "POST", "/api/live/session/cancel", `{}`, sess["session_id"].(string))
		if code != 200 || can["pipedal_was_paused"] != false || can["pipedal_resumed"] != false {
			t.Fatalf("standalone session cancel: code=%d can=%+v", code, can)
		}
	})

	// 2. Integrated mode across active, inactive, paused, unknown, resume_failed, recovery_error.
	t.Run("integrated_states_and_503_guards", func(t *testing.T) {
		tmp := t.TempDir()
		statePath := filepath.Join(tmp, "paused.json")
		lib := library.NewService(tmp, tmp, tmp, capture.MetaDecorator{})
		ctl := &trackingHostCtl{active: true}
		live := session.NewManager(session.Config{
			Lib:           lib,
			AudioCtl:      ctl,
			RecoveryStore: recovery.NewStore(statePath),
			Logger:        discard,
			ArecordCmd:    "/bin/false",
		})
		t.Cleanup(live.CleanupOnExit)
		s := NewServer(lib, live, nil, discard)

		code, meta, _ := doReq(s, "GET", "/api/meta", "", "")
		if code != 200 || meta["pipedal_integration"] != true {
			t.Fatalf("integrated /api/meta: code=%d meta=%+v", code, meta)
		}

		// active
		code, st, _ := doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_state"] != session.PiPedalStateActive || st["pipedal_active"] != true {
			t.Fatalf("expected active: code=%d st=%+v", code, st)
		}

		// inactive
		ctl.active = false
		code, st, _ = doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_state"] != session.PiPedalStateInactive || st["pipedal_active"] != false {
			t.Fatalf("expected inactive: code=%d st=%+v", code, st)
		}

		// unknown -> StartSession & LevelCheck return 503 without leaking paths, while /api/profiles stays 200!
		ctl.statusErr = errors.New("dbus error on /run/dbus/system_bus_socket")
		code, st, raw := doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_state"] != session.PiPedalStateUnknown || strings.Contains(raw, "/run/dbus") {
			t.Fatalf("expected sanitized unknown: code=%d raw=%s", code, raw)
		}
		if code, _, raw = doReq(s, "POST", "/api/live/session/start", `{"mode":"classic"}`, ""); code != 503 || strings.Contains(raw, "/run/dbus") {
			t.Fatalf("expected 503 on session/start: code=%d raw=%s", code, raw)
		}
		if code, _, _ = doReq(s, "POST", "/api/live/level-check", `{"duration_s":1}`, ""); code != 503 {
			t.Fatalf("expected 503 on level-check: code=%d", code)
		}
		if code, _, _ = doReq(s, "GET", "/api/profiles", "", ""); code != 200 {
			t.Fatalf("expected /api/profiles 200 during unknown host status, got %d", code)
		}

		// paused -> resume_failed
		ctl.statusErr = nil
		ctl.active = true
		code, sess, _ := doReq(s, "POST", "/api/live/session/start", `{"mode":"classic"}`, "")
		if code != 200 || sess["pipedal_state"] != session.PiPedalStatePaused || sess["pipedal_paused"] != true {
			t.Fatalf("expected paused: code=%d sess=%+v", code, sess)
		}
		ctl.startErr = errors.New("failed to restart pipedald: /etc/sudoers.d/resomatcha-studio")
		code, can, raw := doReq(s, "POST", "/api/live/session/cancel", `{}`, sess["session_id"].(string))
		if code != 200 || can["pipedal_resumed"] != false || can["resume_error"] == nil || strings.Contains(raw, "/etc/sudoers.d") {
			t.Fatalf("expected sanitized resume_failed on cancel: code=%d raw=%s", code, raw)
		}
		code, st, _ = doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_state"] != session.PiPedalStateResumeFailed || st["recovery_pending"] != true {
			t.Fatalf("expected resume_failed status: code=%d st=%+v", code, st)
		}

		// recovery_error (corrupt marker) -> /api/profiles stays 200, live capture 503, no path leak!
		ctl.startErr = nil
		if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, st, raw = doReq(s, "GET", "/api/live/status", "", "")
		if code != 200 || st["pipedal_state"] != session.PiPedalStateRecoveryError || strings.Contains(raw, tmp) {
			t.Fatalf("expected sanitized recovery_error: code=%d raw=%s", code, raw)
		}
		if code, _, _ = doReq(s, "POST", "/api/live/session/start", `{"mode":"classic"}`, ""); code != 503 {
			t.Fatalf("expected 503 on session/start with corrupt marker, got %d", code)
		}
		if code, _, _ = doReq(s, "GET", "/api/profiles", "", ""); code != 200 {
			t.Fatalf("expected /api/profiles 200 during recovery_error, got %d", code)
		}
	})
}
