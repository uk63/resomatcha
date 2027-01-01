//go:build integration

package integration

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func testCLIGainSafety(t *testing.T) {
	dspExe := resolveBin(*dspBin, "resomatcha-dsp")
	root := t.TempDir()
	src := filepath.Join(root, "s.gtprofile")
	dst := filepath.Join(root, "t.gtprofile")
	out := filepath.Join(root, "out.wav")

	if err := os.WriteFile(src, []byte("GTP1 83 1 0.1\n"+strings.Repeat("1\n", 23918)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("GTP1 83 1 0.4\n"+strings.Repeat("4\n", 23918)), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(extra ...string) (int, string, string) {
		args := append([]string{"ir", src, dst, out}, extra...)
		cmd := exec.Command(dspExe, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		rc := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				rc = ee.ExitCode()
			} else {
				t.Fatalf("exec %s: %v", dspExe, err)
			}
		}
		return rc, stdout.String(), stderr.String()
	}

	measure := func() float64 {
		wav, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[36:40]) != "data" {
			t.Fatalf("invalid WAV header")
		}
		nBytes := int(binary.LittleEndian.Uint32(wav[40:44]))
		if 44+nBytes > len(wav) || nBytes%4 != 0 {
			t.Fatalf("invalid WAV data length: %d", nBytes)
		}
		var l1 float64
		for off := 44; off < 44+nBytes; off += 4 {
			v := float64(math.Float32frombits(binary.LittleEndian.Uint32(wav[off : off+4])))
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("non-finite IR sample")
			}
			l1 += math.Abs(v)
		}
		return l1
	}

	baseArgs := []string{"regularized", "48000", "1", "1", "0", "0", "-40"}
	rc, _, stderr := run(baseArgs...)
	if rc == 0 || !strings.Contains(stderr, "unsafe IR gain") {
		t.Fatalf("expected unsafe IR gain rejection, rc=%d stderr=%q", rc, stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("output should not exist after rejection")
	}

	if err := os.WriteFile(out, []byte("previous file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc, _, _ := run(append(append([]string{}, baseArgs...), "reject")...); rc == 0 {
		t.Fatal("expected reject failure")
	}
	if got, _ := os.ReadFile(out); string(got) != "previous file" {
		t.Fatalf("reject clobbered existing file: %q", got)
	}
	if rc, _, _ := run(append(append([]string{}, baseArgs...), "trim")...); rc == 0 {
		t.Fatal("expected trim no-clobber failure on existing file")
	}
	if got, _ := os.ReadFile(out); string(got) != "previous file" {
		t.Fatalf("trim clobbered existing file: %q", got)
	}

	_ = os.Remove(out)
	if rc, _, stderr := run(append(append([]string{}, baseArgs...), "trim")...); rc != 0 {
		t.Fatalf("trim failed: %s", stderr)
	}
	trimmedBytes, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	trimmed := measure()
	if !(31.98 < trimmed && trimmed <= 32.0) {
		t.Fatalf("unexpected trimmed L1=%f", trimmed)
	}
	if *cliBin != "" {
		pubOut := filepath.Join(root, "pub-trim.wav")
		pubCmd := exec.Command(*cliBin, "ir", src, dst, "-o", pubOut,
			"--algorithm", "regularized", "--rate", "48000", "--profile-gain",
			"--weight", "100", "--regularization-floor", "-40", "--gain-safety", "trim")
		if pubErrOut, perr := pubCmd.CombinedOutput(); perr != nil {
			t.Fatalf("public resomatcha ir trim failed: %v %s", perr, string(pubErrOut))
		}
		pubBytes, err := os.ReadFile(pubOut)
		if err != nil || !bytes.Equal(pubBytes, trimmedBytes) {
			t.Fatalf("public resomatcha ir trim WAV differs from resomatcha-dsp ir")
		}
	}

	_ = os.Remove(out)
	if rc, _, stderr := run(append(append([]string{}, baseArgs...), "raw")...); rc != 0 {
		t.Fatalf("raw failed: %s", stderr)
	}
	rawL1 := measure()
	if !(rawL1 > 32.0) {
		t.Fatalf("expected raw L1 > 32, got %f", rawL1)
	}

	if rc, _, _ := run(append(append([]string{}, baseArgs...), "unknown")...); rc == 0 {
		t.Fatal("expected unknown policy failure")
	}

	if err := os.WriteFile(dst, []byte("GTP1 83 1 0.4\n"+strings.Repeat("1\n", 23918)), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(out)
	if rc, _, stderr := run("reference"); rc != 0 {
		t.Fatalf("reference default failed: %s", stderr)
	}
	defBytes, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(out)
	if rc, _, stderr := run("reference", "48000", "0"); rc != 0 {
		t.Fatalf("reference gain=0 failed: %s", stderr)
	}
	gain0Bytes, _ := os.ReadFile(out)
	if !bytes.Equal(defBytes, gain0Bytes) {
		t.Fatal("default reference must match profile_gain=0")
	}
	_ = os.Remove(out)
	if rc, _, stderr := run("reference", "48000", "1"); rc != 0 {
		t.Fatalf("reference gain=1 failed: %s", stderr)
	}
	gain1Bytes, _ := os.ReadFile(out)
	if bytes.Equal(defBytes, gain1Bytes) {
		t.Fatal("profile_gain=1 should differ from default gain=0")
	}
}

func testIROutputIntegrity(t *testing.T) {
	dspExe := resolveBin(*dspBin, "resomatcha-dsp")
	p := t.TempDir()
	s := filepath.Join(p, "s")
	dst := filepath.Join(p, "t")
	out := filepath.Join(p, "out.wav")
	sData := []byte("GTP1 83 1 0.1\n" + strings.Repeat("1\n", 23918))
	tData := []byte("GTP1 83 1 0.1\n" + strings.Repeat("2\n", 23918))
	if err := os.WriteFile(s, sData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, tData, 0o644); err != nil {
		t.Fatal(err)
	}

	alias := filepath.Join(p, "hard")
	if err := os.Link(s, alias); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(p, "sym")
	if err := os.Symlink(dst, sym); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(p, "dangling")
	missing := filepath.Join(p, "missing")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{s, dst, alias, sym, dangling} {
		if err := exec.Command(dspExe, "ir", s, dst, target).Run(); err == nil {
			t.Fatalf("expected refusal writing to %s", target)
		}
		if *cliBin != "" {
			if err := exec.Command(*cliBin, "ir", s, dst, "-o", target).Run(); err == nil {
				t.Fatalf("expected public resomatcha ir refusal writing to %s", target)
			}
		}
	}
	if got, _ := os.ReadFile(s); !bytes.Equal(got, sData) {
		t.Fatal("source file modified")
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, tData) {
		t.Fatal("target file modified")
	}
	if st, err := os.Lstat(sym); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("sym is no longer a symlink")
	}
	if st, err := os.Lstat(dangling); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dangling is no longer a symlink")
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Fatal("dangling target was unexpectedly created")
	}

	if err := os.WriteFile(out, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(dspExe, "ir", s, dst, out).Run(); err == nil {
		t.Fatal("expected refusal overwriting existing output")
	}
	if got, _ := os.ReadFile(out); string(got) != "keep" {
		t.Fatalf("existing output modified: %q", got)
	}
	_ = os.Remove(out)

	// 4 concurrent publishers: exactly one must succeed.
	var wg sync.WaitGroup
	results := make([]error, 4)
	for i := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = exec.Command(dspExe, "ir", s, dst, out).Run()
		}(i)
	}
	wg.Wait()
	succeeded := 0
	for _, err := range results {
		if err == nil {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("expected exactly 1 concurrent winner, got %d (%v)", succeeded, results)
	}
	outBytes, err := os.ReadFile(out)
	if err != nil || !bytes.HasPrefix(outBytes, []byte("RIFF")) {
		t.Fatalf("missing or invalid RIFF output: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(p, ".resomatcha-ir-*"))
	if len(matches) != 0 {
		t.Fatalf("leftover temp files: %v", matches)
	}
}

func makeRIFFChunk(tag string, data []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(tag)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	if len(data)%2 == 1 {
		buf.WriteByte(0)
	}
	return buf.Bytes()
}

func makeExtendedWAV(data []byte, rate int, bits, fmtCode, channels uint16, extensible bool) []byte {
	align := channels * (bits / 8)
	var fmtBuf bytes.Buffer
	tag := fmtCode
	if extensible {
		tag = 0xfffe
	}
	_ = binary.Write(&fmtBuf, binary.LittleEndian, tag)
	_ = binary.Write(&fmtBuf, binary.LittleEndian, channels)
	_ = binary.Write(&fmtBuf, binary.LittleEndian, uint32(rate))
	_ = binary.Write(&fmtBuf, binary.LittleEndian, uint32(rate)*uint32(align))
	_ = binary.Write(&fmtBuf, binary.LittleEndian, align)
	_ = binary.Write(&fmtBuf, binary.LittleEndian, bits)
	if extensible {
		_ = binary.Write(&fmtBuf, binary.LittleEndian, uint16(22))
		_ = binary.Write(&fmtBuf, binary.LittleEndian, bits)
		_ = binary.Write(&fmtBuf, binary.LittleEndian, uint32(0))
		_ = binary.Write(&fmtBuf, binary.LittleEndian, uint32(fmtCode))
		_ = binary.Write(&fmtBuf, binary.LittleEndian, uint16(0))
		_ = binary.Write(&fmtBuf, binary.LittleEndian, uint16(0x10))
		fmtBuf.Write([]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71})
	}
	var body bytes.Buffer
	body.WriteString("WAVE")
	body.Write(makeRIFFChunk("JUNK", []byte("odd")))
	body.Write(makeRIFFChunk("fmt ", fmtBuf.Bytes()))
	body.Write(makeRIFFChunk("data", data))
	var riff bytes.Buffer
	riff.WriteString("RIFF")
	_ = binary.Write(&riff, binary.LittleEndian, uint32(body.Len()))
	riff.Write(body.Bytes())
	return riff.Bytes()
}

func testWAVCaptureCLI(t *testing.T) {
	dspExe := resolveBin(*dspBin, "resomatcha-dsp")
	p := t.TempDir()
	w := filepath.Join(p, "in.wav")
	out := filepath.Join(p, "out.gtprofile")

	const rate = 48000
	samples := make([]float64, rate*25)
	for i := range 12 {
		f := 82.406889 * math.Pow(2.0, float64(i)/12.0)
		for j := range rate {
			tm := float64(j) / float64(rate)
			var s float64
			for k := 1; k < 20; k++ {
				s += math.Sin(2.0*math.Pi*f*float64(k)*tm) / math.Pow(float64(k), 1.3)
			}
			samples[i*2*rate+rate/2+j] = 0.15 * s * math.Exp(-3.0*tm) * math.Min(tm/0.005, 1.0)
		}
	}

	run := func(name string, data []byte, expectOK bool, expectedRate int, opts ...string) {
		t.Helper()
		if err := os.WriteFile(w, data, 0o644); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"capture", "classic", out}, opts...)
		args = append(args, w)
		cmd := exec.Command(dspExe, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if (err == nil) != expectOK {
			t.Fatalf("%s: expected ok=%v, got err=%v stdout=%q stderr=%q", name, expectOK, err, stdout.String(), stderr.String())
		}
		if expectOK {
			prefix := []byte("GTM1 1 0 0 " + strconv.Itoa(expectedRate) + " 0\nGTP2 ")
			old, rerr := os.ReadFile(out)
			if rerr != nil || !bytes.HasPrefix(old, prefix) {
				t.Fatalf("%s: unexpected header in %q", name, string(old[:min(len(old), 40)]))
			}
			if err := exec.Command(dspExe, args...).Run(); err == nil {
				t.Fatalf("%s: expected no-clobber rejection", name)
			}
			if cur, _ := os.ReadFile(out); !bytes.Equal(cur, old) {
				t.Fatalf("%s: existing output clobbered", name)
			}
			_ = os.Remove(out)
		} else {
			if _, serr := os.Stat(out); !os.IsNotExist(serr) {
				t.Fatalf("%s: output should not exist on error", name)
			}
		}
		if tmps, _ := filepath.Glob(filepath.Join(p, "*.tmp")); len(tmps) != 0 {
			t.Fatalf("%s: leftover tmp files: %v", name, tmps)
		}
	}

	pcm16 := make([]byte, len(samples)*2)
	pcm8 := make([]byte, len(samples))
	pcm32 := make([]byte, len(samples)*4)
	pcm24 := make([]byte, len(samples)*3)
	float32Data := make([]byte, len(samples)*4)
	float64Data := make([]byte, len(samples)*8)
	stereo := make([]byte, len(samples)*4)
	for i, x := range samples {
		s16 := int16(math.Round(x * 32768.0))
		binary.LittleEndian.PutUint16(pcm16[i*2:], uint16(s16))
		pcm8[i] = byte(math.Round(x*128.0 + 128.0))
		binary.LittleEndian.PutUint32(pcm32[i*4:], uint32(int32(math.Round(x*2147483648.0))))
		v24 := int32(math.Round(x * 8388608.0))
		pcm24[i*3] = byte(v24)
		pcm24[i*3+1] = byte(v24 >> 8)
		pcm24[i*3+2] = byte(v24 >> 16)
		binary.LittleEndian.PutUint32(float32Data[i*4:], math.Float32bits(float32(x)))
		binary.LittleEndian.PutUint64(float64Data[i*8:], math.Float64bits(x))
		binary.LittleEndian.PutUint16(stereo[i*4+2:], uint16(s16))
	}

	down := make([]byte, 44100*25*4)
	for i := range 44100 * 25 {
		a := float64(i) * 48000.0 / 44100.0
		j := int(a)
		frac := a - float64(j)
		next := min(j+1, len(samples)-1)
		v := samples[j]*(1.0-frac) + samples[next]*frac
		binary.LittleEndian.PutUint32(down[i*4:], math.Float32bits(float32(v)))
	}

	run("pcm16", makeExtendedWAV(pcm16, 48000, 16, 1, 1, false), true, 48000)
	run("pcm8", makeExtendedWAV(pcm8, 48000, 8, 1, 1, false), true, 48000)
	run("pcm32", makeExtendedWAV(pcm32, 48000, 32, 1, 1, false), true, 48000)
	run("float64", makeExtendedWAV(float64Data, 48000, 64, 3, 1, false), true, 48000)
	run("float32-44k1", makeExtendedWAV(down, 44100, 32, 3, 1, false), true, 44100)
	run("pcm24-ext", makeExtendedWAV(pcm24, 48000, 24, 1, 1, true), true, 48000)
	run("float32-48k", makeExtendedWAV(float32Data, 48000, 32, 3, 1, false), true, 48000)
	run("stereo-auto-reject", makeExtendedWAV(stereo, 48000, 16, 1, 2, false), false, 48000)
	run("stereo-ch2", makeExtendedWAV(stereo, 48000, 16, 1, 2, false), true, 48000, "--channel", "2")
	run("stereo-ch1-silent", makeExtendedWAV(stereo, 48000, 16, 1, 2, false), false, 48000, "--channel", "1")

	valid16 := makeExtendedWAV(pcm16, 48000, 16, 1, 1, false)
	run("truncated", valid16[:len(valid16)-1], false, 48000)
	run("rate-96k", makeExtendedWAV(pcm16, 96000, 16, 1, 1, false), false, 48000)

	nanFloat := append([]byte(nil), float32Data...)
	binary.LittleEndian.PutUint32(nanFloat[0:], math.Float32bits(float32(math.NaN())))
	run("nan-sample", makeExtendedWAV(nanFloat, 48000, 32, 3, 1, false), false, 48000)

	overFloat := append([]byte(nil), float32Data...)
	binary.LittleEndian.PutUint32(overFloat[0:], math.Float32bits(1.1))
	run("over-float", makeExtendedWAV(overFloat, 48000, 32, 3, 1, false), false, 48000)

	clip16 := append([]byte(nil), pcm16...)
	binary.LittleEndian.PutUint16(clip16[0:], uint16(int16(32767)))
	run("clip-pcm16", makeExtendedWAV(clip16, 48000, 16, 1, 1, false), false, 48000)

	run("ref-bass-reject", valid16, false, 48000, "--reference", "--instrument", "8")
	run("noise-nan", valid16, false, 48000, "--noise", "nan")
	run("pickup-6", valid16, false, 48000, "--pickup", "6")

	if err := exec.Command(dspExe, "capture", "guided", out, w).Run(); err == nil {
		t.Fatal("expected guided with 1 WAV to fail")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("guided failure left output file")
	}

	// Verify public `resomatcha capture classic` with human-readable instrument/pickup names
	// produces byte-identical output to `resomatcha-dsp capture classic` with numeric IDs.
	if *cliBin != "" {
		if err := os.WriteFile(w, valid16, 0o644); err != nil {
			t.Fatal(err)
		}
		dspOut := filepath.Join(p, "dsp-drop-cs.gtprofile")
		pubOut := filepath.Join(p, "pub-drop-cs.gtprofile")
		if outErr, err := exec.Command(dspExe, "capture", "classic", dspOut,
			"--instrument", "10", "--pickup", "3", "--noise", "0", "--", w).CombinedOutput(); err != nil {
			t.Fatalf("dsp capture drop-cs failed: %v %s", err, string(outErr))
		}
		if outErr, err := exec.Command(*cliBin, "capture", "classic", w,
			"-o", pubOut, "--instrument", "guitar-6-drop-c-sharp", "--pickup", "bridge").CombinedOutput(); err != nil {
			t.Fatalf("public resomatcha capture classic failed: %v %s", err, string(outErr))
		}
		a, err1 := os.ReadFile(dspOut)
		b, err2 := os.ReadFile(pubOut)
		if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
			t.Fatalf("public resomatcha capture classic output differs from resomatcha-dsp (%v, %v)", err1, err2)
		}
	}
}

