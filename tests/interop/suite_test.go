//go:build interop

// Package interop exercises built tools without importing production code.
// CTest supplies absolute paths so an installed copy cannot shadow a test binary.
package interop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var (
	suite  = flag.String("case", "all", "CTest case")
	cliBin = flag.String("cli", "", "unified resomatcha CLI")
	dspBin = flag.String("dsp", "", "internal resomatcha-dsp CLI")
	xt     = flag.String("xt", "", "roundtrip host")
	mix    = flag.String("mix", "", "reference mix host")
	flat   = flag.String("flat", "", "flat fixture")
)

func TestInterop(t *testing.T) {
	cases := map[string]func(*testing.T){
		"library_cli_compat": compatibility, "library_integrity": integrity,
		"library_interop": libraryInterop, "capture_metadata": metadata,
		"gtp3_interop": gtp3, "gtp4_interop": gtp4, "short_band_interop": shortBand,
		"statistics_interop": statistics, "missing_bins_interop": missingBins,
		"xt_roundtrip":     func(t *testing.T) { corpus(t, *xt) },
		"reference_xt_mix": func(t *testing.T) { corpus(t, *mix) },
	}
	if *suite != "all" && cases[*suite] == nil {
		t.Fatalf("unknown case %q", *suite)
	}
	for name, test := range cases {
		if *suite != "all" && *suite != name {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("RESOMATCHA_SHARED_LIBRARY_DIR", "")
			test(t)
		})
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %.300v, want %.300v", got, want)
	}
}

func write(t *testing.T, name, raw string) string {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(name), 0755))
	check(t, os.WriteFile(name, []byte(raw), 0600))
	return name
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	check(t, err)
	return string(b)
}

func absent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatalf("expected no output at %s: %v", name, err)
	}
}

func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

func command(t *testing.T, bin string, code int, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code ||
		(bin == *cliBin && ((code == 0 && stderr.Len() != 0) || (code != 0 && (len(stdout) != 0 || stderr.Len() == 0)))) {
		t.Fatalf("%s %q: expected status %d, got %v; stderr %.500s", bin, args, code, err, stderr.String())
	}
	return string(stdout)
}

func cli(t *testing.T, args ...string) string {
	t.Helper()
	return command(t, *cliBin, 0, append([]string{"library"}, args...)...)
}

func reject(t *testing.T, args ...string) {
	t.Helper()
	command(t, *cliBin, 2, append([]string{"library"}, args...)...)
	absent(t, "failed")
}

func render(t *testing.T, ok bool, a, b string, opts ...string) string {
	t.Helper()
	args := append([]string{"ir", a, b, "out.wav"}, opts...)
	if !ok {
		cmd := exec.Command(*dspBin, args...)
		if err := cmd.Run(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() < 1 {
			t.Fatalf("expected clean IR rejection: %v %v", args, err)
		}
		absent(t, "out.wav")
		return ""
	}
	command(t, *dspBin, 0, args...)
	data := read(t, "out.wav")
	if len(data) < 44 || !strings.HasPrefix(data, "RIFF") {
		t.Fatal("missing WAV")
	}
	check(t, os.Remove("out.wav"))
	return data
}

func inspectJSON(t *testing.T, path string) string {
	t.Helper()
	before, err := os.Stat(path)
	check(t, err)
	raw := read(t, path)
	data := cli(t, "inspect", path)
	after, err := os.Stat(path)
	check(t, err)
	equal(t, after.ModTime(), before.ModTime())
	equal(t, read(t, path), raw)
	return data
}

func inspect(t *testing.T, path string) map[string]any {
	t.Helper()
	var info map[string]any
	check(t, json.Unmarshal([]byte(inspectJSON(t, path)), &info))
	for _, key := range []string{"hits", "m2", "_slots"} {
		if _, ok := info[key]; ok {
			t.Fatalf("unexpected %s", key)
		}
	}
	return info
}

// Each of the six open strings contributes six frets.
func midi(i int) int { return [...]int{40, 45, 50, 55, 59, 64}[i/6] + i%6 }

func positions(bins, stride int, value string, rich bool) string {
	var b strings.Builder
	header, row, extra := "GTP3", value+"\n", ""
	if rich {
		header, row, extra = "GTP4", value+" 1 0\n", " 1"
	}
	fmt.Fprintln(&b, header, 36)
	for i := range 36 {
		n := bins + i*stride
		fmt.Fprintf(&b, "NOTE %d %d .125 %d%s\n", i+1, midi(i), n, extra)
		b.WriteString(strings.Repeat(row, n))
	}
	return b.String()
}

func number(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	check(t, err)
	return v
}
