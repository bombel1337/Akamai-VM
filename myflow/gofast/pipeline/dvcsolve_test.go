package pipeline

import (
	"encoding/json"
	"os"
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
//
// The solve itself now lives in checksolve.go (SolveChecks + AllOrders) so PredictDvc can use it.
func allSolvedOrders(t *testing.T, script string, limit int) [][]float64 {
	t.Helper()
	s, err := SolveChecks(script)
	if err != nil {
		t.Logf("solve checks: %v", err)
		return nil
	}
	return s.AllOrders(limit)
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
