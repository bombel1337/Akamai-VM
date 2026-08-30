package pipeline

import (
	"math"
	"os"
	"testing"
)

// TestNumberTableFloatRecoversDivisor pins the fix that unblocked static reconstruction of the integrity
// accumulator.
//
// A live frame in the 592377-byte delivery measured the division check's divisor as QL[64] = 1.73 and the
// addend as QL[U4] = 2222, and the two intermediate accumulator values it produced (11693 then 6759) match
// that arithmetic exactly. ExtractNumberTable returns []int and truncates the token at the marker
// character, so it reported 1 — turning a real division into a no-op and making the accumulator
// unreachable by any search over the other operands (RE_STATE cont.106).
//
// The float variant must recover 1.73. Anything else means the decimal reading of the marker is wrong.
func TestNumberTableFloatRecoversDivisor(t *testing.T) {
	path := os.Getenv("DIN_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	const wantBytes = 592377
	if len(raw) != wantBytes {
		t.Skipf("script is %d bytes; this test pins the %d-byte delivery whose frame was measured", len(raw), wantBytes)
	}

	ints, _, okInt := ExtractNumberTable(string(raw))
	floats, _, okFloat := ExtractNumberTableFloat(string(raw))
	if !okInt || !okFloat {
		t.Fatalf("table decode failed (int=%v float=%v)", okInt, okFloat)
	}
	t.Logf("table entries: %d", len(floats))

	const idx = 64
	if idx >= len(floats) || idx >= len(ints) {
		t.Fatalf("table too short: %d entries", len(floats))
	}
	t.Logf("index %d: int reading = %d, float reading = %v", idx, ints[idx], floats[idx])

	if got := floats[idx]; math.Abs(got-1.73) > 1e-9 {
		t.Errorf("divisor at index %d = %v, want 1.73 (measured in a live frame)", idx, got)
	} else {
		t.Logf(">>> divisor recovered as %v — the truncation is fixed", got)
	}
	if ints[idx] == 1 {
		t.Logf("    (the int reading really does report 1, confirming the truncation)")
	}

	// Report how many entries actually carry a fractional part; if it were only this one, a decimal
	// reading of the marker would be suspect rather than established.
	frac := 0
	for _, v := range floats {
		if !math.IsNaN(v) && v != math.Trunc(v) {
			frac++
		}
	}
	t.Logf("entries with a fractional part: %d of %d", frac, len(floats))
}
