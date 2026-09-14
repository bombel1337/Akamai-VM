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

// TestEveryOrderingAgainstTruth closes the ordering dimension completely.
//
// Din() fixes the inline checks in source order and permutes only the nested ones, so "every ordering" has
// so far meant every NESTED ordering — a few hundred of the 11! that exist. This enumerates all of them
// against the delivery's own true Z6d. If no ordering of the extracted checks reaches the value the script
// demonstrably reached, then the check set cannot produce it however it is arranged, and ordering is
// eliminated as an explanation rather than merely un-searched.
func TestEveryOrderingAgainstTruth(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive")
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
		if err != nil || seen[s.Acc] {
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
		used := make([]bool, n)
		var hits, leaves int
		bestDiff, bestSeq := math.Inf(1), ""
		var cur []int
		var dfs func(depth int, v float64)
		dfs = func(depth int, v float64) {
			if depth == n {
				leaves++
				if v == trueZ || v == -trueZ {
					hits++
				}
				if d := math.Abs(math.Abs(v) - math.Abs(trueZ)); d < bestDiff {
					bestDiff = d
					bestSeq = fmt.Sprint(cur)
				}
				return
			}
			for i := 0; i < n; i++ {
				if used[i] {
					continue
				}
				used[i] = true
				cur = append(cur, i)
				nv := steps[i].apply(v)
				if !math.IsNaN(nv) && !math.IsInf(nv, 0) {
					dfs(depth+1, nv)
				}
				cur = cur[:len(cur)-1]
				used[i] = false
			}
		}
		dfs(0, s.Init)
		t.Logf("%-6s %-34s %d!=%d orderings, %d evaluated: %d land on true Z6d %g",
			s.Acc, filepath.Base(p), n, factorial(n), leaves, hits, trueZ)
		t.Logf("        closest |value| differs by %g (order %s)", bestDiff, bestSeq)
	}
}

func factorial(n int) int {
	r := 1
	for i := 2; i <= n; i++ {
		r *= i
	}
	return r
}
