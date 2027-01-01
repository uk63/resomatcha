package library

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func makeGTP2Bytes(vol float64, obs int, magVal float64, meta *CaptureMetadata) []byte {
	var buf bytes.Buffer
	if meta != nil {
		buf.WriteString("GTM1 1 0 1 48000 0\n")
	}
	buf.WriteString("GTP2 83 1 ")
	buf.WriteString(fmtFloat(vol))
	buf.WriteString(" ")
	buf.WriteString(strings.TrimSpace(string(rune('0' + obs))))
	buf.WriteByte('\n')
	for i := 0; i < 6; i++ {
		buf.WriteString(fmtFloat(magVal))
		buf.WriteString(" ")
		buf.WriteString(strings.TrimSpace(string(rune('0' + obs))))
		buf.WriteString(" 0\n")
	}
	return buf.Bytes()
}

func TestParseEncodeAndMerge(t *testing.T) {
	raw1 := makeGTP2Bytes(1.0, 2, 0.5, &CaptureMetadata{Method: 1, Instrument: 0, Pickup: 1, Rate: 48000, Noise: 0})
	raw2 := makeGTP2Bytes(3.0, 2, 1.5, &CaptureMetadata{Method: 1, Instrument: 0, Pickup: 1, Rate: 48000, Noise: 0})

	i1, m1, err := Parse(raw1)
	if err != nil {
		t.Fatalf("Parse raw1 failed: %v", err)
	}
	if i1.Format != "GTP2" || i1.Observations != 2 || i1.CaptureMetadata == nil {
		t.Fatalf("unexpected info1: %+v", i1)
	}
	i2, m2, err := Parse(raw2)
	if err != nil {
		t.Fatalf("Parse raw2 failed: %v", err)
	}

	merged, mm, err := MergeProfiles([]Slot{{Info: i1, Mag: m1}, {Info: i2, Mag: m2}})
	if err != nil {
		t.Fatalf("MergeProfiles failed: %v", err)
	}
	if merged.Observations != 4 || merged.Volume != 2.0 || mm[0] != 1.0 {
		t.Fatalf("unexpected merged result: obs=%d vol=%v mag0=%v", merged.Observations, merged.Volume, mm[0])
	}

	enc, err := Encode(merged, mm, false, false, false)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	i3, _, err := Parse(enc)
	if err != nil {
		t.Fatalf("Re-parse failed: %v", err)
	}
	if i3.Observations != 4 || i3.Bins != 6 {
		t.Fatalf("unexpected re-parsed info: %+v", i3)
	}
}

func TestPublishNoOverwriteAndRenameRace(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "Source", "Profile.gtprofile")
	b1 := makeGTP2Bytes(1.0, 1, 0.5, nil)
	b2 := makeGTP2Bytes(2.0, 1, 0.8, nil)

	if err := Publish(target, b1, true); err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	// Publishing different content must fail AND leave original intact.
	if err := Publish(target, b2, true); err == nil {
		t.Fatalf("expected overwrite error on second Publish")
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, b1) {
		t.Fatalf("original file was corrupted or removed after failed Publish")
	}

	// Concurrent rename test: only one rename may succeed, target must never vanish or be overwritten.
	lib := NewService(tmp, tmp, tmp, nil)
	aPath := filepath.Join(tmp, "Source", "A.gtprofile")
	bPath := filepath.Join(tmp, "Source", "B.gtprofile")
	_ = Publish(aPath, b1, true)
	_ = Publish(bPath, b2, true)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = lib.RenameProfile("Source/A.gtprofile", "Winner")
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = lib.RenameProfile("Source/B.gtprofile", "Winner")
	}()
	wg.Wait()

	okCount := 0
	conflictCount := 0
	for _, e := range errs {
		if e == nil {
			okCount++
		} else if le, ok := e.(*Error); ok && le.Status == 409 {
			conflictCount++
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("expected 1 success and 1 409 conflict, got errs=%v", errs)
	}
	if _, err := os.Stat(filepath.Join(tmp, "Source", "Winner.gtprofile")); err != nil {
		t.Fatalf("Winner.gtprofile missing: %v", err)
	}
}

