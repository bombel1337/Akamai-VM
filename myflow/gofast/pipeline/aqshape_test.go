package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// TestAqTableShape compares the Aq/Ht tables of deliveries that resolve against the ones that refuse.
//
// Every arithmetic explanation of the refusing class is now eliminated (TestRefusingNeighbourhood: 0
// landings in 2469 single- and double-edit hypotheses, with the harness proven able to find a planted
// one). That leaves the possibility that the LANDING TARGET is wrong rather than the value being landed:
// a delivery whose Aq keys or Ht candidates are mis-extracted can never land whatever the checks do.
func TestAqTableShape(t *testing.T) {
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
		var cap struct{ Script string }
		if json.Unmarshal(raw, &cap) != nil || len(cap.Script) < 10000 {
			continue
		}
		s, err := SolveChecks(cap.Script)
		if err != nil {
			continue
		}
		if seen[s.Acc] {
			continue // one row per delivery, not per capture of it
		}
		seen[s.Acc] = true
		_, _, _, derr := s.Din()
		status := "RESOLVES"
		if derr != nil {
			status = "REFUSES"
		}
		pts := s.ProgramTables()
		t.Logf("%-8s %-8s programs=%-3d tables=%d  %s", s.Acc, status, len(s.Programs), len(pts), filepath.Base(p))
		for i, pt := range pts {
			mn, mx := 0.0, 0.0
			for j, v := range pt.Aq {
				if j == 0 || v < mn {
					mn = v
				}
				if j == 0 || v > mx {
					mx = v
				}
			}
			t.Logf("      table[%d] Aq=%-3d cands=%-3d  aq range [%g .. %g]", i, len(pt.Aq), len(pt.Cands), mn, mx)
		}
	}
}
