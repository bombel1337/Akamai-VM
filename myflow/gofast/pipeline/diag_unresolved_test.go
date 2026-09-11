package pipeline

import (
	"math"
	"os"
	"testing"
)

// TestDiagUnresolvedDelivery is a scratch diagnostic: point it at a delivery whose din/dvc the static
// solver refuses, and it reports how far each stage gets. Not an assertion — it always passes; read the
// log.
//
//	DIAG_SCRIPT=jsrun/_unresolved_script.js go test ./pipeline -run DiagUnresolved -v -count=1
func TestDiagUnresolvedDelivery(t *testing.T) {
	path := os.Getenv("DIAG_SCRIPT")
	if path == "" {
		t.Skip("set DIAG_SCRIPT to the delivery to diagnose")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	t.Logf("script: %s (%d bytes)", path, len(raw))

	src, acc, err := Deobfuscate(string(raw))
	if err != nil {
		t.Fatalf("Deobfuscate: %v", err)
	}
	t.Logf("deobfuscated: %d bytes, accumulator=%q", len(src), acc)

	// how many checks does the EXTRACTOR see, before any resolution or filtering?
	if checks, cerr := ExtractIntegrityChecks(src, acc); cerr != nil {
		t.Logf("ExtractIntegrityChecks: %v", cerr)
	} else {
		artifact := 0
		for _, c := range checks {
			if c.ElseArm == nil && c.CatchArm == nil {
				artifact++
			}
		}
		t.Logf("ExtractIntegrityChecks: %d raw (%d dropped as try/if artifacts) -> %d usable",
			len(checks), artifact, len(checks)-artifact)
		for _, c := range checks {
			t.Logf("   raw check op=%q pos=%d if=%v else=%v", rune(c.Op), c.Pos, c.IfArm, c.ElseArm)
		}
	}

	s, err := SolveChecks(string(raw))
	if err != nil {
		t.Fatalf("SolveChecks: %v", err)
	}
	t.Logf("checks: %d inline, %d nested (%d! orderings)  init=%.0f assumed=%v",
		len(s.Inline), len(s.Nested), len(s.Nested), s.Init, s.InitAssumed)
	t.Logf("hasAq=%v  programs=%d  tables=%d", s.HasAq(), len(s.Programs), len(s.Tables))

	pts := s.ProgramTables()
	t.Logf("program tables: %d", len(pts))
	for i, pt := range pts {
		if i >= 4 {
			t.Logf("  ... %d more", len(pts)-i)
			break
		}
		show := pt.Aq
		if len(show) > 6 {
			show = show[:6]
		}
		t.Logf("  [%d] Aq=%d cands=%d  first Aq: %v", i, len(pt.Aq), len(pt.Cands), show)
	}

	// RAW accumulator end states — unfiltered by the Aq match, which is what AllOrders applies.
	// This is the real question: what does the accumulator land on, versus the keys above?
	perms := permutations(s.nestedIndices())
	vals := map[float64]bool{}
	nan := 0
	s.walkArms(func(choice []int) bool {
		for _, perm := range perms {
			v, _ := s.apply(choice, perm)
			if math.IsNaN(v) || math.IsInf(v, 0) {
				nan++
				continue
			}
			vals[v] = true
		}
		return false
	})
	t.Logf("raw accumulator end states: %d distinct, %d NaN/Inf", len(vals), nan)
	shown := 0
	for v := range vals {
		if shown >= 10 {
			t.Logf("  ... %d more", len(vals)-shown)
			break
		}
		t.Logf("  %.0f", v)
		shown++
	}
	checks := append(append([]SolvedCheck{}, s.Inline...), s.Nested...)
	for _, c := range checks {
		t.Logf("check op=%q arms=%v", rune(c.Op), c.Arms)
	}

	// Is the solve exactly ONE operation short? Apply each check's arm once more to every raw end state
	// and see whether that lands on an Aq key. A hit says the extractor missed (or under-applied) a check
	// of that shape, which is a far smaller problem than the model being wrong.
	pt := pts[0]
	hit := func(v float64) (float64, bool) {
		for _, k := range pt.Aq {
			if k == v || k == -v {
				return k, true
			}
		}
		return 0, false
	}
	found := 0
	for v := range vals {
		for _, c := range checks {
			for _, a := range c.Arms {
				for _, cand := range []struct {
					op string
					v  float64
				}{{"*", v * a}, {"/", v / a}, {"+", v + a}, {"-", v - a}} {
					if k, ok := hit(cand.v); ok {
						t.Logf("ONE-OP-SHORT: %.0f %s %v = %.0f  == Aq key %.0f", v, cand.op, a, cand.v, k)
						found++
					}
				}
			}
		}
	}
	t.Logf("one-op-short hits: %d", found)

	din, idx, z6d, err := PredictDin(string(raw))
	if err != nil {
		t.Logf("PredictDin: FAILED: %v", err)
	} else {
		t.Logf("PredictDin: din=%v index=%d z6d=%.0f", din, idx, z6d)
	}

	dvc, letters, err := PredictDvc(string(raw))
	if err != nil {
		t.Logf("PredictDvc: FAILED: %v", err)
	} else {
		t.Logf("PredictDvc: dvc=%q letters=%v", dvc, letters)
	}
}
