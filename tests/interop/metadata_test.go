//go:build interop

package interop

import (
	"fmt"
	"strings"
	"testing"
)

func metadata(t *testing.T) {
	const header = "GTM1 1 0 3 48000 18\n"
	profile := func(name string, instrument, pickup, axis, mag int) string {
		tag := ""
		if instrument >= 0 {
			tag = fmt.Sprintf("GTM1 1 %d %d 48000 18\n", instrument, pickup)
		}
		return write(t, name, tag+fmt.Sprintf("GTP2 %d 1 0.1 1\n", axis)+strings.Repeat(fmt.Sprintf("%d 1 0\n", mag), 2000))
	}
	a := profile("a", 0, 3, 83, 1)
	b := profile("b", 0, 3, 83, 2)
	c := profile("c", 0, 1, 83, 2)
	old := profile("old", -1, 3, 83, 2)
	bass := profile("bass", 8, 3, 20, 2)
	bass2 := profile("bass2", 8, 3, 20, 3)
	tuning := profile("standard", 7, 3, 20, 3)
	bad := profile("bad", 8, 3, 83, 2)
	ref := write(t, "ref", "GTM1 2 0 3 48000 0\nGTP1 83 1 .1\n"+strings.Repeat("1\n", 23916))
	drop := profile("drop", 10, 3, 65, 1)
	dropD := profile("dropD", 2, 3, 65, 1)
	bassCS := profile("bassCS", 11, 3, 20, 1)
	bassD := profile("bassD", 9, 3, 30, 1)
	verify := func(path string, id, obs, noise int) {
		t.Helper()
		info := inspect(t, path)
		meta, ok := info["capture_metadata"].(map[string]any)
		if !ok {
			t.Fatalf("missing metadata %s", path)
		}
		equal(t, len(meta), 5)
		for k, v := range map[string]int{"instrument": id, "pickup": 3, "method": 1, "rate": 48000, "noise": noise} {
			equal(t, meta[k], any(float64(v)))
		}
		equal(t, info["observations"], any(float64(obs)))
	}
	for path, id := range map[string]int{a: 0, bass: 8, drop: 10, bassCS: 11} {
		verify(path, id, 1, 18)
	}
	for _, pair := range [][2]string{{drop, drop}, {bassCS, bassCS}, {a, b}, {old, old}} {
		render(t, true, pair[0], pair[1], "enhanced", "48000", "1")
	}
	render(t, true, a, ref, "enhanced", "48000", "0")
	render(t, false, a, ref, "enhanced", "48000", "1")
	render(t, false, a, old, "enhanced", "48000", "1")
	render(t, false, a, bad, "enhanced", "48000", "0")
	reject(t, "inspect", bad)
	for _, pair := range [][2]string{{bassCS, bassD}, {drop, dropD}, {a, c}, {a, old}, {a, bass}, {bass, tuning}} {
		reject(t, "merge", "failed", pair[0], pair[1])
	}
	cli(t, "merge", "merged", a, b)
	verify("merged", 0, 2, 18)
	cli(t, "merge", "bassmerged", bass, bass2)
	verify("bassmerged", 8, 2, 18)
	want := strings.Replace(read(t, a), " 0.1 ", " 0.10000000000000001 ", 1)
	equal(t, canonical(t, a), want)
	addAndPack(t, a, want)
	cli(t, "strip-metadata", a, "stripped")
	equal(t, read(t, "stripped"), strings.TrimPrefix(want, header))
	cli(t, "export-gtp1", a, "legacy")
	equal(t, read(t, "legacy"), "GTP1 83 1 0.10000000000000001\n"+strings.Repeat("1\n", 2000))
	cli(t, "annotate", old, "tagged", "--method", "enhanced", "--instrument", "0", "--pickup", "3", "--rate", "48000", "--noise", "18", "--confirm-capture-settings")
	verify("tagged", 0, 1, 18)
	pos := func(value string) string {
		return write(t, "pos"+value, "GTM1 1 0 3 48000 0\n"+positions(918, 0, value, false))
	}
	x, y := pos("1"), pos("2")
	cli(t, "merge-positions", "rich", x, y)
	verify("rich", 0, 72, 0)
	cli(t, "export-gtp2", x, "aggregate")
	verify("aggregate", 0, 36, 0)
	render(t, true, x, y, "enhanced", "48000", "1")
	render(t, false, x, old, "enhanced", "48000", "1")
}
