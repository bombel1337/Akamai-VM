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

// allSolvedOrders returns EVERY check ordering that lands the accumulator on one of the delivery's Aq keys.
//
// cont.129 paired dvc's letters against a single solved order and got 7 of 12 checks agreeing, with the
// five conflicts all being COMMUTING operations — the arithmetic cannot distinguish their order, so the
// solve returns an arbitrary member of an equivalence class. Collecting every valid order lets the letter
// map be resolved by consistency ACROSS deliveries instead of by one arbitrary pick.
func allSolvedOrders(t *testing.T, script string, limit int) [][]float64 {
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
		return nil
	}
	progs, err := vmProgramsFromScript(script)
	if err != nil {
		return nil
	}
	var out [][]float64
	seen := map[string]bool{}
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
						key := strings.Trim(strings.Replace(strconv.FormatFloat(seq[0], 'g', -1, 64), " ", "", -1), "")
						for _, s := range seq {
							key += "|" + strconv.FormatFloat(s, 'g', -1, 64)
						}
						if !seen[key] {
							seen[key] = true
							out = append(out, append([]float64(nil), seq...))
						}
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

// TestDvcResolveLetterMap completes the check -> letter map by requiring consistency across deliveries.
//
// Each capture contributes several valid orderings (commuting operations are interchangeable in the
// arithmetic). Choosing one ordering per capture such that all the induced letter maps agree pins the
// letters that a single arbitrary ordering left ambiguous.
func TestDvcResolveLetterMap(t *testing.T) {
	type capRow struct {
		path    string
		letters []string
		orders  [][]float64
	}
	var rows []capRow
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
		orders := allSolvedOrders(t, cap.Script, 400)
		var usable [][]float64
		for _, o := range orders {
			if len(o) == len(letters) {
				usable = append(usable, o)
			}
		}
		t.Logf("%-24s letters=%d  valid orderings=%d (usable %d)", p, len(letters), len(orders), len(usable))
		if len(usable) == 0 {
			continue
		}
		rows = append(rows, capRow{p, letters, usable})
	}
	if len(rows) == 0 {
		t.Skip("no usable captures")
	}

	// Depth-first: pick one ordering per capture, merging into a shared map, backtracking on conflict.
	best := map[string]string{}
	var pick func(i int, m map[string]string) bool
	pick = func(i int, m map[string]string) bool {
		if i == len(rows) {
			for k, v := range m {
				best[k] = v
			}
			return true
		}
		for _, ord := range rows[i].orders {
			next := make(map[string]string, len(m))
			for k, v := range m {
				next[k] = v
			}
			ok := true
			for j, pv := range ord {
				k := strconv.FormatFloat(pv, 'g', -1, 64)
				l := rows[i].letters[j]
				if prev, seen := next[k]; seen && prev != l {
					ok = false
					break
				}
				next[k] = l
			}
			if ok && pick(i+1, next) {
				return true
			}
		}
		return false
	}
	if !pick(0, map[string]string{}) {
		t.Log("no combination of valid orderings yields a consistent map")
		t.Log("  -> either an ordering is missing from the enumeration, or the letter is not a")
		t.Log("     function of the check alone")
		return
	}
	t.Logf(">>> CONSISTENT check -> letter map across %d deliveries (%d entries):", len(rows), len(best))
	for k, v := range best {
		t.Logf("     pass=%-8s -> %q", k, v)
	}
}
