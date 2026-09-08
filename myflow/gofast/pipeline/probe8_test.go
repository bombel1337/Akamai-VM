package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"testing"
)

// probe8_test.go is the diagnostic trail for the "8-check class" — a live delivery on which din AND dvc
// both failed while ver and key succeeded, the first din failure since the solver was written (7/7 until
// then). Every test here LOGS; none asserts. They are kept because each one names a hypothesis and the
// measurement that settled it, which is cheaper to re-read than to re-derive.
//
// RESOLVED — both halves, and NEITHER cause was the check count (cont.135/136):
//
//	din  ExtractAqTable's plausibility floor was 1e6, which discarded this class's real keys 179846 and
//	     59438. Lowered to 1e4, with a stride-regularity tie-break; contiguity became a fallback.
//	dvc  the nested execution order was looked up by the NUMBER of nested checks. That table was a
//	     coincidence — inverting six captures' recorded dvc shows two five-nested deliveries with
//	     DIFFERENT orders. The order is now read from the owner functions' call sites (dvcorder.go), and
//	     the count plays no part.
//
// So the "eight letters instead of twelve" framing below was a red herring: a short delivery is just one
// carrying a SUBSET of the six call-site roles, which the role rule handles without special-casing.
// Recorded because the wrong lead cost several attempts, and the shape of the mistake — treating a
// per-delivery symptom as the class — is worth recognising sooner next time.
//
// TestProbe8ShortDelivery reports what the extractor actually sees on this delivery.
func TestProbe8ShortDelivery(t *testing.T) {
	raw, err := os.ReadFile("../probe8.json")
	if err != nil {
		t.Skip("probe8.json absent — capture with: vendor accept --constants vendor --dump probe8.json")
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
		Dvc    string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("probe8.json has no script")
	}
	t.Logf("script %d bytes | real dvc %q (%d letters) | real din %v",
		len(cap.Script), cap.Dvc, len(cap.Dvc)/2, cap.Din)

	src, acc := deobfuscate(t, cap.Script)
	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		t.Fatalf("extract checks: %v", err)
	}
	both := 0
	for _, c := range checks {
		if c.IfArm != nil && c.ElseArm != nil {
			both++
		}
	}
	t.Logf("accumulator %q: %d checks extracted (%d with both arms)", acc, len(checks), both)
	for i, c := range checks {
		t.Logf("  [%2d] %c if=%-14s else=%-14s catch=%-14s @%d",
			i, c.Op, c.IfArm.String(), c.ElseArm.String(), c.CatchArm.String(), c.Pos)
	}

	// What the shipping solve makes of it.
	s, err := SolveChecks(cap.Script)
	if err != nil {
		t.Logf("SolveChecks: %v", err)
		return
	}
	orders := s.AllOrders(20)
	t.Logf("valid orderings found: %d", len(orders))
	for i, o := range orders {
		if i >= 3 {
			break
		}
		t.Logf("  order[%d] = %v", i, o)
	}
	if din, idx, z6d, err := s.Din(); err != nil {
		t.Logf("Din: %v", err)
	} else {
		t.Logf("Din: idx=%d z6d=%.0f match=%v", idx, z6d, equalInts(din, cap.Din))
	}
	if dvc, cands, err := s.Dvc(); err != nil {
		t.Logf("Dvc: %v", err)
	} else {
		t.Logf("Dvc: %q candidates=%d (want %q)", dvc, len(cands), cap.Dvc)
	}
}

