package pipeline

import (
	"math"
	"sort"
	"testing"
)

// TestHowTheRefusalsMiss measures the RATIO between each Aq key and the nearest value the checks can
// actually reach.
//
// Every edit to the check set has been eliminated (TestRefusingNeighbourhood), so the accumulator is being
// acted on by something the extractor does not model at all. If that something is a single factor, the
// ratio names it — and akamai's own pass/fail multipliers are known candidates: dvc.go records the checks
// as `PASS -> *875, FAIL -> *982`, and the fixed check pairs carry 87, 5, 749, 875, 842, 76, 982, 32, 219.
func TestHowTheRefusalsMiss(t *testing.T) {
	// The multipliers akamai's own check bodies use, from dvc.go's documented shape and the fixed pairs.
	known := map[float64]string{
		875: "PASS multiplier", 982: "FAIL multiplier",
		87: "pair(5)", 5: "pair(123)", 749: "pair(111)", 842: "pair(77)",
		76: "pair(17)", 32: "pair(999)", 219: "pair(2222)",
	}
	for _, p := range []string{"../sensor-values-key-fixed.json", "../sensor-values-auth-baseline.json"} {
		base := loadSolve(t, p)
		perms := permutations(base.nestedIndices())
		var reach []float64
		base.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, _ := base.apply(choice, perm)
				if !math.IsNaN(v) && !math.IsInf(v, 0) {
					reach = append(reach, v)
				}
			}
			return false
		})
		sort.Float64s(reach)
		uniq := reach[:0]
		for i, v := range reach {
			if i == 0 || v != reach[i-1] {
				uniq = append(uniq, v)
			}
		}
		reach = uniq
		pts := base.ProgramTables()
		t.Logf("%s: %d distinct reachable values, range [%g .. %g]", p, len(reach), reach[0], reach[len(reach)-1])
		for _, pt := range pts {
			for i, key := range pt.Aq {
				best, bestR := 0.0, math.Inf(1)
				for _, v := range reach {
					if v == 0 {
						continue
					}
					r := key / v
					if r < 0 {
						r = -r
					}
					if r < 1 {
						r = 1 / r
					}
					if r < bestR {
						bestR, best = r, v
					}
				}
				note := ""
				for k, name := range known {
					if math.Abs(bestR-k) < 0.02*k {
						note = "  <== " + name
					}
				}
				if math.Abs(bestR-math.Round(bestR)) < 1e-6 && bestR > 1.5 {
					note += "  (integer ratio)"
				}
				t.Logf("   Aq[%d]=%-18g closest reachable %-18g ratio %.6g%s", i, key, best, bestR, note)
			}
		}
	}
}
