package pipeline

import (
	"encoding/binary"
	"math"
	"os"
	"strconv"
	"testing"
)

// TestAqIndexOfObservedZ6d finds an observed Z6d among the delivery's baked Aq values and reports its
// INDEX — the number that selects din.
//
// Why this is the decisive test for cold start. cont.109 showed the checks are feature-existence probes
// (`if (!!wp[<name>])`, `if (X[<name>] !== undefined)`), so Z6d is a browser-FEATURE FINGERPRINT and Aq's
// entries are the profiles the delivery accepts. If that reading is right, then for a FIXED browser the
// index should be the same on every delivery — and cold start reduces to extracting the candidates and
// taking a known index, with no need to evaluate the checks at all.
//
// Evidence so far, all from the same Chrome: the 553403 delivery resolved to candidate[3].
//
//	DIN_SCRIPT=<script> Z6D=<value> go test ./pipeline -run AqIndexOfObservedZ6d -v -count=1
func TestAqIndexOfObservedZ6d(t *testing.T) {
	path := os.Getenv("DIN_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	zs := os.Getenv("Z6D")
	if zs == "" {
		zs = "-9551944274" // measured in the 562655 delivery (negative — see the magnitude filter below)
	}
	target, err := strconv.ParseFloat(zs, 64)
	if err != nil {
		t.Fatalf("Z6D: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	t.Logf("script %d bytes, target Z6d = %.0f", len(raw), target)

	progs, err := vmProgramsFromScript(string(raw))
	if err != nil {
		t.Fatalf("recover VM programs: %v", err)
	}
	for _, code := range progs {
		cands := ExtractDinCandidates(code)
		if len(cands) == 0 {
			continue
		}
		// Aq entries are big-endian float64 in the bytecode (cont.104). Collect them in PUSH order.
		type entry struct {
			off int
			val float64
		}
		var push []entry
		for i := 0; i+8 <= len(code); i++ {
			for _, be := range []bool{true, false} {
				var bits uint64
				if be {
					bits = binary.BigEndian.Uint64(code[i : i+8])
				} else {
					bits = binary.LittleEndian.Uint64(code[i : i+8])
				}
				v := math.Float64frombits(bits)
				// Filter on MAGNITUDE, not value. The accumulator can be NEGATIVE — one delivery measured
				// Z6d = -9551944274 — and the original `v <= 1e4` test silently discarded every negative
				// Aq entry, which is indistinguishable from "the value is not present". The oracle notes
				// recorded a negated push at offset 538 all along.
				a := math.Abs(v)
				if math.IsNaN(v) || math.IsInf(v, 0) || a <= 1e4 || a >= 1e18 || v != math.Trunc(v) {
					continue
				}
				push = append(push, entry{i, v})
			}
		}
		t.Logf("din program %d bytes: %d candidates, %d Aq-shaped float64s", len(code), len(cands), len(push))

		// MKARRAY pops LIFO, so the array is push order REVERSED.
		n := len(push)
		for i, e := range push {
			idx := n - 1 - i
			mark := ""
			if e.val == target {
				mark = "   <== OBSERVED Z6d"
			}
			t.Logf("   push@%-4d Aq[%d] = %.0f%s", e.off, idx, e.val, mark)
		}
		for i, e := range push {
			// Match on MAGNITUDE: the VM negates some pushes (the oracle disassembly recorded a negated
			// entry at push offset 538), so a stored 9551944274 becomes an accumulator of -9551944274.
			// Comparing stored-to-observed directly reports "not present" for exactly those entries.
			if e.val == target || e.val == -target {
				idx := n - 1 - i
				if e.val == -target {
					t.Logf("    (matched via NEGATION: stored %.0f, accumulator %.0f)", e.val, target)
				}
				t.Logf(">>> Aq.indexOf(Z6d) = %d  (of %d candidates)", idx, len(cands))
				if idx == 3 {
					t.Log("    SAME index as the 553403 delivery on this browser — consistent with the")
					t.Log("    feature-profile reading, and with cold start needing only a fixed index")
				} else {
					t.Log("    DIFFERENT index from the 553403 delivery (3) on the same browser —")
					t.Log("    the index is not stable per profile, so the checks must be evaluated")
				}
				return
			}
		}
		t.Log("observed Z6d is NOT among the Aq-shaped float64s of this program")
	}
}
