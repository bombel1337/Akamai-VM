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

// solvedCheckOrder returns the check PASS operands in true EXECUTION order for a delivery, by running the
// same solve that predicts din: inline checks in source order, then whichever nested ordering lands the
// accumulator on one of the delivery's Aq keys.
//
// This is the piece the first attempt at the dvc letter map was missing. Pairing letters against SOURCE
// order made only two checks agree across deliveries (555 -> "l", 1.73 -> "k"); the nested block's order is
// not its source order, and Z6d's solve is what determines it.
func solvedCheckOrder(t *testing.T, script string) ([]float64, bool) {
	src, acc := deobfuscate(t, script)
	tables, _, _ := ExtractNumberTablesFloat(src)
	declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
	if declM == nil {
		return nil, false
	}
	init, _ := strconv.ParseFloat(src[declM[2]:declM[3]], 64)
	declOff := declM[0]
	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		return nil, false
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
			inline = append(inline, ck{c.Op, arms})
		} else {
			nested = append(nested, ck{c.Op, arms})
		}
	}
	if len(nested) == 0 || len(nested) > 8 {
		return nil, false
	}
	progs, err := vmProgramsFromScript(script)
	if err != nil {
		return nil, false
	}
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
		var out []float64
		var walk func(d int) bool
		walk = func(d int) bool {
			if d < len(all) {
				for j := range all[d].arms {
					choice[d] = j
					if walk(d + 1) {
						return true
					}
				}
				return false
			}
			for _, perm := range permutations(nidx) {
				v := init
				seq := make([]float64, 0, len(all))
				for i, c := range inline {
					a := c.arms[choice[i]]
					v = step{c.op, a, ""}.apply(v)
					seq = append(seq, a)
				}
				for _, k := range perm {
					a := nested[k].arms[choice[len(inline)+k]]
					v = step{nested[k].op, a, ""}.apply(v)
					seq = append(seq, a)
				}
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for _, val := range aq {
					if val == v || val == -v {
						out = seq
						return true
					}
				}
			}
			return false
		}
		if walk(0) {
			return out, true
		}
	}
	return nil, false
}

// TestDvcLetterMapSolvedOrder pairs dvc's letters with the checks in SOLVED execution order.
//
// If a check's letter is a fixed property of akamai's design — as its operand pair is — the map will agree
// across deliveries, and dvc becomes computable exactly as Z6d is: run the checks in order, emit each
// one's letter followed by '+'.
func TestDvcLetterMapSolvedOrder(t *testing.T) {
	m := map[string][]string{}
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
		var letters []string
		for _, part := range strings.Split(cap.Dvc, "+") {
			if part != "" {
				letters = append(letters, part)
			}
		}
		order, ok := solvedCheckOrder(t, cap.Script)
		if !ok {
			t.Logf("%-24s solve failed", p)
			continue
		}
		t.Logf("%-24s letters=%d checks=%d  order=%v", p, len(letters), len(order), order)
		if len(letters) != len(order) {
			t.Logf("     count mismatch (%d vs %d) — skipped for the map", len(letters), len(order))
			continue
		}
		for i, pv := range order {
			k := strconv.FormatFloat(pv, 'g', -1, 64)
			m[k] = append(m[k], letters[i])
		}
	}
	consistent := true
	for k, vs := range m {
		uniq := map[string]bool{}
		for _, v := range vs {
			uniq[v] = true
		}
		if len(uniq) == 1 {
			t.Logf("  pass=%-8s -> %q  (%d agree)", k, vs[0], len(vs))
		} else {
			consistent = false
			t.Logf("  pass=%-8s -> CONFLICT %v", k, vs)
		}
	}
	if len(m) > 0 && consistent {
		t.Log(">>> check -> letter map is CONSISTENT across deliveries")
	}
}
