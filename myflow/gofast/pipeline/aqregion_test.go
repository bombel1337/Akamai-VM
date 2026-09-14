package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestDumpAqRegion lays out the raw Aq region byte by byte so the table's real structure can be read.
// cont.42c: on p7H the value the checks actually produce sits in this region as an int32 that
// ExtractAqTable's contiguous same-opcode run does not pick up.
func TestDumpAqRegionLayout(t *testing.T) {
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
			continue
		}
		for pi, code := range s.Programs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			start := hits[len(hits)-1].Off + 4*dinPermLen
			t.Logf("%s program[%d]: %d bytes, start @%d, extracted Aq %v",
				p[3:], pi, len(code), start, ExtractAqTable(code, hits[0].Op))
			for k := start; k < len(code) && k < start+130; k++ {
				op := code[k]
				line := ""
				if k+9 <= len(code) {
					f := math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))
					if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Abs(f) >= 1e4 && math.Abs(f) <= 1e13 && f == math.Trunc(f) {
						line += " f64=" + fmtAqF(f)
					}
				}
				if k+5 <= len(code) {
					v := float64(int32(binary.BigEndian.Uint32(code[k+1 : k+5])))
					if math.Abs(v) >= 1e4 && math.Abs(v) <= 1e13 {
						line += " i32=" + fmtAqF(v)
					}
				}
				if line != "" {
					t.Logf("    @%-4d op=%-4d%s", k, op, line)
				}
			}
		}
	}
}

func fmtAqF(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
