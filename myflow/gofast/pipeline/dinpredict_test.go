package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestPredictDin is the end-to-end cold-start test: derive din from the script ALONE and compare it with
// the din the capture actually used.
//
// The algorithm, assembled from what is now measured rather than assumed:
//
//  1. Find the accumulator by shape, and its declaration's init value (1).
//  2. Extract every guarded check from the AST, with all three arms (cont.120).
//  3. Take the IF arm of every check. The synthesis on cap2 showed the combination reproducing its known
//     Z6d is all-if-arms — so a CLEAN environment passes every check, and the else arms seen at
//     breakpoints came from the CDP session's automation detection (cont.109 vs cont.112).
//  4. Apply the inline checks in source order, then the nested ones. Their relative order is not given by
//     the source, so enumerate the 5! and keep whichever lands on a value present in the program's Aq
//     region — that is self-verifying, no oracle needed.
//  5. The matched value's push position gives Aq.indexOf(Z6d); Ht is a constant 5 tables (cont.116), so
//     the din index is 4 - pushPosition.
//
// If the predicted din equals the observed din, cold-start din is solved.
func TestPredictDin(t *testing.T) {
	for _, p := range []string{
		"../cap2.json", "../sandbox_dump.json", "../sandbox_dump2.json",
		"../sandbox_dump3.json", "../sandbox_dump4.json", "../sandbox_dump5.json", "../sandbox_dump6.json",
	} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Din    []int  `json:"din"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || len(cap.Din) != dinPermLen {
			continue
		}
		got, idx, z6d, err := predictDin(t, cap.Script)
		if err != nil {
			t.Logf("%-24s %v", p, err)
			continue
		}
		ok := got != nil && equalInts(got, cap.Din)
		verdict := "MISMATCH"
		if ok {
			verdict = "MATCH"
		}
		t.Logf("%-24s Z6d=%-16.0f idx=%d  %s", p, z6d, idx, verdict)
		if !ok && got != nil {
			t.Logf("     predicted %v", got)
			t.Logf("     observed  %v", cap.Din)
		}
	}
}

// predictDin derives din from a delivery's script alone. The algorithm documented above now lives in
// din.go as PredictDin, so the sensor package can call it; this keeps the fixture test pointed at it.
func predictDin(t *testing.T, script string) ([]int, int, float64, error) {
	t.Helper()
	return PredictDin(script)
}
