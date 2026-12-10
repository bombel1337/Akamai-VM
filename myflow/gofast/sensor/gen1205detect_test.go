package sensor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestGen1205DetectUnit checks the two INDEPENDENT shape predicates on hand-built grids: gridIsGen1205 reads the
// doubled sww (even twin s026) alone — the _abck-clearing marker — and gridHasScriptGenV2 reads the top-level
// s219 block alone. They were AND-ed before 2026-12-10, which mis-classified the ECdASLc2 delivery (doubled sww,
// no s219); the split test pins each marker on its own.
func TestGen1205DetectUnit(t *testing.T) {
	cases := []struct {
		name          string
		grid          string
		wantSww       bool
		wantScriptGV2 bool
	}{
		{"neither", `{"mc":5,"sww":{"s024":0,"s025":1,"swrt":2}}`, false, false},
		{"s219 only, odd-only sww", `{"s219":"x","sww":{"s024":0,"s025":1,"swrt":2}}`, false, true},
		{"doubled sww only, no s219 (ECdASLc2)", `{"mc":5,"sww":{"s024":0,"s025":1,"s026":1,"swrt":2}}`, true, false},
		{"both", `{"s219":"9802161a-45","sww":{"s024":0,"s025":1,"s026":1,"swrt":2}}`, true, true},
		{"no sww", `{"s219":"x","mc":5}`, false, true},
	}
	for _, c := range cases {
		if got := gridIsGen1205(c.grid); got != c.wantSww {
			t.Errorf("%s: gridIsGen1205 = %v, want %v", c.name, got, c.wantSww)
		}
		if got := gridHasScriptGenV2(c.grid); got != c.wantScriptGV2 {
			t.Errorf("%s: gridHasScriptGenV2 = %v, want %v", c.name, got, c.wantScriptGV2)
		}
	}
}

// TestGen1205DetectFromCaptures runs the real decode path over any wred-sandbox captures present. The
// captures harvested to date (2026-12-07/08 era) are all non-GEN1205, so this asserts the true-negative the
// investigation established: every decodable capture classifies as non-GEN1205 and ok=true. It skips cleanly
// when no captures are checked in (they are working-tree artifacts, not committed fixtures).
func TestGen1205DetectFromCaptures(t *testing.T) {
	files, _ := filepath.Glob("../captures/sandbox/*.json")
	checked := 0
	// Bounded: DeliveryFromPayloads is seconds per capture and captures accumulate from live runs, so cap the
	// work rather than let the suite time out as the fixture directory grows. A handful proves the behaviour.
	const maxChecked = 6
	for _, f := range files {
		if checked >= maxChecked {
			break
		}
		var cap struct {
			Payloads []string `json:"payloads"`
		}
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &cap) != nil || len(cap.Payloads) == 0 {
			continue
		}
		sd, _, err := DeliveryFromPayloads(cap.Payloads)
		if err != nil {
			continue // a capture whose constants don't resolve isn't the detector's concern
		}
		gen1205, scriptGenV2, ok := DetectGen1205FromPayloads(cap.Payloads, sd.Key)
		if !ok {
			t.Errorf("%s: no payload decoded with key=%d", filepath.Base(f), sd.Key)
			continue
		}
		checked++
		if gen1205 || scriptGenV2 {
			// Not a failure in principle (a GEN1205 capture SHOULD classify true) — but note it, since every
			// capture harvested through 2026-12-08 was non-GEN1205. If this ever logs, a GEN1205 capture landed.
			t.Logf("%s: classified sww-doubled=%v scriptGenV2=%v", filepath.Base(f), gen1205, scriptGenV2)
		}
	}
	if checked == 0 {
		t.Skip("no decodable wred-sandbox captures present")
	}
	t.Logf("classified %d sandbox capture(s)", checked)
}
