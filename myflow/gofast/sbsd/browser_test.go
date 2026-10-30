package sbsd

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSetChromeF1ea moves build f1ea's 154 template to 156 and checks every version-bearing signal against what
// bypass.fast's 156 bodies of the same build send (runs\ab156-1030, 10-30): the page's values at shift 65, the
// worker's at 67, and the same values plain (a plain build). Device values stay untouched.
func TestSetChromeF1ea(t *testing.T) {
	const (
		ua154     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36"
		ua156     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
		full154   = `[{"brand":"Chromium","version":"154.0.8037.93"},{"brand":"Google Chrome","version":"154.0.8037.93"},{"brand":"Not A(Brand","version":"99.0.0.0"}]`
		full156   = `[{"brand":"Not:A-Brand","version":"8.0.0.0"},{"brand":"Chromium","version":"156.0.8078.48"},{"brand":"Google Chrome","version":"156.0.8078.48"}]`
		brands154 = `[{"brand":"Chromium","version":"154"},{"brand":"Google Chrome","version":"154"},{"brand":"Not A(Brand","version":"99"}]`
		brands156 = `[{"brand":"Not:A-Brand","version":"8"},{"brand":"Chromium","version":"156"},{"brand":"Google Chrome","version":"156"}]`
		gpu       = "ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 (0x00002504) Direct3D11 vs_5_0 ps_5_0, D3D11)"
	)
	cases := [][2]string{
		{ua154, ua156},
		{strings.TrimPrefix(ua154, "Mozilla/"), strings.TrimPrefix(ua156, "Mozilla/")},
		{"154.0.8037.93", "156.0.8078.48"},
		{full154, full156},
		{brands154, brands156},
		{"19.0.0", "19.0.0"},
		{"Windows", "Windows"},
		{gpu, gpu},
	}
	for _, k := range []int{0, 65, 67} {
		f := &FirstPost{}
		for i, c := range cases {
			f.Signals = append(f.Signals, KV{Key: string(rune('a' + i)), Raw: JSString(shiftAlpha(c[0], k))})
		}
		f.Signals = append(f.Signals, KV{Key: "n", Raw: json.RawMessage("154")}) // a number is never a version
		n, err := f.SetChrome("156")
		if err != nil {
			t.Fatal(err)
		}
		if n != 5 {
			t.Errorf("shift %d: %d signals rewritten, want 5", k, n)
		}
		for i, c := range cases {
			var got string
			json.Unmarshal(f.Signals[i].Raw, &got)
			if got = shiftAlpha(got, -k); got != c[1] {
				t.Errorf("shift %d: %q\n  got  %s\n  want %s", k, c[0], got, c[1])
			}
		}
		if string(f.Signals[len(cases)].Raw) != "154" {
			t.Errorf("shift %d: the number changed to %s", k, f.Signals[len(cases)].Raw)
		}
		// on the target already: nothing to do
		if n, _ := f.SetChrome("156"); n != 0 {
			t.Errorf("shift %d: a second pass rewrote %d signals", k, n)
		}
	}
	if _, err := (&FirstPost{}).SetChrome("99"); err == nil {
		t.Error("a major with no UA-CH profile was accepted")
	}
}
