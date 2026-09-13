package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestCheckSetDiff prints the resolved check set for deliveries with the SAME check count where one
// resolves and one refuses. Same count and same init readability, opposite outcome — so whatever differs
// between these sets is the model gap.
func TestCheckSetDiff(t *testing.T) {
	for _, p := range []string{
		"../sandbox_dump5.json",               // 11 checks, resolves
		"../cap2.json",                        // 11 checks, resolves
		"../sensor-values-key-fixed.json",     // 11 checks, REFUSES
		"../sensor-values-auth-baseline.json", // 11 checks, REFUSES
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
			t.Logf("%-38s SolveChecks: %v", p, err)
			continue
		}
		_, _, _, derr := s.Din()
		status := "resolves"
		if derr != nil {
			status = "REFUSES (" + derr.Error() + ")"
		}
		t.Logf("=== %s  init=%v assumed=%v  %s", p, s.Init, s.InitAssumed, status)
		for i, c := range s.Inline {
			t.Logf("    inline[%d] %c %v", i, c.Op, c.Arms)
		}
		for i, c := range s.Nested {
			t.Logf("    nested[%d] %c %v", i, c.Op, c.Arms)
		}
		for _, pt := range s.ProgramTables() {
			t.Logf("    Aq=%v  cands=%d", pt.Aq, len(pt.Cands))
		}
	}
}
