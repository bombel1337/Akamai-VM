package sensor

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestMouseScheduleAcrossCapturedSessions reports the mev sampling schedule from every captured session
// that CLEARED, so the rule can be DERIVED rather than invented.
//
// The open question (RE_STATE cont.35): rows accrue at fixed absolute times and the newest lands 0-1ms
// before ssts, but the rate is not uniform — the long capture shows 21 rows over 390ms then 3 more over
// 377ms. One sample cannot pin that. This prints both captures side by side: a ~10s session and a ~172s
// one, from the same machine and browser.
//
//	go test ./sensor -run TestMouseScheduleAcrossCapturedSessions -v -count=1
func TestMouseScheduleAcrossCapturedSessions(t *testing.T) {
	const scratch = `C:\Users\przyg\AppData\Local\Temp\claude\c--Users-przyg-Desktop-GitHub-Akamai-VM\f1491915-2d17-4c0b-94a1-9140640ac89c\scratchpad`

	for _, c := range []struct{ label, file string }{
		{"SHORT capture", scratch + `\win_short_payloads.json`},
		{"LONG capture", scratch + `\win_cleared_payloads.json`},
	} {
		raw, err := os.ReadFile(c.file)
		if err != nil {
			t.Logf("%s: unavailable (%v)", c.label, err)
			continue
		}
		var payloads []string
		if json.Unmarshal(raw, &payloads) != nil || len(payloads) == 0 {
			t.Logf("%s: no payloads", c.label)
			continue
		}
		sd, _, derr := DeliveryFromPayloads(payloads)
		if derr != nil {
			t.Logf("%s: delivery: %v", c.label, derr)
			continue
		}
		t.Logf("=== %s: %d posts, transpose key=%d ===", c.label, len(payloads), sd.Key)

		for i, pl := range payloads {
			d := DecodeV3(pl)
			if !d.OK {
				t.Logf("  p%d: decode failed", i)
				continue
			}
			g := InvTransposeGrid(d.Plain, sd.Key)
			get := func(k string) string {
				v, ok := GetGridField(g, k)
				if !ok {
					return ""
				}
				return strings.Trim(v, `"`)
			}
			ssts, _ := strconv.Atoi(get("ssts"))
			mev := get("mev")
			if mev == "" {
				t.Logf("  p%d: f3=%-6s ssts=%-7d rows=0  mevl=%s (idle)",
					i, strings.Split(pl, ";")[3], ssts, get("mevl"))
				continue
			}
			var ts []int
			for _, r := range strings.Split(strings.TrimSuffix(mev, ";"), ";") {
				f := strings.Split(r, ",")
				if len(f) < 5 {
					continue
				}
				if v, e := strconv.Atoi(f[2]); e == nil {
					ts = append(ts, v)
				}
			}
			if len(ts) == 0 {
				continue
			}
			first, last := ts[0], ts[len(ts)-1]
			span := last - first
			rate := 0.0
			if span > 0 {
				rate = float64(len(ts)-1) / (float64(span) / 1000.0)
			}
			t.Logf("  p%d: f3=%-6s ssts=%-7d rows=%-3d t=[%d..%d] span=%-6d gap=%-4d rate=%.1f/s mevl=%s mc=%s",
				i, strings.Split(pl, ";")[3], ssts, len(ts), first, last, span, ssts-last, rate,
				get("mevl"), get("mc"))
		}
	}
	t.Logf("ours (failing): ssts=4243 rows=20 t=[2106..2410] span=304 gap=1833")
}
