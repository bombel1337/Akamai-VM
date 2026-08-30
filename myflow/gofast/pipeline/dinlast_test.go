package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDinIsLastCandidate tests a rule that would make cold-start din trivial: is the CLEAN-path din always
// the LAST extracted candidate?
//
// Where this comes from. The wred-sandbox capture CLEARS `_abck` (~0~), so its din is what an undetected
// browser gets — and it is candidate[5] of 6, the last one. Every ghostwire/CDP capture in this session
// landed mid-list (3 of 5, 4 of 7), and those sessions never cleared. The integrity checks probe for
// `__driver_evaluate` and friends (cont.112), so the CDP captures plausibly selected a bot-path din.
//
// If clean captures are consistently last, cold start needs no Z6d at all: extract the candidates, take
// the last. If they are not, the rule dies here and the accumulator work stands.
//
// Each capture must carry BOTH a `script` and the `din` that session actually used.
func TestDinIsLastCandidate(t *testing.T) {
	type capture struct {
		path  string
		label string
	}
	captures := []capture{
		{"../sandbox_dump.json", "wred sandbox #1 (CLEARED)"},
		{"../sandbox_dump2.json", "wred sandbox #2 (CLEARED)"},
		{"../sandbox_dump3.json", "wred sandbox #3 (CLEARED)"},
		{"../sandbox_dump4.json", "wred sandbox #4 (CLEARED)"},
		{"../cap2.json", "cap2 (vendor capture)"},
		{"../captures/din_truth_562655.json", "ghostwire CDP (never cleared)"},
	}

	for _, c := range captures {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			t.Logf("%-30s  (absent: %s)", c.label, c.path)
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if err := json.Unmarshal(raw, &cap); err != nil {
			t.Logf("%-30s  parse error: %v", c.label, err)
			continue
		}
		if cap.Script == "" || len(cap.Din) != dinPermLen {
			t.Logf("%-30s  no script+din in this file", c.label)
			continue
		}
		progs, err := vmProgramsFromScript(cap.Script)
		if err != nil {
			t.Logf("%-30s  vm programs failed: %v", c.label, err)
			continue
		}
		found := false
		for _, code := range progs {
			cands := ExtractDinCandidates(code)
			if len(cands) == 0 {
				continue
			}
			for i, cd := range cands {
				if equalInts(cd, cap.Din) {
					last := i == len(cands)-1
					verdict := "MID-LIST"
					if last {
						verdict = "LAST"
					}
					t.Logf("%-30s  din = candidate[%d] of %d   -> %s", c.label, i, len(cands), verdict)
					found = true
				}
			}
		}
		if !found {
			t.Logf("%-30s  din not among any program's candidates", c.label)
		}
	}
}
