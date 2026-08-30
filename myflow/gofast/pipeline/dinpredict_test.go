package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestPredictDin is the end-to-end cold-start test: derive din from the script ALONE and compare it with
// the din the capture actually used.
//
// The algorithm, assembled from what is now measured rather than assumed:
//
//  1. Find the accumulator by shape, and its declaration's init value (1).
//  2. Extract every guarded check from the AST, with all three arms (cont.120).
//  3. Take the IF arm of every check. The synthesis on cap2 showed the combination reproducing its known
//     Z6d is all-if-arms — so a CLEAN environment passes every check, and the else arms seen at
//     breakpoints came from the CDP session's automation detection (cont.109 vs cont.112).
//  4. Apply the inline checks in source order, then the nested ones. Their relative order is not given by
//     the source, so enumerate the 5! and keep whichever lands on a value present in the program's Aq
//     region — that is self-verifying, no oracle needed.
//  5. The matched value's push position gives Aq.indexOf(Z6d); Ht is a constant 5 tables (cont.116), so
//     the din index is 4 - pushPosition.
//
// If the predicted din equals the observed din, cold-start din is solved.
func TestPredictDin(t *testing.T) {
	for _, p := range []string{
		"../cap2.json", "../sandbox_dump.json", "../sandbox_dump2.json",
		"../sandbox_dump3.json", "../sandbox_dump4.json", "../sandbox_dump5.json", "../sandbox_dump6.json",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || len(cap.Din) != dinPermLen {
			continue
		}
		got, idx, z6d, err := predictDin(t, cap.Script)
		if err != nil {
			t.Logf("%-24s %v", p, err)
			continue
		}
		ok := got != nil && equalInts(got, cap.Din)
		verdict := "MISMATCH"
		if ok {
			verdict = "MATCH"
		}
		t.Logf("%-24s Z6d=%-16.0f idx=%d  %s", p, z6d, idx, verdict)
		if !ok && got != nil {
			t.Logf("     predicted %v", got)
			t.Logf("     observed  %v", cap.Din)
		}
	}
}

// predictDin derives din from a delivery's script alone.
func predictDin(t *testing.T, script string) ([]int, int, float64, error) {
	src, acc := deobfuscate(t, script)
	tables, _, _ := ExtractNumberTablesFloat(src)

	declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
	if declM == nil {
		return nil, -1, 0, errNoDecl
	}
	init, _ := strconv.ParseFloat(src[declM[2]:declM[3]], 64)
	declOff := declM[0]

	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		return nil, -1, 0, err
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
	// Each check contributes the value of its IF arm. Where that arm cannot be resolved directly it is
	// recovered two ways, both grounded in akamai's fixed check design rather than in guessing:
	//   - a known pair partner supplies it (`{17,76}`, `{111,749}`, …), and also CORRECTS an arm that
	//     resolved against the wrong numeric table (one delivery gave `[11 76]` where the pair is
	//     `{17,76}`);
	//   - a division's divisor cannot be paired that way, since divisor pairs vary per delivery
	//     (1.73/2.11, 2/1.81, 1.67/1.43) — but they ARE fractional table entries, so those become
	//     candidates and the correct one is settled by the Aq match.
	type ck struct {
		op   byte
		arms []float64 // candidates; usually one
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
	var inline, nested []ck
	for _, c := range checks {
		if c.ElseArm == nil && c.CatchArm == nil {
			continue // the nested try/if artifact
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
		return nil, -1, 0, errBadChecks
	}

	// Aq-region values with their push positions.
	progs, err := vmProgramsFromScript(script)
	if err != nil {
		return nil, -1, 0, err
	}
	for _, code := range progs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		// Aq in push order, mixed encodings handled (cont.123). The old inline float64 scan found only
		// 1-3 of 5 keys on most deliveries, which is why every capture except cap2 failed here.
		aq := ExtractAqTable(code, hits[0].Op)

		// Ht in the VM's order.
		cands := make([][]int, 0, len(hits))
		for i := len(hits) - 1; i >= 0; i-- {
			pv := hits[i].Vals
			r := make([]int, len(pv))
			for j, v := range pv {
				r[len(pv)-1-j] = v
			}
			cands = append(cands, r)
		}

		nidx := make([]int, len(nested))
		for i := range nidx {
			nidx[i] = i
		}
		// Enumerate candidate arms (only unresolved divisions have more than one) alongside the nested
		// orderings. The Aq match settles both at once: it is the verification, not a heuristic.
		all := append(append([]ck{}, inline...), nested...)
		choice := make([]int, len(all))
		perms := permutations(nidx)
		var res []int
		var resIdx int
		var resZ float64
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
			for _, perm := range perms {
				v := init
				for i, c := range inline {
					v = step{c.op, c.arms[choice[i]], ""}.apply(v)
				}
				for _, k := range perm {
					v = step{nested[k].op, nested[k].arms[choice[len(inline)+k]], ""}.apply(v)
				}
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for pos, val := range aq {
					if val != v && val != -v {
						continue
					}
					// Push position -> Ht index (the outer MKARRAY reverses).
					idx := len(cands) - 1 - pos
					if idx >= 0 && idx < len(cands) {
						res, resIdx, resZ = cands[idx], idx, v
						return true
					}
				}
			}
			return false
		}
		if walk(0) {
			return res, resIdx, resZ, nil
		}
	}
	return nil, -1, 0, errNoMatch
}

var (
	errNoDecl    = errStr("no accumulator declaration")
	errBadChecks = errStr("unusable check set")
	errNoMatch   = errStr("no ordering lands on an Aq-region value")
)

type errStr string

func (e errStr) Error() string { return string(e) }