func TestPackUnpackAndListCache(t *testing.T) {
	tmp := t.TempDir()
	lib := NewService(tmp, tmp, tmp, nil)
	raw := makeGTP2Bytes(1.0, 2, 0.5, nil)
	if err := Publish(filepath.Join(tmp, "Source", "Test.gtprofile"), raw, true); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}

	res, err := lib.ListProfiles()
	if err != nil || res.Count != 1 {
		t.Fatalf("ListProfiles failed: count=%d err=%v", res.Count, err)
	}
	// Second call hits cache.
	res2, err := lib.ListProfiles()
	if err != nil || res2.Count != 1 {
		t.Fatalf("ListProfiles cached failed: count=%d err=%v", res2.Count, err)
	}

	zipBytes, fname, err := lib.PackLibrary()
	if err != nil || len(zipBytes) == 0 || !strings.HasSuffix(fname, ".zip") {
		t.Fatalf("PackLibrary failed: len=%d fname=%s err=%v", len(zipBytes), fname, err)
	}

	unpacked, err := lib.UnpackLibrary(bytes.NewReader(zipBytes), int64(len(zipBytes)), "Restored")
	if err != nil || !unpacked.OK || unpacked.TargetDir != "Restored" {
		t.Fatalf("UnpackLibrary failed: %+v err=%v", unpacked, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "Restored", "Source", "Test.gtprofile")); err != nil {
		t.Fatalf("restored file missing: %v", err)
	}
}

func TestMoveProfileRoleAndDelete(t *testing.T) {
	tmp := t.TempDir()
	lib := NewService(tmp, tmp, tmp, nil)
	raw1 := makeGTP2Bytes(1.0, 2, 0.5, nil)
	raw2 := makeGTP2Bytes(2.0, 2, 0.8, nil)

	if err := Publish(filepath.Join(tmp, "Source", "Bridge.gtprofile"), raw1, true); err != nil {
		t.Fatalf("Publish Bridge failed: %v", err)
	}
	if err := Publish(filepath.Join(tmp, "Target", "Dup.gtprofile"), raw2, true); err != nil {
		t.Fatalf("Publish Target/Dup failed: %v", err)
	}
	if err := Publish(filepath.Join(tmp, "Source", "Dup.gtprofile"), raw1, true); err != nil {
		t.Fatalf("Publish Source/Dup failed: %v", err)
	}

	// Move Source/Bridge.gtprofile -> Target/Bridge.gtprofile
	mv, err := lib.MoveProfileRole("Source/Bridge.gtprofile", "Target")
	if err != nil || !mv.OK || mv.Path != "Target/Bridge.gtprofile" || mv.Role != "Target" || mv.Unchanged {
		t.Fatalf("MoveProfileRole failed: %+v err=%v", mv, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "Source", "Bridge.gtprofile")); !os.IsNotExist(err) {
		t.Fatalf("old source path still exists")
	}
	if _, err := os.Stat(filepath.Join(tmp, "Target", "Bridge.gtprofile")); err != nil {
		t.Fatalf("moved target path missing: %v", err)
	}

	// Moving onto an existing destination must return 409 without overwriting.
	if _, err := lib.MoveProfileRole("Source/Dup.gtprofile", "Target"); err == nil {
		t.Fatalf("expected 409 conflict on MoveProfileRole overwrite")
	} else if le, ok := err.(*Error); !ok || le.Status != 409 {
		t.Fatalf("expected 409 error, got %v", err)
	}

	// Delete Target/Bridge.gtprofile
	del, err := lib.DeleteProfile("Target/Bridge.gtprofile")
	if err != nil || !del.OK || del.Path != "Target/Bridge.gtprofile" {
		t.Fatalf("DeleteProfile failed: %+v err=%v", del, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "Target", "Bridge.gtprofile")); !os.IsNotExist(err) {
		t.Fatalf("deleted file still exists")
	}

	// Path traversal must be rejected.
	if _, err := lib.DeleteProfile("../escape.gtprofile"); err == nil {
		t.Fatalf("expected traversal rejection")
	}
}