func testCheckNoteCLI(t *testing.T) {
	dspExe := resolveBin(*dspBin, "resomatcha-dsp")
	p := t.TempDir()

	runCheck := func(wavPath string, extra ...string) map[string]any {
		t.Helper()
		args := append([]string{"capture", "check-note"}, extra...)
		args = append(args, wavPath)
		cmd := exec.Command(dspExe, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("check-note %v failed: %v stderr=%q", args, err, stderr.String())
		}
		var res map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
			t.Fatalf("invalid JSON %q: %v", stdout.String(), err)
		}
		return res
	}

	writeWAV := func(name string, data []byte) string {
		path := filepath.Join(p, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// 1. Exact pitch match (Guitar 6 Std, pos 1 = E2 = MIDI 40)
	wOK := writeWAV("e2.wav", makeNoteS32WAV(40, 48000, 2.5, 0.2, 1, 1, false))
	res := runCheck(wOK, "--instrument", "0", "--position", "1")
	if res["ok"] != true || int(res["error"].(float64)) != 0 ||
		int(res["expected_midi"].(float64)) != 40 || int(res["detected_midi"].(float64)) != 40 ||
		res["peak_db"].(float64) <= -30.0 || res["band_end"].(float64) <= 1000.0 {
		t.Fatalf("unexpected exact match result: %v", res)
	}

	// 2. Pitch mismatch (A2 = 45 vs E2 = 40)
	wWrong := writeWAV("a2.wav", makeNoteS32WAV(45, 48000, 2.5, 0.2, 1, 1, false))
	resW := runCheck(wWrong, "--instrument", "0", "--position", "1")
	if resW["ok"] != false || int(resW["error"].(float64)) != 6 ||
		int(resW["expected_midi"].(float64)) != 40 || int(resW["detected_midi"].(float64)) != 45 {
		t.Fatalf("unexpected mismatch result: %v", resW)
	}

	// 3. Clipping detection
	wClip := writeWAV("clip.wav", makeNoteS32WAV(40, 48000, 2.5, 0.2, 1, 1, true))
	resC := runCheck(wClip, "--instrument", "0", "--position", "1")
	if resC["ok"] != false || int(resC["error"].(float64)) != 2 {
		t.Fatalf("unexpected clip result: %v", resC)
	}

	// 4. 8-channel S32_LE WAV, DI on channel 5
	w8ch := writeWAV("interface8ch.wav", makeNoteS32WAV(40, 48000, 2.5, 0.2, 8, 5, false))
	resCh5 := runCheck(w8ch, "--instrument", "0", "--position", "1", "--channel", "5")
	if resCh5["ok"] != true || int(resCh5["detected_midi"].(float64)) != 40 {
		t.Fatalf("unexpected 8ch ch5 result: %v", resCh5)
	}
	resCh1 := runCheck(w8ch, "--instrument", "0", "--position", "1", "--channel", "1")
	if resCh1["ok"] != false {
		t.Fatalf("expected silent ch1 failure: %v", resCh1)
	}

	// 5. Guitar 6 Drop C# (instrument 10, pos 1 = C#2 = MIDI 37)
	wCS := writeWAV("cs2.wav", makeNoteS32WAV(37, 48000, 2.5, 0.2, 1, 1, false))
	resCS := runCheck(wCS, "--instrument", "10", "--position", "1")
	if resCS["ok"] != true || int(resCS["expected_midi"].(float64)) != 37 || int(resCS["detected_midi"].(float64)) != 37 {
		t.Fatalf("unexpected Drop C# guitar result: %v", resCS)
	}

	// 6. Bass 5 Half Step Down (instrument 8, pos 1 = Bb0 = MIDI 22)
	wBass := writeWAV("bb0.wav", makeNoteS32WAV(22, 48000, 2.5, 0.2, 1, 1, false))
	resB := runCheck(wBass, "--instrument", "8", "--position", "1")
	if resB["ok"] != true || int(resB["expected_midi"].(float64)) != 22 || int(resB["detected_midi"].(float64)) != 22 {
		t.Fatalf("unexpected Bass 5 result: %v", resB)
	}

	// 7. Bass 4 Drop C# (instrument 11, pos 1 = C#1 = MIDI 25)
	wBassCS := writeWAV("cs1.wav", makeNoteS32WAV(25, 48000, 2.5, 0.2, 1, 1, false))
	resBCS := runCheck(wBassCS, "--instrument", "11", "--position", "1")
	if resBCS["ok"] != true || int(resBCS["expected_midi"].(float64)) != 25 || int(resBCS["detected_midi"].(float64)) != 25 {
		t.Fatalf("unexpected Bass Drop C# result: %v", resBCS)
	}

	// 8. Invalid position rejected
	if err := exec.Command(dspExe, "capture", "check-note", "--instrument", "0", "--position", "37", wOK).Run(); err == nil {
		t.Fatal("expected position 37 to be rejected")
	}

	// 9. Public `resomatcha capture check-note` with human-readable preset names matches resomatcha-dsp JSON.
	if *cliBin != "" {
		cmd := exec.Command(*cliBin, "capture", "check-note", wBassCS, "--instrument", "bass-4-drop-c-sharp", "--position", "1")
		pubRaw, err := cmd.Output()
		if err != nil {
			t.Fatalf("public resomatcha capture check-note failed: %v", err)
		}
		var pubRes map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(pubRaw), &pubRes); err != nil {
			t.Fatalf("invalid JSON from public check-note: %v", err)
		}
		if pubRes["ok"] != true || int(pubRes["expected_midi"].(float64)) != 25 || int(pubRes["detected_midi"].(float64)) != 25 {
			t.Fatalf("unexpected public check-note result: %v", pubRes)
		}
	}
}

