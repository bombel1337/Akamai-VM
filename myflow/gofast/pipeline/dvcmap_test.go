package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestDvcCheckLetterMap derives the check -> letter mapping that produces dvc, without fixing the string
// decoder.
//
// cont.128 established that each integrity check appends a letter to dvc AND mutates Z6d, so dvc is the
// letter trace of the same checks whose arithmetic trace is Z6d. The letters themselves resolve through
// the string cipher and the decoder gets several wrong.
//
// But the letters need not be decoded at all. For each capture we know:
//   - the dvc string, i.e. the letters IN EXECUTION ORDER, from a wred dump;
//   - the checks and their operand pairs, from the AST extractor.
//
// Pairing them by position yields check -> letter. If a check's letter is the same across deliveries — as
// its operand pair is — the map is a fixed property of akamai's design and dvc becomes computable exactly
// the way Z6d is: run the checks in order, emit each one's letter.
//
// A check is identified by its PASS operand, which is delivery-independent (cont.125's checkPairs).
func TestDvcCheckLetterMap(t *testing.T) {
	type row struct {
		path    string
		letters []string
		passes  []float64
	}
	var rows []row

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

		src, acc := deobfuscate(t, cap.Script)
		tables, _, _ := ExtractNumberTablesFloat(src)
		declM := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`).FindStringSubmatchIndex(src)
		if declM == nil {
			continue
		}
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
					if o.Index < 0 || o.Index >= len(tab) {
						continue
					}
					v := tab[o.Index]
					if v != float64(int64(v)) {
						return v, true
					}
					if !have {
						fb, have = v, true
					}
				}
				return fb, have
			}
			return 0, false
		}
		// Inline checks (after the declaration) run first, in source order; then the nested ones.
		var inline, nested []float64
		for _, c := range checks {
			if c.ElseArm == nil && c.CatchArm == nil {
				continue
			}
			v, ok := resolve(c.IfArm)
			other, ok2 := resolve(c.ElseArm)
			if ok && ok2 {
				v, _ = CorrectArms(v, other)
			} else if !ok && ok2 {
				if pv, ok3 := CompleteArm(other, false); ok3 {
					v, ok = pv, true
				}
			}
			if !ok {
				continue
			}
			if c.Pos > declOff {
				inline = append(inline, v)
			} else {
				nested = append(nested, v)
			}
		}
		passes := append(append([]float64{}, inline...), nested...)
		t.Logf("%-24s letters=%d checks=%d  dvc=%q", p, len(letters), len(passes), cap.Dvc)
		t.Logf("     pass operands (inline then nested): %v", passes)
		rows = append(rows, row{p, letters, passes})
	}

	// Do the counts line up? If dvc has one letter per check, pairing is meaningful.
	for _, r := range rows {
		if len(r.letters) != len(r.passes) {
			t.Logf("%-24s COUNT MISMATCH: %d letters vs %d checks — pairing not yet valid",
				r.path, len(r.letters), len(r.passes))
		}
	}

	// Build the map where counts agree, and report conflicts across deliveries.
	m := map[string][]string{}
	for _, r := range rows {
		if len(r.letters) != len(r.passes) {
			continue
		}
		for i, pv := range r.passes {
			k := strconv.FormatFloat(pv, 'g', -1, 64)
			m[k] = append(m[k], r.letters[i])
		}
	}
	if len(m) == 0 {
		t.Log("no capture had matching counts; cannot derive the map yet")
		return
	}
	consistent := true
	for k, vs := range m {
		uniq := map[string]bool{}
		for _, v := range vs {
			uniq[v] = true
		}
		if len(uniq) == 1 {
			t.Logf("  check pass=%-8s -> letter %q  (%d captures agree)", k, vs[0], len(vs))
		} else {
			consistent = false
			t.Logf("  check pass=%-8s -> CONFLICT %v", k, vs)
		}
	}
	if consistent {
		t.Log(">>> the check -> letter map is CONSISTENT across deliveries")
	} else {
		t.Log("map is not consistent; either the order model or the pairing is off")
	}
	_ = fmt.Sprint
}
