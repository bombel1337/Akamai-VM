package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestDinCandidatesForFailingDelivery prints every Ht candidate and the Aq keys for the capture whose din
// comes back WRONG, so the fault can be placed: wrong index chosen, or the truth absent from Ht entirely.
func TestDinCandidatesForFailingDelivery(t *testing.T) {
	raw, err := os.ReadFile("../captures/vendor_f3_dump.vendor-1.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	s, serr := SolveChecks(cap.Script)
	if serr != nil {
		t.Fatalf("SolveChecks: %v", serr)
	}
	truth, _ := json.Marshal(cap.Din)
	for ti, pt := range s.ProgramTables() {
		t.Logf("program table %d: %d candidates, Aq keys %v", ti, len(pt.Cands), pt.Aq)
		for i, c := range pt.Cands {
			b, _ := json.Marshal(c)
			mark := ""
			if string(b) == string(truth) {
				mark = "   <== THE TRUTH"
			}
			t.Logf("   cand[%d] %s%s", i, trunc(string(b)), mark)
		}
	}
}

func trunc(s string) string {
	if len(s) > 70 {
		return s[:70] + "…"
	}
	return fmt.Sprint(s)
}
