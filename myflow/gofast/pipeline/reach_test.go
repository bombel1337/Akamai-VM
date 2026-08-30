package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestReachTarget asks, for a delivery whose Z6d is known, whether ANY arm combination and nested ordering
// reaches it — separating "the operand set is incomplete" from "the all-if-arms rule is wrong here".
//
// Context: cont.124 predicts din correctly on two deliveries and fails on two others. The Aq parser was the
// suspect, but dump3's Aq extracts perfectly:
//
//	[512478700, 4852322577, 303094935, 671215749030, 134925211753]
//
// and its din index is 0, so the target is 134925211753. The failure is therefore in the accumulator, not
// the key table.
//
//   - target reachable by SOME combination -> the operands are right and the all-if rule needs qualifying
//   - target unreachable at all            -> a check is still missing or mis-extracted for this delivery
func TestReachTarget(t *testing.T) {
	cases := []struct {
		path   string
		target float64
	}{
		{"../sandbox_dump3.json", 134925211753},
		{"../sandbox_dump.json", 301726089325}, // din idx 4 -> reversed Aq[4]; see note below
	}
	for _, c := range cases {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		src, acc := deobfuscate(t, cap.Script)
		tables, _, _ := ExtractNumberTablesFloat(src)
		declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
		if declM == nil {
			continue
		}
		init, _ := strconv.ParseFloat(src[declM[2]:declM[3]], 64)
		declOff := declM[0]

		checks, err := ExtractIntegrityChecks(src, acc)
		if err != nil {
			continue
		}
		resolve := func(o *Operand) (float64, bool) {
			if o == nil {
				return 0, false
			}
			if o.Literal {
				return o.Value, true
			}
			if o.TableRef {
				var fb float64
				have := false
				for _, tab := range tables {
					if o.Index < 0 || o.Index >= len(tab) || math.IsNaN(tab[o.Index]) {
						continue
					}
					if tab[o.Index] != math.Trunc(tab[o.Index]) {
						return tab[o.Index], true
					}
					if !have {
						fb, have = tab[o.Index], true
					}
				}
				return fb, have
			}
			return 0, false
		}
		type ck struct {
			op   byte
			arms []float64
		}
		var inline, nested []ck
		for _, c2 := range checks {
			if c2.ElseArm == nil && c2.CatchArm == nil {
				continue
			}
			var arms []float64
			addArm := func(v float64) {
				for _, a := range arms {
					if a == v {
						return
					}
				}
				arms = append(arms, v)
			}
			for _, o := range []*Operand{c2.IfArm, c2.ElseArm, c2.CatchArm} {
				if v, ok := resolve(o); ok {
					addArm(v)
				}
			}
			if len(arms) == 1 {
				if p, ok := CompleteArm(arms[0], false); ok {
					addArm(p)
				}
			} else if len(arms) >= 2 {
				// A table index can exist in several tables; correct a mis-resolved arm from its partner.
				arms[0], arms[1] = CorrectArms(arms[0], arms[1])
			}
			// A division check whose other arm is a call result cannot be completed from checkPairs —
			// divisor pairs vary per delivery (1.73/2.11, 2/1.81, 1.67/1.43). The divisors ARE fractional
			// numeric-table entries though, so offer those as candidates rather than dropping the arm.
			if c2.Op == '/' && len(arms) < 2 {
				for _, tab := range tables {
					for _, v := range tab {
						if !math.IsNaN(v) && v > 1 && v < 4 && v != math.Trunc(v) {
							addArm(v)
						}
					}
				}
			}
			if len(arms) == 0 {
				continue
			}
			if c2.Pos > declOff {
				inline = append(inline, ck{c2.Op, arms})
			} else {
				nested = append(nested, ck{c2.Op, arms})
			}
		}
		t.Logf("%-24s acc=%s init=%.0f  inline=%d nested=%d  target=%.0f",
			c.path, acc, init, len(inline), len(nested), c.target)
		for _, k := range inline {
			t.Logf("    inline %c %v", k.op, k.arms)
		}
		for _, k := range nested {
			t.Logf("    nested %c %v", k.op, k.arms)
		}
		if len(nested) == 0 || len(nested) > 8 {
			t.Logf("    unusable nested count")
			continue
		}

		nidx := make([]int, len(nested))
		for i := range nidx {
			nidx[i] = i
		}
		perms := permutations(nidx)
		all := append(append([]ck{}, inline...), nested...)
		choice := make([]int, len(all))
		hit := false
		var walk func(d int)
		walk = func(d int) {
			if hit {
				return
			}
			if d == len(all) {
				for _, p := range perms {
					v := init
					for i, k := range inline {
						v = step{k.op, k.arms[choice[i]%len(k.arms)], ""}.apply(v)
					}
					for _, idx := range p {
						k := nested[idx]
						v = step{k.op, k.arms[choice[len(inline)+idx]%len(k.arms)], ""}.apply(v)
					}
					if v == c.target || v == -c.target {
						hit = true
						t.Logf("    >>> REACHABLE (some combination reaches the target)")
						return
					}
				}
				return
			}
			for j := range all[d].arms {
				choice[d] = j
				walk(d + 1)
			}
		}
		walk(0)
		if !hit {
			t.Logf("    target NOT reachable by any arm combination or nested ordering")
			t.Logf("    -> a check is still missing or mis-extracted for this delivery")
		}
	}
}
