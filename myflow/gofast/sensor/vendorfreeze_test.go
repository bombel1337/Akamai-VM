package sensor

import (
	"sort"
	"testing"
)

// TestVendorLatePostsDiff asks whether the fixture's frozen tail (posts 4-7 carry identical ssts, delt,
// mc, mevl and tovl) is a real property of the script or an artifact of the capture.
//
// It matters for the ssts derivation: if the vendor's session clock genuinely stops advancing while the
// user is idle, then ssts is the time of the LAST COLLECTED EVENT, not the wall-clock age of the session
// at send time — and deriving ssts = sendMs - anchorMs would be wrong in the idle case.
//
// A capture artifact (the same payload recorded four times) looks like: every field identical.
// A real freeze looks like: the counters frozen but the per-post fields (sequence numbers, the payload's
// own timestamps, ajr/ajt) still moving.
//
//	go test ./sensor -run TestVendorLatePostsDiff -v -count=1
func TestVendorLatePostsDiff(t *testing.T) {
	fx := loadFixtureForTest(t)
	if len(fx.Posts) < 6 {
		t.Skipf("fixture has %d posts, need the frozen tail", len(fx.Posts))
	}
	grids := make([]map[string]string, len(fx.Posts))
	for i, p := range fx.Posts {
		f, err := FlattenGrid(p.Canonical)
		if err != nil {
			t.Fatalf("post%d flatten: %v", p.Index, err)
		}
		grids[i] = f
	}
	for i := 5; i < len(fx.Posts); i++ {
		a, b := grids[i-1], grids[i]
		var diff []string
		for k, av := range a {
			if bv, ok := b[k]; !ok || bv != av {
				diff = append(diff, k)
			}
		}
		for k := range b {
			if _, ok := a[k]; !ok {
				diff = append(diff, k+" (added)")
			}
		}
		sort.Strings(diff)
		t.Logf("post%d -> post%d: %d fields differ", i-1, i, len(diff))
		for _, k := range diff {
			av, bv := a[k], b[k]
			if len(av) > 60 {
				av = av[:60] + "..."
			}
			if len(bv) > 60 {
				bv = bv[:60] + "..."
			}
			t.Logf("    %-14s %s  ->  %s", k, av, bv)
		}
		if fx.Posts[i-1].SensorData != "" && fx.Posts[i-1].SensorData == fx.Posts[i].SensorData {
			t.Logf("    !! post%d and post%d are the SAME BYTES on the wire (duplicate capture)", i-1, i)
		}
	}
}
