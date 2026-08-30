package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestAqAsFloat64 looks for the Aq entries as IEEE-754 doubles in the din program's bytecode.
//
// The oracle delivery pushed its Aq entries as decimal STRINGS, but this delivery's program contains no
// long numeric literals at all (TestAqContainsLiveAccumulator). A 13-digit value cannot be a byte operand,
// and the VM has an indirect float64 reader (opcode 129, identified when the ZY program was first lifted),
// so the natural encoding is an 8-byte double embedded in the code.
//
// If the observed accumulator 1946357489427 appears as a double — and four other large doubles sit beside
// it — then Aq is recovered, `Aq.indexOf(Z6d)` is confirmed end to end, and cold-start din reduces to
// computing one integer that is now checkable against a known answer.
func TestAqAsFloat64(t *testing.T) {
	truthPath := os.Getenv("DIN_TRUTH")
	if truthPath == "" {
		truthPath = "../captures/din_truth_553403.json"
	}
	scriptPath := os.Getenv("DIN_SCRIPT")
	if scriptPath == "" {
		scriptPath = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	rawTruth, err := os.ReadFile(truthPath)
	if err != nil {
		t.Skipf("no ground-truth capture at %s", truthPath)
	}
	var truth struct {
		ScriptBytes int   `json:"scriptBytes"`
		Accumulator int64 `json:"accumulator"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse: %v", err)
	}
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(src) != truth.ScriptBytes {
		t.Skipf("script is %d bytes, capture is for %d — delivery rotated", len(src), truth.ScriptBytes)
	}
	progs, err := vmProgramsFromScript(string(src))
	if err != nil {
		t.Fatalf("recover VM programs: %v", err)
	}
	want := float64(truth.Accumulator)

	for _, code := range progs {
		if len(ExtractDinCandidates(code)) == 0 {
			continue
		}
		t.Logf("scanning din program of %d bytes for float64 values", len(code))
		hit := false
		var big []struct {
			off int
			end string
			val float64
		}
		for i := 0; i+8 <= len(code); i++ {
			for _, e := range []string{"be", "le"} {
				var bits uint64
				if e == "be" {
					bits = binary.BigEndian.Uint64(code[i : i+8])
				} else {
					bits = binary.LittleEndian.Uint64(code[i : i+8])
				}
				v := math.Float64frombits(bits)
				// Aq entries are large positive integers; ignore denormals, NaN and small values.
				if math.IsNaN(v) || math.IsInf(v, 0) || v <= 1e6 || v >= 1e18 || v != math.Trunc(v) {
					continue
				}
				big = append(big, struct {
					off int
					end string
					val float64
				}{i, e, v})
				if v == want {
					hit = true
					t.Logf(">>> ACCUMULATOR %d found as %s float64 at byte offset %d", truth.Accumulator, e, i)
				}
			}
		}
		t.Logf("large integral float64 candidates: %d", len(big))
		for i, b := range big {
			if i >= 40 {
				t.Logf("    (%d more)", len(big)-40)
				break
			}
			mark := ""
			if b.val == want {
				mark = "   <== ACCUMULATOR"
			}
			t.Logf("    off=%4d %s  %.0f%s", b.off, b.end, b.val, mark)
		}
		if !hit {
			t.Logf("accumulator NOT present as a float64 in this program")
		}
	}
}
