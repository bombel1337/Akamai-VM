package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDumpNumericTables prints a refusing delivery's numeric tables so the operands it actually stores can
// be read, instead of being filled in from the canonical checkPairs list.
//
// The three-arm dump shows the checks reference their operands as table indices (Hf[66], Hf[67], Hf[68]).
// getters.go already records that the DIVISION pairs "vary per delivery" — if a stored value differs from
// the canonical one, the solver's fill-in is wrong exactly where cont.42 says the arithmetic goes wrong.
func TestDumpNumericTables(t *testing.T) {
	for _, p := range []string{"../sensor-values-key-fixed.json", "../sensor-values-gate.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c truthCap
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		s, err := SolveChecks(c.Script)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		t.Logf("%s acc=%s", p, s.Acc)
		for ti, tb := range s.Tables {
			t.Logf("  table[%d] len=%d", ti, len(tb))
			for i := 0; i < len(tb); i += 8 {
				end := i + 8
				if end > len(tb) {
					end = len(tb)
				}
				t.Logf("     [%2d..%2d] %v", i, end-1, tb[i:end])
			}
		}
	}
}
