package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestAccumulatorWriteSites lists EVERY site in the deobfuscated source that writes the integrity
// accumulator, and compares that count against the number of checks the solver recognises.
//
// cont.42 established that the checks found, run in the script's own order, do not determine Z6d on the
// refusing deliveries — something outside the check set mutates the accumulator. This looks for that site
// directly in the text: a refuser with more write sites than checks names its own unmodelled mutation, and
// a resolver with write sites == checks is the control that says the count means what it looks like.
func TestAccumulatorWriteSites(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	seen := map[string]bool{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c truthCap
		if json.Unmarshal(raw, &c) != nil || len(c.Script) < 10000 {
			continue
		}
		s, err := SolveChecks(c.Script)
		if err != nil || seen[s.Acc] {
			continue
		}
		seen[s.Acc] = true
		_, _, _, derr := s.Din()
		status := "RESOLVES"
		if derr != nil {
			status = "REFUSES "
		}
		n := len(s.Inline) + len(s.Nested)
		// Any assignment to the accumulator: `ACC =`, `ACC +=`, `ACC *=`, `ACC++`, etc.
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(s.Acc) + `\s*(\+\+|--|[-+*/%|&^]?=[^=]|>>>?=|<<=)`)
		locs := re.FindAllStringIndex(s.Src, -1)
		t.Logf("%-6s %s %-34s checks=%2d writes=%2d  (delta %+d)",
			s.Acc, status, filepath.Base(p), n, len(locs), len(locs)-n)
		if len(locs) <= n {
			continue
		}
		shown := 0
		for _, l := range locs {
			lo := l[0] - 70
			if lo < 0 {
				lo = 0
			}
			hi := l[1] + 90
			if hi > len(s.Src) {
				hi = len(s.Src)
			}
			snip := strings.Join(strings.Fields(s.Src[lo:hi]), " ")
			// Skip the ones that are plainly the recognised checks, to surface the rest.
			if isKnownCheckSnippet(snip, s) {
				continue
			}
			shown++
			if shown > 12 {
				t.Logf("      ... and %d more", len(locs)-n-12)
				break
			}
			t.Logf("      @%-7d %s", l[0], trimTo(snip, 150))
		}
	}
}

func isKnownCheckSnippet(snip string, s *CheckSolve) bool {
	for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
		if strings.Contains(snip, fmt.Sprintf("%c%s", c.Op, formatOperand(c.Arms[0]))) ||
			strings.Contains(snip, fmt.Sprintf("%c= %s", c.Op, formatOperand(c.Arms[0]))) {
			return true
		}
	}
	return false
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
