package sensor

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestExtractStaticOracle is the cold-start gate: given only the script bytes of a known delivery,
// recover ALL FOUR constants and prove they match the delivery's true ones. Nothing is executed.
//
// This delivery is a genuine hold-out for din/dvc: the check-solve, the letter map and the nested
// execution order were all derived from cap2 and the sandbox dumps (pipeline/dvc*_test.go), never from
// this capture, and its dvc `d+j+g+i+b+k+e+l+f+h+c+a+` appears in none of them.
func TestExtractStaticOracle(t *testing.T) {
	raw, err := os.ReadFile("debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string     `json:"script"`
		ScriptData ScriptData `json:"scriptData"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no oracle script")
	}

	start := time.Now()
	got := ExtractStatic(cap.Script)
	took := time.Since(start)

	if !got.Confidence.Ver {
		t.Errorf("ver not recovered; notes=%v", got.Notes)
	} else if got.Data.Ver != cap.ScriptData.Ver {
		t.Errorf("ver = %q, want %q", got.Data.Ver, cap.ScriptData.Ver)
	}
	if !got.Confidence.Key {
		t.Errorf("key not recovered; notes=%v", got.Notes)
	} else if got.Data.Key != cap.ScriptData.Key {
		t.Errorf("key = %d, want %d", got.Data.Key, cap.ScriptData.Key)
	}
	if !got.Confidence.Din {
		t.Errorf("din not recovered; notes=%v", got.Notes)
	} else if !sameInts(got.Data.Din, cap.ScriptData.Din) {
		t.Errorf("din = %v, want %v", got.Data.Din, cap.ScriptData.Din)
	}
	if !got.Confidence.Dvc {
		t.Errorf("dvc not recovered; notes=%v", got.Notes)
	} else if got.Data.Dvc != cap.ScriptData.Dvc {
		t.Errorf("dvc = %q, want %q", got.Data.Dvc, cap.ScriptData.Dvc)
	}
	if missing := got.MissingConstants(); len(missing) != 0 {
		t.Errorf("MissingConstants() = %v, want none", missing)
	}
	if err := got.Data.Valid(); err != nil {
		t.Errorf("extracted ScriptData is not usable: %v", err)
	}
	t.Logf("all four constants in %v: ver=%s key=%d dvc=%s", took, got.Data.Ver, got.Data.Key, got.Data.Dvc)
}

// TestExtractStaticMergeKeepsConfident checks that a cache or reference-sensor value never overwrites a
// constant read straight out of the script.
func TestExtractStaticMergeKeepsConfident(t *testing.T) {
	e := ExtractedScriptData{
		Data:       ScriptData{Ver: "real", Key: 4807943},
		Confidence: ExtractConfidence{Ver: true, Key: true},
	}
	din := make([]int, dinFieldCount)
	for i := range din {
		din[i] = i
	}
	merged := e.Merge(ScriptData{Ver: "stale", Key: 999, Din: din, Dvc: "a+b+"})
	if merged.Data.Ver != "real" || merged.Data.Key != 4807943 {
		t.Errorf("merge overwrote a confident field: ver=%q key=%d", merged.Data.Ver, merged.Data.Key)
	}
	if !merged.Confidence.Din || !merged.Confidence.Dvc {
		t.Error("merge did not fill the unconfident fields")
	}
	if len(merged.MissingConstants()) != 0 {
		t.Errorf("still missing %v after a complete merge", merged.MissingConstants())
	}
}

// TestExtractStaticGeneralises runs the whole static path against a SECOND, independently captured
// delivery. Everything here was at some point believed to be oracle-specific:
//
//	ver  looked delivery-specific until the base64 offset scan was fixed (RE_STATE cont.90)
//	key  looked delivery-specific until the seed was found in a SIBLING numeric table (cont.92)
//
// Both were extraction bugs, not properties of the deliveries. One capture cannot tell those apart, which
// is the whole reason this test takes a second one.
//
// cap2 was for a long time the delivery whose nested execution order did not fit the count-based rule
// (cont.132), so this test used to pin "dvc is REPORTED MISSING rather than guessed". That rule is gone:
// the order is now read from the owner functions' call sites (pipeline/dvcorder.go, cont.136), which
// resolves cap2 and every other capture. The assertion is therefore the ordinary one — all four
// constants recovered and equal to the recorded truth — and pipeline's TestPredictDvcMatchesRecorded is
// where a wrong-vs-refused dvc is adjudicated across the whole corpus.
func TestExtractStaticGeneralises(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script        string `json:"script"`
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
		Din           []int  `json:"din"`
		Dvc           string `json:"dvc"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no capture")
	}
	start := time.Now()
	got := ExtractStatic(cap.Script)
	took := time.Since(start)

	if !got.Confidence.Ver {
		t.Errorf("ver not recovered; notes=%v", got.Notes)
	} else if cap.Section0 != "" && got.Data.Ver != cap.Section0 {
		t.Errorf("ver = %q, want %q", got.Data.Ver, cap.Section0)
	}
	if !got.Confidence.Key {
		t.Errorf("key not recovered; notes=%v", got.Notes)
	} else if cap.TransposeSeed != 0 && got.Data.Key != cap.TransposeSeed {
		t.Errorf("key = %d, want %d", got.Data.Key, cap.TransposeSeed)
	}
	if !got.Confidence.Din {
		t.Errorf("din not recovered; notes=%v", got.Notes)
	} else if len(cap.Din) > 0 && !sameInts(got.Data.Din, cap.Din) {
		t.Errorf("din = %v, want %v", got.Data.Din, cap.Din)
	}
	// A wrong dvc is worse than a missing one, so an unconfident field must also be EMPTY — a caller that
	// reads Data without checking Confidence then gets nothing rather than a plausible-looking guess.
	if !got.Confidence.Dvc {
		t.Errorf("dvc not recovered; notes=%v", got.Notes)
		if got.Data.Dvc != "" {
			t.Errorf("dvc carries a value (%q) despite being unconfident", got.Data.Dvc)
		}
	} else if cap.Dvc != "" && got.Data.Dvc != cap.Dvc {
		t.Errorf("dvc = %q, want %q", got.Data.Dvc, cap.Dvc)
	}
	if missing := got.MissingConstants(); len(missing) != 0 {
		t.Errorf("MissingConstants() = %v, want none", missing)
	}
	t.Logf("delivery 2 in %v: all four constants recovered", took)
}

