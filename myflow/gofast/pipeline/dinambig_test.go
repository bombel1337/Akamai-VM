package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestDinLandingsAreAmbiguous asks WHY static din came back WRONG rather than refusing on a current
// delivery, because the answer decides the fix.
//
// Din() accepts the FIRST (table, arm, permutation) whose accumulator lands on any Aq value, and counts
// a negation as a landing too (`val != v && val != -v`). There is no uniqueness check. So either:
//
//	MULTIPLE distinct candidates land -> the result is ambiguous and Din() silently picks one. The fix is
//	  to refuse on disagreement, turning WRONG into `refused`, which corpus_test calls the always-correct
//	  fallback.
//	ONE candidate lands, and it is the wrong one -> uniqueness checking would change nothing, and the bug
//	  is upstream in arm resolution or the push-position -> Ht index mapping.
//
// This reports which, against the capture whose recorded truth the extractor disagrees with.
func TestDinLandingsAreAmbiguous(t *testing.T) {
	const capture = "../captures/vendor_f3_dump.vendor-1.json"

	raw, err := os.ReadFile(capture)
	if err != nil {
		t.Skipf("no capture at %s: %v", capture, err)
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if uerr := json.Unmarshal(raw, &cap); uerr != nil {
		t.Fatalf("capture json: %v", uerr)
	}
	if cap.Script == "" {
		t.Skip("capture carries no script")
	}
	t.Logf("script %d bytes; recorded truth din = %v", len(cap.Script), cap.Din)

	s, serr := SolveChecks(cap.Script)
	if serr != nil {
		t.Fatalf("SolveChecks: %v", serr)
	}
	t.Logf("InitAssumed=%v  HasAq=%v", s.InitAssumed, s.HasAq())

	// Enumerate EVERY landing rather than stopping at the first, exactly as Din() would have walked them.
	type landing struct {
		idx  int
		z6d  float64
		cand []int
	}
	var all []landing
	perms := permutations(s.nestedIndices())
	for ti, pt := range s.ProgramTables() {
		s.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, _ := s.apply(choice, perm)
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for pos, val := range pt.Aq {
					if val != v && val != -v {
						continue
					}
					idx := len(pt.Cands) - 1 - pos
					if idx >= 0 && idx < len(pt.Cands) {
						all = append(all, landing{idx: idx, z6d: v, cand: pt.Cands[idx]})
					}
				}
			}
			return false // never stop: we want the full set
		})
		_ = ti
	}

	if len(all) == 0 {
		t.Logf("NO landings at all — Din() would have refused here, so the WRONG came from another path")
		return
	}

	// distinct candidate tables among the landings
	distinct := map[string]landing{}
	for _, l := range all {
		b, _ := json.Marshal(l.cand)
		distinct[string(b)] = l
	}
	t.Logf("landings: %d total, %d DISTINCT candidate table(s)", len(all), len(distinct))

	truth, _ := json.Marshal(cap.Din)
	matchesTruth := false
	for k, l := range distinct {
		mark := ""
		if k == string(truth) {
			mark = "  <-- MATCHES THE RECORDED TRUTH"
			matchesTruth = true
		}
		t.Logf("  Ht idx %d  z6d %v  %s%s", l.idx, l.z6d, k, mark)
	}

	switch {
	case len(distinct) > 1 && matchesTruth:
		t.Logf("VERDICT: AMBIGUOUS — the correct table IS among the landings, and Din() picked a different " +
			"one because it stops at the first match. Refusing on disagreement would convert WRONG to refused.")
	case len(distinct) > 1:
		t.Logf("VERDICT: AMBIGUOUS, and the truth is NOT among the landings — refusing on disagreement is " +
			"still correct, but something upstream is also wrong.")
	case matchesTruth:
		t.Logf("VERDICT: a single landing that IS the truth — the WRONG must come from a later step.")
	default:
		t.Logf("VERDICT: a SINGLE landing and it is WRONG — uniqueness checking would not help; the bug is " +
			"upstream in arm resolution or the push-position -> Ht index mapping.")
	}
}
