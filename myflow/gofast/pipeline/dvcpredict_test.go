package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// dvcLetterOf (the check -> letter map derived in cont.129/130) now lives in dvc.go, next to the
// prediction that uses it.

var dvcFixtures = []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"}

func loadDvcFixture(p string) (script, dvc string, ok bool) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", "", false
	}
	var cap struct {
		Script string `json:"script"`
		Dvc    string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.Dvc == "" {
		return "", "", false
	}
	return cap.Script, cap.Dvc, true
}

// TestPredictDvc derives dvc from the delivery script alone and compares it with what the capture used.
//
// dvc is the LETTER TRACE of the same checks whose ARITHMETIC trace is Z6d (cont.128): each check appends
// its letter, then '+' when the check passes. A clean environment passes every check, so the string is
// letter+'+' repeated in execution order.
//
// Several orderings can satisfy the arithmetic when operations commute, and those differ in dvc. This
// reports every ordering's prediction, so it is visible whether the correct dvc is among them and whether
// a canonical choice exists.
func TestPredictDvc(t *testing.T) {
	for _, p := range dvcFixtures {
		script, want, ok := loadDvcFixture(p)
		if !ok {
			continue
		}
		orders := allSolvedOrders(t, script, 400)
		if len(orders) == 0 {
			t.Logf("%-24s no solved ordering", p)
			continue
		}
		matchAt := -1
		var preds []string
		for i, ord := range orders {
			str, ok := dvcString(ord)
			if !ok {
				continue
			}
			preds = append(preds, str)
			if str == want && matchAt < 0 {
				matchAt = i
			}
		}
		switch {
		case matchAt == 0:
			t.Logf("%-24s MATCH on the FIRST ordering   %s", p, want)
		case matchAt > 0:
			t.Logf("%-24s match on ordering %d of %d (first was %s)", p, matchAt, len(preds), preds[0])
		default:
			t.Logf("%-24s NO MATCH among %d orderings", p, len(preds))
			t.Logf("     want %s", want)
			for i, pr := range preds {
				if i >= 3 {
					break
				}
				t.Logf("     got  %s", pr)
			}
		}
	}
}

// TestPredictDvcForcedOrder is the shipping path: PredictDvc runs the checks in the MEASURED execution
// order (cont.132) instead of searching, so a delivery yields ONE dvc rather than a candidate set.
//
// Emitting a wrong token is worse than emitting none — akamai cannot inverse-transpose the grid either
// way, and a wrong one burns the session silently. So the contract is: match, or return no forced answer.
//
// cap2 is the known exception cont.132 recorded. Its correct ordering is 4,1,2,5,3, which does not fit
// the pattern the other deliveries share, and the mismatch is ARITHMETIC, not a letter-map artifact: with
// the forced order no assignment of the divisor candidates lands the accumulator on an Aq key at all. It
// must therefore come back ambiguous, with the true string still among the candidates.
func TestPredictDvcForcedOrder(t *testing.T) {
	// forcedWorks is false only for the delivery whose nested order cont.132 measured as not fitting.
	forcedWorks := map[string]bool{
		"../sandbox_dump.json":  true,
		"../sandbox_dump3.json": true,
		"../sandbox_dump5.json": true,
		"../cap2.json":          false,
	}
	for _, p := range dvcFixtures {
		script, want, ok := loadDvcFixture(p)
		if !ok {
			continue
		}
		got, cands, err := PredictDvc(script)
		if err != nil {
			t.Errorf("%-24s %v", p, err)
			continue
		}
		if !forcedWorks[p] {
			// The generator must not guess here, and the true answer must stay reachable.
			if got != "" {
				t.Errorf("%-24s expected no forced order (cont.132), got %s", p, got)
			}
			inCands := false
			for _, c := range cands {
				if c == want {
					inCands = true
				}
			}
			if !inCands {
				t.Errorf("%-24s true dvc %s is not among the %d candidates", p, want, len(cands))
			}
			t.Logf("%-24s AMBIGUOUS as expected: %d candidates, true string among them", p, len(cands))
			continue
		}
		if got != want {
			t.Errorf("%-24s forced order gives %q, want %s (%d candidates)", p, got, want, len(cands))
			continue
		}
		if len(cands) != 0 {
			t.Errorf("%-24s returned %d candidates alongside a forced answer; the search should be skipped", p, len(cands))
		}
		t.Logf("%-24s MATCH  %s", p, got)
	}
}
