//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func collectRelativeFiles(t *testing.T, root string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return out
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func baseNames(relPaths map[string]bool) []string {
	var names []string
	for p := range relPaths {
		names = append(names, filepath.Base(p))
	}
	slices.Sort(names)
	return names
}

func verifyHelperSudoTarget(t *testing.T, helperPath, expectedTarget string) {
	t.Helper()
	raw, err := os.ReadFile(helperPath)
	if err != nil {
		t.Fatalf("read installed helper %s: %v", helperPath, err)
	}
	content := string(raw)
	wantLine := fmt.Sprintf(`exec /usr/bin/sudo -n -- %s "$1"`, expectedTarget)
	if !strings.Contains(content, wantLine) {
		t.Fatalf("helper %s missing expected fixed sudo target %q:\n%s", helperPath, wantLine, content)
	}
	for _, bad := range []string{"$0", "${0}", "RESOMATCHA_AUDIO_CTL", "exec sudo "} {
		if strings.Contains(content, bad) {
			t.Fatalf("helper %s contains forbidden dynamic privilege pattern %q", helperPath, bad)
		}
	}
}

func resolveStagedDir(dest, prefix, dir string) string {
	if filepath.IsAbs(dir) {
		return filepath.Join(dest, strings.TrimPrefix(filepath.Clean(dir), "/"))
	}
	return filepath.Join(dest, strings.TrimPrefix(filepath.Clean(prefix), "/"), dir)
}

func expectedAudioCtlTarget(prefix, libexecDir string) string {
	if filepath.IsAbs(libexecDir) {
		return filepath.Clean(filepath.Join(libexecDir, "resomatcha-audio-ctl"))
	}
	return filepath.Clean(filepath.Join(prefix, libexecDir, "resomatcha-audio-ctl"))
}

// buildPathWithoutGo returns a PATH value containing symlinks to every executable
// currently reachable on PATH except "go", proving LV2 builds without Go installed.
func buildPathWithoutGo(t *testing.T) string {
	t.Helper()
	shimDir := t.TempDir()
	seen := map[string]bool{"go": true}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if seen[name] {
				continue
			}
			full := filepath.Join(dir, name)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
				continue
			}
			if err := os.Symlink(full, filepath.Join(shimDir, name)); err == nil {
				seen[name] = true
			}
		}
	}
	return shimDir
}

