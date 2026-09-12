package pipeline

import (
	"os"
	"testing"
	"time"
)

// TestPredictDinOnCurrentDelivery answers one question: does din resolve STATICALLY on the class of
// delivery akamai is serving right now, and how long does it take?
//
// serve has three tiers for the delivery constants — static, then akrun, then the wred sandbox. The
// sandbox is bounded at 5 minutes and needs a browser launch plus a 3-round solve, so a delivery that
// falls through to it makes the first /sensor call very slow. akrun cannot cover din at all: under Node
// the din-permuting step never executes, so it returns an identity permutation, which is WRONG rather
// than missing (sensor/staticextract.go).
//
// The script here is a real delivery captured from the live login page with ghostwire, the same class
// serve is being asked to handle. If din resolves from it in milliseconds, the static path works and a
// fallback to the sandbox is delivery-specific rather than the normal case.
func TestPredictDinOnCurrentDelivery(t *testing.T) {
	const script = `C:\Users\przyg\AppData\Local\Temp\claude\c--Users-przyg-Desktop-GitHub-Akamai-VM\f1491915-2d17-4c0b-94a1-9140640ac89c\scratchpad\win_cleared_script.js`

	raw, err := os.ReadFile(script)
	if err != nil {
		t.Skipf("no captured delivery at %s: %v", script, err)
	}
	t.Logf("delivery: %d bytes", len(raw))

	start := time.Now()
	din, idx, z6d, derr := PredictDin(string(raw))
	elapsed := time.Since(start)

	if derr != nil {
		t.Logf("din did NOT resolve statically after %s: %v", elapsed, derr)
		t.Logf("=> this delivery would fall through to the wred sandbox, which is the slow path")
		return
	}
	t.Logf("din RESOLVED statically in %s: Ht index %d, Z6d %v", elapsed, idx, z6d)
	t.Logf("din = %v", din)
	if len(din) != 23 {
		t.Errorf("din has %d entries, want 23", len(din))
	}
	// a permutation must be exactly 0..22, each once — a malformed one is worse than none, since serve
	// would ship it and akamai could not inverse-transpose the grid
	seen := make([]bool, 23)
	for _, v := range din {
		if v < 0 || v >= 23 {
			t.Fatalf("din entry %d out of range", v)
		}
		if seen[v] {
			t.Fatalf("din repeats entry %d — not a permutation", v)
		}
		seen[v] = true
	}
	t.Logf("din is a valid permutation of 0..22")
}
