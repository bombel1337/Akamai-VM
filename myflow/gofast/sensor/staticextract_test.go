package sensor

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestExtractStaticOracle is the cold-start gate: given only the script bytes of a known delivery,
// recover what can be recovered and prove it matches the delivery's true constants. Nothing is executed.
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

	// din and dvc are known-unrecovered. Assert that they are reported as such rather than silently
	// carrying a wrong value — shipping a wrong ordering is worse than refusing to build the sensor.
	if got.Confidence.Din {
		t.Error("din reported confident, but it is not statically recoverable")
	}
	if got.Confidence.Dvc {
		t.Error("dvc reported confident, but it is not statically recoverable")
	}
	if missing := got.MissingConstants(); len(missing) != 2 || missing[0] != "din" || missing[1] != "dvc" {
		t.Errorf("MissingConstants() = %v, want [din dvc]", missing)
	}
	t.Logf("static extraction in %v: ver=%v key=%d (missing %v)", took, got.Confidence.Ver, got.Data.Key, got.MissingConstants())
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
func TestExtractStaticGeneralises(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script        string `json:"script"`
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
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
	// din and dvc remain unrecoverable; they must be REPORTED so, never silently wrong.
	if got.Confidence.Din || got.Confidence.Dvc {
		t.Error("din/dvc reported confident, but neither is statically recoverable yet")
	}
	t.Logf("delivery 2: ver+key recovered in %v (missing %v)", took, got.MissingConstants())
}
