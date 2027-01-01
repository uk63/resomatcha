package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/library"
)

func newTestRunner(dspDir string, captured *[]string) runner {
	return runner{
		dspDir: dspDir,
		execDSP: func(bin string, args []string) error {
			if captured != nil {
				*captured = append([]string{bin}, args...)
			}
			return nil
		},
	}
}

func fakeDSPDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, dsp.BinaryName), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func invokeLib(t *testing.T, code int, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	got := defaultRunner().run(append([]string{"library"}, args...), &out, &stderr)
	if got != code || (code == 0 && stderr.Len() != 0) || (code != 0 && (out.Len() != 0 || stderr.Len() == 0)) {
		t.Fatalf("library %q returned %d, stdout=%q stderr=%q", args, got, out.String(), stderr.String())
	}
	return out.String()
}

func invokeRoot(t *testing.T, r runner, code int, args ...string) (string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	got := r.run(args, &out, &stderr)
	if got != code {
		t.Fatalf("%q returned %d (want %d), stdout=%q stderr=%q", args, got, code, out.String(), stderr.String())
	}
	if code == 0 && stderr.Len() != 0 {
		t.Fatalf("%q succeeded with non-empty stderr=%q", args, stderr.String())
	}
	if code != 0 && (out.Len() != 0 || stderr.Len() == 0) {
		t.Fatalf("%q failed with stdout=%q stderr=%q", args, out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func TestTopLevelAndSubcommandHelpVersion(t *testing.T) {
	r := newTestRunner("", nil)
	invokeRoot(t, r, 2)
	invokeRoot(t, r, 2, "unknown-cmd")
	out, _ := invokeRoot(t, r, 0, "--version")
	if strings.TrimSpace(out) != "resomatcha "+library.Version {
		t.Fatalf("unexpected --version: %q", out)
	}

	root := RootSpec()
	for _, flag := range []string{"-h", "--help"} {
		out, _ := invokeRoot(t, r, 0, flag)
		if !strings.Contains(out, "usage: resomatcha") {
			t.Fatalf("root %s missing usage: %q", flag, out)
		}
	}
	for _, cmd := range root.Subcommands {
		for _, flag := range []string{"-h", "--help"} {
			out, _ := invokeRoot(t, r, 0, cmd.Name, flag)
			if !strings.Contains(out, "usage: resomatcha "+cmd.Name) {
				t.Fatalf("%s %s missing usage: %q", cmd.Name, flag, out)
			}
		}
		if len(cmd.Subcommands) > 0 {
			invokeRoot(t, r, 2, cmd.Name)
			invokeRoot(t, r, 2, cmd.Name, "bogus-sub")
			for _, sub := range cmd.Subcommands {
				for _, flag := range []string{"-h", "--help"} {
					out, _ := invokeRoot(t, r, 0, cmd.Name, sub.Name, flag)
					if !strings.Contains(out, "usage: resomatcha "+cmd.Name+" "+sub.Name) {
						t.Fatalf("%s %s %s missing usage: %q", cmd.Name, sub.Name, flag, out)
					}
				}
			}
		}
	}
}

func TestIRArgumentParsingAndDispatch(t *testing.T) {
	dspDir := fakeDSPDir(t)
	var got []string
	r := newTestRunner(dspDir, &got)

	// Options after positionals, negative floor, = and space forms.
	invokeRoot(t, r, 0,
		"ir", "src.gtprofile", "tgt.gtprofile",
		"--output", "out.wav",
		"--algorithm=regularized",
		"--rate", "48000",
		"--weight", "75",
		"--profile-gain",
		"--confidence",
		"--equal-positions",
		"--regularization-floor", "-35",
		"--gain-safety=trim",
		"--max-correction", "18",
	)
	want := []string{
		filepath.Join(dspDir, dsp.BinaryName),
		"ir", "src.gtprofile", "tgt.gtprofile", "out.wav",
		"regularized", "48000", "1", "0.75", "1", "1", "-35", "trim", "18",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ir dispatch got %v want %v", got, want)
	}

	// Leading-hyphen filenames via --, short -o, spaces & Japanese.
	got = nil
	invokeRoot(t, r, 0, "ir", "-o", "出力 音色.wav", "--", "-source.gtprofile", "-target.gtprofile")
	wantDash := []string{
		filepath.Join(dspDir, dsp.BinaryName),
		"ir", "-source.gtprofile", "-target.gtprofile", "出力 音色.wav",
		"enhanced", "48000", "0", "1", "0", "0", "-40", "reject", "12",
	}
	if !slices.Equal(got, wantDash) {
		t.Fatalf("ir -- dispatch got %v want %v", got, wantDash)
	}

	// Errors: missing -o, bad algorithm, bad weight, missing value before another option, bool with =
	invokeRoot(t, r, 2, "ir", "s", "t")
	invokeRoot(t, r, 2, "ir", "s", "t", "-o", "--algorithm", "enhanced")
	invokeRoot(t, r, 2, "ir", "s", "t", "-o", "o.wav", "--profile-gain=1")
	invokeRoot(t, r, 1, "ir", "s", "t", "-o", "o.wav", "--algorithm", "unknown")
	invokeRoot(t, r, 1, "ir", "s", "t", "-o", "o.wav", "--weight", "105")
	invokeRoot(t, r, 1, "ir", "s", "t", "-o", "o.wav", "--algorithm", "reference", "--rate", "44100")
}

func TestCaptureAndQualityDispatch(t *testing.T) {
	dspDir := fakeDSPDir(t)
	var got []string
	r := newTestRunner(dspDir, &got)

	// Named instrument & pickup slugs
	invokeRoot(t, r, 0,
		"capture", "classic", "in.wav",
		"-o", "out.gtprofile",
		"--instrument", "bass-4-drop-c-sharp",
		"--pickup", "neck-middle",
		"--noise", "24",
		"--channel", "5",
	)
	want := []string{
		filepath.Join(dspDir, dsp.BinaryName),
		"capture", "classic", "out.gtprofile",
		"--instrument", "11", "--pickup", "4", "--noise", "24", "--channel", "5", "--", "in.wav",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("capture classic got %v want %v", got, want)
	}

	// Check-note with named instrument and --
	got = nil
	invokeRoot(t, r, 0,
		"capture", "check-note", "--instrument=guitar-6-drop-c-sharp", "--position", "1", "--", "-take.wav",
	)
	wantCN := []string{
		filepath.Join(dspDir, dsp.BinaryName),
		"capture", "check-note", "--instrument", "10", "--position", "1", "--noise", "0", "--", "-take.wav",
	}
	if !slices.Equal(got, wantCN) {
		t.Fatalf("capture check-note got %v want %v", got, wantCN)
	}

	// Quality
	got = nil
	invokeRoot(t, r, 0, "quality", "positional.gtprofile")
	wantQ := []string{filepath.Join(dspDir, dsp.BinaryName), "quality", "positional.gtprofile"}
	if !slices.Equal(got, wantQ) {
		t.Fatalf("quality got %v want %v", got, wantQ)
	}

	// Reject invalid instrument, invalid channel 0, reference on non-guitar-6
	invokeRoot(t, r, 1, "capture", "classic", "in.wav", "-o", "o", "--instrument", "guitar-99")
	invokeRoot(t, r, 1, "capture", "classic", "in.wav", "-o", "o", "--channel", "0")
	invokeRoot(t, r, 1, "capture", "classic", "in.wav", "-o", "o", "--reference", "--instrument", "guitar-6-drop-d")
}

func TestLibraryArgumentsAndFiles(t *testing.T) {
	invokeLib(t, 2, "add", "a", "b", "--role", "Target")
	invokeLib(t, 2, "add", "a", "b", "--name=x", "--role=Other")
	invokeLib(t, 2, "annotate", "a", "b", "--method=enhanced", "--instrument=0", "--pickup=0", "--rate=48000", "--noise=0")
	invokeLib(t, 2, "inspect", "a", "b")

	t.Chdir(t.TempDir())
	const good = "GTP1 83 1 1\n1\n2\n3\n4\n"
	writeTestFile(t, "-日本 語", good)
	invokeLib(t, 0, "inspect", "--", "-日本 語")
	writeTestFile(t, "input", good)
	invokeLib(t, 0, "convert", "input", "input")
	// Annotate supports both numeric IDs and human-readable instrument/pickup names.
	invokeLib(t, 0, "annotate", "input", "annotated.gtprofile",
		"--method=reference", "--instrument=guitar-6", "--pickup=bridge",
		"--rate=48000", "--noise=0", "--confirm-capture-settings")
	if b, err := os.ReadFile("annotated.gtprofile"); err != nil || !strings.HasPrefix(string(b), "GTM1 2 0 3 48000 0\n") {
		t.Fatalf("unexpected annotated output: %q (%v)", string(b), err)
	}
	writeTestFile(t, "gtp2", "GTP2 65 1 .1 3\n1 3 0\n2 2 0\n3 1 0\n4 1 0\n")
	invokeLib(t, 0, "annotate", "gtp2", "annotated-drop-cs.gtprofile",
		"--method=enhanced", "--instrument=guitar-6-drop-c-sharp", "--pickup=neck-middle",
		"--rate=44100", "--noise=18", "--confirm-capture-settings")
	if b, err := os.ReadFile("annotated-drop-cs.gtprofile"); err != nil || !strings.HasPrefix(string(b), "GTM1 1 10 4 44100 18\n") {
		t.Fatalf("unexpected drop-c-sharp annotated output: %q (%v)", string(b), err)
	}

	writeTestFile(t, "existing", "keep")
	invokeLib(t, 2, "convert", "input", "existing")
	if b, err := os.ReadFile("existing"); err != nil || string(b) != "keep" {
		t.Fatal("overwritten")
	}
	for _, bad := range []string{"", "GTP4 36", good + "-1", good + "NaN", good + "Infinity", "GTP2 83 1 1 99999999999999999999999 " + strings.Repeat("1 1 0 ", 4)} {
		writeTestFile(t, "bad", bad)
		invokeLib(t, 2, "inspect", "bad")
	}
	if err := os.Symlink("input", "link"); err != nil {
		t.Fatal(err)
	}
	invokeLib(t, 2, "inspect", "link")
	invokeLib(t, 2, "convert", "input", "link")
	invokeLib(t, 2, "convert", "input", "existing/child")
	if os.Geteuid() != 0 {
		if err := os.Mkdir("locked", 0500); err != nil {
			t.Fatal(err)
		}
		invokeLib(t, 2, "convert", "input", "locked/output")
	}
	if matches, _ := filepath.Glob(".resomatcha-*"); len(matches) > 0 {
		t.Fatal(matches)
	}
}

func writeTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryRestoreRollbackAndBackupInterop(t *testing.T) {
	t.Chdir(t.TempDir())
	f, err := os.Create("bad.zip")
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, name := range []string{"Source/ok.txt", "Target/" + strings.Repeat("a", 256) + ".txt"} {
		w, err := z.Create("ResoMatcha Library/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fmt.Fprint(w, "GTP1 83 1 1 1 2 3 4"); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	invokeLib(t, 2, "unpack", "bad.zip", "new")
	if _, err = os.Lstat("new"); !os.IsNotExist(err) {
		t.Fatal("partial restore")
	}

	dir := t.TempDir()
	root := filepath.Join(dir, "studio")
	service := library.NewService(dir, root, dir, nil)
	if _, err := service.EnsureLibraryDir(); err != nil {
		t.Fatal(err)
	}
	const name = "音 色.gtprofile"
	const raw = "GTP1 83.0 1 .1\r\n1 2 3 4\r\n"
	writeTestFile(t, filepath.Join(root, name), raw)
	b, _, err := service.PackLibrary()
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "backup.zip")
	writeTestFile(t, archive, string(b))
	dest := filepath.Join(dir, "cli")
	invokeLib(t, 0, "unpack", archive, dest)
	archive = filepath.Join(dir, "cli.zip")
	invokeLib(t, 0, "pack", dest, archive)
	b, err = os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.UnpackLibrary(bytes.NewReader(b), int64(len(b)), "restored"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.UnpackLibrary(bytes.NewReader(b), int64(len(b)), "../escape"); err == nil {
		t.Fatal("escaped Studio root")
	}
	if data, err := os.ReadFile(filepath.Join(root, "restored", name)); err != nil || string(data) != raw {
		t.Fatal(err)
	}
}

func TestLibraryDescriptorsAndCatalogFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	writeTestFile(t, "bad.zip", "not a zip")
	writeTestFile(t, "input", "GTP1 83 1 1 1 2 3 4")
	if files, err := os.ReadDir("/dev/fd"); err == nil {
		before := len(files)
		for range 64 {
			invokeLib(t, 0, "inspect", "input")
			invokeLib(t, 2, "unpack", "bad.zip", "new")
		}
		if after, err := os.ReadDir("/dev/fd"); err == nil && len(after) > before+2 {
			t.Fatalf("descriptor count %d -> %d", before, len(after))
		}
	}

	add := func(code int, dir string) string {
		return strings.TrimSpace(invokeLib(t, code, "add", "input", dir, "--role=Source", "--name=My Guitar"))
	}
	original := add(0, "original")
	catalogs, err := filepath.Glob("original/catalog-*.json")
	if err != nil || len(catalogs) != 1 {
		t.Fatal(catalogs, err)
	}
	writeTestFile(t, catalogs[0], "keep")
	add(2, "original")
	if _, err := os.Stat(original); err != nil {
		t.Fatal("removed pre-existing profile")
	}
	if err := os.Mkdir("new", 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join("new", filepath.Base(catalogs[0])), "keep")
	add(2, "new")
	if names, err := os.ReadDir("new/Source"); err != nil || len(names) != 0 {
		t.Fatalf("partial save: %v %v", names, err)
	}
}
