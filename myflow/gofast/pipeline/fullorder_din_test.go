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

// TestFullOrderDinWouldResolve asks whether searching EVERY ordering — rather than only the nested ones —
// makes a refusing delivery land on an Aq key, and whether the din that lands is the delivery's TRUE din.
//
// Din() fixes the inline checks in source order (the cont.106 split) and permutes only the nested ones.
// TestEveryOrderingAgainstTruth shows two refusers reach their true Z6d under orderings outside that
// space, so the split is not a property of every delivery. For din the ORDER itself does not matter, only
// the value it produces, so a wider search costs nothing in correctness — the Aq landing is still the
// verification, and here it is checked against the true din rather than merely against "some key".
func TestFullOrderDinWouldResolve(t *testing.T) {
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
		if json.Unmarshal(raw, &c) != nil || len(c.Script) < 10000 || len(c.Din) == 0 {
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
		all := append(append([]SolvedCheck{}, s.Inline...), s.Nested...)
		n := len(all)
		if n > 11 {
			continue
		}
		pts := s.ProgramTables()
		used := make([]bool, n)
		type res struct {
			din []int
			z   float64
		}
		var found []res
		var dfs func(depth int, v float64)
		dfs = func(depth int, v float64) {
			if len(found) > 0 && depth == 0 {
				return
			}
			if depth == n {
				for _, pt := range pts {
					for pos, key := range pt.Aq {
						if key != v && key != -v {
							continue
						}
						idx := len(pt.Cands) - 1 - pos
						if idx >= 0 && idx < len(pt.Cands) {
							found = append(found, res{pt.Cands[idx], v})
						}
					}
				}
				return
			}
			for i := 0; i < n; i++ {
				if used[i] {
					continue
				}
				used[i] = true
				nv := all[i].Arms[0]
				w := step{op: all[i].Op, v: nv}.apply(v)
				if !math.IsNaN(w) && !math.IsInf(w, 0) {
					dfs(depth+1, w)
				}
				used[i] = false
			}
		}
		dfs(0, s.Init)
		distinct := map[string]float64{}
		for _, f := range found {
			distinct[fmt.Sprint(f.din)] = f.z
		}
		t.Logf("%-6s %-34s full-order search: %d landing(s), %d DISTINCT din(s)",
			s.Acc, filepath.Base(p), len(found), len(distinct))
		wantS := fmt.Sprint(c.Din)
		for d, z := range distinct {
			verdict := "!= true din"
			if d == wantS {
				verdict = "== TRUE DIN"
			}
			t.Logf("        %s  (Z6d %g)  %s", d, z, verdict)
		}
		if len(distinct) == 0 {
			t.Logf("        true din %s unreachable under ANY ordering", wantS)
		}
		_ = json.Marshal
	}
}
