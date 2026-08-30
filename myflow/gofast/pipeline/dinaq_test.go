package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestAqContainsLiveAccumulator closes the loop on the din mechanism.
//
// din = Ht[Aq.indexOf(Z6d)]. TestDinIndexFromLiveFrame established that the live delivery's din is
// candidate[3] of 5, so if the model is right the delivery's own Aq table must hold the observed
// accumulator AT INDEX 3. On the oracle delivery the Aq entries were pushed as decimal STRINGS
// ("673684126515", "301523816", …) before being converted, so they are findable as text in the decoded
// program.
//
// This matters because it decides what cold start actually requires:
//
//   - If Aq[3] == the observed accumulator, the chain is fully confirmed and Z6d is a pure function of the
//     DELIVERY (its baked constants), not of the browser environment — the integrity checks verify the
//     script, and an untampered script always lands on the same value. That makes Z6d statically
//     computable in principle, and — crucially — now VERIFIABLE, because there is a known answer to check
//     a reconstruction against. All eight previous searches ran blind (cont.103).
//   - If it does not, the model needs revisiting before any more effort goes into Z6d.
func TestAqContainsLiveAccumulator(t *testing.T) {
	truthPath := os.Getenv("DIN_TRUTH")
	if truthPath == "" {
		truthPath = "../captures/din_truth_553403.json"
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
		ScriptBytes int   `json:"scriptBytes"`
		Accumulator int64 `json:"accumulator"`
		Din         []int `json:"din"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse %s: %v", truthPath, err)
	}
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(src) != truth.ScriptBytes {
		t.Skipf("script is %d bytes, capture is for %d — delivery rotated; re-capture together", len(src), truth.ScriptBytes)
	}

	progs, err := vmProgramsFromScript(string(src))
	if err != nil {
		t.Fatalf("recover VM programs: %v", err)
	}
	want := strconv.FormatInt(truth.Accumulator, 10)
	// Aq entries are long decimal runs; anything shorter is ordinary program data.
	num := regexp.MustCompile(`[0-9]{8,}`)

	for _, code := range progs {
		cands := ExtractDinCandidates(code)
		if len(cands) == 0 {
			continue
		}
		found := num.FindAllString(string(code), -1)
		t.Logf("program of %d bytes: %d din candidates, %d long numeric literals", len(code), len(cands), len(found))
		for i, f := range found {
			mark := ""
			if f == want {
				mark = "   <== THE LIVE ACCUMULATOR"
			}
			t.Logf("    [%d] %s%s", i, f, mark)
		}
		for i, f := range found {
			if f == want {
				t.Logf(">>> accumulator %s IS baked into the program, at literal position %d", want, i)
				t.Logf("    din was candidate[3]; if these line up, Aq.indexOf is confirmed end to end")
				return
			}
		}
	}
	t.Logf("accumulator %s is NOT present as a literal in any program", want)
	t.Log("    -> Aq is either encoded differently or built arithmetically; the value is still ground truth")
}
