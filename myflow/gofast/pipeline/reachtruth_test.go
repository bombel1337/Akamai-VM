package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestReachTruthKey asks whether ANY (init, arm choice, nested ordering) reaches the Aq key the TRUTH
// requires, on the delivery that resolved confidently wrong.
//
// We land on Aq[1] (2.835357804e9) and return cand[3]; the truth is cand[2], which needs Aq[2]
// (6.9945825e7). Both keys are in the table, so the Aq parse is fine here — unlike cont.136/137's
// delivery, where nothing landed at all. That leaves two possibilities and this separates them:
//
//	target REACHABLE   -> the arithmetic model is fine and only the SELECTION is wrong
//	target UNREACHABLE -> an operand or the check set is wrong on the ten-check class
func TestReachTruthKey(t *testing.T) {
	const target = 6.9945825e7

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
	t.Logf("inline=%d nested=%d  target=%.0f", len(s.Inline), len(s.Nested), target)

	// init candidates: small integers plus every numeric-table entry, as cont.136 did
	var inits []float64
	for i := 0; i <= 64; i++ {
		inits = append(inits, float64(i))
	}
	for _, tab := range s.Tables {
		for _, v := range tab {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				inits = append(inits, v)
			}
		}
	}
	t.Logf("init candidates: %d", len(inits))

	perms := permutations(s.nestedIndices())
	hit := false
	tried := 0
	for _, init := range inits {
		probe := *s
		probe.Init, probe.InitAssumed = init, false
		probe.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, _ := probe.apply(choice, perm)
				tried++
				if v == target || -v == target {
					t.Logf("*** REACHED target with init=%v", init)
					hit = true
					return true
				}
			}
			return false
		})
		if hit {
			break
		}
	}
	t.Logf("combinations tried: %d", tried)
	if hit {
		t.Logf("VERDICT: REACHABLE — the arithmetic is fine; the SELECTION picks the wrong landing")
	} else {
		t.Logf("VERDICT: UNREACHABLE — an operand or the check set is wrong on this class")
	}
}
