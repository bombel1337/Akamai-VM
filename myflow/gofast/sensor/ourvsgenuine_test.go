package sensor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestOursVsGenuineWindows dumps the grids we POSTED next to the ones a real Windows Chrome posted in a
// session that CLEARED, so they can be compared field by field.
//
// This is the only reference that cannot be wrong about what a passing payload looks like on this
// machine: same site, same browser, same day, _abck observed at ~0~. Both sides are decoded here and
// written out; the comparison itself is printed rather than asserted, because a difference is not
// automatically a defect — behaviour fields and timings MUST differ between sessions.
//
//	go test ./sensor -run TestOursVsGenuineWindows -v -count=1
func TestOursVsGenuineWindows(t *testing.T) {
	const scratch = `C:\Users\przyg\AppData\Local\Temp\claude\c--Users-przyg-Desktop-GitHub-Akamai-VM\f1491915-2d17-4c0b-94a1-9140640ac89c\scratchpad`

	paths, _ := filepath.Glob(filepath.Join("..", "jsrun", "debug", "post*_sensor.txt"))
	var payloads []string
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if s := strings.TrimSpace(string(b)); strings.HasPrefix(s, "3;0;1;") {
			payloads = append(payloads, s)
		}
	}
	payloads, paths = sameDeliveryGroup(payloads, paths)
	if len(payloads) == 0 {
		t.Skip("no posted sensors saved")
	}
	sd, _, err := DeliveryFromPayloads(payloads)
	if err != nil {
		// See postedajr_test: jsrun/debug is shared scratch state, not a fixture.
		t.Skipf("saved sensors do not form one delivery (%v) — re-run the serve flow to refresh them", err)
	}
	t.Logf("ours: %d posts, transpose key=%d", len(payloads), sd.Key)

	ours := make([]map[string]json.RawMessage, 0, len(payloads))
	for i, pl := range payloads {
		d := DecodeV3(pl)
		if !d.OK {
			t.Fatalf("post%d decode failed", i)
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		out := filepath.Join(scratch, fmt.Sprintf("ours_post%d.json", i))
		_ = os.WriteFile(out, []byte(g), 0o644)
		var obj map[string]json.RawMessage
		if uerr := json.Unmarshal([]byte(g), &obj); uerr != nil {
			t.Fatalf("post%d grid not JSON: %v", i, uerr)
		}
		ours = append(ours, obj)
		t.Logf("  ours post%d: %d keys, f3=%s -> %s", i, len(obj), strings.Split(pl, ";")[3], out)
	}

	// the genuine cleared session, harvested with ghostwire from this same machine
	var genuine []map[string]json.RawMessage
	for i := 0; i < 4; i++ {
		b, gerr := os.ReadFile(filepath.Join(scratch, fmt.Sprintf("win_grid_post%d.json", i)))
		if gerr != nil {
			break
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(b, &obj) != nil {
			break
		}
		genuine = append(genuine, obj)
	}
	if len(genuine) == 0 {
		t.Skip("no genuine Windows capture to compare against")
	}
	t.Logf("genuine: %d posts (a session that CLEARED)", len(genuine))

	// Fields whose value MUST differ between two sessions — comparing them says nothing.
	perSession := map[string]bool{
		"ver": true, "pur": true, "ffl": true, "sts": true, "mst": true, "ajr": true, "ajt": true,
		"mev": true, "kev": true, "pev": true, "tev": true, "vev": true, "if": true, "oev": true,
		"dme": true, "doe": true, "din": true, "dsi": true, "fwd": true, "sww": true, "tcd": true,
		"fpc": true, "s158": true, "s183": true, "wsl": true, "hls": true, "inf": true, "ffs": true,
	}

	for i := range ours {
		if i >= len(genuine) {
			break
		}
		o, g := ours[i], genuine[i]
		t.Logf("=== post%d: ours %d keys vs genuine %d keys ===", i, len(o), len(g))

		var onlyOurs, onlyGen, differ []string
		for k := range o {
			if _, ok := g[k]; !ok {
				onlyOurs = append(onlyOurs, k)
			}
		}
		for k := range g {
			if _, ok := o[k]; !ok {
				onlyGen = append(onlyGen, k)
			}
		}
		for k, ov := range o {
			gv, ok := g[k]
			if !ok || perSession[k] {
				continue
			}
			if string(ov) != string(gv) {
				differ = append(differ, k)
			}
		}
		sort.Strings(onlyOurs)
		sort.Strings(onlyGen)
		sort.Strings(differ)

		if len(onlyOurs) > 0 {
			t.Logf("  FIELDS ONLY WE SEND (genuine omits): %s", strings.Join(onlyOurs, ","))
		}
		if len(onlyGen) > 0 {
			t.Logf("  FIELDS ONLY GENUINE SENDS (we omit): %s", strings.Join(onlyGen, ","))
		}
		if len(differ) == 0 {
			t.Logf("  every comparable field matches the cleared session")
			continue
		}
		t.Logf("  %d comparable field(s) differ:", len(differ))
		for _, k := range differ {
			ov, gv := string(o[k]), string(g[k])
			if len(ov) > 100 {
				ov = ov[:100] + "…"
			}
			if len(gv) > 100 {
				gv = gv[:100] + "…"
			}
			t.Logf("    %-6s ours=%s", k, ov)
			t.Logf("    %-6s gen =%s", "", gv)
		}
	}
}