func TestLibrarySymlinks(t *testing.T) {
	for _, kind := range []string{"file", "directory", "broken", "external-file", "external-directory"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			if err := os.Chmod(outside, 0700); err != nil {
				t.Fatal(err)
			}
			lib := NewService("", root, "", nil)
			for _, dir := range []string{root, outside} {
				if err := os.WriteFile(filepath.Join(dir, "real.gtprofile"), makeGTP2Bytes(1, 1, 1, nil), 0600); err != nil {
					t.Fatal(err)
				}
			}
			target := map[string]string{
				"file": "real.gtprofile", "directory": ".", "broken": "missing",
				"external-file": filepath.Join(outside, "real.gtprofile"), "external-directory": outside,
			}[kind]
			if err := os.Symlink(target, filepath.Join(root, "alias.gtprofile")); err != nil {
				t.Fatal(err)
			}
			list, err := lib.ListProfiles()
			if err != nil || list.Count != 1 || list.Profiles[0].Path != "real.gtprofile" || len(list.Skipped) != 0 {
				t.Fatal(list, err)
			}
			if err := Publish(filepath.Join(root, "new.gtprofile"), []byte("profile"), true); err != nil {
				t.Fatal(err)
			}
			for path, want := range map[string]os.FileMode{
				outside: 0700, filepath.Join(outside, "real.gtprofile"): 0600, filepath.Join(root, "real.gtprofile"): 0600, filepath.Join(root, "new.gtprofile"): 0660,
			} {
				if st, err := os.Lstat(path); err != nil || st.Mode().Perm() != want {
					t.Fatal(path, st, err)
				}
			}
			if b, name, err := lib.PackLibrary(); err == nil || b != nil || name != "" || !strings.Contains(err.Error(), "symbolic links") {
				t.Fatalf("expected backup rejection, got %d bytes, %q, %v", len(b), name, err)
			}
		})
	}
}

// Fixed digests of independent synthetic measurements.
func TestMeasurementDigestReference(t *testing.T) {
	var positions strings.Builder
	positions.WriteString("GTP3 36\n")
	for i := range 36 {
		fmt.Fprintf(&positions, "NOTE %d %d .1 918\n%s", i+1, openMIDI6[i/6]+i%6, strings.Repeat("1\n", 918))
	}
	for raw, want := range map[string]string{
		"GTP2 83 1 .1 1\n" + strings.Repeat("1 1 0\n", 4): "5f33b84bc5151ee02e4a73ba9f3b2f935e617383e589446b6edbd46ee6a7d98a",
		positions.String(): "3dd39d2f3b7e6e4774e8104705d9bec5ea17cce23846e77c4586df7f2a625aec",
	} {
		info, mag, err := Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := MeasurementDigest(info, mag); err != nil || got != want {
			t.Fatalf("%s: digest %s, error %v", info.Format, got, err)
		}
	}
	if _, _, err := Parse([]byte("GTP2 83 1 .1 +1\n" + strings.Repeat("1 1 0\n", 4))); err == nil {
		t.Fatal("Studio accepted a signed count")
	}
}

func TestSharedDestinations(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(base, "shared")
	private := shared + "-private"
	for _, p := range []string{shared, private} {
		if err := os.Mkdir(p, 0770); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, os.ModeSetgid|0770); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", shared)
	src := filepath.Join(private, "input.gtprofile")
	raw := makeGTP2Bytes(1, 1, 1, nil)
	if err := Publish(src, raw, false); err != nil {
		t.Fatal(err)
	}
	check := func(p string, want os.FileMode) {
		t.Helper()
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", p, st, err)
		}
	}
	check(src, 0600)
	alias := filepath.Join(shared, "outside")
	if err := os.Symlink(private, alias); err != nil {
		t.Fatal(err)
	}
	if err := Publish(filepath.Join(alias, "second"), raw, false); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(private, "second"), 0600)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	target, err := AddCapture(src, filepath.Join(shared, "nested", "library"), "Source", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	check(target, 0660)
	for d := filepath.Dir(target); d != shared; d = filepath.Dir(d) {
		st, err := os.Stat(d)
		if err != nil || (runtime.GOOS == "linux" && st.Mode()&os.ModeSetgid == 0) || st.Mode().Perm()&0070 != 0070 {
			t.Fatalf("not shared: %v %v", st, err)
		}
	}
	data, _, err := PackLibrary(shared)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(private, "backup.zip")
	if err := Publish(archive, data, false); err != nil {
		t.Fatal(err)
	}
	check(archive, 0600)
	for dir, mode := range map[string]os.FileMode{shared: 0660, private: 0600} {
		dest := filepath.Join(dir, "restore")
		if _, err := UnpackLibrary(archive, dest); err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(shared, target)
		check(filepath.Join(dest, rel), mode)
	}
	captured := filepath.Join(shared, "Target", "saved.gtprofile")
	if err := PublishCapture(src, captured); err != nil {
		t.Fatal(err)
	}
	check(captured, 0660)
	if err := PublishCapture(src, captured); err == nil {
		t.Fatal("capture replaced existing profile")
	}
	if err := publishBatch(shared, []ImportItem{{ID: "a", Role: "Source", Path: "Source/import.txt", data: raw}}); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(shared, "Source", "import.txt"), 0660)
}

func TestSharedRenamePreservesOtherLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, os.ModeSetgid|0770); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", root)
	data := makeGTP2Bytes(1, 1, 1, nil)
	old := filepath.Join(root, "legacy.gtprofile")
	if err := os.WriteFile(old, data, 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.Link(old, outside); err != nil {
		t.Fatal(err)
	}
	svc := NewService("", root, "", nil)
	if _, err := svc.RenameProfile("legacy.gtprofile", "new"); err != nil {
		t.Fatal(err)
	}
	for file, mode := range map[string]os.FileMode{outside: 0600, filepath.Join(root, "new.gtprofile"): 0660} {
		st, err := os.Stat(file)
		if err != nil || st.Mode().Perm() != mode {
			t.Fatal(st, err)
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(data, got) {
			t.Fatal(file, err)
		}
	}
}

// MergeProfiles accepts independent observations. The CLI separately rejects
// duplicate measurements, so repeated slots belong in this unit test.
func TestMergeMissingObservations(t *testing.T) {
	raw := "GTP2 83 1 .1 1\n1 1 0\n0 0 0\n3 1 0\n4 1 0\n"
	parse := func(s string) Slot {
		info, mag, err := Parse([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return Slot{info, mag}
	}
	gap := parse(raw)
	full := parse(strings.Replace(raw, "0 0 0", "2 1 0", 1))
	info, mag, err := MergeProfiles([]Slot{gap, gap, full})
	if err != nil {
		t.Fatal(err)
	}
	if info.Observations != 3 || len(mag) != 4 {
		t.Fatal(info)
	}
	for i, h := range []int{3, 1, 3, 3} {
		if int(info.Hits[i]) != h || mag[i] != float64(i+1) || info.M2[i] != 0 {
			t.Fatalf("bin %d: %v %v %v", i, info.Hits, mag, info.M2)
		}
	}
}

func makeGTP3String(volTok, magTok string) string {
	var b strings.Builder
	b.WriteString("GTP3 36\n")
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&b, "NOTE %d %d %s 918\n", i+1, openMIDI6[i/6]+i%6, volTok)
		b.WriteString(strings.Repeat(magTok+"\n", 918))
	}
	return b.String()
}

func TestNumericSyntaxParityStudioAndCLI(t *testing.T) {
	validGTP1 := "GTP1 83 1 0.1\n1 2.5 3 4\n"
	validGTP2 := "GTP2 83 1 .1 1\n1.25e-2 1 0\n+2. 1 0\n3 1 0\n4 1 0\n"
	validGTP3 := makeGTP3String("0.1", "1.5e-1")
	hdrPrefix := "GTM1 2 0 1 48000 0"
	hdr256LF := hdrPrefix + strings.Repeat(" ", MaxMetadataLineBytes-len(hdrPrefix)) + "\n" + validGTP1
	hdr256CRLF := hdrPrefix + strings.Repeat(" ", MaxMetadataLineBytes-len(hdrPrefix)) + "\r\n" + validGTP1
	hdr257LF := hdrPrefix + strings.Repeat(" ", MaxMetadataLineBytes+1-len(hdrPrefix)) + "\n" + validGTP1
	hdr257CRLF := hdrPrefix + strings.Repeat(" ", MaxMetadataLineBytes+1-len(hdrPrefix)) + "\r\n" + validGTP1
	tok256 := "GTP1 83 1 0.1\n" + "0." + strings.Repeat("0", MaxTokenBytes-3) + "1 2 3 4\n"
	tok257 := "GTP1 83 1 0.1\n" + "0." + strings.Repeat("0", MaxTokenBytes-2) + "1 2 3 4\n"

	// Valid cases accepted identically by both Studio (Parse) and CLI (InspectFile).
	dir := t.TempDir()
	for name, raw := range map[string]string{
		"gtm1_valid":    "GTM1 2 0 1 48000 0\n" + validGTP1,
		"gtm1_exp":      "GTM1 1 0 1 4.8e4 2.4e1\n" + validGTP2,
		"gtm1_256_lf":   hdr256LF,
		"gtm1_256_crlf": hdr256CRLF,
		"tok_256":       tok256,
		"zero_variants": "GTP1 83 1 0.1\n0 0.0 -0.0 0e-999 5e-324 1e-308 1\n",
		"gtp1_valid":    validGTP1,
		"gtp2_valid":    validGTP2,
		"gtp3_valid":    validGTP3,
	} {
		if _, _, err := Parse([]byte(raw)); err != nil {
			t.Errorf("%s: Parse rejected valid profile: %v", name, err)
		}
		p := filepath.Join(dir, name+".gtprofile")
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectFile(p); err != nil {
			t.Errorf("%s: InspectFile rejected valid profile: %v", name, err)
		}
	}

	// Invalid tokens MUST be rejected identically by BOTH Studio and CLI (matching C++ DSP).
	invalidCases := map[string]string{
		"gtm1_257_lf":           hdr257LF,
		"gtm1_257_crlf":         hdr257CRLF,
		"gtm1_nul_byte":         "GTM1 2 0 1 48000 0\x00\n" + validGTP1,
		"tok_257":               tok257,
		"underflow_1e-999":      "GTP1 83 1 0.1\n1e-999 2 3 4\n",
		"underflow_1e-324":      "GTP1 83 1 0.1\n1e-324 2 3 4\n",
		"gtp2_signed_obs":       "GTP2 83 1 .1 +1\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n",
		"gtp2_signed_hit":       "GTP2 83 1 .1 1\n1 +1 0\n0 -0 0\n3 1 0\n4 1 0\n",
		"gtm1_underscore_rate":  "GTM1 2 0 1 48_000 0\n" + validGTP1,
		"gtm1_hex_rate":         "GTM1 2 0 1 0xBB80p0 0\n" + validGTP1,
		"gtm1_hex_noise":        "GTM1 1 0 1 48000 0x18p0\n" + validGTP2,
		"gtm1_underscore_noise": "GTM1 1 0 1 48000 2_4\n" + validGTP2,
		"gtm1_nan_rate":         "GTM1 2 0 1 NaN 0\n" + validGTP1,
		"gtm1_inf_rate":         "GTM1 2 0 1 Inf 0\n" + validGTP1,
		"gtm1_bad_exp":          "GTM1 2 0 1 48e+ 0\n" + validGTP1,
		"gtm1_double_sign":      "GTM1 2 0 1 +-48000 0\n" + validGTP1,
		"gtm1_signed_method":    "GTM1 +2 0 1 48000 0\n" + validGTP1,
		"gtp3_hex_mag":          makeGTP3String("0.1", "0x1p0"),
		"gtp3_hex_vol":          makeGTP3String("0x1p-3", "1"),
		"gtp3_underscore_mag":   makeGTP3String("0.1", "1_0"),
		"gtp3_nan_mag":          makeGTP3String("0.1", "NaN"),
		"gtp3_inf_mag":          makeGTP3String("0.1", "+Inf"),
		"gtp3_trailing_char":    makeGTP3String("0.1", "1a"),
		"gtp1_hex_mag":          "GTP1 83 1 0.1\n0x1p0 2 3 4\n",
		"gtp1_underscore_mag":   "GTP1 83 1 0.1\n1_0 2 3 4\n",
		"gtp2_hex_m2":           "GTP2 83 1 0.1 2\n1 2 0x1p0\n2 1 0\n3 1 0\n4 1 0\n",
		"gtp2_underscore_obs":   "GTP2 83 1 0.1 1_0\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n",
		"gtp2_double_sign_obs":  "GTP2 83 1 0.1 +-1\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n",
	}
	for name, raw := range invalidCases {
		if _, _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: Parse unexpectedly accepted invalid input", name)
		}
		p := filepath.Join(dir, "bad-"+name+".gtprofile")
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectFile(p); err == nil {
			t.Errorf("%s: InspectFile unexpectedly accepted invalid input", name)
		}
	}
}

