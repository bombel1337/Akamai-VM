package sensor

import (
	"strconv"
	"testing"
)

// TestVendorCounterRates prints the cleared vendor session's counters ALONGSIDE its own clock, so the
// relationship between "how long has this session been alive" and "how much movement has it accumulated"
// can be measured rather than modelled.
//
// This is the diagnostic behind the ssts/mevl derivations: the counters were previously ramped from
// postIdx (mevl = base * 2^(postIdx-2)), which can only be right for one posting pace. If mevl is really
// an accumulator over wall-clock time, mevl/ssts should be far steadier across posts than mevl itself.
//
//	go test ./sensor -run TestVendorCounterRates -v -count=1
func TestVendorCounterRates(t *testing.T) {
	fx := loadFixtureForTest(t)
	num := func(f map[string]string, k string) float64 {
		v, err := strconv.ParseFloat(f[k], 64)
		if err != nil {
			return 0
		}
		return v
	}
	t.Logf("%-5s %10s %10s %8s %12s %12s %10s %10s", "post", "ssts", "delt", "mc", "mevl", "tovl", "mevl/ssts", "mc/ssts")
	for _, p := range fx.Posts {
		f, err := FlattenGrid(p.Canonical)
		if err != nil {
			t.Fatalf("post%d flatten: %v", p.Index, err)
		}
		ssts, mevl, mc := num(f, "mst.ssts"), num(f, "mst.mevl"), num(f, "mst.mc")
		var rate, mcRate float64
		if ssts > 0 {
			rate, mcRate = mevl/ssts, mc/ssts*1000
		}
		t.Logf("%-5d %10.0f %10.0f %8.0f %12.0f %12.0f %10.2f %10.2f",
			p.Index, ssts, num(f, "mst.delt"), mc, mevl, num(f, "mst.tovl"), rate, mcRate)
	}
}
