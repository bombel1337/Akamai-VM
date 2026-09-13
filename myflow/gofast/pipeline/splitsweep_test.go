package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestSplitSweep moves the inline/nested boundary across every admissible position on deliveries that
// REFUSE, and reports whether any split lands on an Aq key.
//
// Motivation: cap2 (resolves) and sensor-values-key-fixed (refuses) carry the IDENTICAL eleven operands
// and the same init; they differ only in where the accumulator declaration splits them — 6/5 vs 5/6. The
// split is derived from source position, so if that offset is wrong the checks are mis-classified and no
// ordering can land.
func TestSplitSweep(t *testing.T) {
	for _, p := range []string{
		"../sensor-values-key-fixed.json",
		"../sensor-values-auth-baseline.json",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct{ Script string }
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		s, err := SolveChecks(cap.Script)
		if err != nil {
			continue
		}
		all := append(append([]SolvedCheck{}, s.Inline...), s.Nested...)
		t.Logf("=== %s  %d checks total (current split %d/%d)", p, len(all), len(s.Inline), len(s.Nested))

		var aq []float64
		for _, pt := range s.ProgramTables() {
			aq = append(aq, pt.Aq...)
		}
		hitAny := false
		for cut := 0; cut <= len(all); cut++ {
			probe := *s
			probe.Inline = append([]SolvedCheck{}, all[:cut]...)
			probe.Nested = append([]SolvedCheck{}, all[cut:]...)
			probe.InitAssumed = false
			if len(probe.Nested) > 8 {
				continue // permutation blow-up; current data never needs it
			}
			perms := permutations(probe.nestedIndices())
			landed := false
			probe.walkArms(func(choice []int) bool {
				for _, perm := range perms {
					v, _ := probe.apply(choice, perm)
					if math.IsNaN(v) || math.IsInf(v, 0) {
						continue
					}
					for _, k := range aq {
						if v == k || -v == k {
							t.Logf("    split %d/%d LANDS on %v", cut, len(all)-cut, k)
							landed, hitAny = true, true
							return true
						}
					}
				}
				return false
			})
			_ = landed
		}
		if !hitAny {
			t.Logf("    no split point lands on any Aq key")
		}
	}
}
