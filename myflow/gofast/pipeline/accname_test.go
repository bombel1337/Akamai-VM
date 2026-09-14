package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestAccumulatorNames prints the accumulator identifier and check positions for deliveries that refuse,
// so the variable can be instrumented in a live run.
func TestAccumulatorNames(t *testing.T) {
	for _, p := range []string{
		"../sensor-values-key-fixed.json",
		"../sensor-values-auth-baseline.json",
		"../cap2.json",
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
			t.Logf("%-38s %v", p, err)
			continue
		}
		t.Logf("%-38s acc=%-8s init=%v  inline=%d nested=%d  script=%d bytes",
			p, s.Acc, s.Init, len(s.Inline), len(s.Nested), len(cap.Script))
		for i, c := range s.Inline {
			t.Logf("      inline[%d] %c %v  @%d", i, c.Op, c.Arms, c.Pos)
		}
		for i, c := range s.Nested {
			t.Logf("      nested[%d] %c %v  @%d", i, c.Op, c.Arms, c.Pos)
		}
	}
}
