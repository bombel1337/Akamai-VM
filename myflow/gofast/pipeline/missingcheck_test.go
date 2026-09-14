package pipeline

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
)

// TestInjectTwelfthCheck tests the one explanation of the refusing class that the corpus points at.
//
// Every "no Aq landing" refusal in the corpus has ELEVEN checks and is missing exactly one operand from
// akamai's twelve; every twelve-check delivery resolves (TestCheckCountAgainstResolution). If the cause is
// a check the extractor does not see, then supplying it should make the delivery land — and the landing is
// self-verifying, so this cannot produce a false positive the way a fitted constant could.
//
// Every placement is tried, not just the plausible one: each of the four ops, each of the twelve operands,
// and every position (inline at each slot; nested, where the existing permutation search places it). A
// result is only interesting if the operand that lands is the one the extractor reported missing.
func TestInjectTwelfthCheck(t *testing.T) {
	for _, p := range []string{"../sensor-values-key-fixed.json", "../sensor-values-auth-baseline.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		var cap struct{ Script string }
		if err := json.Unmarshal(raw, &cap); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		base, err := SolveChecks(cap.Script)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if _, _, _, err := base.Din(); err == nil {
			// key-fixed resolves since cont.42c (its "refusal" was a misread Aq key), so it is no longer a
			// refusing fixture for this sweep.
			t.Logf("%s resolves without injection — not a refusing fixture, skipped", p)
			continue
		}
		type hit struct {
			op      byte
			operand float64
			where   string
			din     []int
			idx     int
			z6d     float64
		}
		var hits []hit
		for _, ops := range []byte{'+', '-', '*', '/'} {
			for _, us := range universe {
				var operand float64
				fmt.Sscan(us, &operand)
				// Nested: the Din search permutes these, so one variant covers every nested position.
				probe := *base
				probe.Nested = append(append([]SolvedCheck{}, base.Nested...),
					SolvedCheck{Op: ops, Arms: []float64{operand}})
				if din, idx, z, err := probe.Din(); err == nil {
					hits = append(hits, hit{ops, operand, "nested", din, idx, z})
				}
				// Inline runs in source order, so each slot is a distinct hypothesis.
				for slot := 0; slot <= len(base.Inline); slot++ {
					in := append([]SolvedCheck{}, base.Inline[:slot]...)
					in = append(in, SolvedCheck{Op: ops, Arms: []float64{operand}})
					in = append(in, base.Inline[slot:]...)
					probe := *base
					probe.Inline = in
					if din, idx, z, err := probe.Din(); err == nil {
						hits = append(hits, hit{ops, operand, fmt.Sprintf("inline@%d", slot), din, idx, z})
					}
				}
			}
		}
		t.Logf("%s: %d landing(s) out of %d hypotheses", p, len(hits), 4*len(universe)*(1+len(base.Inline)+1))
		dins := map[string][]string{}
		for _, h := range hits {
			k := fmt.Sprint(h.din)
			dins[k] = append(dins[k], fmt.Sprintf("%c%v@%s(idx=%d,z=%g)",
				h.op, h.operand, h.where, h.idx, h.z6d))
		}
		var keys []string
		for k := range dins {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			t.Logf("   din %s  <- %d variant(s): %v", k, len(dins[k]), truncList(dins[k]))
		}
		if len(hits) == 0 {
			t.Logf("   NO injection lands: a single missing check does not explain this delivery")
		}
		_ = math.NaN
	}
}

func truncList(s []string) []string {
	if len(s) > 6 {
		return append(append([]string{}, s[:6]...), fmt.Sprintf("...+%d more", len(s)-6))
	}
	return s
}
