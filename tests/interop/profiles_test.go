//go:build interop

package interop

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/uk63/resomatcha/internal/library"
)

// Build variable-bandwidth measurements directly from the documented layout.
func variable(delta int, changingVolume bool) string {
	var b strings.Builder
	b.WriteString("GTP3 36\n")
	for i := range 36 {
		n := 9918 + i + delta
		v := .125
		if changingVolume {
			v = .1 + float64(float64(i)*.01)
		}
		fmt.Fprintf(&b, "NOTE %d %d %.17g %d\n", i+1, midi(i), v, n)
		b.WriteString(strings.Repeat(strconv.Itoa(i+1+delta)+"\n", n))
	}
	return b.String()
}

func canonical(t *testing.T, source string) string {
	t.Helper()
	dest := source + ".converted"
	cli(t, "convert", source, dest)
	cli(t, "convert", dest, dest+".again")
	equal(t, read(t, dest), read(t, dest+".again"))
	return read(t, dest)
}

func addAndPack(t *testing.T, src, canonical string) {
	t.Helper()
	path := strings.TrimSpace(cli(t, "add", src, "lib", "--role", "Source", "--name", "Test"))
	equal(t, read(t, path), canonical)
	rel, err := filepath.Rel(absolute(t, "lib"), path)
	check(t, err)
	pack(t, "lib", "pack.zip", map[string]string{rel: canonical})
}

func exports(t *testing.T, src string) []string {
	t.Helper()
	for _, format := range []string{"gtp1", "gtp2"} {
		cli(t, "export-"+format, src, format)
		equal(t, inspect(t, format)["format"], any(strings.ToUpper(format)))
	}
	return strings.Split(strings.TrimSpace(read(t, "gtp2")), "\n")[1:]
}

func identicalIR(t *testing.T, a, b string, options ...string) {
	t.Helper()
	equal(t, render(t, true, a, *flat, options...), render(t, true, b, *flat, options...))
}

func invalidPairs(t *testing.T, source string, mutations [][2]string) {
	t.Helper()
	raw := read(t, source)
	bad := []string{raw[:len(raw)-20], raw + "1\n"}
	for _, m := range mutations {
		data := strings.Replace(raw, m[0], m[1], 1)
		if data == raw {
			t.Fatal("ineffective mutation", m)
		}
		bad = append(bad, data)
	}
	for i, s := range bad {
		path := write(t, fmt.Sprintf("bad-%d", i), s)
		reject(t, "inspect", path)
		render(t, false, path, source, "enhanced", "48000", "0")
	}
}

func gtp3(t *testing.T) {
	raw := variable(0, true)
	a := write(t, "a.gtprofile", raw)
	equal(t, canonical(t, a), raw)
	info := inspect(t, a)
	equal(t, info["positions"], any(36.0))
	equal(t, info["observations"], any(36.0))
	invalidPairs(t, a, [][2]string{{"NOTE 2 41 ", "NOTE 1 41 "}, {"NOTE 1 40 ", "NOTE 1 41 "}, {"\n1\n", "\n-1\n"}, {"\n1\n", "\nnan\n"}, {"\n1\n1\n", "\n1-1\n"}})
	rows := exports(t, a)
	equal(t, len(rows), 9953)
	// The remaining amplitudes at each bin are the consecutive integers
	// 37-n through 36. Their unnormalised variance is n(n²-1)/12.
	for i, row := range rows {
		n := min(36, len(rows)-i)
		equal(t, row, fmt.Sprintf("%g %d %g", float64(73-n)/2, n, float64(n*(n*n-1))/12))
	}
	addAndPack(t, a, raw)
	identicalIR(t, a, "gtp2", "enhanced", "48000", "0", "1", "1")
	reject(t, "merge", "failed", a, write(t, "other", variable(2, false)))
}

