package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestInitAmbiguityOnWrongDelivery asks whether the delivery that resolves WRONG has MORE THAN ONE
// (init, ordering) combination landing on an Aq key. If so, the landing is not a verifier when the init is
// derived, and refusing on ambiguity restores "never confidently wrong" without touching deliveries that
// read their init literally.
func TestInitAmbiguityOnWrongDelivery(t *testing.T) {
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
	t.Logf("InitAssumed=%v  init=%v", s.InitAssumed, s.Init)
	if !s.InitAssumed {
		t.Logf("init is read literally; ambiguity rule would not apply")
		return
	}
	inits := s.DeriveInits(64)
	t.Logf("DeriveInits returned %d candidate init(s): %v", len(inits), inits)

	truth, _ := json.Marshal(cap.Din)
	landed := map[string]bool{}
	for _, init := range inits {
		probe := *s
		probe.Init, probe.InitAssumed = init, false
		din, idx, z6d, derr := probe.Din()
		if derr != nil {
			t.Logf("  init %-6v -> no landing", init)
			continue
		}
		b, _ := json.Marshal(din)
		mark := ""
		if string(b) == string(truth) {
			mark = "  <== TRUTH"
		}
		landed[string(b)] = true
		t.Logf("  init %-6v -> cand[%d] z6d=%v%s", init, idx, z6d, mark)
	}
	t.Logf("distinct din results across candidate inits: %d", len(landed))
	if len(landed) > 1 {
		t.Logf("VERDICT: AMBIGUOUS — refusing when InitAssumed && >1 distinct result restores the invariant")
	} else {
		t.Logf("VERDICT: single result — an ambiguity rule would NOT catch this; a different guard is needed")
	}
}
