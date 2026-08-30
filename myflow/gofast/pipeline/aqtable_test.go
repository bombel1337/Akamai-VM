package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestExtractAqTable checks the mixed-encoding Aq parser against the delivery whose keys are all float64
// (cap2, known-good) and against ones where the float64 scan found only 1-3 entries.
func TestExtractAqTable(t *testing.T) {
	for _, p := range []string{"../cap2.json", "../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json"} {
		raw, err := os.ReadFile(p)
		if err != nil { continue }
		var cap struct{ Script string `json:"script"` }
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" { continue }
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil { continue }
		for _, code := range progs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 { continue }
			aq := ExtractAqTable(code, hits[0].Op)
			t.Logf("%-24s htOp=%3d  Aq(%d) = %v", p, hits[0].Op, len(aq), aq)
		}
	}
}
