package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// universe is akamai's twelve fixed check operands (dvcLetterOf's key set).
var universe = []string{"5", "17", "77", "111", "123", "333", "555", "999", "1.67", "1.73", "2", "2222"}

// TestCheckCountAgainstResolution asks the one question that separates the two competing explanations of
// the refusing class: do deliveries that RESOLVE find all twelve checks while the ones that refuse find
// eleven? If so, the structural gap is a check the extractor does not see, and the missing operand names
// it. Reads captures only; no edits, no network.
func TestCheckCountAgainstResolution(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	byCount := map[int][2]int{} // checks -> [resolved, refused]
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct{ Script string }
		if json.Unmarshal(raw, &cap) != nil || len(cap.Script) < 10000 {
			continue
		}
		s, err := SolveChecks(cap.Script)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
			for _, a := range c.Arms {
				seen[formatOperand(a)] = true
			}
		}
		var missing []string
		for _, u := range universe {
			if !seen[u] {
				missing = append(missing, u)
			}
		}
		n := len(s.Inline) + len(s.Nested)
		_, _, _, derr := s.Din()
		status := "RESOLVES"
		slot := 0
		if derr != nil {
			status = "refuses: " + derr.Error()
			slot = 1
		}
		e := byCount[n]
		e[slot]++
		byCount[n] = e
		t.Logf("%-46s acc=%-6s n=%2d missing=%-12s %s",
			filepath.Base(p), s.Acc, n, strings.Join(missing, ","), status)
	}
	t.Logf("")
	for _, n := range sortedKeys(byCount) {
		t.Logf("  %2d checks -> %d resolve, %d refuse", n, byCount[n][0], byCount[n][1])
	}
}

func sortedKeys(m map[int][2]int) []int {
	var k []int
	for n := range m {
		k = append(k, n)
	}
	sort.Ints(k)
	return k
}
