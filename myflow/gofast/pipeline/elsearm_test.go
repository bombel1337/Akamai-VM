package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestElseArmSubsets tests cont.109's finding that the ALL-PASS assumption is false.
//
// Every check in these deliveries resolves to a single arm, so the solver can only apply IF arms. If some
// checks FAIL, their ELSE operand applies instead — and checkPairs supplies it. This enumerates every
// subset of failing checks against every nested ordering and reports whether any lands on an Aq key.
func TestElseArmSubsets(t *testing.T) {
	for _, p := range []string{
		"../sensor-values-key-fixed.json",
		"../sensor-values-auth-baseline.json",
		"../captures/vendor_f3_dump.vendor-1.json",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct{ Script string }
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		s, err := SolveChecks(cap.Script)
		if err != nil {
			continue
		}
		all := append(append([]SolvedCheck{}, s.Inline...), s.Nested...)
		nIn := len(s.Inline)

		// partner value for each check, where checkPairs knows one
		partner := make([]float64, len(all))
		hasPartner := make([]bool, len(all))
		for i, c := range all {
			if len(c.Arms) == 0 {
				continue
			}
			if v, ok := CompleteArm(c.Arms[0], true); ok {
				partner[i], hasPartner[i] = v, true
			}
		}
		var aq []float64
		for _, pt := range s.ProgramTables() {
			aq = append(aq, pt.Aq...)
		}
		t.Logf("=== %s  %d checks, %d with a known else-partner, %d Aq keys",
			p, len(all), countTrue(hasPartner), len(aq))

		hit := false
		for mask := 0; mask < (1 << len(all)); mask++ {
			ok := true
			probe := *s
			in := append([]SolvedCheck{}, all[:nIn]...)
			ne := append([]SolvedCheck{}, all[nIn:]...)
			for i := range all {
				if mask&(1<<i) == 0 {
					continue
				}
				if !hasPartner[i] {
					ok = false
					break
				}
				if i < nIn {
					in[i].Arms = []float64{partner[i]}
				} else {
					ne[i-nIn].Arms = []float64{partner[i]}
				}
			}
			if !ok {
				continue
			}
			probe.Inline, probe.Nested, probe.InitAssumed = in, ne, false
			perms := permutations(probe.nestedIndices())
			probe.walkArms(func(choice []int) bool {
				for _, perm := range perms {
					v, _ := probe.apply(choice, perm)
					if math.IsNaN(v) || math.IsInf(v, 0) {
						continue
					}
					for _, k := range aq {
						if v == k || -v == k {
							t.Logf("    *** LANDS on %v with failing-check mask %b", k, mask)
							hit = true
							return true
						}
					}
				}
				return false
			})
			if hit {
				break
			}
		}
		if !hit {
			t.Logf("    no subset of failing checks lands")
		}
	}
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}
