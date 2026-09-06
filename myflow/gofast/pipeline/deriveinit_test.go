package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDeriveInitsRecoversKnownDeliveries validates solving the accumulator's starting value from the Aq
// keys, by hiding it on deliveries whose answer is already known.
//
// The method exists for deliveries that COMPUTE their initialiser (`var ACC = <decoder lookup>`), where
// there is no number to read. Those have no oracle — which is exactly why it must be validated on the
// ones that do: force InitAssumed on a delivery that states its init, and the derivation has to recover
// both the init and the same din the literal produces. If it cannot do that here, it cannot be trusted
// where it is actually needed.
func TestDeriveInitsRecoversKnownDeliveries(t *testing.T) {
	if testing.Short() {
		t.Skip("solves several ~550 KB deliveries")
	}
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
			Dvc    string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		s, err := SolveChecks(cap.Script)
		if err != nil {
			t.Errorf("%-24s SolveChecks: %v", p, err)
			continue
		}
		if s.InitAssumed {
			t.Logf("%-24s (already computes its init; nothing to hide)", p)
			continue
		}
		trueInit := s.Init
		wantDin, _, _, err := s.Din()
		if err != nil {
			t.Errorf("%-24s baseline Din: %v", p, err)
			continue
		}

		// Hide the init and make the solver derive it.
		hidden := *s
		hidden.Init, hidden.InitAssumed = 0, true

		inits := hidden.DeriveInits(64)
		found := false
		for _, v := range inits {
			if v == trueInit {
				found = true
			}
		}
		if !found {
			t.Errorf("%-24s derived inits %v do not include the real one (%v)", p, inits, trueInit)
			continue
		}

		gotDin, _, _, err := hidden.Din()
		if err != nil {
			t.Errorf("%-24s Din with derived init: %v", p, err)
			continue
		}
		if !equalInts(gotDin, wantDin) {
			t.Errorf("%-24s din from derived init = %v, want %v", p, gotDin, wantDin)
			continue
		}
		if len(cap.Din) > 0 && !equalInts(gotDin, cap.Din) {
			t.Errorf("%-24s din from derived init = %v, but the capture used %v", p, gotDin, cap.Din)
			continue
		}
		hidden2 := *s
		hidden2.Init, hidden2.InitAssumed = 0, true
		gotDvc, _, derr := hidden2.Dvc()
		if derr == nil && cap.Dvc != "" && gotDvc != "" && gotDvc != cap.Dvc {
			t.Errorf("%-24s dvc from derived init = %q, want %q", p, gotDvc, cap.Dvc)
			continue
		}
		t.Logf("%-24s init %v recovered from the Aq keys (%d candidates); din and dvc unchanged",
			p, trueInit, len(inits))
	}
}
