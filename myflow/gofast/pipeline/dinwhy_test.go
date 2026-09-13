package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestWhyDinWrong separates the two possible causes on the one delivery that resolves WRONG: a bad Z6d, or
// a correct Z6d against a mis-ordered Aq. Prints which Aq key the TRUTH's index implies versus the key our
// accumulator actually landed on.
func TestWhyDinWrong(t *testing.T) {
	raw, err := os.ReadFile("../captures/vendor_f3_dump.vendor-1.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if json.Unmarshal(raw, &cap) != nil {
		t.Skip("bad capture")
	}
	s, err := SolveChecks(cap.Script)
	if err != nil {
		t.Fatalf("SolveChecks: %v", err)
	}
	t.Logf("checks: inline=%d nested=%d  InitAssumed=%v  init=%v", len(s.Inline), len(s.Nested), s.InitAssumed, s.Init)
	truth, _ := json.Marshal(cap.Din)
	for _, pt := range s.ProgramTables() {
		truthIdx := -1
		for i, c := range pt.Cands {
			b, _ := json.Marshal(c)
			if string(b) == string(truth) {
				truthIdx = i
			}
		}
		if truthIdx < 0 {
			continue
		}
		// idx = len(Cands)-1-pos  =>  pos = len(Cands)-1-idx
		wantPos := len(pt.Cands) - 1 - truthIdx
		t.Logf("truth at cand[%d] => needs Aq pos %d => key %v", truthIdx, wantPos, pt.Aq[wantPos])
		for i, k := range pt.Aq {
			t.Logf("   Aq[%d] = %v", i, k)
		}
		got, idx, z6d, derr := s.Din()
		_ = got
		t.Logf("we computed Z6d=%v -> Aq pos %d -> cand[%d] (err=%v)", z6d, len(pt.Cands)-1-idx, idx, derr)
		t.Logf("VERDICT: %s", map[bool]string{
			true:  "our Z6d matched a DIFFERENT Aq key -> accumulator value is wrong",
			false: "our Z6d equals the truth's key -> the Aq ORDER/mapping is wrong",
		}[z6d != pt.Aq[wantPos] && -z6d != pt.Aq[wantPos]])
	}
}