func TestPrivateVsSharedPermissionsAcrossOperations(t *testing.T) {
	checkFilePerm := func(p string, want os.FileMode) {
		t.Helper()
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if st.Mode().Perm() != want {
			t.Fatalf("%s file mode = %04o, want %04o", p, st.Mode().Perm(), want)
		}
	}
	checkDirPerm := func(p string, shared bool, sharedParentMode os.FileMode) {
		t.Helper()
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("stat dir %s: %v", p, err)
		}
		if !st.IsDir() {
			t.Fatalf("%s is not a directory", p)
		}
		if !shared {
			if st.Mode().Perm() != 0o700 {
				t.Fatalf("private dir %s mode = %04o, want 0700", p, st.Mode().Perm())
			}
			return
		}
		if st.Mode().Perm()&0o070 != 0o070 {
			t.Fatalf("shared dir %s missing group rwx: %04o", p, st.Mode().Perm())
		}
		if runtime.GOOS == "linux" && sharedParentMode&os.ModeSetgid != 0 && st.Mode()&os.ModeSetgid == 0 {
			t.Fatalf("shared dir %s missing inherited setgid: %v", p, st.Mode())
		}
	}

	raw1 := makeGTP2Bytes(1, 1, 1, nil)
	raw2 := makeGTP2Bytes(2, 1, 1, nil)

	for _, mask := range []int{0002, 0022, 0027, 0077} {
		t.Run(fmt.Sprintf("umask_%04o", mask), func(t *testing.T) {
			defer syscall.Umask(syscall.Umask(mask))
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// Private root does NOT exist yet so EnsureLibraryDir creates it!
			private := filepath.Join(base, "private-lib", "nested-root")
			shared := filepath.Join(base, "shared-lib")
			if err := os.MkdirAll(shared, 0o775); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(shared, os.ModeSetgid|0o775); err != nil {
				t.Fatal(err)
			}
			sharedInfo, err := os.Stat(shared)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", shared)

			tmpSrc := filepath.Join(base, "src.gtprofile")
			if err := os.WriteFile(tmpSrc, raw1, 0o644); err != nil {
				t.Fatal(err)
			}

			// Verify pre-existing directory permissions are NEVER altered.
			preExisting := filepath.Join(base, "preexisting-private")
			if err := os.Mkdir(preExisting, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(preExisting, 0o755); err != nil {
				t.Fatal(err)
			}
			preSvc := NewService("", preExisting, "", nil)
			if _, err := preSvc.EnsureLibraryDir(); err != nil {
				t.Fatal(err)
			}
			if st, err := os.Lstat(preExisting); err != nil || st.Mode().Perm() != 0o755 {
				t.Fatalf("existing directory mode was altered: err=%v mode=%v", err, st)
			}

			for _, tc := range []struct {
				name     string
				dir      string
				shared   bool
				wantFile os.FileMode
			}{
				{"private", private, false, 0o600},
				{"shared", filepath.Join(shared, "subroot"), true, 0o660},
			} {
				t.Run(tc.name, func(t *testing.T) {
					svc := NewService("", tc.dir, "", nil)
					if _, err := svc.EnsureLibraryDir(); err != nil {
						t.Fatal(err)
					}
					checkDirPerm(tc.dir, tc.shared, sharedInfo.Mode())

					// 1. PublishCapture
					capDest := filepath.Join(tc.dir, "Source", "Cap1.gtprofile")
					if err := PublishCapture(tmpSrc, capDest); err != nil {
						t.Fatal(err)
					}
					checkDirPerm(filepath.Join(tc.dir, "Source"), tc.shared, sharedInfo.Mode())
					checkFilePerm(capDest, tc.wantFile)

					// 2. Second file for merge
					cap2 := filepath.Join(tc.dir, "Source", "Cap2.gtprofile")
					if err := Publish(cap2, raw2, false); err != nil {
						t.Fatal(err)
					}
					checkFilePerm(cap2, tc.wantFile)

					// 3. MergeProfilesToFile into nested subdir
					merged, err := svc.MergeProfilesToFile("merge", []string{"Source/Cap1.gtprofile", "Source/Cap2.gtprofile"}, "Merged", "Source", "Source/SubMerge")
					if err != nil {
						t.Fatal(err)
					}
					checkDirPerm(filepath.Join(tc.dir, "Source", "SubMerge"), tc.shared, sharedInfo.Mode())
					checkFilePerm(filepath.Join(tc.dir, filepath.FromSlash(merged.Path)), tc.wantFile)

					// 4. RenameProfile
					renamed, err := svc.RenameProfile("Source/Cap1.gtprofile", "Cap1Renamed")
					if err != nil {
						t.Fatal(err)
					}
					checkFilePerm(filepath.Join(tc.dir, filepath.FromSlash(renamed.Path)), tc.wantFile)

					// 5. MoveProfileRole (creates Target/)
					moved, err := svc.MoveProfileRole(renamed.Path, "Target")
					if err != nil {
						t.Fatal(err)
					}
					checkDirPerm(filepath.Join(tc.dir, "Target"), tc.shared, sharedInfo.Mode())
					checkFilePerm(filepath.Join(tc.dir, filepath.FromSlash(moved.Path)), tc.wantFile)

					// 6. Import batch (creates fresh role dirs under another fresh root)
					impRoot := filepath.Join(tc.dir, "ImpSub")
					if err := EnsureDirectory(impRoot); err != nil {
						t.Fatal(err)
					}
					checkDirPerm(impRoot, tc.shared, sharedInfo.Mode())
					if err := publishBatch(impRoot, []ImportItem{{ID: "x", Role: "Source", Path: "Source/Imp.gtprofile", data: raw1}}); err != nil {
						t.Fatal(err)
					}
					checkDirPerm(filepath.Join(impRoot, "Source"), tc.shared, sharedInfo.Mode())
					checkFilePerm(filepath.Join(impRoot, "Source", "Imp.gtprofile"), tc.wantFile)

					// 7. Pack & UnpackLibrary into a NESTED non-existent path
					zipBytes, _, err := svc.PackLibrary()
					if err != nil {
						t.Fatal(err)
					}
					if _, err := svc.UnpackLibrary(bytes.NewReader(zipBytes), int64(len(zipBytes)), "Deep/Nested/Restored"); err != nil {
						t.Fatal(err)
					}
					for _, d := range []string{
						filepath.Join(tc.dir, "Deep"),
						filepath.Join(tc.dir, "Deep", "Nested"),
						filepath.Join(tc.dir, "Deep", "Nested", "Restored"),
						filepath.Join(tc.dir, "Deep", "Nested", "Restored", "Target"),
					} {
						checkDirPerm(d, tc.shared, sharedInfo.Mode())
					}
					checkFilePerm(filepath.Join(tc.dir, "Deep", "Nested", "Restored", "Target", "Cap1Renamed.gtprofile"), tc.wantFile)
				})
			}
		})
	}
}

