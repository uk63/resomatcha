package input

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
)

func decodeNumberMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	return m
}

func TestParseJSONInt(t *testing.T) {
	m := decodeNumberMap(t, `{"ok":48000,"neg":-12,"dec":48000.9,"dec0":48000.0,"ovf":9999999999999999999999,"str":"48000","oops":"oops","nilv":null,"boolv":true,"arr":[1]}`)
	if v, err := ParseJSONInt(m, "missing", 44100); err != nil || v != 44100 {
		t.Fatalf("missing: got (%d, %v)", v, err)
	}
	if v, err := ParseJSONInt(m, "ok", 0); err != nil || v != 48000 {
		t.Fatalf("ok: got (%d, %v)", v, err)
	}
	if v, err := ParseJSONInt(m, "neg", 0); err != nil || v != -12 {
		t.Fatalf("neg: got (%d, %v)", v, err)
	}
	for _, k := range []string{"dec", "dec0", "ovf", "str", "oops", "nilv", "boolv", "arr"} {
		if v, err := ParseJSONInt(m, k, 48000); err == nil {
			t.Errorf("ParseJSONInt(%s) unexpectedly succeeded with %d", k, v)
		}
	}
	// Direct float64 inputs (non-JSON callers)
	if v, err := ParseJSONInt(map[string]any{"x": float64(48000)}, "x", 0); err != nil || v != 48000 {
		t.Fatalf("float64 exact int failed: (%d, %v)", v, err)
	}
	for _, bad := range []float64{48000.9, math.NaN(), math.Inf(1), math.Inf(-1), 1e30} {
		if _, err := ParseJSONInt(map[string]any{"x": bad}, "x", 0); err == nil {
			t.Errorf("ParseJSONInt(float64 %v) unexpectedly succeeded", bad)
		}
	}
	if p, err := ParseJSONIntPtr(m, "missing"); err != nil || p != nil {
		t.Fatalf("ParseJSONIntPtr(missing): got (%v, %v)", p, err)
	}
	if p, err := ParseJSONIntPtr(m, "ok"); err != nil || p == nil || *p != 48000 {
		t.Fatalf("ParseJSONIntPtr(ok): got (%v, %v)", p, err)
	}
	if _, err := ParseJSONIntPtr(m, "nilv"); err == nil {
		t.Errorf("ParseJSONIntPtr(null) unexpectedly succeeded")
	}
}

func TestParseJSONFloat(t *testing.T) {
	m := decodeNumberMap(t, `{"int":50,"dec":-35.5,"ovf":1e400,"str":"50","oops":"oops","nilv":null,"boolv":false}`)
	if v, err := ParseJSONFloat(m, "missing", 100); err != nil || v != 100 {
		t.Fatalf("missing: got (%v, %v)", v, err)
	}
	if v, err := ParseJSONFloat(m, "int", 0); err != nil || v != 50 {
		t.Fatalf("int: got (%v, %v)", v, err)
	}
	if v, err := ParseJSONFloat(m, "dec", 0); err != nil || v != -35.5 {
		t.Fatalf("dec: got (%v, %v)", v, err)
	}
	for _, k := range []string{"ovf", "str", "oops", "nilv", "boolv"} {
		if v, err := ParseJSONFloat(m, k, 100); err == nil {
			t.Errorf("ParseJSONFloat(%s) unexpectedly succeeded with %v", k, v)
		}
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := ParseJSONFloat(map[string]any{"x": bad}, "x", 0); err == nil {
			t.Errorf("ParseJSONFloat(%v) unexpectedly succeeded", bad)
		}
	}
}

func TestParseJSONBoolAndString(t *testing.T) {
	m := decodeNumberMap(t, `{"bt":true,"bf":false,"bstr":"true","bnum":1,"bnil":null,"s":" enhanced ","empty":"  ","snum":42}`)
	if v, err := ParseJSONBool(m, "missing", true); err != nil || !v {
		t.Fatalf("bool missing: (%v, %v)", v, err)
	}
	if v, err := ParseJSONBool(m, "bt", false); err != nil || !v {
		t.Fatalf("bool true: (%v, %v)", v, err)
	}
	if v, err := ParseJSONBool(m, "bf", true); err != nil || v {
		t.Fatalf("bool false: (%v, %v)", v, err)
	}
	for _, k := range []string{"bstr", "bnum", "bnil"} {
		if _, err := ParseJSONBool(m, k, false); err == nil {
			t.Errorf("ParseJSONBool(%s) unexpectedly succeeded", k)
		}
	}
	if v, err := ParseJSONString(m, "s", "", false); err != nil || v != "enhanced" {
		t.Fatalf("string trim: (%q, %v)", v, err)
	}
	if _, err := ParseJSONString(m, "empty", "def", false); err == nil {
		t.Errorf("ParseJSONString(empty, allowEmpty=false) unexpectedly succeeded")
	}
	if v, err := ParseJSONString(m, "empty", "def", true); err != nil || v != "" {
		t.Fatalf("ParseJSONString(empty, allowEmpty=true): (%q, %v)", v, err)
	}
	for _, k := range []string{"bnil", "snum", "bt"} {
		if _, err := ParseJSONString(m, k, "def", true); err == nil {
			t.Errorf("ParseJSONString(%s) unexpectedly succeeded", k)
		}
	}
}

func TestParseFormHelpers(t *testing.T) {
	if v, err := ParseFormInt("", "instrument", 0); err != nil || v != 0 {
		t.Fatalf("empty form int: (%d, %v)", v, err)
	}
	if v, err := ParseFormInt(" 3 ", "instrument", 0); err != nil || v != 3 {
		t.Fatalf("valid form int: (%d, %v)", v, err)
	}
	for _, bad := range []string{"1.5", "oops", "9999999999999999999999"} {
		if _, err := ParseFormInt(bad, "instrument", 0); err == nil {
			t.Errorf("ParseFormInt(%q) unexpectedly succeeded", bad)
		}
	}

	if v, err := ParseFormFloat("", "noise", 0); err != nil || v != 0 {
		t.Fatalf("empty form float: (%v, %v)", v, err)
	}
	if v, err := ParseFormFloat("-60", "noise", 0); err != nil || v != -60 {
		t.Fatalf("valid form float: (%v, %v)", v, err)
	}
	for _, bad := range []string{"NaN", "Inf", "-Inf", "1e400", "oops"} {
		if _, err := ParseFormFloat(bad, "noise", 0); err == nil {
			t.Errorf("ParseFormFloat(%q) unexpectedly succeeded", bad)
		}
	}

	if v, err := ParseFormBool("", "reference", false); err != nil || v {
		t.Fatalf("empty form bool: (%v, %v)", v, err)
	}
	for _, tru := range []string{"1", "true", "TRUE", "yes", "on"} {
		if v, err := ParseFormBool(tru, "reference", false); err != nil || !v {
			t.Errorf("ParseFormBool(%q): (%v, %v)", tru, v, err)
		}
	}
	for _, fls := range []string{"0", "false", "FALSE", "no", "off"} {
		if v, err := ParseFormBool(fls, "reference", true); err != nil || v {
			t.Errorf("ParseFormBool(%q): (%v, %v)", fls, v, err)
		}
	}
	for _, bad := range []string{"maybe", "2", "oops"} {
		if _, err := ParseFormBool(bad, "reference", false); err == nil {
			t.Errorf("ParseFormBool(%q) unexpectedly succeeded", bad)
		}
	}
}