// TestProbe8AqRegion dumps the Aq region of the delivery whose key table the parser cannot find, to test
// the hypothesis that its keys are ALL int32 — leaving no float64 for ExtractAqTable to anchor on.
func TestProbe8AqRegion(t *testing.T) {
	raw, err := os.ReadFile("../probe8.json")
	if err != nil {
		t.Skip("probe8.json absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatalf("vm programs: %v", err)
	}
	for pi, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		t.Logf("program %d: %d bytes, %d din tables", pi, len(code), len(hits))
		if len(hits) == 0 {
			continue
		}
		start := hits[len(hits)-1].Off + 4*dinPermLen
		t.Logf("  Ht last @%d, htOp=%d, region starts %d", hits[len(hits)-1].Off, hits[0].Op, start)
		f64, i32 := 0, 0
		for i := start; i+9 <= len(code) && i < start+180; i++ {
			v := math.Float64frombits(binary.BigEndian.Uint64(code[i+1 : i+9]))
			if a := math.Abs(v); !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e6 && a <= 1e13 && v == math.Trunc(v) {
				f64++
				t.Logf("    float64 @%d (op %d) = %.0f", i, code[i], v)
			}
			w := float64(int32(binary.BigEndian.Uint32(code[i+1 : i+5])))
			if a := math.Abs(w); a >= 1e6 && a <= 2.2e9 {
				i32++
			}
		}
		t.Logf("  in-region: %d float64 candidates, %d int32 candidates", f64, i32)
		t.Logf("  ExtractAqTable returns %d keys", len(ExtractAqTable(code, hits[0].Op)))
	}
}

