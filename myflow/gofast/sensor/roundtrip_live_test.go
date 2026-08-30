package sensor

import (
	"encoding/json"
	"os"
	"testing"
)

// Same question as the fixture test, but against payloads gofast actually POSTED live: is the `dvcprefix`
// bisect arm (substitute nothing, re-derive dvc, re-encode) a byte-exact no-op on our real output? If it
// is, that arm posted the same bytes as the baseline and their differing verdicts cannot be about content.
func TestLiveRoundTripIsNoOp(t *testing.T) {
	raw, err := os.ReadFile("../diff.json")
	if err != nil {
		t.Skip(err)
	}
	var d struct {
		Gofast        []string `json:"gofast"`
		TransposeSeed int      `json:"transposeSeed"`
	}
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Gofast) == 0 {
		t.Skip("no gofast payloads")
	}
	for i, p := range d.Gofast {
		dec := DecodeV3(p)
		if !dec.OK {
			t.Errorf("post%d did not decode", i)
			continue
		}
		grid := InvTransposeGrid(dec.Plain, d.TransposeSeed)
		synced, ok := RecomputeDvc(grid)
		dvcChanged := ok && synced != grid
		round := ReEncode(p, grid, d.TransposeSeed)
		t.Logf("post%d: RecomputeDvc changed=%v   ReEncode identical=%v (len %d -> %d)",
			i, dvcChanged, round == p, len(p), len(round))
	}
}