func testStudioInstall(t *testing.T) {
	if *cmakeBin == "" || *buildDirFlag == "" {
		t.Fatal("-cmake and -build flags are required for studio_install")
	}
	root := t.TempDir()
	customPrefix := "/custom prefix/resomatcha"
	configuredPrefix := filepath.Clean(*prefixFlag)

	runInstall := func(dest, prefix string, extra ...string) ([]byte, error) {
		args := []string{"--install", *buildDirFlag}
		if prefix != "" {
			args = append(args, "--prefix", prefix)
		}
		if *configFlag != "" {
			args = append(args, "--config", *configFlag)
		}
		args = append(args, extra...)
		cmd := exec.Command(*cmakeBin, args...)
		cmd.Env = append(os.Environ(), "DESTDIR="+dest)
		return cmd.CombinedOutput()
	}

	mustInstall := func(dest, prefix string, extra ...string) {
		t.Helper()
		if out, err := runInstall(dest, prefix, extra...); err != nil {
			t.Fatalf("cmake --install (prefix=%q extra=%v) failed: %v\n%s", prefix, extra, err, string(out))
		}
	}

	expectedCLI := []string{"resomatcha-dsp"}
	if *cliOnFlag {
		expectedCLI = append(expectedCLI, "resomatcha", "resomatcha", "_resomatcha", "resomatcha.fish")
	}
	slices.Sort(expectedCLI)
	expected := map[string][]string{
		"LV2":     {"manifest.ttl", "plugin.ttl", "resomatcha.so"},
		"CLI":     expectedCLI,
		"Studio":  {"resomatcha-studio"},
		"PiPedal": {"resomatcha-audio-ctl"},
	}

	// 1. Verify all 4 components install cleanly with zero file overlap.
	compPaths := map[string]map[string]bool{}
	for comp, wantNames := range expected {
		iso := filepath.Join(root, "comp-"+comp)
		pfx := customPrefix
		if comp == "PiPedal" {
			pfx = configuredPrefix
		}
		mustInstall(iso, pfx, "--component", comp)
		files := collectRelativeFiles(t, iso)
		gotNames := baseNames(files)
		if !slices.Equal(gotNames, wantNames) {
			t.Fatalf("component %s files=%v want %v", comp, gotNames, wantNames)
		}
		compPaths[comp] = files
	}
	comps := []string{"LV2", "CLI", "Studio", "PiPedal"}
	for i := range comps {
		for j := i + 1; j < len(comps); j++ {
			for p := range compPaths[comps[i]] {
				if compPaths[comps[j]][p] {
					t.Fatalf("file overlap between %s and %s: %s", comps[i], comps[j], p)
				}
			}
		}
	}

	// Verify installed PiPedal helper internal sudo path matches configured libexecdir.
	stagedHelper := filepath.Join(resolveStagedDir(filepath.Join(root, "comp-PiPedal"), configuredPrefix, *libexecDirFlag), "resomatcha-audio-ctl")
	verifyHelperSudoTarget(t, stagedHelper, expectedAudioCtlTarget(configuredPrefix, *libexecDirFlag))

	// 2. Explicit --component PiPedal with mismatched --prefix MUST fail BEFORE copying any file.
	badPiPedalDest := filepath.Join(root, "bad-pipedal-prefix")
	badPrefix := "/mismatched-prefix/resomatcha"
	if out, err := runInstall(badPiPedalDest, badPrefix, "--component", "PiPedal"); err == nil {
		t.Fatalf("expected PiPedal install with mismatched --prefix to fail, but succeeded:\n%s", string(out))
	} else if !strings.Contains(strings.Join(strings.Fields(string(out)), " "), "does not match configured sudo target") {
		t.Fatalf("unexpected error for PiPedal prefix mismatch: %v\n%s", err, string(out))
	}
	if leftover := collectRelativeFiles(t, badPiPedalDest); len(leftover) != 0 {
		t.Fatalf("mismatched PiPedal install left files behind: %v", leftover)
	}

	// 3. Default install with changed --prefix:
	//    - When RESOMATCHA_INSTALL_PIPEDAL_HELPER=OFF (default): installs LV2/CLI/Studio and OMITS resomatcha-audio-ctl.
	//    - When RESOMATCHA_INSTALL_PIPEDAL_HELPER=ON (e.g. Debian build): rejects BEFORE copying any file.
	defaultChangedDest := filepath.Join(root, "default-changed-prefix")
	out, err := runInstall(defaultChangedDest, customPrefix)
	if *pipedalDefaultFlag {
		if err == nil {
			t.Fatalf("expected default install with RESOMATCHA_INSTALL_PIPEDAL_HELPER=ON and changed --prefix to fail:\n%s", string(out))
		}
		if leftover := collectRelativeFiles(t, defaultChangedDest); len(leftover) != 0 {
			t.Fatalf("aborted default install left files behind before mismatch check: %v", leftover)
		}
	} else {
		if err != nil {
			t.Fatalf("expected default install without PiPedal helper to succeed with custom --prefix: %v\n%s", err, string(out))
		}
		got := baseNames(collectRelativeFiles(t, defaultChangedDest))
		for _, f := range got {
			if f == "resomatcha-audio-ctl" {
				t.Fatalf("default install unexpectedly included privileged helper resomatcha-audio-ctl: %v", got)
			}
		}
		for _, req := range []string{"manifest.ttl", "plugin.ttl", "resomatcha.so", "resomatcha-dsp", "resomatcha-studio"} {
			if !slices.Contains(got, req) {
				t.Fatalf("default install missing %s: %v", req, got)
			}
		}
	}

	// 4. Studio component alone (without CLI) must fail fast with a clear diagnostic.
	studioOnlyToolsDir := resolveStagedDir(filepath.Join(root, "comp-Studio"), customPrefix, *binDirFlag)
	studioOnlyCmd := exec.Command(filepath.Join(studioOnlyToolsDir, "resomatcha-studio"),
		"--host", "127.0.0.1", "--port", "0", "--library-dir", filepath.Join(root, "studio-only-lib"))
	studioOnlyCmd.Dir = root
	studioOnlyCmd.Env = []string{"RESOMATCHA_STATE_FILE=" + filepath.Join(root, "studio-only-state")}
	if soOut, soErr := studioOnlyCmd.CombinedOutput(); soErr == nil ||
		!bytes.Contains(soOut, []byte("resomatcha-dsp")) ||
		!bytes.Contains(soOut, []byte("CLI")) {
		t.Fatalf("expected clear missing-DSP diagnostic for Studio-only install, got err=%v out=%q", soErr, string(soOut))
	}

	// 5. Install CLI + Studio together into the same custom prefix (without PiPedal helper)
	//    and exercise full Studio API + direct-recording-unavailable behavior outside source tree.
	standaloneRoot := filepath.Join(root, "standalone-cli-studio")
	mustInstall(standaloneRoot, customPrefix, "--component", "CLI")
	mustInstall(standaloneRoot, customPrefix, "--component", "Studio")
	toolsDir := resolveStagedDir(standaloneRoot, customPrefix, *binDirFlag)
	libexecStagedDir := resolveStagedDir(standaloneRoot, customPrefix, *libexecDirFlag)
	dataStagedDir := resolveStagedDir(standaloneRoot, customPrefix, *dataDirFlag)

	checkExec := func(p string) {
		t.Helper()
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			t.Fatalf("staged binary missing or not executable: %s (%v)", p, err)
		}
	}
	checkExec(filepath.Join(toolsDir, "resomatcha-studio"))
	checkExec(filepath.Join(libexecStagedDir, "resomatcha-dsp"))
	stagedCLI := ""
	if *cliOnFlag {
		stagedCLI = filepath.Join(toolsDir, "resomatcha")
		checkExec(stagedCLI)
		for _, rel := range []string{
			filepath.Join("bash-completion", "completions", "resomatcha"),
			filepath.Join("zsh", "vendor-completions", "_resomatcha"),
			filepath.Join("fish", "vendor_completions.d", "resomatcha.fish"),
		} {
			if st, err := os.Stat(filepath.Join(dataStagedDir, rel)); err != nil || !st.Mode().IsRegular() {
				t.Fatalf("missing installed completion file %s: %v", rel, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(libexecStagedDir, "resomatcha-audio-ctl")); !os.IsNotExist(err) {
		t.Fatalf("CLI+Studio install must not contain resomatcha-audio-ctl")
	}

	// Full Studio API suite (Library, Import, WAV Capture, Inspect, Export IR, profile ops)
	// executed with cwd outside source tree and without resomatcha-audio-ctl.
	runStudioAPISuite(t, toolsDir, filepath.Join(libexecStagedDir, "resomatcha-dsp"), stagedCLI, true)

	// Verify direct-recording-unavailable API behavior on standalone manual Studio.
	noRecLib := filepath.Join(root, "no-rec-lib")
	if err := os.MkdirAll(noRecLib, 0o755); err != nil {
		t.Fatal(err)
	}
	noRecState := filepath.Join(root, "no-rec-paused.json")
	noRecCmd, noRecPort, _, _ := startStudio(t, filepath.Join(toolsDir, "resomatcha-studio"),
		noRecLib, noRecState, root, nil, map[string]string{
			"RESOMATCHA_ARECORD_CMD": filepath.Join(root, "missing-arecord"),
		}, true)
	httpClient := &http.Client{Timeout: 5 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", noRecPort)
	func() {
		defer stopStudio(noRecCmd)
		resp, err := httpClient.Get(baseURL + "/api/live/status")
		if err != nil {
			t.Fatal(err)
		}
		var stBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&stBody)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || stBody["active"] != false || stBody["pipedal_active"] != false ||
			stBody["pipedal_integration"] != false || stBody["pipedal_state"] != "unavailable" {
			t.Fatalf("unexpected /api/live/status without PiPedal: status=%d body=%v", resp.StatusCode, stBody)
		}

		resp, err = httpClient.Get(baseURL + "/api/live/devices")
		if err != nil {
			t.Fatal(err)
		}
		var devBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&devBody)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || devBody["ok"] != true {
			t.Fatalf("unexpected /api/live/devices without arecord: status=%d body=%v", resp.StatusCode, devBody)
		}
		if devs, ok := devBody["devices"].([]any); ok && len(devs) != 0 {
			t.Fatalf("expected empty devices without arecord, got %v", devs)
		}

		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/live/level-check", strings.NewReader(`{"duration_s":1}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err = httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var lcBody map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&lcBody)
		_ = resp.Body.Close()
		if resp.StatusCode == 200 || lcBody["error"] == nil {
			t.Fatalf("expected error from /api/live/level-check without arecord, got status=%d body=%v", resp.StatusCode, lcBody)
		}
		if _, err := os.Stat(noRecState); !os.IsNotExist(err) {
			t.Fatalf("failed level-check without PiPedal must not leave paused marker %s", noRecState)
		}
	}()

	// 6. Exercise CLI argument precedence over RESOMATCHA_* environment variables.
	precPort := findFreePort(t)
	precLib := filepath.Join(root, "prec-lib")
	_ = os.MkdirAll(precLib, 0o755)
	precCmd := exec.Command(filepath.Join(toolsDir, "resomatcha-studio"),
		"--host", "127.0.0.1", "--port", strconv.Itoa(precPort), "--library-dir", precLib)
	precCmd.Dir = root
	precCmd.Env = []string{
		"RESOMATCHA_STUDIO_QUIET=1",
		"RESOMATCHA_STUDIO_HOST=0.0.0.0",
		"RESOMATCHA_STUDIO_PORT=1", // invalid privileged port unless CLI --port wins
		"RESOMATCHA_LIBRARY_DIR=/nonexistent-override-test",
		"RESOMATCHA_STATE_FILE=" + filepath.Join(root, "prec-state"),
		"RESOMATCHA_STUDIO_LOCK_FILE=" + filepath.Join(root, "prec-state.lock"),
	}
	if err := precCmd.Start(); err != nil {
		t.Fatal(err)
	}
	precOK := false
	for range 60 {
		resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", precPort))
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				precOK = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopStudio(precCmd)
	if !precOK {
		t.Fatal("CLI flags did not take precedence over RESOMATCHA_* env vars")
	}

	// 6b. Relative `--build-dir .` with empty PATH must pass BOTH /api/health AND /api/inspect (HTTP 200).
	dotPort := findFreePort(t)
	dotLib := filepath.Join(root, "dot-lib")
	_ = os.MkdirAll(filepath.Join(dotLib, "Source"), 0o755)
	_ = os.MkdirAll(filepath.Join(dotLib, "Target"), 0o755)
	flatData, err := os.ReadFile(filepath.Join(*repoDirFlag, "examples", "flat.gtprofile"))
	if err != nil {
		t.Fatal(err)
	}
	resData, err := os.ReadFile(filepath.Join(*repoDirFlag, "examples", "synthetic-resonance.gtprofile"))
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dotLib, "Source", "s.gtprofile"), flatData, 0o644)
	_ = os.WriteFile(filepath.Join(dotLib, "Target", "t.gtprofile"), resData, 0o644)
	dotCmd := exec.Command(filepath.Join(toolsDir, "resomatcha-studio"),
		"--host", "127.0.0.1", "--port", strconv.Itoa(dotPort), "--library-dir", dotLib, "--build-dir", ".")
	dotCmd.Dir = libexecStagedDir
	dotCmd.Env = []string{
		"PATH=",
		"RESOMATCHA_STUDIO_QUIET=1",
		"RESOMATCHA_STATE_FILE=" + filepath.Join(root, "dot-state"),
		"RESOMATCHA_STUDIO_LOCK_FILE=" + filepath.Join(root, "dot-state.lock"),
	}
	if err := dotCmd.Start(); err != nil {
		t.Fatal(err)
	}
	func() {
		defer stopStudio(dotCmd)
		dotBase := fmt.Sprintf("http://127.0.0.1:%d", dotPort)
		ready := false
		for range 60 {
			resp, err := httpClient.Get(dotBase + "/api/health")
			if err == nil {
				var hb map[string]any
				_ = json.NewDecoder(resp.Body).Decode(&hb)
				_ = resp.Body.Close()
				if resp.StatusCode == 200 {
					if bins, ok := hb["binaries"].(map[string]any); ok && bins["resomatcha_dsp"] == true {
						ready = true
						break
					}
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !ready {
			t.Fatal("Studio with --build-dir . and empty PATH failed health readiness")
		}
		req, _ := http.NewRequest(http.MethodPost, dotBase+"/api/inspect",
			strings.NewReader(`{"source":"Source/s.gtprofile","target":"Target/t.gtprofile"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("POST /api/inspect with --build-dir . failed: %v", err)
		}
		var ib map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&ib)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || ib["ok"] != true {
			t.Fatalf("POST /api/inspect with --build-dir . returned %d: %v", resp.StatusCode, ib)
		}
	}()

	// 7. Guided profile fixture for staged resomatcha (empty PATH!) and resomatcha-dsp checks.
	profile := filepath.Join(root, "guided.gtprofile")
	var pb strings.Builder
	pb.WriteString("GTP3 36\n")
	opens := [6]int{40, 45, 50, 55, 59, 64}
	for i := range 36 {
		fmt.Fprintf(&pb, "NOTE %d %d 0.1 9918\n", i+1, opens[i/6]+i%6)
		pb.WriteString(strings.Repeat("1\n", 9918))
	}
	if err := os.WriteFile(profile, []byte(pb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	if *cliOnFlag {
		cli := filepath.Join(toolsDir, "resomatcha")
		stagedBytes, err := os.ReadFile(cli)
		if err != nil {
			t.Fatal(err)
		}
		builtBytes, err := os.ReadFile(filepath.Join(*buildDirFlag, "resomatcha"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(stagedBytes, builtBytes) {
			t.Fatal("staged resomatcha differs from built binary")
		}
		if fi, _ := os.Stat(cli); fi.Mode().Perm() != 0o755 {
			t.Fatalf("expected 0755 on resomatcha, got %04o", fi.Mode().Perm())
		}
		cmd := exec.Command(cli, "library", "inspect", profile)
		cmd.Dir = root
		cmd.Env = []string{"PATH="}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("staged resomatcha library inspect with empty PATH failed: %v\n%s", err, string(out))
		}
		// Public `resomatcha quality` MUST locate relative ../libexec/resomatcha/resomatcha-dsp with empty PATH!
		qPub := exec.Command(cli, "quality", profile)
		qPub.Dir = root
		qPub.Env = []string{"PATH="}
		qOut, err := qPub.Output()
		if err != nil || !bytes.HasPrefix(qOut, []byte("position,string,")) || len(bytes.Split(bytes.TrimSpace(qOut), []byte("\n"))) != 37 {
			t.Fatalf("staged resomatcha quality with empty PATH failed: err=%v lines=%d", err, len(bytes.Split(bytes.TrimSpace(qOut), []byte("\n"))))
		}
	}

	qCmd := exec.Command(filepath.Join(libexecStagedDir, "resomatcha-dsp"), "quality", profile)
	qCmd.Dir = root
	qOut, err := qCmd.Output()
	if err != nil || !bytes.HasPrefix(qOut, []byte("position,string,")) || len(bytes.Split(bytes.TrimSpace(qOut), []byte("\n"))) != 37 {
		t.Fatalf("staged resomatcha-dsp quality failed: err=%v lines=%d", err, len(bytes.Split(bytes.TrimSpace(qOut), []byte("\n"))))
	}

	// 8. Explicit missing RESOMATCHA_AUDIO_CTL must fail fast before listening.
	badCtlCmd := exec.Command(filepath.Join(toolsDir, "resomatcha-studio"),
		"--host", "127.0.0.1", "--port", "0", "--library-dir", filepath.Join(root, "profiles"))
	badCtlCmd.Dir = root
	badCtlCmd.Env = []string{
		"RESOMATCHA_AUDIO_CTL=" + filepath.Join(root, "missing-audio-ctl"),
		"RESOMATCHA_STATE_FILE=" + filepath.Join(root, "state"),
	}
	if out, err := badCtlCmd.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("missing-audio-ctl")) {
		t.Fatalf("expected fail-fast for explicit missing RESOMATCHA_AUDIO_CTL, got err=%v out=%q", err, string(out))
	}

	// 9. Missing required DSP dependency (resomatcha-dsp) must fail before listening (even if a decoy exists on PATH!).
	missing := filepath.Join(libexecStagedDir, "resomatcha-dsp")
	saved := missing + ".saved"
	if err := os.Rename(missing, saved); err != nil {
		t.Fatal(err)
	}
	decoyDir := filepath.Join(root, "path-decoy")
	_ = os.MkdirAll(decoyDir, 0o755)
	_ = os.WriteFile(filepath.Join(decoyDir, "resomatcha-dsp"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	cmd := exec.Command(filepath.Join(toolsDir, "resomatcha-studio"),
		"--host", "127.0.0.1", "--port", "0", "--library-dir", filepath.Join(root, "profiles"))
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + decoyDir, "RESOMATCHA_STATE_FILE=" + filepath.Join(root, "state")}
	out, err = cmd.CombinedOutput()
	_ = os.Rename(saved, missing)
	if err == nil || !bytes.Contains(out, []byte("resomatcha-dsp")) {
		t.Fatalf("expected fail-fast mentioning resomatcha-dsp (no PATH fallback), got err=%v out=%q", err, string(out))
	}

	// 10. Source-tree multi-configuration install & documentation consistency checks.
	if *repoDirFlag != "" {
		if _, err := os.Stat(filepath.Join(*repoDirFlag, "CMakeLists.txt")); err == nil {
			t.Run("lv2_only_without_go", func(t *testing.T) {
				testLV2OnlyWithoutGo(t, *repoDirFlag)
			})
			t.Run("custom_bindir_libexecdir_and_helper_guard", func(t *testing.T) {
				testCustomBindirLibexecdirAndHelperGuard(t, *repoDirFlag)
			})
			t.Run("sequential_cli_only_build", func(t *testing.T) {
				testSequentialCLIOnlyBuild(t, *repoDirFlag)
			})
			t.Run("docs_command_consistency", func(t *testing.T) {
				testDocsCommandConsistency(t, *repoDirFlag)
			})
		}
	}
}

func sdkArg() string {
	if *sdkRequiredFlag {
		return "-DRESOMATCHA_REQUIRE_LV2_SDK=ON"
	}
	return "-DRESOMATCHA_REQUIRE_LV2_SDK=OFF"
}

func goArgs() []string {
	if *goBinFlag != "" {
		return []string{"-DGO_EXECUTABLE=" + *goBinFlag}
	}
	return nil
}

func testLV2OnlyWithoutGo(t *testing.T, repoDir string) {
	work := t.TempDir()
	buildDir := filepath.Join(work, "build-lv2")
	personalLV2 := filepath.Join(work, "home", ".lv2")
	noGoPath := buildPathWithoutGo(t)

	var envNoGo []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "GO_EXECUTABLE=") {
			continue
		}
		envNoGo = append(envNoGo, kv)
	}
	envNoGo = append(envNoGo, "PATH="+noGoPath)

	runNoGo := func(args ...string) {
		t.Helper()
		cmd := exec.Command(*cmakeBin, args...)
		cmd.Env = envNoGo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cmake %v without Go failed: %v\n%s", args, err, string(out))
		}
	}

	runNoGo("-S", repoDir, "-B", buildDir,
		"-DCMAKE_BUILD_TYPE=Release", "-DBUILD_TESTING=OFF",
		"-DRESOMATCHA_BUILD_STUDIO=OFF", "-DRESOMATCHA_BUILD_CLI=OFF",
		sdkArg(), "-DRESOMATCHA_LV2_DIR="+personalLV2)
	runNoGo("--build", buildDir, "--target", "resomatcha", "resomatcha-dsp", "-j2")
	runNoGo("--install", buildDir, "--component", "LV2")

	got := baseNames(collectRelativeFiles(t, personalLV2))
	want := []string{"manifest.ttl", "plugin.ttl", "resomatcha.so"}
	if !slices.Equal(got, want) {
		t.Fatalf("LV2-only personal install files=%v want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(personalLV2, "ResoMatcha.lv2", "resomatcha.so")); err != nil {
		t.Fatalf("expected bundle at %s/ResoMatcha.lv2/resomatcha.so: %v", personalLV2, err)
	}
}

func testCustomBindirLibexecdirAndHelperGuard(t *testing.T, repoDir string) {
	work := t.TempDir()
	buildDir := filepath.Join(work, "build-custom-dirs")
	cfgPrefix := "/opt/resomatcha-custom"

	cfgArgs := []string{
		"-S", repoDir, "-B", buildDir,
		"-DCMAKE_BUILD_TYPE=Release", "-DBUILD_TESTING=OFF",
		"-DCMAKE_INSTALL_PREFIX=" + cfgPrefix,
		"-DCMAKE_INSTALL_BINDIR=custom-bin",
		"-DCMAKE_INSTALL_LIBEXECDIR=custom/libexec",
		"-DRESOMATCHA_LV2_DIR=custom-lv2",
		"-DRESOMATCHA_BUILD_STUDIO=ON",
		"-DRESOMATCHA_BUILD_CLI=OFF",
		"-DRESOMATCHA_INSTALL_PIPEDAL_HELPER=ON",
		sdkArg(),
	}
	cfgArgs = append(cfgArgs, goArgs()...)
	if out, err := exec.Command(*cmakeBin, cfgArgs...).CombinedOutput(); err != nil {
		t.Fatalf("configure custom dirs failed: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(*cmakeBin, "--build", buildDir, "-j2").CombinedOutput(); err != nil {
		t.Fatalf("build custom dirs failed: %v\n%s", err, string(out))
	}

	// Prefix override at install time MUST abort BEFORE installing ANY component.
	badDest := filepath.Join(work, "bad-dest")
	badCmd := exec.Command(*cmakeBin, "--install", buildDir, "--prefix", "/wrong/prefix")
	badCmd.Env = append(os.Environ(), "DESTDIR="+badDest)
	if out, err := badCmd.CombinedOutput(); err == nil {
		t.Fatalf("expected install with mismatched prefix to abort, succeeded:\n%s", string(out))
	}
	if files := collectRelativeFiles(t, badDest); len(files) != 0 {
		t.Fatalf("pre-copy mismatch guard failed; files were already copied: %v", files)
	}

	// DESTDIR staging with matching configured prefix succeeds and matches internal helper path.
	goodDest := filepath.Join(work, "good-dest")
	goodCmd := exec.Command(*cmakeBin, "--install", buildDir)
	goodCmd.Env = append(os.Environ(), "DESTDIR="+goodDest)
	if out, err := goodCmd.CombinedOutput(); err != nil {
		t.Fatalf("DESTDIR install with matching configured prefix failed: %v\n%s", err, string(out))
	}

	stagedBin := filepath.Join(goodDest, strings.TrimPrefix(cfgPrefix, "/"), "custom-bin")
	stagedCtl := filepath.Join(goodDest, strings.TrimPrefix(cfgPrefix, "/"), "custom/libexec/resomatcha-audio-ctl")
	stagedLV2 := filepath.Join(goodDest, strings.TrimPrefix(cfgPrefix, "/"), "custom-lv2/ResoMatcha.lv2/resomatcha.so")
	for _, p := range []string{filepath.Join(stagedBin, "resomatcha-studio"), stagedCtl, stagedLV2} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected custom-dir staged file missing: %s (%v)", p, err)
		}
	}
	verifyHelperSudoTarget(t, stagedCtl, "/opt/resomatcha-custom/custom/libexec/resomatcha-audio-ctl")

	// Start staged Studio from outside source tree and verify it resolves custom ../custom/libexec/resomatcha-audio-ctl.
	libDir := filepath.Join(work, "lib")
	_ = os.MkdirAll(libDir, 0o755)
	cmd, _, _, stderr := startStudio(t, filepath.Join(stagedBin, "resomatcha-studio"),
		libDir, filepath.Join(work, "state"), work, nil, map[string]string{
			"RESOMATCHA_STUDIO_QUIET": "0",
		}, true)
	stopStudio(cmd)
	if strings.Contains(stderr.String(), "PiPedal audio control helper not installed") {
		t.Fatalf("Studio failed to locate custom libexecdir helper via embedded ctlDir; stderr=%q", stderr.String())
	}
}

func testSequentialCLIOnlyBuild(t *testing.T, repoDir string) {
	work := t.TempDir()
	buildDir := filepath.Join(work, "build-cli")
	dest := filepath.Join(work, "cli-prefix")

	cfgArgs := []string{
		"-S", repoDir, "-B", buildDir,
		"-DCMAKE_BUILD_TYPE=Release", "-DBUILD_TESTING=OFF",
		"-DRESOMATCHA_BUILD_STUDIO=OFF",
		"-DRESOMATCHA_BUILD_CLI=ON",
		sdkArg(),
	}
	cfgArgs = append(cfgArgs, goArgs()...)
	if out, err := exec.Command(*cmakeBin, cfgArgs...).CombinedOutput(); err != nil {
		t.Fatalf("configure build-cli failed: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(*cmakeBin, "--build", buildDir, "-j2").CombinedOutput(); err != nil {
		t.Fatalf("build build-cli failed: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(*cmakeBin, "--install", buildDir, "--component", "CLI", "--prefix", dest).CombinedOutput(); err != nil {
		t.Fatalf("install build-cli failed: %v\n%s", err, string(out))
	}
	got := baseNames(collectRelativeFiles(t, dest))
	want := []string{"_resomatcha", "resomatcha", "resomatcha", "resomatcha-dsp", "resomatcha.fish"}
	if !slices.Equal(got, want) {
		t.Fatalf("CLI-only install files=%v want %v", got, want)
	}

	// Verify documented CLI commands against bundled synthetic examples with empty PATH.
	binDir := filepath.Join(dest, "bin")
	inspectCmd := exec.Command(filepath.Join(binDir, "resomatcha"), "library", "inspect",
		filepath.Join(repoDir, "examples/flat.gtprofile"))
	inspectCmd.Env = []string{"PATH="}
	if out, err := inspectCmd.CombinedOutput(); err != nil {
		t.Fatalf("resomatcha library inspect example failed: %v\n%s", err, string(out))
	}
	irOut := filepath.Join(work, "test.wav")
	irCmd := exec.Command(filepath.Join(binDir, "resomatcha"), "ir",
		filepath.Join(repoDir, "examples/flat.gtprofile"),
		filepath.Join(repoDir, "examples/synthetic-resonance.gtprofile"),
		"-o", irOut, "--algorithm", "enhanced", "--rate", "48000", "--gain-safety", "reject")
	irCmd.Env = []string{"PATH="}
	if out, err := irCmd.CombinedOutput(); err != nil {
		t.Fatalf("resomatcha ir example failed: %v\n%s", err, string(out))
	}
	if fi, err := os.Stat(irOut); err != nil || fi.Size() < 44 {
		t.Fatalf("expected valid WAV output at %s: %v", irOut, err)
	}
}

func testDocsCommandConsistency(t *testing.T, repoDir string) {
	buildEn, err := os.ReadFile(filepath.Join(repoDir, "docs/BUILD.md"))
	if err != nil {
		t.Fatal(err)
	}
	buildJa, err := os.ReadFile(filepath.Join(repoDir, "docs/BUILD.ja.md"))
	if err != nil {
		t.Fatal(err)
	}
	installEn, err := os.ReadFile(filepath.Join(repoDir, "docs/INSTALL.md"))
	if err != nil {
		t.Fatal(err)
	}
	installJa, err := os.ReadFile(filepath.Join(repoDir, "docs/INSTALL.ja.md"))
	if err != nil {
		t.Fatal(err)
	}
	requiredBuildTokens := []string{
		"RESOMATCHA_INSTALL_PIPEDAL_HELPER=OFF",
		"build-lv2",
		"build-lv2-sys",
		"build-cli",
		"build-studio",
		"build-service",
		`-DRESOMATCHA_LV2_DIR="$HOME/.lv2"`,
		`-DRESOMATCHA_LV2_DIR=lib/lv2`,
		"--component LV2",
		"--component CLI",
		"--component Studio",
		"--component PiPedal",
		"--host 127.0.0.1",
		`--library-dir "$HOME/ResoMatcha"`,
		"examples/flat.gtprofile",
		"examples/synthetic-resonance.gtprofile",
		"mktemp -d",
		"deploy/studio-service.sh install",
		"deploy/studio-service.sh enable-pipedal",
		"deploy/studio-service.sh disable-pipedal",
		"deploy/studio-service.sh uninstall",
		"deploy/studio-service.sh check",
		"deploy/uninstall.sh",
	}
	for _, tok := range requiredBuildTokens {
		if !bytes.Contains(buildEn, []byte(tok)) {
			t.Errorf("docs/BUILD.md missing required token %q", tok)
		}
		if !bytes.Contains(buildJa, []byte(tok)) {
			t.Errorf("docs/BUILD.ja.md missing required token %q", tok)
		}
	}
	for _, inlineBoilerplate := range []string{"/tmp/resomatcha-test.wav", "trap cleanup", "visudo -cf"} {
		if bytes.Contains(buildEn, []byte(inlineBoilerplate)) || bytes.Contains(buildJa, []byte(inlineBoilerplate)) {
			t.Errorf("BUILD docs must not embed %q directly (keep complex logic in deploy/ helpers)", inlineBoilerplate)
		}
	}

	serviceSh, err := os.ReadFile(filepath.Join(repoDir, "deploy/studio-service.sh"))
	if err != nil {
		t.Fatal(err)
	}
	uninstallSh, err := os.ReadFile(filepath.Join(repoDir, "deploy/uninstall.sh"))
	if err != nil {
		t.Fatal(err)
	}
	commonSh, err := os.ReadFile(filepath.Join(repoDir, "deploy/lib/common.sh"))
	if err != nil {
		t.Fatal(err)
	}
	studioConfSh, err := os.ReadFile(filepath.Join(repoDir, "deploy/lib/studio-conf.sh"))
	if err != nil {
		t.Fatal(err)
	}
	deployCombined := bytes.Join([][]byte{serviceSh, uninstallSh, commonSh, studioConfSh}, []byte("\n"))
	for _, tok := range []string{
		"deploy/studio.conf",
		"debian/resomatcha-studio.service",
		"debian/resomatcha-studio.tmpfiles",
		"debian/resomatcha-pipedal.10-pipedal.conf",
		"debian/resomatcha-pipedal.tmpfiles",
		"debian/pipedal.sudoers",
		"visudo -cf",
		"/usr/local/libexec/resomatcha/resomatcha-audio-ctl",
		"dpkg -S",
		"parse_studio_conf_var",
		"resolve_studio_state_file",
		"inspect_pending_recovery",
		"systemd_unit_active_state",
	} {
		if !bytes.Contains(deployCombined, []byte(tok)) {
			t.Errorf("deploy/ source helpers missing required safety token %q", tok)
		}
	}
	if bytes.Contains(buildEn, []byte("unmanaged manual sudoers")) {
		t.Errorf("docs/BUILD.md still contains typo 'unmanaged manual sudoers'")
	}
	requiredInstallTokens := []string{
		"arch=$(dpkg --print-architecture)",
		"resomatcha-v1.0.0-SHA256SUMS.txt",
		"resomatcha --version",
		"resomatcha completion",
		"systemctl is-active pipedald",
		"mkdir -p \"$HOME/ResoMatcha\"",
	}
	for _, tok := range requiredInstallTokens {
		if !bytes.Contains(installEn, []byte(tok)) {
			t.Errorf("docs/INSTALL.md missing required token %q", tok)
		}
		if !bytes.Contains(installJa, []byte(tok)) {
			t.Errorf("docs/INSTALL.ja.md missing required token %q", tok)
		}
	}

	publicDocs := []string{
		"README.md",
		"README.ja.md",
		"docs/INSTALL.md",
		"docs/INSTALL.ja.md",
		"docs/BUILD.md",
		"docs/BUILD.ja.md",
		"docs/QUALIFICATION.md",
		"docs/QUALIFICATION.ja.md",
		"studio/README.md",
		"studio/README.ja.md",
	}
	forbidden := []string{
		"resomatcha-setup",
		"resomatcha-ir",
		"resomatcha-capture",
		"resomatcha-quality",
		"resomatcha-library",
		"morphilum",
		"guitar-morph",
		"zvumorf",
		"cm4stack",
		"phase 5",
		"phase 4",
		"phase 3",
		"/opt/resomatcha",
		"piuser",
	}
	for _, rel := range publicDocs {
		raw, err := os.ReadFile(filepath.Join(repoDir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lower := strings.ToLower(string(raw))
		for _, bad := range forbidden {
			if strings.Contains(lower, bad) {
				t.Errorf("public doc %s contains forbidden term %q", rel, bad)
			}
		}
	}
}

func TestDeployHelpersBehavior(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	repoDir := filepath.Clean(*repoDirFlag)
	if !filepath.IsAbs(repoDir) {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		repoDir = filepath.Clean(filepath.Join(wd, "..", ".."))
	}
	uninstallScript := filepath.Join(repoDir, "deploy/uninstall.sh")
	commonLib := filepath.Join(repoDir, "deploy/lib/common.sh")
	if _, err := os.Stat(uninstallScript); err != nil {
		t.Fatalf("missing %s: %v", uninstallScript, err)
	}

	writeDummy := func(path string, mode os.FileMode, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}

	// 1. LV2 unknown files/subdirs preserved, empty bundle rmdir'd, --component LV2 never touches libexec.
	t.Run("lv2_preserves_unknown_files_and_does_not_touch_libexec", func(t *testing.T) {
		root := t.TempDir()
		prefix := filepath.Join(root, "pfx")
		lv2Dir := filepath.Join(root, "lv2")
		bundle := filepath.Join(lv2Dir, "ResoMatcha.lv2")
		libexec := filepath.Join(prefix, "libexec", "resomatcha")
		if err := os.MkdirAll(libexec, 0o755); err != nil {
			t.Fatal(err)
		}
		writeDummy(filepath.Join(bundle, "manifest.ttl"), 0o644, "manifest")
		writeDummy(filepath.Join(bundle, "plugin.ttl"), 0o644, "plugin")
		writeDummy(filepath.Join(bundle, "resomatcha.so"), 0o755, "so")
		customFile := filepath.Join(bundle, "user-notes.txt")
		customSub := filepath.Join(bundle, "custom-presets", "mine.ttl")
		writeDummy(customFile, 0o644, "keep me")
		writeDummy(customSub, 0o644, "keep subdir")

		// --dry-run must NOT delete anything and must NOT claim rmdir on non-empty bundle.
		dryCmd := exec.Command("bash", uninstallScript, "--prefix", prefix, "--lv2-dir", lv2Dir, "--component", "LV2", "--dry-run")
		dryOut, err := dryCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dry-run failed: %v\n%s", err, dryOut)
		}
		if bytes.Contains(dryOut, []byte("rmdir "+bundle)) {
			t.Fatalf("dry-run wrongly planned rmdir on non-empty LV2 bundle:\n%s", dryOut)
		}
		if _, err := os.Stat(filepath.Join(bundle, "resomatcha.so")); err != nil {
			t.Fatal("dry-run deleted resomatcha.so")
		}

		// Real LV2 uninstall removes ONLY known CMake files and preserves unknown files + libexec.
		rmCmd := exec.Command("bash", uninstallScript, "--prefix", prefix, "--lv2-dir", lv2Dir, "--component", "LV2")
		rmOut, err := rmCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("LV2 uninstall failed: %v\n%s", err, rmOut)
		}
		for _, gone := range []string{"manifest.ttl", "plugin.ttl", "resomatcha.so"} {
			if _, err := os.Stat(filepath.Join(bundle, gone)); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be removed", gone)
			}
		}
		if raw, err := os.ReadFile(customFile); err != nil || string(raw) != "keep me" {
			t.Fatalf("custom file inside LV2 bundle lost: %v %q", err, string(raw))
		}
		if raw, err := os.ReadFile(customSub); err != nil || string(raw) != "keep subdir" {
			t.Fatalf("custom subdir inside LV2 bundle lost: %v %q", err, string(raw))
		}
		if _, err := os.Stat(libexec); err != nil {
			t.Fatalf("LV2-only uninstall unexpectedly removed empty libexec dir: %v", err)
		}

		// Removing unknown entries and re-running uninstall cleans up empty bundle via rmdir.
		_ = os.Remove(customFile)
		_ = os.RemoveAll(filepath.Join(bundle, "custom-presets"))
		dry2 := exec.Command("bash", uninstallScript, "--prefix", prefix, "--lv2-dir", lv2Dir, "--component", "LV2", "--dry-run")
		dry2Out, err := dry2.CombinedOutput()
		if err != nil || !bytes.Contains(dry2Out, []byte("[dry-run] rmdir "+bundle)) {
			t.Fatalf("expected dry-run rmdir for empty bundle: err=%v out=%s", err, dry2Out)
		}
		rm2 := exec.Command("bash", uninstallScript, "--prefix", prefix, "--lv2-dir", lv2Dir, "--component", "LV2")
		if out2, err := rm2.CombinedOutput(); err != nil {
			t.Fatalf("empty bundle cleanup failed: %v\n%s", err, out2)
		}
		if _, err := os.Stat(bundle); !os.IsNotExist(err) {
			t.Fatalf("expected empty LV2 bundle directory to be removed")
		}
	})

	// 2. CLI/Studio dependency protection & independent prefixes.
	t.Run("cli_studio_dependency_guard_and_component_isolation", func(t *testing.T) {
		root := t.TempDir()
		pfxA := filepath.Join(root, "pfxA")
		pfxB := filepath.Join(root, "pfxB")

		writeDummy(filepath.Join(pfxA, "bin", "resomatcha"), 0o755, "cli")
		writeDummy(filepath.Join(pfxA, "libexec", "resomatcha", "resomatcha-dsp"), 0o755, "dsp")
		writeDummy(filepath.Join(pfxA, "bin", "resomatcha-studio"), 0o755, "studio")
		writeDummy(filepath.Join(pfxB, "bin", "resomatcha"), 0o755, "cli-b")
		writeDummy(filepath.Join(pfxB, "libexec", "resomatcha", "resomatcha-dsp"), 0o755, "dsp-b")

		// Removing CLI alone from pfxA while Studio exists in pfxA MUST be refused (real and --dry-run).
		for _, extra := range [][]string{{}, {"--dry-run"}} {
			args := append([]string{uninstallScript, "--prefix", pfxA, "--component", "CLI"}, extra...)
			cmd := exec.Command("bash", args...)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected CLI-only uninstall with Studio present to fail (args=%v):\n%s", args, out)
			}
			if !bytes.Contains(out, []byte("Studio")) || !bytes.Contains(out, []byte("CLI,Studio")) {
				t.Fatalf("expected Studio dependency guidance, got:\n%s", out)
			}
		}
		if _, err := os.Stat(filepath.Join(pfxA, "libexec", "resomatcha", "resomatcha-dsp")); err != nil {
			t.Fatal("blocked CLI uninstall still removed resomatcha-dsp")
		}

		// Removing CLI from independent prefix pfxB (no Studio in pfxB) MUST succeed without touching pfxA.
		if out, err := exec.Command("bash", uninstallScript, "--prefix", pfxB, "--component", "CLI").CombinedOutput(); err != nil {
			t.Fatalf("independent prefix CLI uninstall failed: %v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(pfxB, "bin", "resomatcha")); !os.IsNotExist(err) {
			t.Fatal("pfxB CLI not removed")
		}
		if _, err := os.Stat(filepath.Join(pfxA, "bin", "resomatcha")); err != nil {
			t.Fatal("pfxA CLI unexpectedly modified")
		}

		// Removing CLI,Studio together from pfxA MUST succeed and be idempotent on re-run.
		if out, err := exec.Command("bash", uninstallScript, "--prefix", pfxA, "--component", "CLI,Studio").CombinedOutput(); err != nil {
			t.Fatalf("CLI,Studio uninstall failed: %v\n%s", err, out)
		}
		if out, err := exec.Command("bash", uninstallScript, "--prefix", pfxA, "--component", "CLI,Studio").CombinedOutput(); err != nil {
			t.Fatalf("idempotent re-run failed: %v\n%s", err, out)
		}
		for _, gone := range []string{
			filepath.Join(pfxA, "bin", "resomatcha"),
			filepath.Join(pfxA, "libexec", "resomatcha", "resomatcha-dsp"),
			filepath.Join(pfxA, "bin", "resomatcha-studio"),
		} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be removed", gone)
			}
		}
	})

	// 3. Nested command substitution in get_studio_state_file MUST propagate parse_studio_conf_var failure
	//    even under default Bash (without inherit_errexit).
	t.Run("studio_conf_error_propagates_without_inherit_errexit", func(t *testing.T) {
		script := `
set -euo pipefail
shopt -u inherit_errexit 2>/dev/null || true
. "` + commonLib + `"
parse_studio_conf_var() {
  echo "mock: invalid syntax in /etc/resomatcha/studio.conf:1" >&2
  return 1
}
if out=$(get_studio_state_file); then
  echo "UNEXPECTED_FALLBACK:$out"
  exit 0
fi
echo "PROPAGATED_ERROR_OK"
`
		out, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("test harness failed: %v\n%s", err, out)
		}
		if bytes.Contains(out, []byte("UNEXPECTED_FALLBACK")) || !bytes.Contains(out, []byte("PROPAGATED_ERROR_OK")) {
			t.Fatalf("get_studio_state_file swallowed parse error:\n%s", out)
		}
	})

	// 4. Shared resolve_studio_state_file resolves relative paths against WorkingDirectory
	//    and rejects non-directory config parent paths (regular file, symlink, whitespace-only).
	t.Run("resolve_studio_state_file_relative_and_parent_dir_checks", func(t *testing.T) {
		root := t.TempDir()
		confSrc, err := os.ReadFile(filepath.Join(repoDir, "deploy/lib/studio-conf.sh"))
		if err != nil {
			t.Fatal(err)
		}
		confDir := filepath.Join(root, "etc_resomatcha")
		if err := os.MkdirAll(confDir, 0o755); err != nil {
			t.Fatal(err)
		}
		confPath := filepath.Join(confDir, "studio.conf")
		if err := os.WriteFile(confPath, []byte("RESOMATCHA_STATE_FILE=\"sub dir/paused.json\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		patched := strings.Replace(string(confSrc), `conf="/etc/resomatcha/studio.conf"`, `conf="`+confPath+`"`, 1)
		harness := filepath.Join(root, "run.sh")
		if err := os.WriteFile(harness, []byte("set -eu\n"+patched+"\nresolve_studio_state_file test-pkg\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", harness)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("relative state file resolution failed: %v\n%s", err, out)
		}
		if got := strings.TrimSpace(string(out)); got != "/var/lib/resomatcha-studio/sub dir/paused.json" {
			t.Fatalf("got %q, want /var/lib/resomatcha-studio/sub dir/paused.json", got)
		}

		// Regular file in place of /etc/resomatcha MUST fail (not be treated as missing config).
		fileAsDir := filepath.Join(root, "file_as_dir")
		if err := os.WriteFile(fileAsDir, []byte("not a dir\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		patchedBad := strings.Replace(string(confSrc), `conf="/etc/resomatcha/studio.conf"`, `conf="`+filepath.Join(fileAsDir, "studio.conf")+`"`, 1)
		harnessBad := filepath.Join(root, "run_bad.sh")
		if err := os.WriteFile(harnessBad, []byte("set -eu\n"+patchedBad+"\nresolve_studio_state_file test-pkg\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if outBad, errBad := exec.Command("/bin/sh", harnessBad).CombinedOutput(); errBad == nil {
			t.Fatalf("expected non-directory config parent to fail, got success: %s", outBad)
		}
	})

	// 5. Full-content SHA-256 stamp validation and stat fault injection (never treats stat failure as uid 0 / mode 0).
	t.Run("stamp_full_content_validation_and_stat_fault_injection", func(t *testing.T) {
		root := t.TempDir()
		serviceSrc, err := os.ReadFile(filepath.Join(repoDir, "deploy/studio-service.sh"))
		if err != nil {
			t.Fatal(err)
		}
		// Strip trailing main case dispatch so we can source functions directly in a controlled test harness.
		idx := bytes.Index(serviceSrc, []byte("\ncase \"${1:-}\" in\n"))
		if idx < 0 {
			t.Fatal("cannot locate case dispatch in deploy/studio-service.sh")
		}
		libCopy := filepath.Join(root, "service_funcs.sh")
		patchedSvc := strings.Replace(
			string(serviceSrc[:idx]),
			`ROOT=$(cd "$(dirname "$0")/.." && pwd)`,
			`ROOT="`+repoDir+`"`,
			1,
		)
		if err := os.WriteFile(libCopy, []byte(patchedSvc+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		validHex := strings.Repeat("a1b2c3d4", 8) // 64 lowercase hex chars
		stampDir := filepath.Join(root, "stamps")
		if err := os.MkdirAll(stampDir, 0o700); err != nil {
			t.Fatal(err)
		}

		// Mock GNU stat that reports root:root 0600 + actual file byte size unless FAKE_STAT_MODE overrides it.
		mockBin := filepath.Join(root, "mockbin")
		if err := os.MkdirAll(mockBin, 0o755); err != nil {
			t.Fatal(err)
		}
		mockStat := `#!/bin/bash
set -euo pipefail
target="${@: -1}"
if [[ "${FAKE_STAT_FAIL_TARGET:-}" == "$target" ]]; then
  exit 1
fi
if [[ -n "${FAKE_STAT_RAW+x}" && "${FAKE_STAT_RAW_TARGET:-}" == "$target" ]]; then
  printf '%s' "$FAKE_STAT_RAW"
  exit 0
fi
if [[ -d "$target" ]]; then
  printf '0 0 700 0\n'
else
  sz=$(wc -c < "$target" | tr -d ' ')
  printf '0 0 600 %s\n' "$sz"
fi
`
		if err := os.WriteFile(filepath.Join(mockBin, "stat"), []byte(mockStat), 0o755); err != nil {
			t.Fatal(err)
		}

		runValidate := func(stampPath string, extraEnv ...string) (string, error) {
			cmd := exec.Command("bash", "-c", `
set -euo pipefail
. "`+libCopy+`"
STAMP_DIR="`+stampDir+`"
rc=0
validate_stamp_file "`+stampPath+`" "test" || rc=$?
printf 'STATE=%s SHA=%s RC=%d\n' "$STAMP_STATE" "$STAMP_SHA" "$rc"
`)
			cmd.Env = append(os.Environ(), "PATH="+mockBin+":"+os.Getenv("PATH"))
			cmd.Env = append(cmd.Env, extraEnv...)
			out, err := cmd.CombinedOutput()
			return string(out), err
		}

		// Valid stamps: 64 hex + LF, and 64 hex without LF.
		for _, tc := range []struct {
			name string
			raw  []byte
		}{
			{"valid_with_lf", []byte(validHex + "\n")},
			{"valid_no_lf", []byte(validHex)},
		} {
			p := filepath.Join(stampDir, tc.name+".sha256")
			if err := os.WriteFile(p, tc.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := runValidate(p)
			if err != nil || !strings.Contains(out, "STATE=valid SHA="+validHex+" RC=0") {
				t.Fatalf("%s failed: err=%v out=%q", tc.name, err, out)
			}
		}

		// Invalid stamps: EVERY malformed case MUST be rejected (STATE=invalid, RC=1).
		badStamps := []struct {
			name string
			raw  []byte
		}{
			{"short_63", []byte(validHex[:63] + "\n")},
			{"long_65", []byte(validHex + "a\n")},
			{"uppercase", []byte(strings.ToUpper(validHex) + "\n")},
			{"non_hex", []byte(validHex[:63] + "g\n")},
			{"leading_space", []byte(" " + validHex + "\n")},
			{"trailing_space", []byte(validHex + " \n")},
			{"extra_token", []byte(validHex + " extra\n")},
			{"extra_newline", []byte(validHex + "\n\n")},
			{"second_line_no_lf", []byte(validHex + "\nextra")},
			{"nul_byte", append([]byte(validHex), 0x00)},
			{"crlf", []byte(validHex + "\r\n")},
			{"empty", []byte("")},
		}
		for _, tc := range badStamps {
			p := filepath.Join(stampDir, tc.name+".sha256")
			if err := os.WriteFile(p, tc.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := runValidate(p)
			if err != nil || !strings.Contains(out, "STATE=invalid SHA= RC=1") {
				t.Fatalf("expected invalid stamp for %s, got err=%v out=%q", tc.name, err, out)
			}
		}

		// Unreadable stamp (non-root) must fail cleanly.
		if os.Geteuid() != 0 {
			unr := filepath.Join(stampDir, "unreadable.sha256")
			if err := os.WriteFile(unr, []byte(validHex+"\n"), 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(unr, 0o600) })
			out, err := runValidate(unr)
			if err != nil || !strings.Contains(out, "STATE=invalid SHA= RC=1") {
				t.Fatalf("expected unreadable stamp to be invalid, got err=%v out=%q", err, out)
			}
		}

		// Stat fault injection on STAMP_DIR, on stamp file, and malformed stat output MUST return invalid!
		goodStamp := filepath.Join(stampDir, "valid_with_lf.sha256")
		for _, tc := range []struct {
			name string
			env  []string
		}{
			{"stat_fail_dir", []string{"FAKE_STAT_FAIL_TARGET=" + stampDir}},
			{"stat_fail_stamp", []string{"FAKE_STAT_FAIL_TARGET=" + goodStamp}},
			{"stat_empty_output", []string{"FAKE_STAT_RAW_TARGET=" + goodStamp, "FAKE_STAT_RAW="}},
			{"stat_bad_uid", []string{"FAKE_STAT_RAW_TARGET=" + goodStamp, "FAKE_STAT_RAW=root 0 600 65"}},
			{"stat_bad_mode", []string{"FAKE_STAT_RAW_TARGET=" + goodStamp, "FAKE_STAT_RAW=0 0 999 65"}},
			{"stat_extra_field", []string{"FAKE_STAT_RAW_TARGET=" + goodStamp, "FAKE_STAT_RAW=0 0 600 65 extra"}},
		} {
			out, err := runValidate(goodStamp, tc.env...)
			if err != nil || !strings.Contains(out, "STATE=invalid SHA= RC=1") {
				t.Fatalf("stat fault %s was not rejected: err=%v out=%q", tc.name, err, out)
			}
		}

		// Stat failure on target dest inside remove_managed_file MUST preserve target and set STAT_CHECK_FAILED=1.
		targetFile := filepath.Join(root, "target.conf")
		if err := os.WriteFile(targetFile, []byte("keep-me\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rmCmd := exec.Command("bash", "-c", `
set -euo pipefail
. "`+libCopy+`"
STAMP_DIR="`+stampDir+`"
STAT_CHECK_FAILED=0
PRESERVED_FILES=()
remove_managed_file "`+targetFile+`" "`+goodStamp+`" "`+validHex+`" "test file" 0
printf 'STAT_FAIL=%d PRESERVED=%d\n' "$STAT_CHECK_FAILED" "${#PRESERVED_FILES[@]}"
`)
		rmCmd.Env = append(os.Environ(), "PATH="+mockBin+":"+os.Getenv("PATH"), "FAKE_STAT_FAIL_TARGET="+targetFile)
		rmOut, rmErr := rmCmd.CombinedOutput()
		if rmErr != nil || !strings.Contains(string(rmOut), "STAT_FAIL=1 PRESERVED=1") {
			t.Fatalf("remove_managed_file did not fail-safe on dest stat error: err=%v out=%q", rmErr, string(rmOut))
		}
		if raw, err := os.ReadFile(targetFile); err != nil || string(raw) != "keep-me\n" {
			t.Fatalf("targetFile was modified/deleted on stat failure: err=%v raw=%q", err, string(raw))
		}
	})

	// 6. Verify BUILD.md subshell verification pattern preserves non-zero exit codes AND cleans up tmpdir.
	t.Run("build_doc_cli_verify_subshell_preserves_exit_code", func(t *testing.T) {
		markerFile := filepath.Join(t.TempDir(), "tmpdir_path.txt")
		// Failure case: exit 42 MUST be preserved and tmpdir MUST be cleaned up!
		failCmd := exec.Command("sh", "-c", `
(
  set -e
  tmpdir=$(mktemp -d)
  trap 'rm -rf "$tmpdir"' EXIT
  printf '%s' "$tmpdir" > "`+markerFile+`"
  exit 42
)
`)
		err := failCmd.Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 42 {
			t.Fatalf("expected subshell exit code 42, got %v", err)
		}
		tdPath, rerr := os.ReadFile(markerFile)
		if rerr != nil || len(tdPath) == 0 {
			t.Fatalf("failed to read tmpdir path: %v", rerr)
		}
		if _, serr := os.Stat(string(tdPath)); !os.IsNotExist(serr) {
			t.Fatalf("tmpdir %s was NOT cleaned up on subshell failure", string(tdPath))
		}
	})
}
