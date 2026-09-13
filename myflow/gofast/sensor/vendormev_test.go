package sensor

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestVendorMevSpanAtClearingAge asks one question: in a session that CLEARED with a third post ~67s
// old, does the mouse stream SPAN the session, or cluster early the way ours does?
//
// It matters because our own stream does not scale with session age at all. TestSessionAgeIsControllable
// shows mevl fixed at 99051 and rows fixed at 24 whether the post claims 4s, 67s or 172s. So telling a
// caller to pass an older anchorMs would produce a payload claiming to be 67s old whose last pointer
// sample sits at t~2-4s — potentially a NEW contradiction rather than a fix.
//
// Reads the payloads dumped by `vendor accept --only vendor --dump` (written with an arm suffix, e.g.
// vendor_f3_dump.vendor-1.json). Logs rather than asserts: this is a reference measurement.
func TestVendorMevSpanAtClearingAge(t *testing.T) {
	const dump = "../vendor_f3_dump.vendor-1.json"

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Skipf("no vendor dump at %s: %v", dump, err)
	}
	var top map[string]json.RawMessage
	if uerr := json.Unmarshal(raw, &top); uerr != nil {
		t.Fatalf("dump json: %v", uerr)
	}

	// pull every v3 payload out of the document, wherever it sits
	var payloads []string
	var walk func(json.RawMessage)
	seen := map[string]bool{}
	walk = func(m json.RawMessage) {
		var s string
		if json.Unmarshal(m, &s) == nil {
			if strings.HasPrefix(s, "3;0;1;") && !seen[s] {
				seen[s] = true
				payloads = append(payloads, s)
			}
			return
		}
		var arr []json.RawMessage
		if json.Unmarshal(m, &arr) == nil {
			for _, e := range arr {
				walk(e)
			}
			return
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(m, &obj) == nil {
			for _, e := range obj {
				walk(e)
			}
		}
	}
	for _, v := range top {
		walk(v)
	}
	if len(payloads) == 0 {
		t.Skip("no v3 payloads in the dump")
	}

	sd, _, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		t.Skipf("delivery: %v", derr)
	}
	t.Logf("vendor dump: %d payloads, transpose key=%d", len(payloads), sd.Key)

	for i, pl := range payloads {
		d := DecodeV3(pl)
		if !d.OK {
			t.Logf("  post%d: decode failed", i)
			continue
		}
		grid := InvTransposeGrid(d.Plain, sd.Key)
		get := func(k string) string {
			v, ok := GetGridField(grid, k)
			if !ok {
				return ""
			}
			return strings.Trim(v, `"`)
		}
		mev := get("mev")
		rows := 0
		minT, maxT := -1, -1
		if mev != "" {
			for _, r := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
				c := strings.Split(r, ",")
				if len(c) < 5 {
					continue
				}
				rows++
				tv, e := strconv.Atoi(c[2])
				if e != nil {
					continue
				}
				if minT < 0 || tv < minT {
					minT = tv
				}
				if tv > maxT {
					maxT = tv
				}
			}
		}
		t.Logf("  post%d: f3=%s ssts=%s mevl=%s rows=%d mev t-range=[%d..%d]",
			i, strings.Split(pl, ";")[3], get("ssts"), get("mevl"), rows, minT, maxT)
	}
	// Measured from the failing run's decoded post2, not estimated: 20 rows, t-range [2106..2410]
	// against ssts=4243 — the stream ends 1833ms BEFORE the post, where every cleared reference ends
	// within 0-1ms of it.
	t.Logf("ours for comparison: ssts 4243, mevl 72043, 20 rows, t-range [2106..2410] (gap to ssts = 1833ms)")
}
