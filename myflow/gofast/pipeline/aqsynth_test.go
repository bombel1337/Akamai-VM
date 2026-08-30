package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestSynthesiseAq tests the idea that removes the need to extract Aq from bytecode at all.
//
// Aq's entries ARE the accumulator's possible values — one per combination of check outcomes. So
// enumerating arm choices should REPRODUCE the Aq set, and our profile's combination is the one whose
// value sits at the observed din index. That matters because Aq cannot be pattern-scanned: its entries use
// mixed encodings within a delivery (RE_STATE cont.118).
//
// cap2 is the test case: it is the one delivery whose Aq extracts cleanly, so the answer is known.
//
//	Aq push order : 167699979195  670692970935  11774486183  28171958093  678905704210
//	reversed (Ht order) : [678905704210, 28171958093, 11774486183, 670692970935, 167699979195]
//	observed din index 4  ->  Z6d = 167699979195
//
// If the enumeration produces that value — and ideally the whole set — the arithmetic model is confirmed
// end to end and the combination that yields it IS our profile's check outcomes, which is exactly what
// cold start needs.
func TestSynthesiseAq(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip("cap2 absent")
	}
	var cap struct {
		Script string `json:"script"`
		Din    []int  `json:"din"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("cap2 unusable")
	}
	wantAq := []float64{678905704210, 28171958093, 11774486183, 670692970935, 167699979195}
	const target = 167699979195.0 // Aq[4], the entry the observed din index selects

	src, acc := deobfuscate(t, cap.Script)
	tables, _, ok := ExtractNumberTablesFloat(src)
	if !ok {
		t.Fatal("number tables did not decode")
	}
	declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
	if declM == nil {
		t.Fatal("no declaration")
	}
	init, _ := strconv.ParseFloat(src[declM[2]:declM[3]], 64)
	declOff := declM[0]
	t.Logf("accumulator %q, init %.0f, target Z6d %.0f", acc, init, target)


	// AST extraction, not regex: the regex path lost `+2222` entirely and collapsed arms, which is why
	// this synthesis (and two earlier approaches) reproduced nothing.
	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		t.Fatalf("extract checks: %v", err)
	}
	type ck struct {
		op     byte
		arms   []float64
		nested bool
	}
	resolve := func(o *Operand) (float64, bool) {
		if o == nil {
			return 0, false
		}
		if o.Literal {
			return o.Value, true
		}
		if o.TableRef {
			// Prefer a fractional hit; the divisors are fractional entries in a non-primary table.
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
	var inline, nested []ck
	unresolved := 0
	for _, c := range checks {
		var arms []float64
		add := func(v float64) {
			for _, a := range arms {
				if a == v {
					return
				}
			}
			arms = append(arms, v)
		}
		for _, o := range []*Operand{c.IfArm, c.ElseArm, c.CatchArm} {
			if v, ok := resolve(o); ok {
				add(v)
			} else if o != nil {
				unresolved++
			}
		}
		// Complete a missing arm from its known partner. The operand PAIRS are fixed across deliveries;
		// only their storage varies (literal / table index / getter), and the getter form cannot be
		// resolved statically because the returned variable is itself computed.
		if len(arms) == 1 {
			if p, ok := CompleteArm(arms[0], false); ok {
				add(p)
			}
		}
		if len(arms) == 0 {
			continue
		}
		// Drop the arm-less artifact: a check with only an if-arm is the nested try/if duplicate, not a
		// real check (cont.120).
		if c.ElseArm == nil && c.CatchArm == nil {
			continue
		}
		// Split by the declaration's position, the way execution actually works: the declaring function
		// runs its own checks inline in source order, and checks in nested functions run afterwards
		// (measured, cont.106/108). Guessing the split by taking "the last N" was a placeholder.
		if c.Pos > declOff {
			inline = append(inline, ck{c.Op, arms, false})
		} else {
			nested = append(nested, ck{c.Op, arms, true})
		}
	}
	t.Logf("checks: %d inline, %d nested (unresolved arms: %d)", len(inline), len(nested), unresolved)
	for _, c := range inline {
		t.Logf("  inline %c %v", c.op, c.arms)
	}
	for _, c := range nested {
		t.Logf("  nested %c %v", c.op, c.arms)
	}
	if len(inline)+len(nested) == 0 || len(nested) > 8 {
		t.Skipf("check set unusable for enumeration (%d nested)", len(nested))
	}

	nidx := make([]int, len(nested))
	for i := range nidx {
		nidx[i] = i
	}
	perms := permutations(nidx)

	// Collect every reachable value, then ask two questions: is the target reachable, and does the set of
	// reachable values contain the known Aq entries?
	reachable := map[float64]bool{}
	all := append(append([]ck{}, inline...), nested...)
	choice := make([]int, len(all))
	// Record the solutions that land on the target. The arm choices ARE the check outcomes for the
	// profile that produced this capture — which is what cold start needs, since our sandbox always
	// presents the same environment.
	type solution struct {
		armsInline []float64
		armsNested []float64
		order      []int
	}
	var solutions []solution
	var walk func(d int)
	walk = func(d int) {
		if d == len(all) {
			for _, p := range perms {
				v := init
				for i, c := range inline {
					v = step{c.op, c.arms[choice[i]%len(c.arms)], ""}.apply(v)
				}
				for _, k := range p {
					c := nested[k]
					v = step{c.op, c.arms[choice[len(inline)+k]%len(c.arms)], ""}.apply(v)
				}
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				reachable[v] = true
				if v == target || v == -target {
					s := solution{order: append([]int(nil), p...)}
					for i, c := range inline {
						s.armsInline = append(s.armsInline, c.arms[choice[i]%len(c.arms)])
					}
					for k := range nested {
						s.armsNested = append(s.armsNested, nested[k].arms[choice[len(inline)+k]%len(nested[k].arms)])
					}
					solutions = append(solutions, s)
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
	t.Logf("solutions landing on the target: %d", len(solutions))
	for i, s := range solutions {
		if i >= 6 {
			t.Logf("  (%d more)", len(solutions)-6)
			break
		}
		t.Logf("  inline arms %v | nested arms %v | nested order %v", s.armsInline, s.armsNested, s.order)
	}
	t.Logf("distinct reachable accumulator values: %d", len(reachable))

	hitTarget := reachable[target]
	hits := 0
	for _, a := range wantAq {
		if reachable[a] || reachable[-a] {
			hits++
			t.Logf("  Aq entry %.0f  REACHABLE", a)
		}
	}
	t.Logf("Aq entries reproduced: %d of %d;  target reachable: %v", hits, len(wantAq), hitTarget)
	if hits == 0 {
		t.Log("    -> the enumeration reproduces none of Aq. Either checks are missing from the")
		t.Log("       extraction (cont.113: the /RZ operands and skipped checks) or the order model is wrong.")
	}
}
