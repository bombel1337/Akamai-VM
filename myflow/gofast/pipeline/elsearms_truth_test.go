package pipeline

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func elseOf(v float64) (float64, bool) {
	for _, p := range checkPairs {
		if p[0] == v {
			return p[1], true
		}
	}
	return 0, false
}

// TestElseArmsAgainstGroundTruth tests, against each refusing delivery's OWN true Z6d, whether some
// checks took their ELSE arm.
//
// This is a different question from the earlier arm sweep, which asked only "does some arm assignment land
// anywhere in Aq". Here the order is fixed by the delivery's own dvc and the target is the single value
// its own din names, so a hit is an explanation rather than a coincidence. checkPairs supplies each
// check's else operand, including the three division pairs.
func TestElseArmsAgainstGroundTruth(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	seen := map[string]bool{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c truthCap
		if json.Unmarshal(raw, &c) != nil || len(c.Script) < 10000 || c.Dvc == "" || len(c.Din) == 0 {
			continue
		}
		s, err := SolveChecks(c.Script)
		if err != nil {
			continue
		}
		if seen[s.Acc] {
			continue
		}
		seen[s.Acc] = true
		if _, _, _, derr := s.Din(); derr == nil {
			continue
		}
		steps, ok := trueOrderSteps(s, c.Dvc)
		if !ok {
			continue
		}
		var trueZ float64
		found := false
		for _, pt := range s.ProgramTables() {
			for i, cand := range pt.Cands {
				if fmt.Sprint(cand) == fmt.Sprint(c.Din) {
					if pos := len(pt.Cands) - 1 - i; pos >= 0 && pos < len(pt.Aq) {
						trueZ, found = pt.Aq[pos], true
					}
				}
			}
		}
		if !found {
			continue
		}
		n := len(steps)
		hits := 0
		best, bestRatio := "", math.Inf(1)
		for mask := 0; mask < 1<<n; mask++ {
			v := s.Init
			for i, st := range steps {
				op := st
				if mask&(1<<i) != 0 {
					e, ok := elseOf(st.v)
					if !ok {
						v = math.NaN()
						break
					}
					op = step{op: st.op, v: e}
				}
				v = op.apply(v)
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if v == trueZ || v == -trueZ {
				hits++
				if hits <= 4 {
					t.Logf("%-6s LANDS on true Z6d with else-arm mask %0*b", s.Acc, n, mask)
				}
			}
			if v != 0 {
				r := math.Abs(trueZ / v)
				if r < 1 {
					r = 1 / r
				}
				if r < bestRatio {
					bestRatio, best = r, fmt.Sprintf("mask %0*b -> %g", n, mask, v)
				}
			}
		}
		t.Logf("%-6s %-34s %d/%d else-arm assignments land on true Z6d %g; closest %s (ratio %.6g)",
			s.Acc, filepath.Base(p), hits, 1<<n, trueZ, best, bestRatio)
	}
}
