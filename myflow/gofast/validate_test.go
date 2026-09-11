package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gofast/sensor"
)

// clearedHAR is a capture of the vendor API's session that CLEARED (_abck ~-1~ -> ~0~ on its third
// post). It also carries the delivery script, in the hypersolutions /v2/sensor request body — which is
// what makes it a self-contained validator input. It is a working file, not committed, so every test
// here skips when it is absent.
func clearedHAR(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "..", "test1234.har")
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not present", p)
	}
	return p
}

// TestSensorsFromHAR pins the extraction: a HAR of this shape must yield the delivery script and every
// sensor_data POST, with no network involved.
func TestSensorsFromHAR(t *testing.T) {
	script, sensors, err := sensorsFromHAR(clearedHAR(t))
	if err != nil {
		t.Fatalf("sensorsFromHAR: %v", err)
	}
	if len(sensors) != 3 {
		t.Errorf("got %d sensor posts, want 3", len(sensors))
	}
	if !strings.HasPrefix(strings.TrimSpace(script), "(function") {
		t.Errorf("script does not look like the Akamai delivery: %.60q", script)
	}
	for i, sd := range sensors {
		if !strings.HasPrefix(sd, "3;0;1;") {
			t.Errorf("post%d is not a v3 sensor body: %.20q", i, sd)
		}
	}
}

// TestClearedSessionSatisfiesTovlInvariant checks the total-velocity invariant against a SECOND
// independent cleared source. TestTovlInvariantHoldsOnVendorFixture pins it to Akamai's own script; this
// pins it to the vendor API's cleared session, decoded straight off the wire. Both must agree, because
// the invariant is what the generator now computes rather than the fitted constant it used to.
func TestClearedSessionSatisfiesTovlInvariant(t *testing.T) {
	_, sensors, err := sensorsFromHAR(clearedHAR(t))
	if err != nil {
		t.Fatalf("sensorsFromHAR: %v", err)
	}
	checked := 0
	for i, sd := range sensors {
		canon, _, _, ok := sensor.DecodeWire(sd)
		if !ok {
			t.Fatalf("post%d: DecodeWire failed", i)
		}
		want, got, ok := tovlFromCanonical(canon)
		if !ok {
			t.Fatalf("post%d: could not read the mst velocity block", i)
		}
		if want != got {
			t.Errorf("post%d: cleared session has tovl=%d but components sum to %d — "+
				"the invariant is wrong, not the generator", i, got, want)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no posts checked")
	}
}

// TestValidatorScoresClearedSession is the live end-to-end call. Gated on GOFAST_VALIDATE=1 (the
// GOFAST_REALSENSOR pattern) so the default suite stays offline and deterministic.
//
// It asserts the tool WORKS — every post is scored, none rejected — not a particular score. Scores are
// the validator's business and it fails two behavioural checks even on the post that cleared, so
// asserting them would encode someone else's heuristics as our contract.
func TestValidatorScoresClearedSession(t *testing.T) {
	if os.Getenv("GOFAST_VALIDATE") != "1" {
		t.Skip("set GOFAST_VALIDATE=1 to call the live validator")
	}
	script, sensors, err := sensorsFromHAR(clearedHAR(t))
	if err != nil {
		t.Fatalf("sensorsFromHAR: %v", err)
	}
	for i, sd := range sensors {
		if n := countNonASCII(sd); n > 0 {
			t.Logf("post%d: %d non-ASCII byte(s); the validator cannot parse those, skipping", i, n)
			continue
		}
		resp, err := postValidator(sd, script)
		if err != nil {
			t.Errorf("post%d: %v", i, err)
			continue
		}
		pass := 0
		for _, c := range resp.Validation {
			if c.Valid {
				pass++
			}
		}
		t.Logf("post%d: %d/%d checks passed", i, pass, len(resp.Validation))
		if len(resp.Validation) == 0 {
			t.Errorf("post%d: validator returned no checks", i)
		}
	}
}
