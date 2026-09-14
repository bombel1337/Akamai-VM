package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestDumpAqEntryCandidates prints, per separator, every plausible operand read (both widths, both
// alignments) with the byte sitting where its push opcode would be. It exists to see why the opcode rule in
// aqalign_test.go cannot resolve p7H's ambiguous second key: which widths are ambiguous, and whether any
// unambiguous entry of the same width exists to learn the opcode from.
func TestDumpAqEntryCandidates(t *testing.T) {
	plausible := func(v float64) bool {
		a := math.Abs(v)
		return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
	}
	for _, p := range []string{"../sensor-values-key-fixed.json", "../sensor-values-auth-baseline.json", "../sensor-values-gate.json"} {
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
		for _, code := range s.Programs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			start := hits[len(hits)-1].Off + 4*dinPermLen
			anchor := -1
			for k := start; k+9 <= len(code); k++ {
				if plausible(math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))) {
					anchor = k
					break
				}
			}
			if anchor < 0 {
				continue
			}
			htOp := hits[0].Op
			t.Logf("%s acc=%s htOp=%d anchor=@%d shipped=%v", p[3:], s.Acc, htOp, anchor, ExtractAqTable(code, htOp))
			n := 0
			for sp := anchor - 4; sp+1 < len(code) && n < len(hits)+2; sp++ {
				if int(code[sp]) != htOp || code[sp+1] != 0 {
					continue
				}
				n++
				line := ""
				for _, d := range []int{0, 1} {
					if sp-9-d >= 0 {
						if v := math.Float64frombits(binary.BigEndian.Uint64(code[sp-8-d : sp-d])); plausible(v) {
							line += "  f64/d" + string(rune('0'+d)) + "=" + fmtAqF(v) + " op@" + fmtAqF(float64(code[sp-9-d]))
						}
					}
				}
				for _, d := range []int{0, 1} {
					if sp-5-d >= 0 {
						if v := float64(int32(binary.BigEndian.Uint32(code[sp-4-d : sp-d]))); plausible(v) {
							line += "  i32/d" + string(rune('0'+d)) + "=" + fmtAqF(v) + " op@" + fmtAqF(float64(code[sp-5-d]))
						}
					}
				}
				t.Logf("   sep@%-4d%s", sp, line)
			}
		}
	}
}
