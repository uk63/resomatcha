//go:build integration

package integration

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"math/cmplx"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testStudioAPI(t *testing.T) {
	bdir := *buildDirFlag
	if bdir == "" && *studioBin != "" {
		bdir = filepath.Dir(*studioBin)
	}
	runStudioAPISuite(t, bdir, resolveBin(*dspBin, "resomatcha-dsp"), resolveBin(*cliBin, "resomatcha"), false)
}

func makeMinimalZIP64(name string, payload []byte) []byte {
	crc := crc32.ChecksumIEEE(payload)
	n := uint64(len(payload))
	var extra bytes.Buffer
	_ = binary.Write(&extra, binary.LittleEndian, uint16(0x0001)) // ZIP64 extended info tag
	_ = binary.Write(&extra, binary.LittleEndian, uint16(16))     // data size
	_ = binary.Write(&extra, binary.LittleEndian, n)              // uncompressed size
	_ = binary.Write(&extra, binary.LittleEndian, n)              // compressed size

	var buf bytes.Buffer
	// Local file header (version needed 45 for ZIP64)
	buf.WriteString("PK\x03\x04")
	_ = binary.Write(&buf, binary.LittleEndian, uint16(45))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // Store
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, crc)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xffffffff))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xffffffff))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(name)))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(extra.Len()))
	buf.WriteString(name)
	buf.Write(extra.Bytes())
	buf.Write(payload)

	cdOffset := uint64(buf.Len())
	// Central directory header
	buf.WriteString("PK\x01\x02")
	_ = binary.Write(&buf, binary.LittleEndian, uint16(45))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(45))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, crc)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xffffffff))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0xffffffff))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(name)))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(extra.Len()))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	buf.WriteString(name)
	buf.Write(extra.Bytes())
	cdSize := uint64(buf.Len()) - cdOffset

	zip64EOCDOffset := uint64(buf.Len())
	// ZIP64 EOCD record
	buf.WriteString("PK\x06\x06")
	_ = binary.Write(&buf, binary.LittleEndian, uint64(44))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(45))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(45))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint64(1))
	_ = binary.Write(&buf, binary.LittleEndian, cdSize)
	_ = binary.Write(&buf, binary.LittleEndian, cdOffset)

	// ZIP64 EOCD locator
	buf.WriteString("PK\x06\x07")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, zip64EOCDOffset)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(1))

	// Standard EOCD record
	buf.WriteString("PK\x05\x06")
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(cdSize))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(cdOffset))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	return buf.Bytes()
}

func makeProfileZipBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	xt := append([]byte("0.5\n"), bytes.Repeat([]byte("1.0\n"), 23916)...)
	writeEntry("Backup/Target/pickup.txt", xt)
	writeEntry("Backup/Source/input.gtprofile", []byte("GTP1 83 1 1\n1 2 3 4\n"))
	writeEntry("Backup/CAB/ignore.txt", xt)
	writeEntry("settings.ini", []byte("level=1"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type uploadFile struct {
	Field    string
	Filename string
	Data     []byte
}

func encodeMultipart(t *testing.T, fields map[string]string, files []uploadFile) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		pw, err := mw.CreateFormFile(f.Field, f.Filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(f.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

// runStudioAPISuite exercises the full Studio HTTP API, multipart uploads, ZIP import/pack/unpack,
// traversal/symlink security, Drop C#, and independent Horner DFT verification against a real binary.
func runStudioAPISuite(t *testing.T, buildDir, dspCLI, publicCLI string, stripEnv bool) {
	t.Helper()
	root := t.TempDir()
	libDir := filepath.Join(root, "library")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(root, "secret.gtprofile")
	if err := os.WriteFile(outsideFile, []byte("GTP1 83 1 1\n1\n1\n1\n1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uploadTmp := filepath.Join(root, "uploads")
	if err := os.MkdirAll(uploadTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(root, "paused.json")
	studioExe := filepath.Join(buildDir, "resomatcha-studio")

	proc, port, _, _ := startStudio(t, studioExe, libDir, stateFile, root, nil, map[string]string{
		"TMPDIR": uploadTmp,
	}, stripEnv)
	defer stopStudio(proc)

	client := &http.Client{Timeout: 60 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	reqRaw := func(method, path string, body []byte, contentType string) (int, http.Header, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, baseURL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, raw
	}

	reqJSON := func(method, path string, payload any) (int, map[string]any) {
		t.Helper()
		var body []byte
		ct := ""
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			ct = "application/json"
		}
		st, _, raw := reqRaw(method, path, body, ct)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s (%d): invalid JSON %q: %v", method, path, st, string(raw), err)
		}
		return st, out
	}

	uploadImport := func(files []uploadFile, wantStatus int, fields map[string]string) map[string]any {
		t.Helper()
		body, ct := encodeMultipart(t, fields, files)
		st, _, raw := reqRaw("POST", "/api/profiles/import", body, ct)
		if st != wantStatus {
			t.Fatalf("import status=%d want=%d body=%s", st, wantStatus, string(raw))
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("import invalid JSON: %v", err)
		}
		return out
	}

	wavSource := makeGuitarWAVBytes(48000, 1.35, 0.15)
	wavTarget := makeGuitarWAVBytes(48000, 1.10, 0.14)

	// 1. Health, meta (12 presets, Drop C#), static assets, static traversal
	st, health := reqJSON("GET", "/api/health", nil)
	if st != 200 || health["status"] != "ok" {
		t.Fatalf("health failed: %d %v", st, health)
	}
	bins := health["binaries"].(map[string]any)
	for _, k := range []string{"resomatcha_dsp", "resomatcha_capture", "resomatcha_ir", "resomatcha_quality", "profile_library"} {
		if bins[k] != true {
			t.Fatalf("health binary %s not true: %v", k, bins)
		}
	}

	st, meta := reqJSON("GET", "/api/meta", nil)
	if st != 200 {
		t.Fatalf("meta status=%d", st)
	}
	insts := meta["instruments"].([]any)
	if len(insts) != 12 {
		t.Fatalf("expected 12 instruments, got %d", len(insts))
	}
	for i, rawInst := range insts {
		if int(rawInst.(map[string]any)["id"].(float64)) != i {
			t.Fatalf("instrument id mismatch at %d", i)
		}
	}
	inst10 := insts[10].(map[string]any)
	inst2 := insts[2].(map[string]any)
	if inst10["bass"] != false || int(inst10["position_count"].(float64)) != 36 {
		t.Fatalf("unexpected Drop C# guitar meta: %v", inst10)
	}
	wantNotes10 := []string{"C#2", "G#2", "C#3", "F#3", "A#3", "D#4"}
	gotNotes10 := inst10["open_notes"].([]any)
	if len(gotNotes10) != len(wantNotes10) {
		t.Fatalf("Drop C# guitar open_notes=%v want %v", gotNotes10, wantNotes10)
	}
	for i, w := range wantNotes10 {
		if gotNotes10[i] != w {
			t.Fatalf("Drop C# guitar open_notes[%d]=%v want %q", i, gotNotes10[i], w)
		}
	}
	pos10 := inst10["positions"].([]any)
	pos2 := inst2["positions"].([]any)
	for i := range pos10 {
		if int(pos10[i].(map[string]any)["midi"].(float64)) != int(pos2[i].(map[string]any)["midi"].(float64))-1 {
			t.Fatalf("Drop C# guitar midi mismatch at %d", i)
		}
	}
	inst11 := insts[11].(map[string]any)
	inst9 := insts[9].(map[string]any)
	if inst11["bass"] != true || int(inst11["position_count"].(float64)) != 36 {
		t.Fatalf("unexpected Drop C# bass meta: %v", inst11)
	}
	wantNotes11 := []string{"C#1", "G#1", "C#2", "F#2"}
	gotNotes11 := inst11["open_notes"].([]any)
	if len(gotNotes11) != len(wantNotes11) {
		t.Fatalf("Drop C# bass open_notes=%v want %v", gotNotes11, wantNotes11)
	}
	for i, w := range wantNotes11 {
		if gotNotes11[i] != w {
			t.Fatalf("Drop C# bass open_notes[%d]=%v want %q", i, gotNotes11[i], w)
		}
	}
	pos11 := inst11["positions"].([]any)
	pos9 := inst9["positions"].([]any)
	for i := range pos11 {
		if int(pos11[i].(map[string]any)["midi"].(float64)) != int(pos9[i].(map[string]any)["midi"].(float64))-1 {
			t.Fatalf("Drop C# bass midi mismatch at %d", i)
		}
	}
	if len(meta["pickups"].([]any)) != 6 {
		t.Fatalf("expected 6 pickups")
	}

	for _, asset := range []string{"/", "/static/style.css", "/static/theme.js", "/static/app.js"} {
		st, _, raw := reqRaw("GET", asset, nil, "")
		if st != 200 || len(raw) <= 100 {
			t.Fatalf("static asset %s failed: status=%d len=%d", asset, st, len(raw))
		}
	}
	if st, _, _ := reqRaw("GET", "/static/../go.mod", nil, ""); st != 404 {
		t.Fatalf("expected 404 for static traversal, got %d", st)
	}

	// 2. Empty library
	st, listed := reqJSON("GET", "/api/profiles", nil)
	if st != 200 || int(listed["count"].(float64)) != 0 {
		t.Fatalf("expected empty library, got %v", listed)
	}

	// 3. Capture & duplicate 409 rejection
	capBody, capCT := encodeMultipart(t, map[string]string{
		"mode": "classic", "instrument": "0", "pickup": "1", "role": "Source",
		"noise": "0", "channel": "0", "name": "Guitar Neck A", "subdir": "Source",
	}, []uploadFile{{Field: "files", Filename: "source_a.wav", Data: wavSource}})
	st, _, raw := reqRaw("POST", "/api/capture", capBody, capCT)
	if st != 200 {
		t.Fatalf("capture A failed: %d %s", st, string(raw))
	}
	var capRes map[string]any
	_ = json.Unmarshal(raw, &capRes)
	if capRes["ok"] != true || capRes["path"] != "Source/Guitar Neck A.gtprofile" {
		t.Fatalf("unexpected capture A response: %v", capRes)
	}
	savedPath := filepath.Join(libDir, "Source", "Guitar Neck A.gtprofile")
	savedBytes, err := os.ReadFile(savedPath)
	if err != nil {
		t.Fatal(err)
	}
	if st2, _, _ := reqRaw("POST", "/api/capture", capBody, capCT); st2 != 409 {
		t.Fatalf("expected 409 on duplicate capture, got %d", st2)
	}
	if after, _ := os.ReadFile(savedPath); !bytes.Equal(after, savedBytes) {
		t.Fatal("duplicate capture modified existing file")
	}

	// Capture Guitar Neck B (Source) & Guitar Bridge (Target)
	for _, spec := range []struct {
		pickup, role, name, subdir, fname string
		wav                               []byte
	}{
		{"1", "Source", "Guitar Neck B", "Source", "source_b.wav", wavTarget},
		{"3", "Target", "Guitar Bridge", "Target", "target.wav", wavTarget},
	} {
		b, ct := encodeMultipart(t, map[string]string{
			"mode": "classic", "instrument": "0", "pickup": spec.pickup, "role": spec.role,
			"noise": "0", "channel": "0", "name": spec.name, "subdir": spec.subdir,
		}, []uploadFile{{Field: "files", Filename: spec.fname, Data: spec.wav}})
		if st, _, r := reqRaw("POST", "/api/capture", b, ct); st != 200 {
			t.Fatalf("capture %s failed: %d %s", spec.name, st, string(r))
		}
	}

	st, listed = reqJSON("GET", "/api/profiles", nil)
	if st != 200 || int(listed["count"].(float64)) != 3 {
		t.Fatalf("expected 3 profiles, got %v", listed)
	}

	// 4. Path traversal & symlink rejection
	badSubdirBody, badSubdirCT := encodeMultipart(t, map[string]string{
		"mode": "classic", "instrument": "0", "pickup": "0", "role": "Source",
		"noise": "0", "channel": "0", "name": "evil", "subdir": "../outside",
	}, []uploadFile{{Field: "files", Filename: "in.wav", Data: wavSource}})
	if st, _, _ := reqRaw("POST", "/api/capture", badSubdirBody, badSubdirCT); st != 400 {
		t.Fatalf("expected 400 on subdir traversal, got %d", st)
	}
	if st, _ := reqJSON("POST", "/api/inspect", map[string]any{
		"source": "../secret.gtprofile", "target": "Target/Guitar Bridge.gtprofile",
	}); st != 400 {
		t.Fatalf("expected 400 on inspect traversal, got %d", st)
	}
	if st, _ := reqJSON("POST", "/api/inspect", map[string]any{
		"source": outsideFile, "target": "Target/Guitar Bridge.gtprofile",
	}); st != 400 {
		t.Fatalf("expected 400 on inspect abs path, got %d", st)
	}
	sym := filepath.Join(libDir, "Source", "escape_link.gtprofile")
	if err := os.Symlink(outsideFile, sym); err != nil {
		t.Fatal(err)
	}
	st, listed = reqJSON("GET", "/api/profiles", nil)
	for _, p := range listed["profiles"].([]any) {
		if p.(map[string]any)["path"] == "Source/escape_link.gtprofile" {
			t.Fatal("symlink appeared in library listing")
		}
	}
	if st, _ := reqJSON("POST", "/api/inspect", map[string]any{
		"source": "Source/escape_link.gtprofile", "target": "Target/Guitar Bridge.gtprofile",
	}); st != 400 {
		t.Fatalf("expected 400 on inspecting symlink, got %d", st)
	}
	_ = os.Remove(sym)

	// 5. Inspect pair (Enhanced + Regularized/Spectral Morph)
	st, data := reqJSON("POST", "/api/inspect", map[string]any{
		"source": "Source/Guitar Neck A.gtprofile", "target": "Target/Guitar Bridge.gtprofile",
		"algorithm": "enhanced", "rate": 48000, "profile_gain": false,
		"mix_mode": "blend", "weight": 100, "max_correction": 12, "gain_safety": "trim",
	})
	if st != 200 || data["ok"] != true {
		t.Fatalf("inspect enhanced failed: %d %v", st, data)
	}
	curve := data["curve"].([]any)
	if len(curve) != 192 || math.Abs(curve[0].(map[string]any)["hz"].(float64)-20.0) > 0.1 ||
		curve[191].(map[string]any)["hz"].(float64) <= 18000.0 {
		t.Fatalf("unexpected curve bounds: len=%d", len(curve))
	}
	st, data2 := reqJSON("POST", "/api/inspect", map[string]any{
		"source": "Source/Guitar Neck A.gtprofile", "target": "Target/Guitar Bridge.gtprofile",
		"algorithm": "regularized", "regularization_floor": -35,
		"mix_mode": "spectral_morph", "weight": 50, "gain_safety": "trim",
	})
	if st != 200 || len(data2["curve"].([]any)) != 192 {
		t.Fatalf("inspect regularized failed: %d", st)
	}

	// 5b. Strict JSON input rejection (no silent coercion to defaults or float truncation)
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"unsupported_rate", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","rate":96000}`},
		{"decimal_rate", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","rate":48000.9}`},
		{"string_rate", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","rate":"oops"}`},
		{"string_weight", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","weight":"oops"}`},
		{"string_bool", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","profile_gain":"true"}`},
		{"null_rate", `{"source":"Source/Guitar Neck A.gtprofile","target":"Target/Guitar Bridge.gtprofile","rate":null}`},
	} {
		stBad, _, rawBad := reqRaw("POST", "/api/inspect", []byte(tc.raw), "application/json")
		if stBad != 400 {
			t.Fatalf("inspect invalid case %s: expected 400, got %d (%s)", tc.name, stBad, string(rawBad))
		}
	}

	// 6. Merge & metadata mismatch & overwrite refusal
	st, merged := reqJSON("POST", "/api/profiles/merge", map[string]any{
		"mode":        "merge",
		"sources":     []string{"Source/Guitar Neck A.gtprofile", "Source/Guitar Neck B.gtprofile"},
		"output_name": "Guitar Neck Combined",
		"role":        "Source",
	})
	if st != 200 || merged["path"] != "Source/Guitar Neck Combined.gtprofile" {
		t.Fatalf("merge failed: %d %v", st, merged)
	}
	st, mismatch := reqJSON("POST", "/api/profiles/merge", map[string]any{
		"mode":        "merge",
		"sources":     []string{"Source/Guitar Neck A.gtprofile", "Target/Guitar Bridge.gtprofile"},
		"output_name": "Should Fail Mismatch",
		"role":        "Source",
	})
	if st != 400 || !strings.Contains(strings.ToLower(mismatch["error"].(string)), "metadata") {
		t.Fatalf("expected 400 metadata mismatch, got %d %v", st, mismatch)
	}
	if st, _ := reqJSON("POST", "/api/profiles/merge", map[string]any{
		"mode":        "merge",
		"sources":     []string{"Source/Guitar Neck A.gtprofile", "Source/Guitar Neck B.gtprofile"},
		"output_name": "Guitar Neck Combined",
		"role":        "Source",
	}); st != 409 {
		t.Fatalf("expected 409 duplicate merge, got %d", st)
	}

	// 7. Import preview/select & backup pack/unpack
	pzip := makeProfileZipBytes(t)
	uploadImport([]uploadFile{{Field: "file", Filename: "backup.arc", Data: pzip}}, 400, nil)
	uploadImport([]uploadFile{{Field: "file", Filename: "hidden.txt", Data: pzip}}, 400, nil)
	uploadImport([]uploadFile{{Field: "file", Filename: "fake.zip", Data: []byte("GTP1 83 1 1 1 2 3 4")}}, 400, nil)
	zFiles := []uploadFile{{Field: "file", Filename: "profiles.zip", Data: pzip}}
	uploadImport([]uploadFile{zFiles[0], zFiles[0]}, 400, nil)

	preview := uploadImport(zFiles, 200, nil)
	if int(preview["target"].(float64)) != 1 || int(preview["source"].(float64)) != 1 ||
		int(preview["skipped"].(float64)) != 2 || int(preview["duplicates"].(float64)) != 0 {
		t.Fatalf("unexpected import preview: %v", preview)
	}
	if _, err := os.Stat(filepath.Join(libDir, "Target", "pickup.txt")); !os.IsNotExist(err) {
		t.Fatal("preview must not write files")
	}
	firstID := preview["items"].([]any)[0].(map[string]any)["id"].(string)
	choiceJSON, _ := json.Marshal([]string{firstID})
	imp := uploadImport(zFiles, 200, map[string]string{"selected": string(choiceJSON)})
	if int(imp["imported"].(float64)) != 1 {
		t.Fatalf("expected 1 imported, got %v", imp)
	}
	if _, err := os.Stat(filepath.Join(libDir, "Target", "pickup.txt")); err != nil {
		t.Fatalf("expected imported Target/pickup.txt: %v", err)
	}
	if _, err := os.Stat(filepath.Join(libDir, "Source", "input.gtprofile")); !os.IsNotExist(err) {
		t.Fatal("unselected profile should not be imported")
	}
	preview2 := uploadImport(zFiles, 200, nil)
	if int(preview2["duplicates"].(float64)) != 1 {
		t.Fatalf("expected 1 duplicate, got %v", preview2)
	}
	// Selecting both the existing item and the unselected item must fail 409 and roll back cleanly!
	var bothIDs []string
	for _, it := range preview2["items"].([]any) {
		bothIDs = append(bothIDs, it.(map[string]any)["id"].(string))
	}
	bothJSON, _ := json.Marshal(bothIDs)
	uploadImport(zFiles, 409, map[string]string{"selected": string(bothJSON)})
	if _, err := os.Stat(filepath.Join(libDir, "Source", "input.gtprofile")); !os.IsNotExist(err) {
		t.Fatal("conflict import failed to roll back Source/input.gtprofile")
	}
	// Corrupted CRC in ZIP payload must be rejected 400!
	badCRC := append([]byte(nil), pzip...)
	if idx := bytes.Index(badCRC, []byte("PK\x03\x04")); idx >= 0 && idx+18 < len(badCRC) {
		badCRC[idx+14] ^= 0xff // flip CRC32 byte
	}
	uploadImport([]uploadFile{{Field: "file", Filename: "badcrc.zip", Data: badCRC}}, 400, nil)
	uploadImport(zFiles, 409, map[string]string{"selected": string(choiceJSON)})
	uploadImport(zFiles, 400, map[string]string{"selected": "[]"})
	uploadImport(zFiles, 400, map[string]string{"selected": "null"})
	uploadImport([]uploadFile{{Field: "file", Filename: "../escape.gtprofile", Data: []byte("GTP1 83 1 1 1 1 1 1")}}, 400, nil)
	uploadImport([]uploadFile{{Field: "file", Filename: "broken.arc", Data: []byte("PK")}}, 400, nil)

	st, hdrs, zipBytes := reqRaw("GET", "/api/library/pack", nil, "")
	if st != 200 || !strings.Contains(hdrs.Get("Content-Type"), "application/zip") {
		t.Fatalf("pack failed: status=%d ct=%q", st, hdrs.Get("Content-Type"))
	}
	if _, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes))); err != nil {
		t.Fatalf("pack returned invalid zip: %v", err)
	}
	upBody, upCT := encodeMultipart(t, map[string]string{"target_subdir": "RestoredBackup"},
		[]uploadFile{{Field: "file", Filename: "backup.zip", Data: zipBytes}})
	if st, _, r := reqRaw("POST", "/api/library/unpack", upBody, upCT); st != 200 {
		t.Fatalf("unpack failed: %d %s", st, string(r))
	}
	if st, _, _ := reqRaw("POST", "/api/library/unpack", upBody, upCT); st != 409 {
		t.Fatalf("expected 409 duplicate unpack, got %d", st)
	}
	badUpBody, badUpCT := encodeMultipart(t, map[string]string{"target_subdir": "../escape"},
		[]uploadFile{{Field: "file", Filename: "backup.zip", Data: zipBytes}})
	if st, _, _ := reqRaw("POST", "/api/library/unpack", badUpBody, badUpCT); st != 400 {
		t.Fatalf("expected 400 unpack traversal, got %d", st)
	}

	// 8. Move role & delete
	st, mv := reqJSON("POST", "/api/profiles/move-role", map[string]any{
		"path": "Source/Guitar Neck Combined.gtprofile", "role": "Target",
	})
	if st != 200 || mv["path"] != "Target/Guitar Neck Combined.gtprofile" || mv["role"] != "Target" {
		t.Fatalf("move-role failed: %d %v", st, mv)
	}
	st, dl := reqJSON("POST", "/api/profiles/delete", map[string]any{
		"path": "Target/Guitar Neck Combined.gtprofile",
	})
	if st != 200 || dl["ok"] != true {
		t.Fatalf("delete failed: %d %v", st, dl)
	}
	if _, err := os.Stat(filepath.Join(libDir, "Target", "Guitar Neck Combined.gtprofile")); !os.IsNotExist(err) {
		t.Fatal("deleted profile still exists")
	}

	// 9. Independent Horner DFT & Export IR verification (Unicode filenames, full matrix)
	srcName := strings.Repeat("ギター", 12) + ".gtprofile"
	dstName := strings.Repeat("低音", 16) + ".txt"
	srcFile := filepath.Join(libDir, srcName)
	dstFile := filepath.Join(libDir, dstName)
	cliOut := filepath.Join(root, "expected.wav")

	checkInspectExport := func(mode string, rate int, gain bool, mix string, weight int, policy string, balanced bool) bool {
		t.Helper()
		params := map[string]any{
			"source": srcName, "target": dstName, "algorithm": mode, "rate": rate,
			"profile_gain": gain, "mix_mode": mix, "weight": weight, "gain_safety": policy,
			"equal_positions": balanced, "confidence": balanced,
		}
		st, result := reqJSON("POST", "/api/inspect", params)
		if st != 200 {
			t.Fatalf("inspect %v failed (%d): %v", params, st, result)
		}
		rawRes, _ := json.Marshal(result)
		if strings.Contains(string(rawRes), root) {
			t.Fatalf("internal temp path leaked in inspect JSON")
		}
		irMap := result["ir"].(map[string]any)
		if irMap["gain_safety_rejected"] == true {
			if _, hasExp := result["export"]; hasExp {
				t.Fatal("rejected IR must not include export")
			}
			if len(result["curve"].([]any)) != 0 {
				t.Fatal("rejected IR must have empty curve")
			}
			return false
		}
		exp := result["export"].(map[string]any)
		if exp["mime_type"] != "audio/wav" {
			t.Fatalf("unexpected mime_type: %v", exp["mime_type"])
		}
		label := "48k"
		if rate == 44100 {
			label = "44k1"
		}
		srcStemRunes := []rune(strings.TrimSuffix(srcName, filepath.Ext(srcName)))
		dstStemRunes := []rune(strings.TrimSuffix(dstName, filepath.Ext(dstName)))
		wantFname := fmt.Sprintf("%s_to_%s_%s_%s.wav",
			string(srcStemRunes[:min(len(srcStemRunes), 26)]),
			string(dstStemRunes[:min(len(dstStemRunes), 26)]),
			strings.ToUpper(mode[:1])+mode[1:], label)
		if exp["filename"] != wantFname {
			t.Fatalf("export filename=%q want %q", exp["filename"], wantFname)
		}
		wav, err := base64.StdEncoding.DecodeString(exp["wav_base64"].(string))
		if err != nil {
			t.Fatalf("invalid wav_base64: %v", err)
		}
		n := int(irMap["taps"].(float64))
		if len(wav) != 44+4*n || string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " ||
			binary.LittleEndian.Uint32(wav[4:8]) != uint32(36+4*n) ||
			binary.LittleEndian.Uint16(wav[20:22]) != 3 ||
			binary.LittleEndian.Uint16(wav[22:24]) != 1 ||
			binary.LittleEndian.Uint32(wav[24:28]) != uint32(rate) ||
			binary.LittleEndian.Uint16(wav[34:36]) != 32 ||
			string(wav[36:40]) != "data" ||
			binary.LittleEndian.Uint32(wav[40:44]) != uint32(4*n) {
			t.Fatalf("invalid export WAV header (taps=%d len=%d)", n, len(wav))
		}
		taps := make([]float32, n)
		for i := range n {
			v := math.Float32frombits(binary.LittleEndian.Uint32(wav[44+i*4:]))
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("non-finite tap at %d", i)
			}
			taps[i] = v
		}

		// Cross-check against independent external resomatcha-dsp ir (and public resomatcha ir when present)
		morph := 1.0
		cliWeight := 100
		if mix == "spectral_morph" {
			morph = float64(weight) / 100.0
			cliWeight = weight
		}
		bInt := func(b bool) string {
			if b {
				return "1"
			}
			return "0"
		}
		_ = os.Remove(cliOut)
		cmd := exec.Command(dspCLI, "ir", srcFile, dstFile, cliOut, mode, strconv.Itoa(rate),
			bInt(gain), fmt.Sprintf("%.6f", morph), bInt(balanced), bInt(balanced), "-40", policy, "12")
		if outErr, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("external resomatcha-dsp ir failed: %v %s", err, string(outErr))
		}
		wet, err := os.ReadFile(cliOut)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(cliOut)
		if publicCLI != "" {
			if fi, err := os.Stat(publicCLI); err == nil && fi.Mode().IsRegular() {
				pubArgs := []string{"ir", srcFile, dstFile, "-o", cliOut,
					"--algorithm", mode, "--rate", strconv.Itoa(rate),
					"--weight", strconv.Itoa(cliWeight), "--regularization-floor", "-40",
					"--gain-safety", policy, "--max-correction", "12"}
				if gain {
					pubArgs = append(pubArgs, "--profile-gain")
				}
				if balanced {
					pubArgs = append(pubArgs, "--confidence", "--equal-positions")
				}
				if outErr, err := exec.Command(publicCLI, pubArgs...).CombinedOutput(); err != nil {
					t.Fatalf("public resomatcha ir failed: %v %s", err, string(outErr))
				}
				pubWet, err := os.ReadFile(cliOut)
				_ = os.Remove(cliOut)
				if err != nil || !bytes.Equal(pubWet, wet) {
					t.Fatalf("public resomatcha ir WAV differs from internal resomatcha-dsp ir for %v", params)
				}
			}
		}
		var l1 float64
		wetTaps := make([]float32, n)
		for i := range n {
			v := math.Float32frombits(binary.LittleEndian.Uint32(wet[44+i*4:]))
			wetTaps[i] = v
			l1 += math.Abs(float64(v))
		}
		if math.Abs(irMap["l1_norm"].(float64)-l1) > 0.00000051 {
			t.Fatalf("l1_norm mismatch: got %v want %v", irMap["l1_norm"], l1)
		}
		if mix == "blend" && weight < 100 {
			w := float64(weight) / 100.0
			for i := range n {
				wantTap := float64(wetTaps[i]) * w
				if i == 0 {
					wantTap += 1.0 - w
				}
				if math.Float32bits(taps[i]) != math.Float32bits(float32(wantTap)) {
					t.Fatalf("blend tap[%d] mismatch: got %v want %v", i, taps[i], float32(wantTap))
				}
			}
		} else {
			if !bytes.Equal(wav, wet) {
				t.Fatalf("export WAV differs from external resomatcha-dsp ir CLI for %v", params)
			}
		}

		// Independent direct Horner DFT evaluation across all 192 logarithmic plot frequencies!
		pts := result["curve"].([]any)
		if len(pts) != 192 {
			t.Fatalf("expected 192 curve points, got %d", len(pts))
		}
		for k, rawPt := range pts {
			pt := rawPt.(map[string]any)
			hz := 20.0 * math.Pow(1000.0, float64(k)/192.0)
			if math.Abs(pt["hz"].(float64)-hz) > 0.005001 {
				t.Fatalf("curve hz[%d] mismatch: got %v want %v", k, pt["hz"], hz)
			}
			z := cmplx.Exp(complex(0, -2.0*math.Pi*hz/float64(rate)))
			var h complex128
			for i := n - 1; i >= 0; i-- {
				h = h*z + complex(float64(taps[i]), 0)
			}
			mag := cmplx.Abs(h)
			if mag < 1e-6 {
				mag = 1e-6
			}
			wantDB := 20.0 * math.Log10(mag)
			if diff := math.Abs(wantDB - pt["db"].(float64)); diff > 0.00051 {
				t.Fatalf("independent Horner DFT error %f dB at %.2f Hz (%v)", diff, hz, params)
			}
		}
		if policy == "trim" {
			if irMap["safety_trim_db"].(float64) >= 0 || math.Abs(irMap["l1_norm"].(float64)-31.99) > 0.0001 {
				t.Fatalf("unexpected trim metrics: %v", irMap)
			}
		}
		if policy == "raw" && irMap["l1_norm"].(float64) <= 32.0 {
			t.Fatalf("expected raw l1_norm > 32, got %v", irMap["l1_norm"])
		}
		return true
	}

	for _, cfg := range []struct{ start, bins int }{{83, 23916}, {42, 23957}} {
		_ = os.WriteFile(srcFile, []byte(fmt.Sprintf("GTP1 %d 1 0.2\n", cfg.start)+strings.Repeat("1\n", cfg.bins)), 0o644)
		var dstBuf strings.Builder
		dstBuf.WriteString("0.3\n")
		for i := range cfg.bins + 2 {
			fmt.Fprintf(&dstBuf, "%.6f\n", 1.0+0.3*math.Sin(float64(i)/500.0))
		}
		_ = os.WriteFile(dstFile, []byte(dstBuf.String()), 0o644)
		for _, mode := range []string{"reference", "enhanced", "regularized"} {
			rates := []int{44100, 48000}
			if mode == "reference" {
				rates = []int{48000}
			}
			for _, rate := range rates {
				for _, mix := range []string{"blend", "spectral_morph"} {
					for _, weight := range []int{0, 25, 50, 75, 100} {
						for _, gain := range []bool{false, true} {
							if !checkInspectExport(mode, rate, gain, mix, weight, "reject", false) {
								t.Fatalf("expected pass for %s/%d/%s/%d/%v", mode, rate, mix, weight, gain)
							}
						}
					}
				}
			}
		}
		_ = os.WriteFile(srcFile, []byte("0.2\n"+strings.Repeat("1\n", cfg.bins)), 0o644)
		if !checkInspectExport("reference", 48000, false, "blend", 100, "reject", false) {
			t.Fatal("expected plain XT reference pass")
		}
	}

	// Gain safety rejection / trim / raw + GTM1/GTP2/GTP3/GTP4
	_ = os.WriteFile(srcFile, []byte("GTP1 83 1 0.01\n"+strings.Repeat("1\n", 23916)), 0o644)
	_ = os.WriteFile(dstFile, []byte("1\n"+strings.Repeat("1\n", 23916)), 0o644)
	if checkInspectExport("reference", 48000, true, "blend", 0, "reject", false) {
		t.Fatal("expected gain safety rejection")
	}
	for _, policy := range []string{"trim", "raw"} {
		for _, weight := range []int{50, 100} {
			if !checkInspectExport("reference", 48000, true, "blend", weight, policy, false) {
				t.Fatalf("expected %s pass", policy)
			}
		}
	}
	dstName = strings.TrimSuffix(dstName, ".txt") + ".gtprofile"
	dstFile = filepath.Join(libDir, dstName)
	metaHdr := "GTM1 1 0 3 48000 18\n"
	_ = os.WriteFile(srcFile, []byte(metaHdr+"GTP2 83 1 0.1 1\n"+strings.Repeat("1 1 0\n", 2000)), 0o644)
	_ = os.WriteFile(dstFile, []byte(metaHdr+"GTP2 83 1 0.2 1\n"+strings.Repeat("2 1 0\n", 2000)), 0o644)
	if !checkInspectExport("enhanced", 44100, true, "blend", 75, "reject", false) {
		t.Fatal("expected GTP2 enhanced pass")
	}
	for _, rate := range []int{44100, 48000} {
		st, errObj := reqJSON("POST", "/api/inspect", map[string]any{
			"source": srcName, "target": dstName, "algorithm": "reference", "rate": rate,
		})
		if st != 400 || errObj["export"] != nil {
			t.Fatalf("expected 400 for GTP2 reference rate=%d, got %d", rate, st)
		}
	}
	opens := [6]int{40, 45, 50, 55, 59, 64}
	writePos := func(path string, rich bool) {
		var b strings.Builder
		b.WriteString(metaHdr)
		if rich {
			b.WriteString("GTP4 36\n")
		} else {
			b.WriteString("GTP3 36\n")
		}
		for i := range 36 {
			midi := opens[i/6] + i%6
			if rich {
				fmt.Fprintf(&b, "NOTE %d %d 0.1 1000 1\n", i+1, midi)
				b.WriteString(strings.Repeat("2 1 0\n", 1000))
			} else {
				fmt.Fprintf(&b, "NOTE %d %d 0.1 1000\n", i+1, midi)
				b.WriteString(strings.Repeat("1\n", 1000))
			}
		}
		_ = os.WriteFile(path, []byte(b.String()), 0o644)
	}
	writePos(srcFile, false)
	writePos(dstFile, true)
	if !checkInspectExport("regularized", 48000, true, "spectral_morph", 25, "reject", true) {
		t.Fatal("expected GTP3/GTP4 regularized balanced pass")
	}
	if entries, _ := os.ReadDir(uploadTmp); len(entries) != 0 {
		t.Fatalf("leaked files in TMPDIR: %v", entries)
	}

	// 10. Direct 256-file upload limit
	directFiles := make([]uploadFile, 256)
	for i := range 256 {
		directFiles[i] = uploadFile{Field: "file", Filename: fmt.Sprintf("direct%d.gtprofile", i), Data: []byte("GTP1 83 1 1 1 2 3 4")}
	}
	prevDirect := uploadImport(directFiles, 200, nil)
	if int(prevDirect["source"].(float64)) != 256 {
		t.Fatalf("expected 256 direct files, got %v", prevDirect["source"])
	}
	var ids []string
	for _, item := range prevDirect["items"].([]any) {
		ids = append(ids, item.(map[string]any)["id"].(string))
	}
	idsJSON, _ := json.Marshal(ids)
	overLimit := append(append([]uploadFile{}, directFiles...), directFiles[0])
	uploadImport(overLimit, 400, nil)
	uploadImport(overLimit, 400, map[string]string{"selected": string(idsJSON)})
	impDirect := uploadImport(directFiles, 200, map[string]string{"selected": string(idsJSON)})
	if int(impDirect["imported"].(float64)) != 256 {
		t.Fatalf("expected 256 imported, got %v", impDirect)
	}

	// 11. Collection ZIP (15 Source + 110 Target + 21 CAB skipped)
	var colBuf bytes.Buffer
	cw := zip.NewWriter(&colBuf)
	expectedCol := map[string][]byte{}
	var lastData []byte
	for _, grp := range []struct {
		role  string
		count int
	}{{"Source", 15}, {"Target", 110}} {
		for i := range grp.count {
			dest := fmt.Sprintf("%s/sample%d.txt", grp.role, i)
			d := append([]byte(fmt.Sprintf("%.4f\n", 0.5+float64(i)/1000.0)), bytes.Repeat([]byte("1\n"), 23916)...)
			lastData = d
			w, _ := cw.Create("nested/Backup/" + dest)
			_, _ = w.Write(d)
			expectedCol[dest] = d
		}
	}
	for i := range 21 {
		w, _ := cw.Create(fmt.Sprintf("CAB/file%d.txt", i))
		_, _ = w.Write(lastData)
	}
	_ = cw.Close()
	colFiles := []uploadFile{{Field: "file", Filename: "collection.zip", Data: colBuf.Bytes()}}
	colPrev := uploadImport(colFiles, 200, nil)
	if int(colPrev["source"].(float64)) != 15 || int(colPrev["target"].(float64)) != 110 ||
		int(colPrev["skipped"].(float64)) != 21 || int(colPrev["unsupported"].(float64)) != 0 {
		t.Fatalf("unexpected collection preview: %v", colPrev)
	}
	var colIDs []string
	for _, item := range colPrev["items"].([]any) {
		m := item.(map[string]any)
		if m["format"] != "XT-Guitar-plain" {
			t.Fatalf("unexpected format: %v", m["format"])
		}
		colIDs = append(colIDs, m["id"].(string))
	}
	colIDsJSON, _ := json.Marshal(colIDs)
	colImp := uploadImport(colFiles, 200, map[string]string{"selected": string(colIDsJSON)})
	if int(colImp["imported"].(float64)) != 125 {
		t.Fatalf("expected 125 imported, got %v", colImp)
	}
	colDup := uploadImport(colFiles, 200, nil)
	if int(colDup["duplicates"].(float64)) != 125 {
		t.Fatalf("expected 125 duplicates, got %v", colDup)
	}
	for rel, wantData := range expectedCol {
		got, err := os.ReadFile(filepath.Join(libDir, filepath.FromSlash(rel)))
		if err != nil || !bytes.Equal(got, wantData) {
			t.Fatalf("collection file %s mismatch", rel)
		}
	}
	uploadImport([]uploadFile{{Field: "file", Filename: "bad.zip", Data: bytes.Repeat([]byte("x"), 3<<20)}}, 400, nil)
	if entries, _ := os.ReadDir(uploadTmp); len(entries) != 0 {
		t.Fatalf("leaked files in TMPDIR after bad.zip: %v", entries)
	}
	for _, mode := range []string{"reference", "enhanced", "regularized"} {
		for i := range 110 {
			wavPath := filepath.Join(root, fmt.Sprintf("%s-col-%d.wav", mode, i))
			if outErr, err := exec.Command(dspCLI, "ir", filepath.Join(libDir, fmt.Sprintf("Source/sample%d.txt", i%15)),
				filepath.Join(libDir, fmt.Sprintf("Target/sample%d.txt", i)), wavPath, mode).CombinedOutput(); err != nil {
				t.Fatalf("collection resomatcha-dsp ir %s[%d] failed: %v %s", mode, i, err, string(outErr))
			}
			fi, err := os.Stat(wavPath)
			_ = os.Remove(wavPath)
			if err != nil || fi.Size() <= 44 {
				t.Fatalf("invalid collection WAV for %s[%d]", mode, i)
			}
		}
	}

	// 12. Archive diagnostics: unknown txt, ini, encrypted ZIP, ZIP64
	var unkBuf bytes.Buffer
	uw := zip.NewWriter(&unkBuf)
	for i := range 125 {
		w, _ := uw.Create(fmt.Sprintf("unknown%d.txt", i))
		_, _ = w.Write([]byte("unknown"))
	}
	for i := range 21 {
		w, _ := uw.Create(fmt.Sprintf("other%d.ini", i))
		_, _ = w.Write([]byte("settings"))
	}
	_ = uw.Close()
	unkPrev := uploadImport([]uploadFile{{Field: "file", Filename: "unknown.zip", Data: unkBuf.Bytes()}}, 200, nil)
	if len(unkPrev["items"].([]any)) != 0 || int(unkPrev["unsupported"].(float64)) != 125 || int(unkPrev["skipped"].(float64)) != 21 {
		t.Fatalf("unexpected unknown archive diagnostics: %v", unkPrev)
	}
	uploadImport([]uploadFile{{Field: "file", Filename: "zip64.zip", Data: makeMinimalZIP64("test.gtprofile", []byte("GTP1 83 1 1 1 2 3 4"))}}, 400, nil)
	encZip := append([]byte(nil), pzip...)
	encZip[6] |= 1
	if idx := bytes.Index(encZip, []byte("PK\x01\x02")); idx >= 0 {
		encZip[idx+8] |= 1
	}
	encErr := uploadImport([]uploadFile{{Field: "file", Filename: "encrypted.zip", Data: encZip}}, 400, nil)
	if encErr["error"] != "Encrypted ZIP archives are not supported." {
		t.Fatalf("unexpected encrypted zip error: %v", encErr)
	}

	// 13. Drop C# capture (inst 10 -> start=65, inst 11 -> start=20)
	for _, dc := range []struct {
		inst, start int
		label       string
	}{
		{10, 65, "Guitar 6 Drop C#"},
		{11, 20, "Bass 4 Drop C#"},
	} {
		b, ct := encodeMultipart(t, map[string]string{
			"mode": "classic", "instrument": strconv.Itoa(dc.inst), "pickup": "1",
			"role": "Source", "noise": "0", "channel": "0",
			"name": fmt.Sprintf("Drop Cs %d", dc.inst), "subdir": "Source",
		}, []uploadFile{{Field: "files", Filename: "drop.wav", Data: wavSource}})
		st, _, r := reqRaw("POST", "/api/capture", b, ct)
		if st != 200 {
			t.Fatalf("Drop C# %d capture failed: %d %s", dc.inst, st, string(r))
		}
		var saved map[string]any
		_ = json.Unmarshal(r, &saved)
		st, all := reqJSON("GET", "/api/profiles", nil)
		found := false
		for _, rawP := range all["profiles"].([]any) {
			item := rawP.(map[string]any)
			if item["path"] == saved["path"] {
				found = true
				cm := item["capture_metadata"].(map[string]any)
				if int(item["start"].(float64)) != dc.start ||
					int(cm["instrument"].(float64)) != dc.inst ||
					cm["instrument_label"] != dc.label {
					t.Fatalf("unexpected Drop C# metadata: %v", item)
				}
			}
		}
		if !found {
			t.Fatalf("Drop C# profile not found in listing: %v", saved["path"])
		}
	}
}
