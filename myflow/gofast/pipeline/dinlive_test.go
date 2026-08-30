package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestDinIndexFromLiveFrame is the decisive test for cold-start din.
//
// din = Ht[Aq.indexOf(Z6d)] (RE_STATE cont.81). The Ht permutation tables come out of any delivery's own
// VM programs; only the index needs Z6d, the anti-tamper accumulator. Eight static searches for Z6d
// returned nothing (cont.103), so the accumulator was finally read directly out of a paused debugger frame
// at its consuming call site — ghostwire's gw_vm evaluates watch expressions IN the frame, so it sees
// closure state that gw_eval cannot (cont.99).
//
// That capture gives a matched triple for one delivery: the script, the accumulator (1946357489427), and
// the din it actually produced. This asks the two questions that decide whether /sensor can cold-start:
//
//  1. Is the observed din among the statically extractable candidates?  (if no, the model is wrong)
//  2. At which index — and is that index the same as the oracle's 1?    (if yes, Z6d is not needed at all)
func TestDinIndexFromLiveFrame(t *testing.T) {
	truthPath := os.Getenv("DIN_TRUTH")
	if truthPath == "" {
		truthPath = "../captures/din_truth_562655.json"
	}
	scriptPath := os.Getenv("DIN_SCRIPT")
	if scriptPath == "" {
		scriptPath = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}

	rawTruth, err := os.ReadFile(truthPath)
	if err != nil {
		t.Skipf("no ground-truth capture at %s", truthPath)
	}
	var truth struct {
		ScriptBytes int    `json:"scriptBytes"`
		Accumulator int64  `json:"accumulator"`
		AccVar      string `json:"accumulatorVar"`
		Din         []int  `json:"din"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse %s: %v", truthPath, err)
	}
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(src) != truth.ScriptBytes {
		t.Skipf("script at %s is %d bytes but the capture is for %d — the delivery rotated; re-capture both together",
			scriptPath, len(src), truth.ScriptBytes)
	}
	t.Logf("script: %d bytes | accumulator %s = %d | din = %v",
		len(src), truth.AccVar, truth.Accumulator, truth.Din)

	progs, err := vmProgramsFromScript(string(src))
	if err != nil {
		t.Fatalf("recover VM programs: %v", err)
	}
	t.Logf("VM programs recovered: %d", len(progs))

	matched := false
	for _, code := range progs {
		cands := ExtractDinCandidates(code)
		if len(cands) == 0 {
			continue
		}
		at := -1
		for i, c := range cands {
			if equalInts(c, truth.Din) {
				at = i
				break
			}
		}
		t.Logf("program of %d bytes: %d din candidates", len(code), len(cands))
		if at < 0 {
			for i, c := range cands {
				t.Logf("    candidate[%d] = %v", i, c)
			}
			continue
		}
		matched = true
		t.Logf(">>> the LIVE din is candidate[%d] of %d  (the oracle delivery's was 1 of 5)", at, len(cands))
		if at == 1 {
			t.Logf("    SAME index as the oracle — if this holds across deliveries, Z6d is never needed")
		} else {
			t.Logf("    DIFFERENT index from the oracle — the index is not constant, so it must be derived")
		}
	}
	if !matched {
		t.Errorf("the live din is NOT among any program's candidates — the Ht model does not hold here\n  din = %v", truth.Din)
	}
}
