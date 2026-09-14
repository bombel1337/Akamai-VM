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

// TestSolveOperandPerPosition solves, at each check position, for the operand value that would make the
// delivery land on its OWN true Z6d, holding every other check fixed.
//
// Motivation: the check set, their operators, their execution order (from dvc) and the initialiser are all
// verified — the same model reproduces the true Z6d exactly on 7/7 resolving deliveries. What getters.go
// records as varying per delivery is the operand STORAGE, and an operand hidden behind a getter is filled
// in from the canonical set. If that fill-in is wrong for these four deliveries, then exactly one position
// should demand a different value, and this prints what value that is.
func TestSolveOperandPerPosition(t *testing.T) {
	tailOf := func(steps []step, k int, w float64) float64 {
		for _, st := range steps[k:] {
			w = st.apply(w)
		}
		return w
	}
	// Bisect the monotone tail for the input that produces target.
	bisect := func(steps []step, k int, target float64) (float64, bool) {
		lo, hi := -1e18, 1e18
		if tailOf(steps, k, lo) > target || tailOf(steps, k, hi) < target {
			return 0, false
		}
		for i := 0; i < 500; i++ {
			mid := lo + (hi-lo)/2
			if mid == lo || mid == hi {
				break
			}
			if tailOf(steps, k, mid) < target {
				lo = mid
			} else {
				hi = mid
			}
		}
		for _, cnd := range []float64{lo, hi, math.Nextafter(hi, 1e18)} {
			if tailOf(steps, k, cnd) == target {
				return cnd, true
			}
		}
		return 0, false
	}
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
		t.Logf("%-6s %s   true Z6d=%g", s.Acc, filepath.Base(p), trueZ)
		for _, target := range []float64{trueZ, -trueZ} {
			for k := range steps {
				w, ok := bisect(steps, k+1, target)
				if !ok {
					continue
				}
				v := s.Init
				for _, st := range steps[:k] {
					v = st.apply(v)
				}
				var x float64
				switch steps[k].op {
				case '+':
					x = w - v
				case '-':
					x = v - w
				case '*':
					if v == 0 {
						continue
					}
					x = w / v
				case '/':
					if w == 0 {
						continue
					}
					x = v / w
				}
				partner, hasPartner := elseOf(steps[k].v)
				note := ""
				if math.Abs(x-math.Round(x)) < 1e-9 {
					note = " INTEGER"
				}
				if hasPartner && math.Abs(x-partner) < 1e-9 {
					note += " == ELSE ARM"
				}
				t.Logf("   pos %2d: %c%-6g would need %c%.12g%s (target %g)",
					k, steps[k].op, steps[k].v, steps[k].op, x, note, target)
			}
		}
	}
}
