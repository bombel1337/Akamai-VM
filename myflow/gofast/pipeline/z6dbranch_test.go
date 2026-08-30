package pipeline

import (
	"encoding/binary"
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestReachableAqValues asks whether the delivery's Aq entries are exactly the outcomes of the integrity
// checks under different BRANCH choices.
//
// cont.112: the checks are automation-detection and self-integrity probes, and a check whose else arm runs
// is one that FAILED. So Aq should hold the accumulator values for the different pass/fail combinations
// Akamai anticipates — one of which is the CLEAN browser. If flipping arms reaches other Aq entries
// exactly, the model is confirmed and the clean value is identifiable.
//
// That matters because every Z6d captured in this session came from a CDP-driven Chrome, which may itself
// trip the automation checks. If so those captures are the BOT path and must not be baked into the
// generator.
func TestReachableAqValues(t *testing.T) {
	path := os.Getenv("DIN_SCRIPT")
	if path == "" {
		path = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no script at %s", path)
	}
	src, acc := deobfuscate(t, string(raw))
	tables, _, ok := ExtractNumberTablesFloat(src)
	if !ok {
		t.Fatal("float number tables did not decode")
	}
	t.Logf("numeric tables: %d", len(tables))

	// Aq entries from the din program, magnitude-filtered and sign-agnostic (cont.111).
	progs, err := vmProgramsFromScript(string(raw))
	if err != nil {
		t.Fatalf("vm programs: %v", err)
	}
	var aq []float64
	for _, code := range progs {
		if len(ExtractDinCandidates(code)) == 0 {
			continue
		}
		for i := 0; i+8 <= len(code); i++ {
			v := math.Float64frombits(binary.BigEndian.Uint64(code[i : i+8]))
			a := math.Abs(v)
			if math.IsNaN(v) || math.IsInf(v, 0) || a <= 1e4 || a >= 1e15 || v != math.Trunc(v) {
				continue
			}
			aq = append(aq, v)
		}
	}
	t.Logf("Aq entries (|v| in [1e4,1e15)): %v", aq)
	if len(aq) == 0 {
		t.Fatal("no Aq entries located")
	}

	// Declaration and check groups.
	decl := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
	if decl == nil {
		t.Fatal("no declaration")
	}
	init, _ := strconv.ParseFloat(src[decl[2]:decl[3]], 64)
	declOff := decl[0]

	type ck struct {
		op         byte
		arms       []float64 // resolved operands, if-arm first
		nestedSide bool
	}
	var checks []ck
	for _, g := range extractCheckGroups(src, acc) {
		op := g.Op[0]
		if g.Op == "/round" {
			op = '/'
		}
		for k := 0; k < len(g.Sites) && k < len(g.Vals); k += 3 {
			var arms []float64
			for j := k; j < k+3 && j < len(g.Vals); j++ {
				if v, ok := resolveOperandAll(g.Vals[j], tables); ok {
					dup := false
					for _, a := range arms {
						if a == v {
							dup = true
						}
					}
					if !dup {
						arms = append(arms, v)
					}
				}
			}
			if len(arms) == 0 {
				continue
			}
			checks = append(checks, ck{op, arms, g.Sites[k] <= declOff})
		}
	}
	t.Logf("init = %.0f, checks = %d", init, len(checks))
	for i, c := range checks {
		side := "inline"
		if c.nestedSide {
			side = "nested"
		}
		t.Logf("  [%2d] %s %c arms=%v", i, side, c.op, c.arms)
	}
	if len(checks) > 14 {
		t.Skipf("too many checks (%d) to enumerate arms exhaustively here", len(checks))
	}

	// Enumerate arm choices for every check, applying inline checks in source order followed by nested
	// ones (cont.106: the accumulator still reads its init value at the first inline check).
	var inline, nested []ck
	for _, c := range checks {
		if c.nestedSide {
			nested = append(nested, c)
		} else {
			inline = append(inline, c)
		}
	}
	// The nested checks live in functions invoked after the declaring one, so their relative order is not
	// given by the source. Enumerate it alongside the arm choices rather than assuming source order.
	nidx := make([]int, len(nested))
	for i := range nidx {
		nidx[i] = i
	}
	nperms := permutations(nidx)
	t.Logf("inline=%d nested=%d, nested orderings=%d", len(inline), len(nested), len(nperms))

	hitsByAq := map[float64]int{}
	all := append(append([]ck{}, inline...), nested...)
	choice := make([]int, len(all))
	var walk func(d int)
	walk = func(d int) {
		if d == len(all) {
			for _, p := range nperms {
				v := init
				bad := false
				for i, c := range inline {
					v = step{c.op, c.arms[choice[i]%len(c.arms)], ""}.apply(v)
					if math.IsNaN(v) || math.IsInf(v, 0) {
						bad = true
						break
					}
				}
				if bad {
					continue
				}
				for _, k := range p {
					c := nested[k]
					v = step{c.op, c.arms[choice[len(inline)+k]%len(c.arms)], ""}.apply(v)
					if math.IsNaN(v) || math.IsInf(v, 0) {
						bad = true
						break
					}
				}
				if bad {
					continue
				}
				for _, a := range aq {
					if v == a || v == -a {
						hitsByAq[a]++
					}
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

	if len(hitsByAq) == 0 {
		t.Log("no arm combination reaches ANY Aq entry in this fixed order")
		t.Log("    -> either the nested order matters (it is not enumerated here) or an operand is wrong")
		return
	}
	for a, n := range hitsByAq {
		t.Logf(">>> Aq entry %.0f reachable by %d arm combination(s)", a, n)
	}
	t.Logf("%d of %d Aq entries are reachable", len(hitsByAq), len(aq))
}
