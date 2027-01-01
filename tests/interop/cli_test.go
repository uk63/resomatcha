//go:build interop

package interop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Independently recorded SHA-256 and canonical JSON for the synthetic corpus.
// Output filenames are stable because the catalog includes the input basename.
func compatibility(t *testing.T) {
	for _, cmd := range strings.Fields("inspect convert export-xt export-gtp1 export-gtp2 strip-metadata merge merge-positions annotate add pack unpack") {
		reject(t, cmd)
		reject(t, cmd, "--invalid")
		if !strings.Contains(cli(t, cmd, "--help"), "usage:") {
			t.Fatal(cmd)
		}
	}
	reject(t, "unknown")
	outputs, summaries := 0, 0
	summary := func(path string) {
		t.Helper()
		raw := inspectJSON(t, path)
		if !json.Valid([]byte(raw)) {
			t.Fatalf("invalid inspect JSON for %s", path)
		}
		var v map[string]any
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		check(t, decoder.Decode(&v))
		canonical, err := json.Marshal(v)
		check(t, err)
		equal(t, string(canonical), wantJSON[summaries])
		summaries++
	}
	compare := func(cmd string, args ...string) string {
		t.Helper()
		dest := filepath.Join("out", strconv.Itoa(outputs))
		for i, s := range args {
			if s == "@" {
				args[i] = dest
			}
		}
		expected := wantOutput[outputs]
		equal(t, cmd, expected.command)
		equal(t, cli(t, append([]string{cmd}, args...)...), expected.stdout)
		equal(t, digest(read(t, dest)), expected.hash)
		outputs++
		return dest
	}
	plain := write(t, "日本 語.gtprofile", "GTP1 83 1 .1\n1 2.5 3 4\n")
	summary(plain)
	ref := compare("annotate", plain, "@", "--method=reference", "--instrument=0", "--pickup=3", "--rate=48000", "--noise=0", "--confirm-capture-settings")
	summary(ref)
	compare("strip-metadata", ref, "@")
	for _, size := range []int{23916, 23918, 23957, 23959} {
		path := write(t, "plain.txt", "0.12345678901234567\n"+strings.Repeat("1.23e-5\n", size))
		summary(path)
		native := compare("convert", path, "@")
		compare("export-xt", native, "@")
	}
	raw := "GTP2 83 1 .123 3\n1.125 3 .001\n0 0 0\n3 2 0\n4 1 0\n"
	a := write(t, "a", raw)
	summary(a)
	compare("convert", a, "@")
	// Signed GTP2 counts (+3 / -0) are rejected uniformly across Studio, Go CLI, and C++ DSP.
	signed := write(t, "signed", strings.NewReplacer(".123 3", ".123 +3", "0 0 0", "0 -0 0").Replace(raw))
	reject(t, "inspect", signed)
	render(t, false, signed, a, "enhanced", "48000", "0")
	b := write(t, "b", strings.Replace(raw, "1.125", "2.3", 1)+"1 2 0\n")
	c := write(t, "c", strings.Replace(raw, "1.125", "3.7", 1))
	var tagged string
	for id, start := range []int{83, 65, 65, 50, 50, 30, 30, 20, 20, 30, 65, 20} {
		src := write(t, "input", strings.Replace(raw, "83", strconv.Itoa(start), 1))
		tagged = compare("annotate", "--method", "enhanced", src, "--instrument", strconv.Itoa(id), "@", "--pickup", "3", "--rate=44100", "--noise=18", "--confirm-capture-settings")
		summary(tagged)
		compare("convert", tagged, "@")
	}
	reject(t, "merge", "failed", tagged, a)
	reject(t, "merge", "failed", a, a)
	reject(t, "merge", "failed", a, write(t, "dup", strings.Replace(raw, "1.125", "1.1250", 1)))
	reject(t, "merge", "failed", a, write(t, "overflow", strings.Replace(raw, ".123 3", ".123 1000000", 1)))
	reject(t, "export-gtp1", a, "failed")
	reject(t, "export-gtp2", plain, "failed")
	reject(t, "export-xt", plain, "failed")
	aggregate := compare("merge", "@", compare("merge", "@", a, b), c)
	summary(aggregate)
	left := write(t, "left", positions(918, 1, "1", false))
	right := write(t, "right", positions(918, 1, "2.345", false))
	summary(left)
	compare("convert", left, "@")
	const header = "GTM1 1 0 3 48000 0\n"
	l := write(t, "tagged-left", header+read(t, left))
	r := write(t, "tagged-right", header+read(t, right))
	reject(t, "merge-positions", "failed", l, right)
	merged := compare("merge-positions", "@", l, r)
	summary(merged)
	compare("export-gtp2", merged, "@")
	compare("strip-metadata", merged, "@")
	reject(t, "merge-positions", "failed", left, write(t, "singleton", positions(918, 1, "1", true)))
	rich := compare("merge-positions", "@", left, right)
	rich = compare("merge-positions", "@", rich, write(t, "third", positions(918, 1, "3", false)))
	summary(rich)
	for _, cmd := range []string{"convert", "export-gtp1", "export-gtp2"} {
		compare(cmd, rich, "@")
	}
	sparse := write(t, "sparse", strings.Replace(positions(918, 1, "1", true), "1 1 0\n", "0 0 0\n", 1))
	compare("merge-positions", "@", sparse, right)
	equal(t, outputs, len(wantOutput))
	equal(t, summaries, len(wantJSON))
	for _, p := range []string{aggregate, rich} {
		render(t, true, p, p, "enhanced", "48000", "0", "1", "1")
	}
	for role, profile := range map[string]string{"Source": tagged, "Target": rich} {
		args := []string{"add", profile, "catalog", "--role=" + role, "--name=試験 A&B / #"}
		if role == "Source" {
			args = append(args, "--pickup=橋")
		}
		path := strings.TrimSpace(cli(t, args...))
		if !strings.HasSuffix(path, ".gtprofile") {
			t.Fatal(path)
		}
		equal(t, filepath.Dir(path), absolute(t, "catalog/"+role))
		read(t, path)
	}
	tree := files(t, "catalog")
	equal(t, len(tree), len(wantCatalog))
	for name, hash := range wantCatalog {
		equal(t, digest(tree[name]), hash)
	}
	for _, bad := range []string{"", header, raw + "1 2", strings.Replace(raw, "1.125", "-1", 1), strings.Replace(raw, "1.125", "NaN", 1), strings.Replace(raw, ".001", "Infinity", 1), strings.Replace(raw, ".123 3", ".123 99999999999999999999", 1)} {
		reject(t, "inspect", write(t, "bad", bad))
	}
	for _, cmd := range []string{"convert", "strip-metadata"} {
		reject(t, cmd, "missing", "failed")
	}
	reject(t, "add", a, "failed", "--name=x", "--role=wrong")
	reject(t, "annotate", plain, "failed", "--method=enhanced", "--instrument=0", "--pickup=3", "--rate=48000", "--noise=0", "--confirm-capture-settings")
	backups(t)
	unsafeArchives(t, read(t, plain))
	check(t, filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".resomatcha-") {
			return fmt.Errorf("leaked temporary path %s", p)
		}
		return err
	}))
}

func absolute(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	check(t, err)
	return a
}
