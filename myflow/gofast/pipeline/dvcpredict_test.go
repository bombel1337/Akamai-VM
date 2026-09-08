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

// The shipping path's contract — PredictDvc reproduces a delivery's dvc exactly or refuses — now lives in
// dvcexecorder_test.go's TestPredictDvcMatchesRecorded, which discovers every capture carrying a recorded dvc
// instead of listing four here.
//
// TestPredictDvcForcedOrder used to sit here and asserted the opposite for cap2: that it MUST come back
// ambiguous, because the execution order was looked up by the NUMBER of nested checks and cap2 did not fit
// (cont.132). The order is now read from the owner functions' call sites (dvcorder.go, cont.136) and cap2
// resolves, so the test was asserting a limitation rather than a requirement. Removed rather than adapted:
// a hardcoded fixture list plus a per-delivery exception map is exactly the shape that let one delivery's
// behaviour be pinned as if it were the contract.