func gtp4(t *testing.T) {
	a := write(t, "a", variable(0, false))
	b := write(t, "b", variable(2, false))
	cli(t, "merge-positions", "rich", a, b)
	info := inspect(t, "rich")
	equal(t, info["format"], any("GTP4"))
	equal(t, info["observations"], any(72.0))
	equal(t, info["positions"], any(36.0))
	raw := read(t, "rich")
	// Independently construct every slot. Two samples x and x+2 have
	// mean x+1 and M2=2, with only the second sample at the last two bins.
	var want strings.Builder
	want.WriteString("GTP4 36\n")
	for i := range 36 {
		fmt.Fprintf(&want, "NOTE %d %d 0.125 %d 2\n", i+1, midi(i), 9920+i)
		want.WriteString(strings.Repeat(fmt.Sprintf("%d 2 2\n", i+2), 9918+i))
		fmt.Fprintf(&want, "%d 1 0\n%d 1 0\n", i+3, i+3)
	}
	equal(t, raw, want.String())
	equal(t, canonical(t, "rich"), raw)
	reject(t, "merge-positions", "failed", a, write(t, "duplicate", read(t, a)))
	cli(t, "merge-positions", "next", "rich", write(t, "c", variable(4, false)))
	equal(t, inspect(t, "next")["observations"], any(108.0))
	exports(t, "rich")
	addAndPack(t, "rich", raw)
	identicalIR(t, "rich", "gtp2", "enhanced", "48000", "0", "1", "1")
	invalidPairs(t, "rich", [][2]string{{"NOTE 1 40 ", "NOTE 1 41 "}, {"\n2 2 2\n", "\n2 3 2\n"}, {"\n2 2 2\n", "\n2 1 2\n"}})
}

func shortBand(t *testing.T) {
	raw := positions(918, 20, "1", false)
	a := write(t, "a", raw)
	equal(t, canonical(t, a), strings.ReplaceAll(raw, " .125 ", " 0.125 "))
	equal(t, inspect(t, a)["observations"], any(36.0))
	rows := exports(t, a)
	equal(t, len(rows), 1618)
	equal(t, rows[len(rows)-1], "1 1 0")
	for _, f := range []string{"gtp1", "gtp2"} {
		render(t, true, a, f, "regularized", "48000", "0")
	}
	render(t, false, a, a, "reference", "48000", "0")
	reject(t, "export-xt", a, "failed")
}

func statistics(t *testing.T) {
	raw := "GTP2 83 1 .1 1\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n"
	a := write(t, "a", raw)
	b := write(t, "b", "GTP2 83 1 .3 1\n3 1 0\n4 1 0\n5 1 0\n6 1 0\n7 1 0\n")
	cli(t, "merge", "merged", a, b)
	want := "GTP2 83 1 0.20000000000000001 2\n2 2 2\n3 2 2\n4 2 2\n5 2 2\n7 1 0\n"
	equal(t, read(t, "merged"), want)
	equal(t, canonical(t, "merged"), want)
	for _, row := range []string{"1 0 0", "1 1 1", "1 2 0"} {
		reject(t, "inspect", write(t, "bad", strings.Replace(raw, "1 1 0", row, 1)))
	}
	reject(t, "inspect", write(t, "bad", raw+"1 2"))
	reject(t, "merge", "failed", a, write(t, "duplicate", raw))
	cli(t, "export-gtp1", "merged", "plain")
	equal(t, read(t, "plain"), "GTP1 83 1 0.20000000000000001\n2\n3\n4\n5\n7\n")
	addAndPack(t, "merged", want)
	render(t, true, "merged", "plain", "enhanced", "48000", "0", "1", "1")
}

func missingBins(t *testing.T) {
	raw := "GTP2 83 1 .1 1\n1 1 0\n0 0 0\n3 1 0\n4 1 0\n"
	a := write(t, "gap", raw)
	for _, cmd := range []string{"export-gtp1", "export-xt"} {
		reject(t, cmd, a, "failed")
	}
	cli(t, "export-gtp2", a, "good")
	equal(t, read(t, "good"), strings.Replace(raw, ".1 ", "0.10000000000000001 ", 1))
	for _, s := range []string{"1 0 0", "0 0 1"} {
		bad := write(t, "bad", strings.Replace(raw, "0 0 0", s, 1))
		reject(t, "inspect", bad)
		render(t, false, bad, a)
	}
	slots := strings.ReplaceAll(positions(918, 0, "1", true), strings.Repeat("1 1 0\n", 918),
		strings.Repeat("1 1 0\n", 400)+strings.Repeat("0 0 0\n", 100)+strings.Repeat("1 1 0\n", 418))
	f := write(t, "slots", slots)
	want := strings.ReplaceAll(slots, " .125 ", " 0.125 ")
	equal(t, canonical(t, f), want)
	cli(t, "export-gtp2", f, "agg")
	reject(t, "export-gtp1", f, "failed")
	equal(t, read(t, "agg"), "GTP2 83 1 0.125 36\n"+strings.Repeat("1 36 0\n", 400)+strings.Repeat("0 0 0\n", 100)+strings.Repeat("1 36 0\n", 418))
	addAndPack(t, f, want)
	identicalIR(t, f, "agg", "regularized", "48000", "0")
	qDSP := command(t, *dspBin, 0, "quality", f)
	if !strings.Contains(qDSP, "measured_coverage_100_8000") {
		t.Fatal("missing coverage")
	}
	equal(t, command(t, *cliBin, 0, "quality", f), qDSP)
}

