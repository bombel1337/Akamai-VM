package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestRelaxArmFindsFaultyOperand relaxes each check's arm in turn over every known operand, and reports
// which single relaxation makes the truth's Aq key reachable. On this delivery the target key is known to
// be present, so a hit names the faulty operand outright.
func TestRelaxArmFindsFaultyOperand(t *testing.T) {
	const target = 6.9945825e7

	raw, err := os.ReadFile("../captures/vendor_f3_dump.vendor-1.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct{ Script string }
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("bad capture")
	}
	s, err := SolveChecks(cap.Script)
	if err != nil {
		t.Fatalf("SolveChecks: %v", err)
	}

	// every operand the model knows about, from the delivery's own tables plus small ints
	var operands []float64
	for i := 0; i <= 64; i++ {
		operands = append(operands, float64(i))
	}
	for _, tab := range s.Tables {
		for _, v := range tab {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				operands = append(operands, v)
			}
		}
	}
	perms := permutations(s.nestedIndices())

	reaches := func(probe CheckSolve) bool {
		found := false
		probe.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, _ := probe.apply(choice, perm)
				if v == target || -v == target {
					found = true
					return true
				}
			}
			return false
		})
		return found
	}

	type site struct {
		where string
		idx   int
	}
	var sites []site
	for i := range s.Inline {
		sites = append(sites, site{"inline", i})
	}
	for i := range s.Nested {
		sites = append(sites, site{"nested", i})
	}

	hits := 0
	for _, st := range sites {
		for _, cand := range operands {
			probe := *s
			probe.Inline = append([]SolvedCheck(nil), s.Inline...)
			probe.Nested = append([]SolvedCheck(nil), s.Nested...)
			probe.InitAssumed = false
			var orig []float64
			if st.where == "inline" {
				orig = probe.Inline[st.idx].Arms
				probe.Inline[st.idx].Arms = []float64{cand}
			} else {
				orig = probe.Nested[st.idx].Arms
				probe.Nested[st.idx].Arms = []float64{cand}
			}
			if len(orig) == 1 && orig[0] == cand {
				continue
			}
			for _, init := range []float64{0, 1} {
				probe.Init = init
				if reaches(probe) {
					t.Logf("*** %s[%d] arms %v -> %v  (init %v) REACHES the target", st.where, st.idx, orig, cand, init)
					hits++
				}
			}
		}
	}
	if hits == 0 {
		t.Logf("VERDICT: no single operand relaxation reaches the target — the check SET is wrong, not one value")
	} else {
		t.Logf("VERDICT: %d single-operand relaxation(s) reach it", hits)
	}
}
