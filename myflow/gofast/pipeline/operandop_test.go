package pipeline

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"testing"
)

// TestOperandOperatorIsFixed asks whether a check's OPERATOR is a property of its operand, the way the
// if/else pairing already is (checkPairs). If it is, an unresolved check can be offered only the operands
// that match its operator, instead of all twelve — a much smaller search and far less room for an
// accidental Aq landing.
//
// Empirical, over whatever fixtures carry a script. Logs the map it finds and fails only on a genuine
// contradiction (one operand seen with two different operators).
func TestOperandOperatorIsFixed(t *testing.T) {
	fixtures := []string{
		"../cap2.json", "../sandbox_dump.json", "../sandbox_dump2.json", "../sandbox_dump3.json",
		"../sandbox_dump4.json", "../sandbox_dump5.json", "../sandbox_dump6.json",
	}
	if p := os.Getenv("DIAG_SCRIPT"); p != "" {
		fixtures = append(fixtures, p)
	}

	seen := map[string]map[byte]int{} // operand -> op -> count
	used := 0
	for _, p := range fixtures {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		script := string(raw)
		if len(raw) > 0 && raw[0] == '{' {
			var cap struct {
				Script string `json:"script"`
			}
			if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
				continue
			}
			script = cap.Script
		}
		s, err := SolveChecks(script)
		if err != nil {
			t.Logf("%s: SolveChecks: %v", p, err)
			continue
		}
		used++
		for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
			if len(c.Arms) != 1 {
				continue // unresolved: candidates, not an observation
			}
			k := strconv.FormatFloat(c.Arms[0], 'g', -1, 64)
			if seen[k] == nil {
				seen[k] = map[byte]int{}
			}
			seen[k][c.Op]++
		}
	}
	if used == 0 {
		t.Skip("no fixture carried a usable script")
	}

	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	conflicts := 0
	for _, k := range keys {
		ops := seen[k]
		var desc string
		for op, n := range ops {
			desc += " " + string(rune(op)) + "x" + strconv.Itoa(n)
		}
		if len(ops) > 1 {
			conflicts++
			t.Errorf("operand %s appears with %d different operators:%s", k, len(ops), desc)
			continue
		}
		t.Logf("operand %-6s ->%s", k, desc)
	}
	t.Logf("%d fixtures, %d distinct operands, %d conflicts", used, len(seen), conflicts)
}
