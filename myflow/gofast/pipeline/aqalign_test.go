package pipeline

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// aqRead extracts the Aq keys from one program, choosing between the two operand alignments by RULE.
//
// ExtractAqTable's own comment records the defect this addresses: each entry is followed by `<htOp> 00`,
// a marker byte sits between operand and separator on SOME entries only, and where both alignments decode
// plausibly it takes the first — which is wrong on p7H's second key (aqscan_test.go).
//
//	d0      the shipped behaviour (first plausible alignment wins)
//	opcode  learn each width's push opcode from unambiguous entries; pick the agreeing alignment
//	marker  learn the MARKER byte from unambiguous shifted (d=1) entries of any width; an ambiguous entry
//	        is read shifted when the byte before its separator is that marker
//	strict  marker AND corroboration: read shifted only when the marker matches and the shifted read's
//	        push opcode also occurs on a different entry of the same width. Two independent signals, so a
//	        coincidental marker byte alone cannot move a key.
//
// The marker is width-independent — it sits between operand and separator whatever the operand's size —
// so float64 entries, which are never ambiguous, can teach it to the int32 ones that are.
func aqRead(code []byte, htOp int, start, want int, rule string) []float64 {
	plausible := func(v float64) bool {
		a := math.Abs(v)
		return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
	}
	var seps []int
	for s := start; s+1 < len(code); s++ {
		if int(code[s]) == htOp && code[s+1] == 0 {
			seps = append(seps, s)
		}
	}
	type cand struct {
		v     float64
		opAt  int
		isF64 bool
		d, s  int
	}
	var entries [][]cand
	for _, s := range seps {
		if len(entries) >= want {
			break
		}
		var cs []cand
		for _, d := range []int{0, 1} {
			if s-9-d >= 0 {
				if v := math.Float64frombits(binary.BigEndian.Uint64(code[s-8-d : s-d])); plausible(v) {
					cs = append(cs, cand{v, s - 9 - d, true, d, s})
				}
			}
		}
		if len(cs) == 0 {
			for _, d := range []int{0, 1} {
				if s-5-d >= 0 {
					if v := float64(int32(binary.BigEndian.Uint32(code[s-4-d : s-d]))); plausible(v) {
						cs = append(cs, cand{v, s - 5 - d, false, d, s})
					}
				}
			}
		}
		if len(cs) > 0 {
			entries = append(entries, cs)
		}
	}
	learnedOp := map[bool]map[byte]int{true: {}, false: {}}
	markers := map[byte]int{}
	for _, cs := range entries {
		if len(cs) != 1 {
			continue
		}
		learnedOp[cs[0].isF64][code[cs[0].opAt]]++
		if cs[0].d == 1 {
			markers[code[cs[0].s-1]]++
		}
	}
	var out []float64
	for _, cs := range entries {
		v := cs[0].v
		if len(cs) > 1 {
			switch rule {
			case "opcode":
				bestN := 0
				for _, c := range cs {
					if n := learnedOp[c.isF64][code[c.opAt]]; n > bestN {
						v, bestN = c.v, n
					}
				}
			case "marker":
				for _, c := range cs {
					if c.d == 1 && markers[code[c.s-1]] > 0 {
						v = c.v
						break
					}
				}
			case "strict":
				for _, c := range cs {
					if c.d != 1 || markers[code[c.s-1]] == 0 {
						continue
					}
					for _, other := range entries {
						if other[0].s == c.s {
							continue
						}
						for _, o := range other {
							if o.isF64 == c.isF64 && code[o.opAt] == code[c.opAt] {
								v = c.v
							}
						}
					}
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// TestAqAlignmentRule scores the shipped alignment choice and the alternatives against every delivery
// whose TRUE din is known: which Aq table puts the delivery's own replayed accumulator value (dvc order)
// at the position that names its true din. "CHANGED" marks a table that differs from the shipped one, so a
// rule that keeps a verdict while silently moving a key is visible.
func TestAqAlignmentRule(t *testing.T) {
	rules := []string{"d0", "opcode", "marker", "strict"}
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	seen := map[string]bool{}
	score := map[string][2]int{}
	changed := map[string]int{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c truthCap
		if json.Unmarshal(raw, &c) != nil || len(c.Script) < 10000 || c.Dvc == "" || len(c.Din) == 0 {
			continue
		}
		s, err := SolveChecks(c.Script)
		if err != nil || seen[s.Acc] {
			continue
		}
		seen[s.Acc] = true
		steps, ok := trueOrderSteps(s, c.Dvc)
		if !ok {
			continue
		}
		replay := s.Init
		for _, st := range steps {
			replay = st.apply(replay)
		}
		for _, code := range s.Programs {
			hits := DelimitPermTable(code, dinPermLen)
			if len(hits) == 0 {
				continue
			}
			start := hits[len(hits)-1].Off + 4*dinPermLen
			// Same anchoring as ExtractAqTable: begin 4 bytes before the first plausible float64. Starting at
			// the table end instead admits an earlier separator and shifts every position by one.
			anchor := -1
			for k := start; k+9 <= len(code); k++ {
				f := math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))
				if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Abs(f) >= 1e4 && math.Abs(f) <= 1e13 && f == math.Trunc(f) {
					anchor = k
					break
				}
			}
			if anchor < 0 {
				t.Logf("%-6s no float64 anchor (contiguous-run fallback) — not covered by this rule test", s.Acc)
				continue
			}
			if start = anchor - 4; start < 0 {
				start = 0
			}
			shipped := fmt.Sprint(ExtractAqTable(code, hits[0].Op))
			// Control: rule d0 must BE the shipped extractor, or no score below means anything.
			if got := fmt.Sprint(aqRead(code, hits[0].Op, start, len(hits), "d0")); got != shipped {
				t.Errorf("%-6s control failed: d0 %s != shipped %s", s.Acc, got, shipped)
			}
			var cands [][]int
			for i := len(hits) - 1; i >= 0; i-- {
				pv := hits[i].Vals
				r := make([]int, len(pv))
				for j, v := range pv {
					r[len(pv)-1-j] = v
				}
				cands = append(cands, r)
			}
			wantDin := fmt.Sprint(c.Din)
			line := fmt.Sprintf("%-6s %-38s", s.Acc, filepath.Base(p))
			for _, rule := range rules {
				aq := aqRead(code, hits[0].Op, start, len(hits), rule)
				verdict := "no-landing"
				for pos, k := range aq {
					if k != replay && k != -replay {
						continue
					}
					if idx := len(cands) - 1 - pos; idx >= 0 && idx < len(cands) {
						verdict = "WRONG-din"
						if fmt.Sprint(cands[idx]) == wantDin {
							verdict = "TRUE-din"
						}
					}
				}
				e := score[rule]
				if verdict == "TRUE-din" {
					e[0]++
				} else {
					e[1]++
				}
				score[rule] = e
				mark := ""
				if fmt.Sprint(aq) != shipped {
					mark = "*"
					changed[rule]++
				}
				line += fmt.Sprintf("  %s=%s%-10s", rule, mark, verdict)
			}
			t.Log(line)
		}
	}
	for _, r := range rules {
		t.Logf("rule %-7s: %d true din, %d not, %d table(s) CHANGED vs shipped (* above)", r, score[r][0], score[r][1], changed[r])
	}
}