// TestProbe8AqHex hex-dumps the all-int32 Aq region so its layout can be read rather than guessed. htOp is
// 25, so the entry separator is the byte pair `19 00`.
func TestProbe8AqHex(t *testing.T) {
	raw, err := os.ReadFile("../probe8.json")
	if err != nil {
		t.Skip("probe8.json absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		htOp := hits[0].Op
		start := hits[len(hits)-1].Off + 4*dinPermLen
		end := start + 140
		if end > len(code) {
			end = len(code)
		}
		t.Logf("htOp=%d (sep %02x 00), region [%d,%d)", htOp, htOp, start, end)
		for i := start; i < end; i += 16 {
			j := i + 16
			if j > end {
				j = end
			}
			line := ""
			for k := i; k < j; k++ {
				line += fmt.Sprintf("%02x ", code[k])
			}
			t.Logf("  %4d  %s", i, line)
		}
		// Separator positions and the int32 that would precede each.
		for s := start; s+1 < end; s++ {
			if int(code[s]) == htOp && code[s+1] == 0 && s-4 >= 0 {
				v0 := int32(binary.BigEndian.Uint32(code[s-4 : s]))
				v1 := int32(binary.BigEndian.Uint32(code[s-5 : s-1]))
				t.Logf("    sep@%d  int32[s-4,s)=%d  int32[s-5,s-1)=%d  opByte=%d/%d",
					s, v0, v1, code[s-5], code[s-6])
			}
		}
	}
}

// TestProbe8AqValues prints the extracted keys against the ones read by hand from the bytes:
//   179846, 16908009, 32922253, 59438, 7394913   (opcode 0xf9, 4-byte operands)
func TestProbe8AqValues(t *testing.T) {
	raw, err := os.ReadFile("../probe8.json")
	if err != nil {
		t.Skip("probe8.json absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{179846, 16908009, 32922253, 59438, 7394913}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		got := ExtractAqTable(code, hits[0].Op)
		t.Logf("got  %v", got)
		t.Logf("want %v", want)
		ok := len(got) == len(want)
		for i := range got {
			if i < len(want) && got[i] != want[i] {
				ok = false
			}
		}
		t.Logf("exact match: %v", ok)
	}
}

// TestProbe8RunSearch shows what runs the contiguity finder sees, per (opcode,width), so a miss can be
// attributed rather than guessed at. Real keys sit at 526,534,542,549,557 behind opcode 0xf9 (249).
func TestProbe8RunSearch(t *testing.T) {
	raw, err := os.ReadFile("../probe8.json")
	if err != nil {
		t.Skip("probe8.json absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		htOp := hits[0].Op
		from := hits[len(hits)-1].Off + 4*dinPermLen
		t.Logf("htOp=%d from=%d want=%d", htOp, from, len(hits))
		plausible := func(v float64) bool {
			a := math.Abs(v)
			return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e6 && a <= 1e13 && v == math.Trunc(v)
		}
		for _, w := range []int{8, 4} {
			for op := 0; op < 256; op++ {
				if op == htOp {
					continue
				}
				var offs []int
				for p := from; p+w+3 < len(code); p++ {
					if int(code[p]) != op {
						continue
					}
					var v float64
					if w == 8 {
						v = math.Float64frombits(binary.BigEndian.Uint64(code[p+1 : p+9]))
					} else {
						v = float64(int32(binary.BigEndian.Uint32(code[p+1 : p+5])))
					}
					if !plausible(v) {
						continue
					}
					for _, d := range []int{0, 1} {
						q := p + 1 + w + d
						if q+1 < len(code) && int(code[q]) == htOp && code[q+1] == 0 {
							offs = append(offs, p)
							break
						}
					}
				}
				if len(offs) >= 3 {
					t.Logf("  w=%d op=%3d (0x%02x): %d matches at %v", w, op, op, len(offs), offs)
				}
			}
		}
	}
}

// TestProbe8bRunSearch is TestProbe8RunSearch against the second capture of the same class, to see whether
// its key table fails for the same reason or a new one.
func TestProbe8bRunSearch(t *testing.T) {
	raw, err := os.ReadFile("../probe8b.json")
	if err != nil {
		t.Skip("probe8b.json absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		htOp := hits[0].Op
		from := hits[len(hits)-1].Off + 4*dinPermLen
		t.Logf("htOp=%d from=%d want=%d  ExtractAqTable -> %v",
			htOp, from, len(hits), ExtractAqTable(code, htOp))
		plausible := func(v float64) bool {
			a := math.Abs(v)
			return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
		}
		for _, w := range []int{8, 4} {
			for op := 0; op < 256; op++ {
				if op == htOp {
					continue
				}
				var offs []int
				for p := from; p+w+3 < len(code); p++ {
					if int(code[p]) != op {
						continue
					}
					var v float64
					if w == 8 {
						v = math.Float64frombits(binary.BigEndian.Uint64(code[p+1 : p+9]))
					} else {
						v = float64(int32(binary.BigEndian.Uint32(code[p+1 : p+5])))
					}
					if !plausible(v) {
						continue
					}
					for _, d := range []int{0, 1} {
						q := p + 1 + w + d
						if q+1 < len(code) && int(code[q]) == htOp && code[q+1] == 0 {
							offs = append(offs, p)
							break
						}
					}
				}
				if len(offs) >= 3 {
					t.Logf("  w=%d op=%3d: %d matches at %v", w, op, len(offs), offs)
				}
			}
		}
	}
}

// TestZ8J1RunSearch checks the delivery that regressed when the Aq run finder gained a stride tie-break.
func TestZ8J1RunSearch(t *testing.T) {
	raw, err := os.ReadFile("../captures/delivery_Z8J1.json")
	if err != nil {
		t.Skip("absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no script")
	}
	progs, err := vmProgramsFromScript(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		htOp := hits[0].Op
		from := hits[len(hits)-1].Off + 4*dinPermLen
		t.Logf("htOp=%d from=%d want=%d  ExtractAqTable -> %v", htOp, from, len(hits), ExtractAqTable(code, htOp))
		plausible := func(v float64) bool {
			a := math.Abs(v)
			return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
		}
		for _, w := range []int{8, 4} {
			for op := 0; op < 256; op++ {
				if op == htOp {
					continue
				}
				var offs []int
				var vals []float64
				for p := from; p+w+3 < len(code); p++ {
					if int(code[p]) != op {
						continue
					}
					var v float64
					if w == 8 {
						v = math.Float64frombits(binary.BigEndian.Uint64(code[p+1 : p+9]))
					} else {
						v = float64(int32(binary.BigEndian.Uint32(code[p+1 : p+5])))
					}
					if !plausible(v) {
						continue
					}
					for _, d := range []int{0, 1} {
						q := p + 1 + w + d
						if q+1 < len(code) && int(code[q]) == htOp && code[q+1] == 0 {
							offs = append(offs, p)
							vals = append(vals, v)
							break
						}
					}
				}
				if len(offs) >= 3 {
					t.Logf("  w=%d op=%3d: %d at %v = %v", w, op, len(offs), offs, vals)
				}
			}
		}
	}
}
