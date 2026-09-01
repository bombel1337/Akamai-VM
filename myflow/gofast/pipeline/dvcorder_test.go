package pipeline

import (
	"encoding/json"
	"os"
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
//
// The solve lives in checksolve.go now; this keeps the research tests reading the same code PredictDvc does.
func solvedCheckOrder(t *testing.T, script string) ([]float64, bool) {
	t.Helper()
	s, err := SolveChecks(script)
	if err != nil {
		return nil, false
	}
	orders := s.AllOrders(1)
	if len(orders) == 0 {
		return nil, false
	}
	return orders[0], true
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
