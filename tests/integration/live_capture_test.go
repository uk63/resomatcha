//go:build integration

package integration

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildClassic8ChFixture(path string) error {
	const (
		rate     = 48000
		channels = 8
		activeCh = 5
	)
	samples := make([]float64, rate*25)
	for i := range 12 {
		f := 82.406889 * math.Pow(2.0, float64(i)/12.0)
		base := i*2*rate + rate/2
		for j := range rate {
			t := float64(j) / float64(rate)
			env := math.Exp(-3.0*t) * math.Min(t/0.005, 1.0)
			var s float64
			for k := 1; k < 12; k++ {
				s += math.Sin(2.0*math.Pi*f*float64(k)*t) / math.Pow(float64(k), 1.3)
			}
			samples[base+j] = 0.16 * s * env
		}
	}
	frames := make([]byte, len(samples)*channels*4)
	act := activeCh - 1
	for i, v := range samples {
		iv := int64(math.Round(v * 2147483647.0))
		if iv < -2147483647 {
			iv = -2147483647
		} else if iv > 2147483647 {
			iv = 2147483647
		}
		binary.LittleEndian.PutUint32(frames[(i*channels+act)*4:], uint32(int32(iv)))
	}
	wav := encodeSimpleWAV(1, channels, rate, 32, frames)
	return os.WriteFile(path, wav, 0o644)
}