func corpus(t *testing.T, binary string) {
	var pairs strings.Builder
	for role, value := range map[string]string{"Source": "1.25", "Target": "0.75"} {
		body := strings.Repeat(value+"\n", 23916)
		original := write(t, role+".txt", "0.1\n"+body)
		native := role + ".gtprofile"
		cli(t, "convert", original, native)
		equal(t, read(t, native), "GTP1 83 1 0.10000000000000001\n"+body)
		fmt.Fprintf(&pairs, "%s\n%s\n%s\n", role, original, native)
	}
	command(t, binary, 0, write(t, "pairs", pairs.String()))
}

func libraryInterop(t *testing.T) {
	var paths []string
	expected := map[string]string{}
	for i, role := range []string{"Source", "Target"} {
		n := 23916 + 2*i
		volume := []string{"0.1", "0.2"}[i]
		value := []string{"1.2345678901234567", "2"}[i]
		body := strings.Repeat(value+"\n", n)
		orig := write(t, role+"/synthetic.txt", volume+"\n"+body)
		args := []string{"add", orig, "out", "--role", role, "--name", "Synthetic"}
		saved := cli(t, args...)
		equal(t, cli(t, args...), saved)
		p := strings.TrimSpace(saved)
		paths = append(paths, p)
		want := fmt.Sprintf("%.17g\n", number(t, volume)) + body
		equal(t, read(t, p), "GTP1 83 1 "+want)
		cli(t, "export-xt", p, role+".txt")
		equal(t, read(t, role+".txt"), want)
		expected[role+"/"+filepath.Base(p)] = read(t, p)
	}
	reject(t, "inspect", write(t, "bad", "ENCRYPTED"))
	for _, bad := range []string{"1\n" + strings.Repeat("1\n", 4096), "1\n" + strings.Repeat("1\n", 23956), "GTP1 83 1 .1\n0\n0\n0\n0\n"} {
		f := write(t, "bad", bad)
		reject(t, "inspect", f)
		render(t, false, f, f)
	}
	reject(t, "export-xt", write(t, "tiny", "GTP1 83 1 .1\n1\n1\n1\n1\n"), "failed")
	reject(t, "convert", paths[1], paths[0])
	user := strings.TrimSpace(cli(t, "add", paths[0], "out", "--role", "Source", "--name", "My Guitar", "--pickup", "Bridge"))
	if !strings.Contains(user, "My Guitar") {
		t.Fatal(user)
	}
	expected["Source/"+filepath.Base(user)] = read(t, paths[0])
	for range 2 {
		pack(t, "out", "all.zip", expected)
	}
	native := "Source - Native-ABC.gtprofile"
	expected[native] = read(t, user)
	write(t, "out/"+native, expected[native])
	pack(t, "out", "native.zip", expected)
	write(t, "rootonly/Native.gtprofile", expected[native])
	pack(t, "rootonly", "rootonly.zip", map[string]string{"Native.gtprofile": expected[native]})
	check(t, os.Symlink("../out/"+native, "rootonly/bad.gtprofile"))
	reject(t, "pack", "rootonly", "failed")
	render(t, true, paths[0], paths[1], "reference")
	// Independent synthetic bass spectrum, including every sample in both exports.
	var bass strings.Builder
	for hz := 42; hz <= 24000; hz++ {
		x := float64(hz-900) / 250
		fmt.Fprintf(&bass, "%.17g\n", 1+math.Exp(-x*x))
	}
	f := write(t, "bass.txt", "0.1\n"+bass.String())
	info := inspect(t, f)
	equal(t, info["format"], any("XT-Bass-plain"))
	equal(t, info["start"], any(42.0))
	cli(t, "convert", f, "bass")
	cli(t, "export-xt", "bass", "roundtrip")
	equal(t, read(t, "bass"), "GTP1 42 1 0.10000000000000001\n"+bass.String())
	equal(t, read(t, "roundtrip"), "0.10000000000000001\n"+bass.String())
	render(t, false, f, "Target.txt", "reference", "48000", "0")

	// Shared numeric & metadata syntax parity across Studio Parse, Go CLI inspect, and C++ DSP ir.
	validGTP1 := "GTP1 83 1 0.1\n1 2.5 3 4\n"
	validGTM1 := "GTM1 2 0 1 48000 0\n" + validGTP1
	goodPath := write(t, "syntax-good.gtprofile", validGTM1)
	if _, _, err := library.Parse([]byte(validGTM1)); err != nil {
		t.Fatalf("Studio Parse rejected valid GTM1: %v", err)
	}
	inspect(t, goodPath)
	render(t, true, goodPath, goodPath, "enhanced", "48000", "0")

	hdrPrefix := "GTM1 2 0 1 48000 0"
	hdr256LF := hdrPrefix + strings.Repeat(" ", library.MaxMetadataLineBytes-len(hdrPrefix)) + "\n" + validGTP1
	hdr256CRLF := hdrPrefix + strings.Repeat(" ", library.MaxMetadataLineBytes-len(hdrPrefix)) + "\r\n" + validGTP1
	hdr257LF := hdrPrefix + strings.Repeat(" ", library.MaxMetadataLineBytes+1-len(hdrPrefix)) + "\n" + validGTP1
	hdr257CRLF := hdrPrefix + strings.Repeat(" ", library.MaxMetadataLineBytes+1-len(hdrPrefix)) + "\r\n" + validGTP1
	tok256 := "GTP1 83 1 0.1\n" + "0." + strings.Repeat("0", library.MaxTokenBytes-3) + "1 2 3 4\n"
	tok257 := "GTP1 83 1 0.1\n" + "0." + strings.Repeat("0", library.MaxTokenBytes-2) + "1 2 3 4\n"

	for name, goodRaw := range map[string]string{
		"gtm1_256_lf":   hdr256LF,
		"gtm1_256_crlf": hdr256CRLF,
		"tok_256":       tok256,
		"zero_subnorm":  "GTP1 83 1 0.1\n0 0.0 -0.0 0e-999 5e-324 1e-308 1\n",
	} {
		if _, _, err := library.Parse([]byte(goodRaw)); err != nil {
			t.Errorf("%s: Studio Parse rejected valid boundary profile: %v", name, err)
		}
		p := write(t, "syntax-ok-"+name+".gtprofile", goodRaw)
		inspect(t, p)
		render(t, true, p, goodPath, "enhanced", "48000", "0")
	}

	// Verify IR WAV output created by C++ write_new_file uses private mode 0600 (5.2).
	irPermPath := "ir-perm-check.wav"
	command(t, *dspBin, 0, "ir", goodPath, goodPath, irPermPath, "enhanced", "48000", "0")
	if st, err := os.Lstat(irPermPath); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 on IR WAV output, got err=%v mode=%v", err, st)
	}
	// Verify C++ cli.cpp rejects trailing garbage on numeric CLI args (6.4).
	command(t, *dspBin, 1, "ir", goodPath, goodPath, "ir-bad-rate.wav", "enhanced", "48000abc", "0")
	command(t, *dspBin, 1, "ir", goodPath, goodPath, "ir-bad-corr.wav", "enhanced", "48000", "0", "1", "0", "0", "-40", "reject", "12xyz")

	badGTP3Hex := strings.Replace(positions(918, 0, "1", false), "\n1\n", "\n0x1p0\n", 1)
	for name, badRaw := range map[string]string{
		"gtm1_257_lf":          hdr257LF,
		"gtm1_257_crlf":        hdr257CRLF,
		"tok_257":              tok257,
		"underflow_1e-999":     "GTP1 83 1 0.1\n1e-999 2 3 4\n",
		"underflow_1e-324":     "GTP1 83 1 0.1\n1e-324 2 3 4\n",
		"gtp2_signed_obs":      "GTP2 83 1 0.1 +1\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n",
		"gtp2_signed_hit":      "GTP2 83 1 0.1 1\n1 +1 0\n0 -0 0\n3 1 0\n4 1 0\n",
		"gtm1_underscore_rate": "GTM1 2 0 1 48_000 0\n" + validGTP1,
		"gtm1_hex_rate":        "GTM1 2 0 1 0xBB80p0 0\n" + validGTP1,
		"gtp3_hex_mag":         badGTP3Hex,
		"gtp1_hex_mag":         "GTP1 83 1 0.1\n0x1p0 2 3 4\n",
		"gtp1_underscore_mag":  "GTP1 83 1 0.1\n1_0 2 3 4\n",
		"gtp1_double_sign":     "GTP1 83 1 0.1\n+-1 2 3 4\n",
		"gtp1_bad_exp":         "GTP1 83 1 0.1\n1e+ 2 3 4\n",
		"gtp2_signed_obs_hex":  "GTP2 83 1 0.1 0x1\n1 1 0\n2 1 0\n3 1 0\n4 1 0\n",
	} {
		if _, _, err := library.Parse([]byte(badRaw)); err == nil {
			t.Errorf("%s: Studio Parse unexpectedly accepted invalid syntax", name)
		}
		badPath := write(t, "syntax-"+name+".gtprofile", badRaw)
		reject(t, "inspect", badPath)
		render(t, false, badPath, goodPath, "enhanced", "48000", "0")
	}
}
