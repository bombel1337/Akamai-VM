package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestScanForReplayValueInBytecode asks whether the value our replay produces is present in the VM
// bytecode as a constant, near the permutation tables.
//
// The script matches its own Z6d against its Aq keys, so whatever Z6d it reached MUST be one of them. On
// p7H the replayed value is not in the EXTRACTED table — so either the replay is wrong, or ExtractAqTable
// is dropping keys. ExtractAqTable reads a contiguous same-opcode run of exactly len(hits) entries within
// a 1e4..1e13 integer window, which is a real assumption and worth testing against the raw bytes.
func TestScanForReplayValueInBytecode(t *testing.T) {
	raw, err := os.ReadFile("../sensor-values-key-fixed.json")
	if err != nil {
		t.Skip(err)
	}
	var c truthCap
	if json.Unmarshal(raw, &c) != nil {
		t.Skip("no script")
	}
	s, err := SolveChecks(c.Script)
	if err != nil {
		t.Fatal(err)
	}
	// The value the checks actually produce in the delivery's own dvc order.
	steps, ok := trueOrderSteps(s, c.Dvc)
	if !ok {
		t.Fatal("dvc order unavailable")
	}
	replay := s.Init
	for _, st := range steps {
		replay = st.apply(replay)
	}
	t.Logf("acc=%s replay=%g", s.Acc, replay)
	for pi, code := range s.Programs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		start := hits[len(hits)-1].Off + 4*dinPermLen
		t.Logf("  program[%d] %d bytes, %d perm hits, Aq scan starts @%d", pi, len(code), len(hits), start)
		t.Logf("     extracted Aq: %v", ExtractAqTable(code, hits[0].Op))
		// Every plausible constant after the tables, both encodings, with its offset.
		type c2 struct {
			off int
			enc string
			v   float64
		}
		var all []c2
		for k := start; k+9 <= len(code); k++ {
			f := math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))
			if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Abs(f) >= 1e4 && math.Abs(f) <= 1e13 && f == math.Trunc(f) {
				all = append(all, c2{k, "f64", f})
			}
		}
		for k := start; k+5 <= len(code); k++ {
			v := float64(int32(binary.BigEndian.Uint32(code[k+1 : k+5])))
			if math.Abs(v) >= 1e4 && math.Abs(v) <= 1e13 {
				all = append(all, c2{k, "i32", v})
			}
		}
		hit := false
		for _, e := range all {
			if e.v == replay || e.v == -replay {
				t.Logf("     *** replay value %g FOUND as %s @%d — ExtractAqTable is dropping a key", e.v, e.enc, e.off)
				hit = true
			}
		}
		if !hit {
			t.Logf("     replay value NOT present as a constant anywhere after the tables (%d candidates scanned)", len(all))
		}
		// Show the f64 constants, which are the unambiguous reads.
		var f64 []float64
		for _, e := range all {
			if e.enc == "f64" {
				f64 = append(f64, e.v)
			}
		}
		if len(f64) > 24 {
			f64 = f64[:24]
		}
		t.Logf("     f64 constants after tables: %v", f64)
	}
}
