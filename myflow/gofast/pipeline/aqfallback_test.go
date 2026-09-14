package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// TestCorroboratedAqFallbackAgainstTruth is the regression guard for aqalign.go.
//
// Across every capture carrying the din/dvc its session actually posted (sensor/dinprovenance_test.go
// proves those are the session's own), it asserts the two properties the fallback must have:
//
//  1. NEVER a wrong din: whenever Din() answers, the answer is the true din. A refusal is acceptable; a
//     confident wrong permutation is the one outcome that silently burns a session.
//  2. p7H (key-fixed, the class that was refusing) now resolves, to its true din.
//
// dvc is reported rather than asserted: Dvc() may legitimately return a candidate set instead of a token.
func TestCorroboratedAqFallbackAgainstTruth(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../captures"} {
		g, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		paths = append(paths, g...)
	}
	sort.Strings(paths)
	seen := map[string]bool{}
	p7hResolved := false
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c truthCap
		if json.Unmarshal(raw, &c) != nil || len(c.Script) < 10000 || len(c.Din) == 0 {
			continue
		}
		s, err := SolveChecks(c.Script)
		if err != nil || seen[s.Acc] {
			continue
		}
		seen[s.Acc] = true
		din, idx, z, derr := s.Din()
		want := fmt.Sprint(c.Din)
		switch {
		case derr != nil:
			t.Logf("%-6s %-38s refuses: %v", s.Acc, filepath.Base(p), derr)
		case fmt.Sprint(din) != want:
			t.Errorf("%-6s %-38s WRONG din %v (idx %d, z %g), true %s", s.Acc, filepath.Base(p), din, idx, z, want)
		default:
			t.Logf("%-6s %-38s true din (idx %d, z %g)", s.Acc, filepath.Base(p), idx, z)
			if s.Acc == "p7H" {
				p7hResolved = true
			}
		}
		if c.Dvc != "" {
			tok, cands, verr := s.Dvc()
			inCands := false
			for _, cd := range cands {
				if cd == c.Dvc {
					inCands = true
				}
			}
			t.Logf("        dvc: token=%q (true %q, match=%v) cands=%d containsTrue=%v err=%v",
				tok, c.Dvc, tok == c.Dvc, len(cands), inCands, verr)
			if tok != "" && tok != c.Dvc {
				t.Errorf("%-6s WRONG dvc token %q, true %q", s.Acc, tok, c.Dvc)
			}
		}
	}
	if !p7hResolved {
		t.Errorf("p7H did not resolve to its true din")
	}
}
