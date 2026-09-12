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

// winCanonPayloads is where the ghostwire harvest drops a CLEARED session's sensor payloads.
const winCanonPayloads = `C:\Users\przyg\AppData\Local\Temp\claude\c--Users-przyg-Desktop-GitHub-Akamai-VM\f1491915-2d17-4c0b-94a1-9140640ac89c\scratchpad\win_cleared_payloads.json`

// TestWindowsHarvestDecode decodes a session harvested from a REAL Windows Chrome that cleared.
//
// The generator's canonical was captured on a Mac: it reports navigator.platform "MacIntel" while the
// caller's user agent is Windows, a contradiction no real Chrome can produce and one that cannot be
// patched out (splicing a device into a genuine grid breaks a payload that otherwise clears, because
// the grid self-attests its device through derived hashes). wred cannot supply a Windows grid either —
// its profile library is empty and the only builtin is a Mac Chrome.
//
// So this reads a session captured over a debug pipe on the user's own Windows machine, with
// navigator.webdriver false and _abck observed at ~0~, and reports what the grid actually says. It is
// the raw material for a Windows canonical; nothing is written here.
func TestWindowsHarvestDecode(t *testing.T) {
	raw, err := os.ReadFile(winCanonPayloads)
	if err != nil {
		t.Skipf("no harvest at %s: %v", winCanonPayloads, err)
	}
	var payloads []string
	if uerr := json.Unmarshal(raw, &payloads); uerr != nil {
		t.Fatalf("payloads: %v", uerr)
	}
	sd, _, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		t.Fatalf("delivery: %v", derr)
	}
	t.Logf("delivery: transpose key=%d", sd.Key)

	for i, pl := range payloads {
		d := DecodeV3(pl)
		if !d.OK {
			t.Errorf("post%d: decode failed", i)
			continue
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		f3 := strings.Split(pl, ";")[3]
		t.Logf("=== post%d (f3=%s, %d bytes) ===", i, f3, len(pl))

		// the fields that carry the device identity and the locale, plus ajr for the rule check
		for _, k := range []string{"ajr", "ajt", "delt", "mst", "sts", "tovl", "mc", "mevl"} {
			if v, ok := GetGridField(g, k); ok {
				t.Logf("    %-5s %.110s", k, v)
			}
		}
		if v, ok := GetGridField(g, "ajr"); ok {
			emitted, recomputed, shaped := ajrRecompute(strings.Trim(v, `"`))
			switch {
			case !shaped:
				t.Errorf("post%d: ajr not in expected shape", i)
			case emitted != recomputed:
				t.Errorf("post%d: WINDOWS capture's ajr head does not commit to its tail — the rule is wrong", i)
			default:
				t.Logf("    ajr rule HOLDS on this genuine Windows capture")
			}
		}
		// Write the decoded grid out so the device block can be read in full, rather than guessing which
		// sNNN index holds what in this script generation.
		out := filepath.Join(filepath.Dir(winCanonPayloads), fmt.Sprintf("win_grid_post%d.json", i))
		if werr := os.WriteFile(out, []byte(g), 0o644); werr != nil {
			t.Logf("    (could not write %s: %v)", out, werr)
		} else {
			t.Logf("    grid -> %s (%d bytes)", out, len(g))
		}
	}
	_ = sort.Strings
}