// TestExtractStaticColdStartFixtures runs the full static extraction over every sandbox delivery, so a
// regression in any one stage shows up as "this delivery stopped resolving" rather than as a live
// failure. Slow by nature — each delivery is a ~550 KB deobfuscation plus a check solve.
func TestExtractStaticColdStartFixtures(t *testing.T) {
	if testing.Short() {
		t.Skip("cold-start extraction is minutes of AST work")
	}
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script        string `json:"script"`
			Section0      string `json:"section0"`
			TransposeSeed int    `json:"transposeSeed"`
			Din           []int  `json:"din"`
			Dvc           string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		start := time.Now()
		got := ExtractStatic(cap.Script)
		took := time.Since(start)

		if missing := got.MissingConstants(); len(missing) != 0 {
			t.Errorf("%-24s missing %v; notes=%v", p, missing, got.Notes)
			continue
		}
		switch {
		case cap.Section0 != "" && got.Data.Ver != cap.Section0:
			t.Errorf("%-24s ver = %q, want %q", p, got.Data.Ver, cap.Section0)
		case cap.TransposeSeed != 0 && got.Data.Key != cap.TransposeSeed:
			t.Errorf("%-24s key = %d, want %d", p, got.Data.Key, cap.TransposeSeed)
		case !sameInts(got.Data.Din, cap.Din):
			t.Errorf("%-24s din = %v, want %v", p, got.Data.Din, cap.Din)
		case got.Data.Dvc != cap.Dvc:
			t.Errorf("%-24s dvc = %q, want %q", p, got.Data.Dvc, cap.Dvc)
		default:
			t.Logf("%-24s 4/4 in %v (dvc=%s)", p, took, got.Data.Dvc)
		}
	}
}

