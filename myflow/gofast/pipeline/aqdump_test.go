package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestDumpAqRegion prints every plausible float64 in the din program with its offset, so the Aq table can
// be delimited by INSPECTION rather than by a filter that keeps guessing wrong.
//
// The delimited Ht sits at offsets ~36..420 and is a constant 5 tables. Aq should be a run of 5 constants
// somewhere after it (562655 had them at 527/539/559/570). Current extraction returns 1-5 entries across
// deliveries, so the filter — not the model — is wrong.
func TestDumpAqRegion(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			continue
		}
		for _, code := range progs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			htEnd := hits[len(hits)-1].Off
			t.Logf("=== %s : program %d bytes, Ht ends near %d", p, len(code), htEnd)
			// Everything integral with a plausible magnitude, anywhere after Ht.
			for i := htEnd; i+8 <= len(code); i++ {
				v := math.Float64frombits(binary.BigEndian.Uint64(code[i : i+8]))
				a := math.Abs(v)
				if math.IsNaN(v) || math.IsInf(v, 0) || a < 1e5 || a > 1e16 || v != math.Trunc(v) {
					continue
				}
				t.Logf("    off=%4d (prev byte %3d)  %.0f", i, code[i-1], v)
			}
		}
	}
}
