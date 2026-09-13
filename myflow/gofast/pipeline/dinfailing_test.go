package pipeline

import (
	"os"
	"testing"
)

// TestPredictDinOnFailingDelivery reports what STATIC extraction derives for the script of the run that
// failed to clear. It is a REPORT, not a verdict: the cache value it is compared against may itself have
// come from static, so agreement proves consistency, not correctness.
func TestPredictDinOnFailingDelivery(t *testing.T) {
	raw, err := os.ReadFile("../jsrun/debug/script.js")
	if err != nil {
		t.Skipf("no saved script: %v", err)
	}
	t.Logf("script: %d bytes", len(raw))
	din, idx, z6d, derr := PredictDin(string(raw))
	if derr != nil {
		t.Logf("static din REFUSED: %v  (refusing is the safe outcome)", derr)
		return
	}
	t.Logf("static din = %v  (Ht index %d, Z6d %v)", din, idx, z6d)
	t.Logf("serve used   [2 4 10 21 9 7 3 13 20 16 6 1 12 22 14 18 19 5 15 0 11 8 17]")
}