func TestConcurrentRenameMoveDeleteSerialized(t *testing.T) {
	root := t.TempDir()
	svc := NewService("", root, "", nil)
	if err := os.MkdirAll(filepath.Join(root, "Source"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := makeGTP2Bytes(1, 1, 1, nil)

	for iter := 0; iter < 25; iter++ {
		name := fmt.Sprintf("Race%d.gtprofile", iter)
		rel := "Source/" + name
		if err := os.WriteFile(filepath.Join(root, "Source", name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var okRename, okMove, okDelete int
		var mu sync.Mutex
		wg.Add(3)
		go func() {
			defer wg.Done()
			if _, err := svc.RenameProfile(rel, fmt.Sprintf("Renamed%d", iter)); err == nil {
				mu.Lock()
				okRename++
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := svc.MoveProfileRole(rel, "Target"); err == nil {
				mu.Lock()
				okMove++
				mu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := svc.DeleteProfile(rel); err == nil {
				mu.Lock()
				okDelete++
				mu.Unlock()
			}
		}()
		wg.Wait()
		if total := okRename + okMove + okDelete; total != 1 {
			t.Fatalf("iter %d: expected exactly 1 winning op, got rename=%d move=%d delete=%d", iter, okRename, okMove, okDelete)
		}
	}
}

func BenchmarkParseLargeGTP4(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("GTP4 36\n")
	row := "1.25 2 0.01\n"
	slotBody := strings.Repeat(row, 9918)
	for i := 0; i < 36; i++ {
		fmt.Fprintf(&sb, "NOTE %d %d 0.125 9918 2\n", i+1, openMIDI6[i/6]+i%6)
		sb.WriteString(slotBody)
	}
	data := []byte(sb.String())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