// TestExtractStaticOutOfSample is the honest generalisation test: a delivery captured from a browser
// AFTER this extractor was written, which no part of the derivation saw.
//
// The oracle is not recorded in the fixture — it is DERIVED from a real sensor body the page POSTed, by
// DeliveryFromPayload. That closes the loop a hardcoded expectation leaves open: a fixture whose expected
// values came from the extractor under test would agree with it no matter how wrong both were. Here the
// body was built by akamai's own script, and the ver match is what proves the body and the script are the
// same delivery rather than two captures that happen to sit in one file.
func TestExtractStaticOutOfSample(t *testing.T) {
	if testing.Short() {
		t.Skip("cold-start extraction is seconds of AST work")
	}
	raw, err := os.ReadFile("../captures/delivery_Z8J1.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string `json:"script"`
		SensorData string `json:"sensor_data"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" || cap.SensorData == "" {
		t.Skipf("capture unusable: %v", err)
	}
	truth, _, err := DeliveryFromPayload(cap.SensorData)
	if err != nil {
		t.Fatalf("recover the oracle from the capture's own sensor body: %v", err)
	}

	start := time.Now()
	got := ExtractStatic(cap.Script)
	took := time.Since(start)

	if missing := got.MissingConstants(); len(missing) != 0 {
		t.Fatalf("missing %v on an out-of-sample delivery; notes=%v", missing, got.Notes)
	}
	switch {
	case got.Data.Ver != truth.Ver:
		t.Errorf("ver = %q, want %q (script and body are not the same delivery)", got.Data.Ver, truth.Ver)
	case got.Data.Key != truth.Key:
		t.Errorf("key = %d, want %d", got.Data.Key, truth.Key)
	case !sameInts(got.Data.Din, truth.Din):
		t.Errorf("din = %v, want %v", got.Data.Din, truth.Din)
	case got.Data.Dvc != truth.Dvc:
		t.Errorf("dvc = %q, want %q", got.Data.Dvc, truth.Dvc)
	default:
		t.Logf("4/4 in %v against a payload-derived oracle (ver=%s dvc=%s)", took, got.Data.Ver, got.Data.Dvc)
	}
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestKeyNeverConfidentWithoutVer pins the safety coupling added after a live delivery returned a
// transpose seed of 7265373 with full confidence against a true seed of 4288427.
//
// SelectTransposeSeed refuses when several candidates survive its filter, but a LONE survivor only means
// the seed if the tables decoded completely — it cannot tell "one candidate" from "one candidate because
// the real one was never extracted". section0 and the seed come from the same table crack, so a missing
// section0 is evidence the crack was partial and the seed is not trustworthy.
//
// A wrong seed is the worst failure mode available: the grid is unparseable, akamai rejects it, and the
// session is burned with no error raised anywhere. A 422 costs a retry.
//
// On the current fixtures ver always resolves, so this asserts an INVARIANT rather than exercising the
// branch — it is a guard against the coupling being removed, not a reproduction of the live failure. The
// delivery that failed has rotated away; capturing one is item B1 of the plan.
func TestKeyNeverConfidentWithoutVer(t *testing.T) {
	if testing.Short() {
		t.Skip("cold-start extraction is minutes of AST work")
	}
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		st := ExtractStatic(cap.Script)
		if !st.Confidence.Ver && st.Confidence.Key {
			t.Errorf("%s: key confident (%d) while ver was not recovered — the table crack was partial, "+
				"so the seed cannot be trusted", p, st.Data.Key)
		}
	}
}
