package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// checkStep is one check in a candidate ordering, carrying where it was written.
type checkStep struct {
	Op     byte
	Arm    float64
	Pos    int  // source offset of the try statement
	Nested bool // before the accumulator's declaration, i.e. runs in a later-invoked function
}

// solvedOrdersDetailed is allSolvedOrders but keeping each step's source position, so the correct ordering
// can be compared against candidate discriminators.
//
// cont.130: dvc is reproduced byte-for-byte, but commuting operations leave several orderings that satisfy
// the arithmetic identically while differing in dvc. Source order is NOT the tie-break (dump5's correct
// ordering is the third of six). This exposes the positions so a real rule can be looked for.
func solvedOrdersDetailed(t *testing.T, script string, limit int) [][]checkStep {
	src, acc := deobfuscate(t, script)
	tables, _, _ := ExtractNumberTablesFloat(src)
	declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
	if declM == nil {
		return nil
	}
	init, _ := strconv.ParseFloat(src[declM[2]:declM[3]], 64)
	declOff := declM[0]
	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		return nil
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
	var fracs []float64
	for _, tab := range tables {
		for _, v := range tab {
			if !math.IsNaN(v) && v > 1 && v < 4 && v != math.Trunc(v) {
				dup := false
				for _, f := range fracs {
					if f == v {
						dup = true
					}
				}
				if !dup {
					fracs = append(fracs, v)
				}
			}
		}
	}
	type ck struct {
		op   byte
		arms []float64
		pos  int
	}
	var inline, nested []ck
	for _, c := range checks {
		if c.ElseArm == nil && c.CatchArm == nil {
			continue
		}
		var arms []float64
		v, ok := resolve(c.IfArm)
		other, ok2 := resolve(c.ElseArm)
		switch {
		case ok && ok2:
			v, _ = CorrectArms(v, other)
			arms = []float64{v}
		case ok:
			arms = []float64{v}
		case ok2:
			if pv, ok3 := CompleteArm(other, false); ok3 {
				arms = []float64{pv}
			}
		}
		if len(arms) == 0 && c.Op == '/' {
			arms = append(arms, fracs...)
		}
		if len(arms) == 0 {
			continue
		}
		if c.Pos > declOff {
			inline = append(inline, ck{c.Op, arms, c.Pos})
		} else {
			nested = append(nested, ck{c.Op, arms, c.Pos})
		}
	}
	if len(nested) == 0 || len(nested) > 8 {
		return nil
	}
	progs, err := vmProgramsFromScript(script)
	if err != nil {
		return nil
	}
	var out [][]checkStep
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		aq := ExtractAqTable(code, hits[0].Op)
		nidx := make([]int, len(nested))
		for i := range nidx {
			nidx[i] = i
		}
		all := append(append([]ck{}, inline...), nested...)
		choice := make([]int, len(all))
		var walk func(d int)
		walk = func(d int) {
			if len(out) >= limit {
				return
			}
			if d < len(all) {
				for j := range all[d].arms {
					choice[d] = j
					walk(d + 1)
				}
				return
			}
			for _, perm := range permutations(nidx) {
				v := init
				seq := make([]checkStep, 0, len(all))
				for i, c := range inline {
					a := c.arms[choice[i]]
					v = step{c.op, a, ""}.apply(v)
					seq = append(seq, checkStep{c.op, a, c.pos, false})
				}
				for _, k := range perm {
					a := nested[k].arms[choice[len(inline)+k]]
					v = step{nested[k].op, a, ""}.apply(v)
					seq = append(seq, checkStep{nested[k].op, a, nested[k].pos, true})
				}
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for _, val := range aq {
					if val == v || val == -v {
						out = append(out, seq)
						break
					}
				}
				if len(out) >= limit {
					return
				}
			}
		}
		walk(0)
		if len(out) > 0 {
			return out
		}
	}
	return out
}

// TestDvcOrderDiscriminator prints every candidate ordering with its source positions and marks the one
// that reproduces the capture's dvc, so the tie-break rule can be identified.
func TestDvcOrderDiscriminator(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Dvc    string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.Dvc == "" {
			continue
		}
		orders := solvedOrdersDetailed(t, cap.Script, 400)
		t.Logf("=== %s  want %s", p, cap.Dvc)
		for i, ord := range orders {
			var sb strings.Builder
			var nestedPos []int
			ok := true
			for _, s := range ord {
				l, have := dvcLetterOf[strconv.FormatFloat(s.Arm, 'g', -1, 64)]
				if !have {
					ok = false
					break
				}
				sb.WriteString(l)
				sb.WriteString("+")
				if s.Nested {
					nestedPos = append(nestedPos, s.Pos)
				}
			}
			if !ok {
				continue
			}
			mark := "   "
			if sb.String() == cap.Dvc {
				mark = ">>>"
			}
			asc := true
			for k := 1; k < len(nestedPos); k++ {
				if nestedPos[k] < nestedPos[k-1] {
					asc = false
				}
			}
			t.Logf(" %s [%d] %-28s nestedPosAscending=%-5v pos=%v", mark, i, sb.String(), asc, nestedPos)
			if i >= 7 {
				t.Logf("     (more suppressed)")
				break
			}
		}
	}
}
