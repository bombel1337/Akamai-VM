package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestInjectionHarnessPositiveControl proves the injection sweep can actually find a missing check.
//
// Without this, TestInjectTwelfthCheck's "0 landings" is uninterpretable: a sweep that never lands on
// anything looks identical to a sweep that is broken. So take a delivery that DOES resolve, delete one of
// its checks, confirm it then refuses, and confirm the sweep recovers the deleted check and the ORIGINAL
// din. Every check is removed in turn, so this is not one lucky case.
func TestInjectionHarnessPositiveControl(t *testing.T) {
	raw, err := os.ReadFile("../sensor-values-gate.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct{ Script string }
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatal(err)
	}
	base, err := SolveChecks(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	want, _, _, err := base.Din()
	if err != nil {
		t.Fatalf("control fixture must resolve: %v", err)
	}
	t.Logf("gate: %d inline + %d nested, din=%v", len(base.Inline), len(base.Nested), want)

	recovered := 0
	for k := 0; k < len(base.Nested); k++ {
		cut := *base
		cut.Nested = append(append([]SolvedCheck{}, base.Nested[:k]...), base.Nested[k+1:]...)
		if _, _, _, err := cut.Din(); err == nil {
			t.Logf("  nested[%d] (%c%v) removed: still resolves — this check does not constrain the landing",
				k, base.Nested[k].Op, base.Nested[k].Arms)
			continue
		}
		// Same sweep TestInjectTwelfthCheck runs: every op, every operand, nested placement.
		found := ""
		for _, op := range []byte{'+', '-', '*', '/'} {
			for _, us := range universe {
				var operand float64
				fmt.Sscan(us, &operand)
				probe := cut
				probe.Nested = append(append([]SolvedCheck{}, cut.Nested...),
					SolvedCheck{Op: op, Arms: []float64{operand}})
				if din, _, _, err := probe.Din(); err == nil && fmt.Sprint(din) == fmt.Sprint(want) {
					found = fmt.Sprintf("%c%v", op, operand)
					break
				}
			}
			if found != "" {
				break
			}
		}
		if found == "" {
			t.Errorf("  nested[%d] (%c%v) removed: sweep did NOT recover it — harness is blind",
				k, base.Nested[k].Op, base.Nested[k].Arms)
			continue
		}
		recovered++
		t.Logf("  nested[%d] (%c%v) removed -> sweep recovered %s and the original din", k,
			base.Nested[k].Op, base.Nested[k].Arms, found)
	}
	if recovered == 0 {
		t.Fatal("no check was constraining, so this control proves nothing — pick another fixture")
	}
	t.Logf("harness recovered %d/%d constraining checks", recovered, len(base.Nested))
}
