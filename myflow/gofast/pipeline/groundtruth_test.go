package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type truthCap struct {
	Script     string `json:"script"`
	Din        []int  `json:"din"`
	Dvc        string `json:"dvc"`
	AbckStatus string `json:"abckStatus"`
}

// TestGroundTruthOrder runs the check set in the order the delivery's OWN dvc dictates, and compares the
// resulting accumulator against the Aq key that the delivery's OWN din selects.
//
// This removes every free parameter the static search was enumerating. dvc is the execution order and the
// letter set; din names the Ht candidate, hence the Aq position, hence the exact Z6d the script reached.
// Both come from captures whose abckStatus is '0' — sessions that CLEARED — so they are verified by the
// only oracle that matters, whatever produced them.
//
// If the accumulator computed in the true order does not equal the true Z6d, the arithmetic model is
// wrong independently of ordering, operand resolution and check count: exactly the residue left after
// TestRefusingNeighbourhood eliminated every edit to the check set.
func TestGroundTruthOrder(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	opByOperand := func(s *CheckSolve) map[string]SolvedCheck {
		m := map[string]SolvedCheck{}
		for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
			m[formatOperand(c.Arms[0])] = c
		}
		return m
	}
	operandOfLetter := map[string]string{}
	for op, l := range dvcLetterOf {
		operandOfLetter[l] = op
	}
	seen := map[string]bool{}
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
		if err != nil {
			continue
		}
		if seen[s.Acc] {
			continue
		}
		seen[s.Acc] = true
		_, _, _, derr := s.Din()
		status := "RESOLVES"
		if derr != nil {
			status = "REFUSES"
		}
		letters := strings.Split(strings.TrimSuffix(c.Dvc, "+"), "+")
		byOp := opByOperand(s)
		// Replay in the true order.
		v := s.Init
		var trace []string
		missing := 0
		for _, l := range letters {
			operand, ok := operandOfLetter[l]
			if !ok {
				continue
			}
			ck, ok := byOp[operand]
			if !ok {
				missing++
				trace = append(trace, "?"+operand)
				continue
			}
			v = step{op: ck.Op, v: ck.Arms[0]}.apply(v)
			trace = append(trace, fmt.Sprintf("%c%s", ck.Op, operand))
		}
		// Where does the TRUE din sit in the candidate table, and what Aq key does that position name?
		trueIdx, trueZ, haveZ := -1, 0.0, false
		for _, pt := range s.ProgramTables() {
			for i, cand := range pt.Cands {
				if fmt.Sprint(cand) == fmt.Sprint(c.Din) {
					trueIdx = i
					if pos := len(pt.Cands) - 1 - i; pos >= 0 && pos < len(pt.Aq) {
						trueZ, haveZ = pt.Aq[pos], true
					}
				}
			}
		}
		t.Logf("%-8s %-8s abck=%-3s dvc letters=%2d  %s", s.Acc, status, c.AbckStatus, len(letters), filepath.Base(p))
		t.Logf("      true order: %s", strings.Join(trace, " "))
		if missing > 0 {
			t.Logf("      %d dvc letter(s) name an operand the extractor never found", missing)
		}
		if trueIdx < 0 {
			t.Logf("      TRUE din is NOT in the candidate table  <== Ht extraction is wrong for this delivery")
			continue
		}
		if !haveZ {
			t.Logf("      true din at Cands[%d] but no Aq key at that position", trueIdx)
			continue
		}
		verdict := "MISMATCH"
		if v == trueZ || v == -trueZ {
			verdict = "MATCH"
		}
		t.Logf("      true din at Cands[%d] -> true Z6d %g | replay gave %g  ==> %s", trueIdx, trueZ, v, verdict)
	}
}

// trueOrderSteps returns a delivery's checks in the order its own dvc dictates — the execution order read
// off the script's own output rather than enumerated.
func trueOrderSteps(s *CheckSolve, dvc string) ([]step, bool) {
	operandOfLetter := map[string]string{}
	for op, l := range dvcLetterOf {
		operandOfLetter[l] = op
	}
	byOp := map[string]SolvedCheck{}
	for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
		byOp[formatOperand(c.Arms[0])] = c
	}
	var out []step
	for _, l := range strings.Split(strings.TrimSuffix(dvc, "+"), "+") {
		operand, ok := operandOfLetter[l]
		if !ok {
			return nil, false
		}
		ck, ok := byOp[operand]
		if !ok {
			return nil, false
		}
		out = append(out, step{op: ck.Op, v: ck.Arms[0]})
	}
	return out, true
}