// testAudioCtl verifies the privileged branch, strict argument validation,
// environment scrubbing (env -i), and Phase 2 deactivating deadlock guard in tools/resomatcha-audio-ctl.
func testAudioCtl(t *testing.T) {
	ctlSrc := *audioCtlFlag
	if ctlSrc == "" {
		ctlSrc = filepath.Join(*repoDirFlag, "tools", "resomatcha-audio-ctl")
	}
	raw, err := os.ReadFile(ctlSrc)
	if err != nil {
		t.Fatalf("read %s: %v", ctlSrc, err)
	}
	text := string(raw)
	if strings.Contains(text, "/opt/resomatcha") {
		t.Fatalf("unexpected legacy /opt/resomatcha path in %s", ctlSrc)
	}
	if !strings.Contains(text, "/usr/libexec/resomatcha/resomatcha-audio-ctl") {
		t.Fatalf("expected canonical /usr/libexec/resomatcha/resomatcha-audio-ctl path in %s", ctlSrc)
	}

	root := t.TempDir()
	fake := filepath.Join(root, "systemctl")
	cmdLog := filepath.Join(root, "commands")
	stateFile := filepath.Join(root, "state")
	statusOutFile := filepath.Join(root, "status_out")
	statusRCFile := filepath.Join(root, "status_rc")
	fakeScript := "#!/bin/bash\n" +
		"[[ -z ${RESOMATCHA_UNTRUSTED:-} ]] || exit 3\n" +
		"echo \"$*\" >> \"" + cmdLog + "\"\n" +
		"if [[ $1 == show && $* == *pipedald.service* ]]; then\n" +
		"  rc=$(cat \"" + statusRCFile + "\" 2>/dev/null || echo 0)\n" +
		"  cat \"" + statusOutFile + "\" 2>/dev/null || true\n" +
		"  exit \"$rc\"\n" +
		"fi\n" +
		"if [[ $1 == show ]]; then cat \"" + stateFile + "\"; fi\n"
	if err := os.WriteFile(fake, []byte(fakeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	patched := strings.ReplaceAll(text, "EUID == 0", "1 == 1")
	patched = strings.ReplaceAll(patched, "/usr/bin/systemctl", "\""+fake+"\"")
	helper := filepath.Join(root, "audio-ctl")
	if err := os.WriteFile(helper, []byte(patched), 0o755); err != nil {
		t.Fatal(err)
	}

	invokeOut := func(args ...string) (int, string, string) {
		cmdArgs := append([]string{"-p", helper}, args...)
		cmd := exec.Command("/bin/bash", cmdArgs...)
		cmd.Env = append(os.Environ(), "RESOMATCHA_UNTRUSTED=test")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err == nil {
			return 0, stdout.String(), stderr.String()
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), stdout.String(), stderr.String()
		}
		t.Fatalf("bash -p %s failed: %v (GOOS=%s)", helper, err, runtime.GOOS)
		return -1, "", ""
	}
	invoke := func(args ...string) int {
		rc, _, _ := invokeOut(args...)
		return rc
	}

	for _, bad := range [][]string{{}, {"start", "other"}, {"start pipedald"}, {"--help"}, {"restart"}} {
		if rc := invoke(bad...); rc != 2 {
			t.Fatalf("expected exit 2 for args %v, got %d", bad, rc)
		}
	}
	if _, err := os.Stat(cmdLog); !os.IsNotExist(err) {
		t.Fatal("invalid args must not invoke systemctl")
	}

	// Strict status tests: only LoadState=loaded + ActiveState=active|inactive succeed.
	for _, tc := range []struct {
		name    string
		out     string
		rc      string
		wantRC  int
		wantOut string
	}{
		{"active", "LoadState=loaded\nActiveState=active\n", "0", 0, "active"},
		{"inactive", "LoadState=loaded\nActiveState=inactive\n", "0", 0, "inactive"},
		{"unit_not_found", "LoadState=not-found\nActiveState=inactive\n", "0", 1, ""},
		{"unit_masked", "LoadState=masked\nActiveState=inactive\n", "0", 1, ""},
		{"activating", "LoadState=loaded\nActiveState=activating\n", "0", 1, ""},
		{"deactivating", "LoadState=loaded\nActiveState=deactivating\n", "0", 1, ""},
		{"reloading", "LoadState=loaded\nActiveState=reloading\n", "0", 1, ""},
		{"failed", "LoadState=loaded\nActiveState=failed\n", "0", 1, ""},
		{"dbus_error", "", "1", 1, ""},
		{"empty_output", "", "0", 1, ""},
		{"unexpected_output", "LoadState=loaded\nActiveState=inactive\nExtra=1\n", "0", 1, ""},
	} {
		_ = os.WriteFile(statusOutFile, []byte(tc.out), 0o644)
		_ = os.WriteFile(statusRCFile, []byte(tc.rc+"\n"), 0o644)
		rc, out, errOut := invokeOut("status")
		if rc != tc.wantRC || strings.TrimSpace(out) != tc.wantOut {
			t.Fatalf("status/%s: got rc=%d out=%q err=%q, want rc=%d out=%q", tc.name, rc, out, errOut, tc.wantRC, tc.wantOut)
		}
	}
	_ = os.Remove(cmdLog)

	if err := os.WriteFile(stateFile, []byte("active\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := invoke("stop"); rc != 0 {
		t.Fatalf("stop expected 0, got %d", rc)
	}
	if rc := invoke("start"); rc != 0 {
		t.Fatalf("start expected 0, got %d", rc)
	}
	lines := strings.Split(strings.TrimSpace(readFileStr(t, cmdLog)), "\n")
	want := []string{
		"stop pipedald",
		"show -p ActiveState --value resomatcha-studio.service",
		"start pipedald",
	}
	if len(lines) != len(want) {
		t.Fatalf("unexpected commands: got %v want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("command[%d]=%q want %q", i, lines[i], want[i])
		}
	}

	if err := os.WriteFile(stateFile, []byte("deactivating\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rc := invoke("start"); rc != 1 {
		t.Fatalf("start during deactivating expected exit 1, got %d", rc)
	}
	allLines := strings.Split(strings.TrimSpace(readFileStr(t, cmdLog)), "\n")
	if got := allLines[len(allLines)-1]; got != "--no-block start pipedald" {
		t.Fatalf("expected --no-block start pipedald during deactivating, got %q", got)
	}
}

func readFileStr(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func runExitCode(t *testing.T, bin string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stdout.String(), stderr.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), stdout.String(), stderr.String()
	}
	t.Fatalf("exec %s %v failed: %v", bin, args, err)
	return -1, "", ""
}

// testCLIHelpAndArgs verifies --help, -h, --version, missing arguments, and invalid arguments
// across resomatcha, resomatcha-dsp, and resomatcha-studio.
func testCLIHelpAndArgs(t *testing.T) {
	dspExe := resolveBin(*dspBin, "resomatcha-dsp")
	cliExe := resolveBin(*cliBin, "resomatcha")
	studio := resolveBin(*studioBin, "resomatcha-studio")

	// 1. Internal resomatcha-dsp: top-level and ir/capture/quality help & error exit codes.
	for _, flag := range []string{"--help", "-h"} {
		rc, out, _ := runExitCode(t, dspExe, flag)
		if rc != 0 || !strings.Contains(out, "usage: resomatcha-dsp") {
			t.Fatalf("resomatcha-dsp %s: rc=%d stdout=%q", flag, rc, out)
		}
	}
	if rc, _, _ := runExitCode(t, dspExe); rc != 2 {
		t.Fatalf("resomatcha-dsp missing subcmd: expected 2, got %d", rc)
	}
	if rc, _, _ := runExitCode(t, dspExe, "unknown"); rc != 2 {
		t.Fatalf("resomatcha-dsp unknown subcmd: expected 2, got %d", rc)
	}
	for _, flag := range []string{"--help", "-h"} {
		rc, out, _ := runExitCode(t, dspExe, "quality", flag)
		if rc != 0 || !strings.Contains(out, "usage: resomatcha-dsp quality") {
			t.Fatalf("resomatcha-dsp quality %s: rc=%d stdout=%q", flag, rc, out)
		}
		rc, out, _ = runExitCode(t, dspExe, "ir", flag)
		if rc != 0 || !strings.Contains(out, "usage: resomatcha-dsp ir") {
			t.Fatalf("resomatcha-dsp ir %s: rc=%d stdout=%q", flag, rc, out)
		}
		rc, out, _ = runExitCode(t, dspExe, "capture", flag)
		if rc != 0 || !strings.Contains(out, "resomatcha-dsp capture") {
			t.Fatalf("resomatcha-dsp capture %s: rc=%d stdout=%q", flag, rc, out)
		}
	}
	if rc, _, _ := runExitCode(t, dspExe, "quality"); rc != 2 {
		t.Fatalf("resomatcha-dsp quality missing args: expected 2, got %d", rc)
	}
	if rc, _, _ := runExitCode(t, dspExe, "quality", "/nonexistent-resomatcha-profile.gtprofile"); rc != 1 {
		t.Fatalf("resomatcha-dsp quality invalid file: expected 1, got %d", rc)
	}
	if rc, _, _ := runExitCode(t, dspExe, "ir", "a", "b", "c", "invalid-mode"); rc != 1 {
		t.Fatalf("resomatcha-dsp ir invalid mode: expected 1, got %d", rc)
	}
	if rc, _, _ := runExitCode(t, dspExe, "capture", "unknown-mode", "out.gtprofile", "in.wav"); rc != 1 {
		t.Fatalf("resomatcha-dsp capture invalid mode: expected 1, got %d", rc)
	}

	// 2. Public resomatcha CLI (when built): --help, -h, --version, subcommand help, missing/invalid args.
	if *cliOnFlag {
		rc, out, _ := runExitCode(t, cliExe, "--version")
		if rc != 0 || !strings.HasPrefix(strings.TrimSpace(out), "resomatcha 1.0.0") {
			t.Fatalf("resomatcha --version: rc=%d stdout=%q", rc, out)
		}
		helpCases := [][]string{
			{"--help"}, {"-h"},
			{"ir", "--help"},
			{"capture", "--help"},
			{"capture", "classic", "--help"},
			{"capture", "guided", "--help"},
			{"capture", "check-note", "--help"},
			{"quality", "--help"},
			{"library", "--help"},
			{"library", "inspect", "--help"},
			{"completion", "--help"},
			{"completion", "bash", "--help"},
		}
		for _, args := range helpCases {
			rc, out, errOut := runExitCode(t, cliExe, args...)
			if rc != 0 || !strings.Contains(out, "usage: resomatcha") || errOut != "" {
				t.Fatalf("resomatcha %v: rc=%d stdout=%q stderr=%q", args, rc, out, errOut)
			}
		}
		if rc, _, _ := runExitCode(t, cliExe); rc != 2 {
			t.Fatalf("resomatcha missing args: expected 2, got %d", rc)
		}
		if rc, _, _ := runExitCode(t, cliExe, "no-such-cmd"); rc != 2 {
			t.Fatalf("resomatcha invalid cmd: expected 2, got %d", rc)
		}
		if rc, _, _ := runExitCode(t, cliExe, "quality", "/nonexistent-resomatcha-profile.gtprofile"); rc != 1 {
			t.Fatalf("resomatcha quality invalid file: expected 1, got %d", rc)
		}
	}

	// 3. resomatcha-studio (when built): --help / -h exit 0 with flags; invalid flag exit 2.
	if *studioBin != "" {
		for _, flag := range []string{"--help", "-h"} {
			rc, out, errOut := runExitCode(t, studio, flag)
			combined := out + errOut
			if rc != 0 || !strings.Contains(combined, "-library-dir") {
				t.Fatalf("resomatcha-studio %s: rc=%d output=%q", flag, rc, combined)
			}
		}
		if rc, _, _ := runExitCode(t, studio, "--no-such-flag"); rc != 2 {
			t.Fatalf("resomatcha-studio invalid flag: expected rc=2, got %d", rc)
		}
	}
}

// testCLICompletion verifies Bash/Zsh/Fish completion regeneration match, syntax checks,
// and real Bash completion behavior across commands, enums, Unicode/spaces/quotes, and zero side effects.
func testCLICompletion(t *testing.T) {
	cliExe := resolveBin(*cliBin, "resomatcha")
	shells := []struct {
		name string
		rel  string
	}{
		{"bash", filepath.Join("bash", "resomatcha")},
		{"zsh", filepath.Join("zsh", "_resomatcha")},
		{"fish", filepath.Join("fish", "resomatcha.fish")},
	}
	scripts := map[string]string{}
	for _, sh := range shells {
		rc, out, errOut := runExitCode(t, cliExe, "completion", sh.name)
		if rc != 0 || errOut != "" {
			t.Fatalf("resomatcha completion %s failed: rc=%d stderr=%q", sh.name, rc, errOut)
		}
		scripts[sh.name] = out
		if *completionsDirFlag != "" {
			wantPath := filepath.Join(*completionsDirFlag, sh.rel)
			disk, err := os.ReadFile(wantPath)
			if err != nil {
				t.Fatalf("missing generated completion file %s: %v", wantPath, err)
			}
			if string(disk) != out {
				t.Fatalf("generated %s completion file differs from `resomatcha completion %s`", wantPath, sh.name)
			}
		}
		if bin, err := exec.LookPath(sh.name); err == nil {
			cmd := exec.Command(bin, "-n")
			cmd.Stdin = strings.NewReader(out)
			if synOut, synErr := cmd.CombinedOutput(); synErr != nil {
				t.Fatalf("%s -n failed: %v\n%s", sh.name, synErr, string(synOut))
			}
		}
	}

	// Live Bash completion checks (commands, subcommands, options, --opt=val, enums, Japanese/space/quoted files, dir traversal, zero side effects).
	if bashBin, err := exec.LookPath("bash"); err == nil {
		work := t.TempDir()
		bashScript := filepath.Join(work, "resomatcha.bash")
		if err := os.WriteFile(bashScript, []byte(scripts["bash"]), 0o644); err != nil {
			t.Fatal(err)
		}
		fixture := filepath.Join(work, "files")
		if err := os.MkdirAll(filepath.Join(fixture, "sub dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"音色 テスト.gtprofile", "plain.txt", "take 01.wav", "backup.zip", "ignore.bin"} {
			if err := os.WriteFile(filepath.Join(fixture, f), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		runBashComp := func(cword int, words ...string) []string {
			t.Helper()
			var b strings.Builder
			b.WriteString("set -euo pipefail\n")
			b.WriteString("source \"" + bashScript + "\"\n")
			b.WriteString("COMP_WORDS=(")
			for _, w := range words {
				b.WriteString(" " + strconv.Quote(w))
			}
			b.WriteString(" )\n")
			b.WriteString("COMP_CWORD=" + strconv.Itoa(cword) + "\n")
			b.WriteString("_resomatcha_completions\n")
			b.WriteString("printf '%s\\n' \"${COMPREPLY[@]}\"\n")
			cmd := exec.Command(bashBin, "-c", b.String())
			cmd.Dir = fixture
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("bash completion %v failed: %v\n%s", words, err, string(out))
			}
			var got []string
			for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
				if line != "" {
					got = append(got, line)
				}
			}
			return got
		}

		hasAll := func(label string, got []string, want ...string) {
			t.Helper()
			for _, w := range want {
				found := false
				for _, g := range got {
					if g == w {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("%s: missing %q in %v", label, w, got)
				}
			}
		}
		hasNone := func(label string, got []string, bad ...string) {
			t.Helper()
			for _, b := range bad {
				for _, g := range got {
					if g == b {
						t.Fatalf("%s: unexpected %q in %v", label, b, got)
					}
				}
			}
		}

		hasAll("top-level", runBashComp(1, "resomatcha", ""), "ir", "capture", "quality", "library", "completion")
		hasAll("capture sub", runBashComp(2, "resomatcha", "capture", ""), "classic", "guided", "check-note")
		hasAll("library sub", runBashComp(2, "resomatcha", "library", ""), "inspect", "pack", "unpack", "annotate", "merge-positions")
		hasAll("completion sub", runBashComp(2, "resomatcha", "completion", ""), "bash", "zsh", "fish")
		hasAll("ir opts", runBashComp(2, "resomatcha", "ir", "--"), "--algorithm", "--gain-safety", "--output", "--weight", "--regularization-floor")
		hasAll("ir algo space", runBashComp(3, "resomatcha", "ir", "--algorithm", ""), "enhanced", "reference", "regularized")
		hasAll("ir algo eq", runBashComp(2, "resomatcha", "ir", "--algorithm=reg"), "--algorithm=regularized")
		hasAll("capture inst", runBashComp(4, "resomatcha", "capture", "classic", "--instrument", "bass-4-drop-"), "bass-4-drop-d", "bass-4-drop-c-sharp")
		hasAll("capture pickup", runBashComp(4, "resomatcha", "capture", "classic", "--pickup", ""), "unspecified", "neck", "middle", "bridge", "neck-middle", "middle-bridge")

		profFiles := runBashComp(2, "resomatcha", "ir", "")
		hasAll("profile files + dir", profFiles, "音色 テスト.gtprofile", "plain.txt", "sub dir")
		hasNone("profile excludes wav/bin", profFiles, "take 01.wav", "ignore.bin")

		// With compopt -o filenames, Bash readline preserves the user's opening quote and
		// appends the closing quote when COMPREPLY contains the unquoted filename.
		quotedJP := runBashComp(2, "resomatcha", "ir", "\"音色")
		hasAll("quoted Japanese file", quotedJP, "音色 テスト.gtprofile")
		hasNone("quoted Japanese file no duplicate quote", quotedJP, "\"音色 テスト.gtprofile")

		// Already-specified options (and short/long alias pairs) are excluded from option suggestions.
		usedAlg := runBashComp(4, "resomatcha", "ir", "--algorithm", "regularized", "--")
		hasAll("ir remaining opts", usedAlg, "--rate", "--weight", "--output")
		hasNone("ir excludes used --algorithm", usedAlg, "--algorithm")

		usedShortOut := runBashComp(4, "resomatcha", "ir", "-o", "out.wav", "-")
		hasAll("ir remaining opts after -o", usedShortOut, "--algorithm", "--rate")
		hasNone("ir excludes used -o and --output", usedShortOut, "-o", "--output")

		wavFiles := runBashComp(3, "resomatcha", "capture", "classic", "")
		hasAll("wav files + dir", wavFiles, "take 01.wav", "sub dir")
		hasNone("wav excludes profile", wavFiles, "plain.txt", "ignore.bin")

		// Confirm zero files were created/deleted in fixture during completion.
		entries, err := os.ReadDir(fixture)
		if err != nil || len(entries) != 6 {
			t.Fatalf("unexpected fixture mutation during completion: len=%d err=%v", len(entries), err)
		}
	}
}