func writeGoHelperShim(t *testing.T, dest, helperMode, mockDir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nexec env RESOMATCHA_TEST_HELPER=%s RESOMATCHA_MOCK_DIR=%q %q \"$@\"\n",
		helperMode, mockDir, self)
	if err := os.WriteFile(dest, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func testLiveCaptureAPI(t *testing.T) {
	bdir := *buildDirFlag
	if bdir == "" && *studioBin != "" {
		bdir = filepath.Dir(*studioBin)
	}
	studioExe := filepath.Join(bdir, "resomatcha-studio")
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "library")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	mockCtl := filepath.Join(tmp, "mock-audio-ctl")
	mockArecord := filepath.Join(tmp, "mock-arecord")
	writeGoHelperShim(t, mockCtl, "mock-audio-ctl", tmp)
	writeGoHelperShim(t, mockArecord, "mock-arecord", tmp)
	if err := buildClassic8ChFixture(filepath.Join(tmp, "classic_fixture.wav")); err != nil {
		t.Fatal(err)
	}

	stateFile := filepath.Join(tmp, "pipedal_state.txt")
	logFile := filepath.Join(tmp, "pipedal_log.txt")
	arecordMode := filepath.Join(tmp, "arecord_mode.txt")

	extraEnv := map[string]string{
		"RESOMATCHA_AUDIO_CTL":            mockCtl,
		"RESOMATCHA_ARECORD_CMD":          mockArecord,
		"RESOMATCHA_ALSA_CHANNELS":        "8",
		"RESOMATCHA_ALSA_SETTLE_S":        "0",
		"RESOMATCHA_ALSA_DUPLEX_PLAYBACK": "0",
	}
	extraArgs := []string{"--build-dir", bdir}
	if *repoDirFlag != "" {
		extraArgs = append(extraArgs, "--repo-dir", *repoDirFlag)
	}

	proc, port, _, _ := startStudio(t, studioExe, libDir, filepath.Join(tmp, "paused.json"), tmp, extraArgs, extraEnv, false)
	defer stopStudio(proc)

	client := &http.Client{Timeout: 60 * time.Second}
	sid := ""
	jsonReq := func(method, path string, payload any, customPort int) (int, map[string]any) {
		t.Helper()
		p := port
		if customPort != 0 {
			p = customPort
		}
		var rdr io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", p, path), rdr)
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if sid != "" {
			req.Header.Set("X-ResoMatcha-Session", sid)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s (%d): invalid JSON %q", method, path, resp.StatusCode, string(raw))
		}
		if strings.HasSuffix(path, "/session/start") && resp.StatusCode == 200 {
			sid = out["session_id"].(string)
		}
		return resp.StatusCode, out
	}

	resetMocks := func() {
		sid = ""
		_ = os.WriteFile(stateFile, []byte("active\n"), 0o644)
		_ = os.WriteFile(logFile, nil, 0o644)
		_ = os.WriteFile(arecordMode, []byte("note:40:5\n"), 0o644)
	}
	readLogLines := func() []string {
		raw, _ := os.ReadFile(logFile)
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}
	readState := func() string {
		raw, _ := os.ReadFile(stateFile)
		return strings.TrimSpace(string(raw))
	}

	// 1. Level check pauses & resumes pipedald
	resetMocks()
	st, live := jsonReq("GET", "/api/live/status", nil, 0)
	if st != 200 || live["pipedal_integration"] != true || live["pipedal_state"] != "active" ||
		int(live["defaults"].(map[string]any)["alsa_channels"].(float64)) != 8 {
		t.Fatalf("unexpected live status: %d %v", st, live)
	}
	// 1b. Status query failure -> unknown + HTTP 503 on level-check & session/start (zero stop/start)
	_ = os.WriteFile(stateFile, []byte("error\n"), 0o644)
	st, liveErr := jsonReq("GET", "/api/live/status", nil, 0)
	if st != 200 || liveErr["pipedal_state"] != "unknown" || liveErr["pipedal_active"] != false {
		t.Fatalf("expected unknown status on error: %d %v", st, liveErr)
	}
	if st, _ = jsonReq("POST", "/api/live/level-check", map[string]any{"duration_s": 1}, 0); st != 503 {
		t.Fatalf("expected 503 on level-check when status unknown, got %d", st)
	}
	if st, _ = jsonReq("POST", "/api/live/session/start", map[string]any{"mode": "classic"}, 0); st != 503 {
		t.Fatalf("expected 503 on session/start when status unknown, got %d", st)
	}
	if len(readLogLines()) != 0 {
		t.Fatalf("unexpected stop/start on unknown status: %v", readLogLines())
	}
	resetMocks()
	st, lvl := jsonReq("POST", "/api/live/level-check", map[string]any{
		"device": "hw:Interface", "alsa_channels": 8, "di_channel": 5, "duration_s": 1,
	}, 0)
	if st != 200 || int(lvl["suggested_channel"].(float64)) != 5 ||
		lvl["di_channel_stats"].(map[string]any)["peak_dbfs"].(float64) <= -30.0 {
		t.Fatalf("level-check failed: %d %v", st, lvl)
	}
	if lines := readLogLines(); len(lines) != 2 || lines[0] != "stop" || lines[1] != "start" || readState() != "active" {
		t.Fatalf("level-check did not stop+start pipedald: log=%v state=%q", lines, readState())
	}

	// 2. Guided state transitions, X-ResoMatcha-Session 409 guards, and cancel recovery
	resetMocks()
	st, sess := jsonReq("POST", "/api/live/session/start", map[string]any{
		"mode": "guided", "instrument": 0, "pickup": 1, "role": "Source", "alsa_channels": 8, "di_channel": 5,
	}, 0)
	if st != 200 || sess["active"] != true || sess["pipedal_paused"] != true ||
		readState() != "inactive" || int(sess["current_position"].(float64)) != 1 {
		t.Fatalf("guided start failed: %d %v state=%q", st, sess, readState())
	}
	realSID := sess["session_id"].(string)
	sid = ""
	if st, _ := jsonReq("POST", "/api/live/session/cancel", map[string]any{}, 0); st != 409 {
		t.Fatalf("expected 409 without session header, got %d", st)
	}
	sid = "old"
	for _, act := range []string{
		"session/cancel", "session/save", "session/select", "guided/record",
		"guided/retry-prev", "guided/skip", "classic/start", "classic/stop",
	} {
		if st, _ := jsonReq("POST", "/api/live/"+act, map[string]any{}, 0); st != 409 {
			t.Fatalf("expected 409 for stale session on %s, got %d", act, st)
		}
	}
	sid = realSID

	// Wrong pitch (A2=45 vs E2=40) -> retry error 6
	_ = os.WriteFile(arecordMode, []byte("note:45:5\n"), 0o644)
	st, rec1 := jsonReq("POST", "/api/live/guided/record", map[string]any{}, 0)
	if st != 200 || rec1["last_take"].(map[string]any)["ok"] != false ||
		int(rec1["last_take"].(map[string]any)["error"].(float64)) != 6 ||
		rec1["positions"].([]any)[0].(map[string]any)["status"] != "retry" ||
		int(rec1["current_position"].(float64)) != 1 {
		t.Fatalf("unexpected wrong pitch response: %d %v", st, rec1)
	}

	// Correct pitch (E2=40) with note_duration_s=2 -> ok & advance to pos 2
	_ = os.WriteFile(arecordMode, []byte("note:40:5\n"), 0o644)
	st, rec2 := jsonReq("POST", "/api/live/guided/record", map[string]any{"note_duration_s": 2}, 0)
	if st != 200 || rec2["last_take"].(map[string]any)["ok"] != true ||
		int(rec2["note_duration_s"].(float64)) != 2 ||
		rec2["positions"].([]any)[0].(map[string]any)["status"] != "ok" ||
		int(rec2["completed_count"].(float64)) != 1 ||
		int(rec2["current_position"].(float64)) != 2 {
		t.Fatalf("unexpected correct pitch response: %d %v", st, rec2)
	}

	// retry-prev retains accepted take even after failed retake
	st, ret := jsonReq("POST", "/api/live/guided/retry-prev", map[string]any{}, 0)
	if st != 200 || int(ret["current_position"].(float64)) != 1 ||
		ret["positions"].([]any)[0].(map[string]any)["status"] != "ok" {
		t.Fatalf("unexpected retry-prev: %v", ret)
	}
	_ = os.WriteFile(arecordMode, []byte("note:45:5\n"), 0o644)
	st, rej := jsonReq("POST", "/api/live/guided/record", map[string]any{}, 0)
	if st != 200 || rej["last_take"].(map[string]any)["ok"] != false ||
		rej["positions"].([]any)[0].(map[string]any)["take"].(map[string]any)["ok"] != true ||
		int(rej["completed_count"].(float64)) != 1 {
		t.Fatalf("failed retake discarded accepted take: %v", rej)
	}

	// skip keeps accepted take & advances to pos 2
	st, sk := jsonReq("POST", "/api/live/guided/skip", map[string]any{}, 0)
	if st != 200 || sk["positions"].([]any)[0].(map[string]any)["status"] != "ok" ||
		int(sk["current_position"].(float64)) != 2 {
		t.Fatalf("unexpected skip: %v", sk)
	}

	// Incomplete save rejected 400
	st, incErr := jsonReq("POST", "/api/live/session/save", map[string]any{"name": "Incomplete"}, 0)
	if st != 400 || !strings.Contains(strings.ToLower(incErr["error"].(string)), "incomplete") {
		t.Fatalf("expected 400 incomplete save, got %d %v", st, incErr)
	}

	// Cancel must resume pipedald
	st, can := jsonReq("POST", "/api/live/session/cancel", map[string]any{}, 0)
	if st != 200 || can["pipedal_resumed"] != true ||
		can["state"].(map[string]any)["active"] != false ||
		readState() != "active" {
		t.Fatalf("cancel failed to resume pipedald: %d %v state=%q", st, can, readState())
	}

	// 3. Classic direct capture save & resume
	resetMocks()
	_ = os.WriteFile(arecordMode, []byte("classic\n"), 0o644)
	st, _ = jsonReq("POST", "/api/live/session/start", map[string]any{
		"mode": "classic", "instrument": 0, "pickup": 3, "role": "Target", "alsa_channels": 8, "di_channel": 5,
	}, 0)
	if st != 200 || readState() != "inactive" {
		t.Fatalf("classic start failed: %d", st)
	}
	st, rec := jsonReq("POST", "/api/live/classic/start", map[string]any{}, 0)
	if st != 200 || rec["classic"].(map[string]any)["recording"] != true {
		t.Fatalf("classic record start failed: %d %v", st, rec)
	}
	time.Sleep(250 * time.Millisecond)
	st, stopped := jsonReq("POST", "/api/live/classic/stop", map[string]any{}, 0)
	if st != 200 || stopped["classic"].(map[string]any)["recording"] != false || stopped["ready_to_save"] != true {
		t.Fatalf("classic record stop failed: %d %v", st, stopped)
	}
	st, saved := jsonReq("POST", "/api/live/session/save", map[string]any{
		"name": "Guitar Classic Live", "role": "Target", "pickup": 3,
	}, 0)
	if st != 200 || saved["path"] != "Target/Guitar Classic Live.gtprofile" ||
		saved["pipedal_resumed"] != true || readState() != "active" {
		t.Fatalf("classic save failed: %d %v state=%q", st, saved, readState())
	}
	if _, err := os.Stat(filepath.Join(libDir, "Target", "Guitar Classic Live.gtprofile")); err != nil {
		t.Fatalf("saved classic profile missing: %v", err)
	}

	// 4. Abnormal exit (SIGTERM) resumes pipedald ONLY when originally active
	// Case A: originally active -> resumes on SIGTERM
	resetMocks()
	procA, portA, _, _ := startStudio(t, studioExe, libDir, filepath.Join(tmp, "paused_a.json"), tmp, extraArgs, extraEnv, false)
	st, _ = jsonReq("POST", "/api/live/session/start", map[string]any{"mode": "guided", "instrument": 0}, portA)
	if st != 200 || readState() != "inactive" {
		stopStudio(procA)
		t.Fatalf("case A session start failed: %d", st)
	}
	stopStudio(procA)
	if readState() != "active" {
		t.Fatalf("case A SIGTERM did not resume pipedald: state=%q", readState())
	}

	// Case B: originally inactive -> stays inactive on SIGTERM
	resetMocks()
	_ = os.WriteFile(stateFile, []byte("inactive\n"), 0o644)
	_ = os.WriteFile(logFile, nil, 0o644)
	procB, portB, _, _ := startStudio(t, studioExe, libDir, filepath.Join(tmp, "paused_b.json"), tmp, extraArgs, extraEnv, false)
	st, _ = jsonReq("POST", "/api/live/session/start", map[string]any{"mode": "guided", "instrument": 0}, portB)
	if st != 200 {
		stopStudio(procB)
		t.Fatalf("case B session start failed: %d", st)
	}
	stopStudio(procB)
	if readState() != "inactive" || len(readLogLines()) != 0 {
		t.Fatalf("case B SIGTERM unexpectedly touched inactive pipedald: state=%q log=%v", readState(), readLogLines())
	}
}
