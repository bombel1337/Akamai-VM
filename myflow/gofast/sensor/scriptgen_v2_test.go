package sensor

import (
	"encoding/json"
	"strings"
	"testing"
)

// a minimal canonical grid with the two anchors the 1205 block inserts before, plus s184 (the
// full-post marker the block is gated on; the reduced opening post has none).
const v2TestGrid = `{"mc":5,"pev":"0,0","s184":"1,0","sde":"x","tab":1}`

// the reduced opening post (no s184) must be left untouched even with the toggle on.
const v2OpeningGrid = `{"mc":5,"pev":"0,0","sde":"x","tab":1}`

func TestScriptGenV2OffIsNoop(t *testing.T) {
	t.Setenv("GOFAST_GEN1205", "off")
	if got := addScriptGenV2Fields(v2TestGrid); got != v2TestGrid {
		t.Fatalf("default/off must be a no-op, got %q", got)
	}
}

// the opening post (no s184) is reduced and must not grow, even with the toggle on.
func TestScriptGenV2SkipsOpeningPost(t *testing.T) {
	t.Setenv("GOFAST_GEN1205", "on")
	if got := addScriptGenV2Fields(v2OpeningGrid); got != v2OpeningGrid {
		t.Fatalf("opening post (no s184) must be left reduced, got %q", got)
	}
}

func TestScriptGenV2AddsOrderedValidBlock(t *testing.T) {
	t.Setenv("GOFAST_GEN1205", "on")
	got := addScriptGenV2Fields(v2TestGrid)

	// still valid JSON
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("result is not valid JSON: %v\n%s", err, got)
	}

	// every new key present
	for _, k := range []string{"perf", "s219", "s222", "s225", "s227", "s231", "s232", "s233", "s234", "s235", "s236", "s239", "s240"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing field %q", k)
		}
	}

	// perf is a nested object with its three members
	var perf map[string]string
	if err := json.Unmarshal(m["perf"], &perf); err != nil {
		t.Fatalf("perf not an object: %v", err)
	}
	for _, k := range []string{"s236", "s239", "s240"} {
		if _, ok := perf[k]; !ok {
			t.Errorf("perf missing %q", k)
		}
	}

	// s225 is the page theme colors, unchanged
	if string(m["s225"]) != `"rgb(0, 117, 255)|rgb(16, 16, 16)"` {
		t.Errorf("s225 = %s", m["s225"])
	}

	// perf (a nested object) sits immediately before pev.
	if i := strings.Index(got, `"perf":`); i < 0 || i > strings.Index(got, `"pev":`) {
		t.Errorf("perf must precede pev:\n%s", got)
	}
	// The top-level s2xx run is contiguous, in ascending order, immediately before sde — assert the
	// exact block so order, values and placement are all covered. (s236/s239/s240 also appear nested
	// in perf, so a naive per-key index would match perf's copies; the contiguous substring cannot.)
	block := `"s219":"9802161a-45","s222":"e215b759","s225":"rgb(0, 117, 255)|rgb(16, 16, 16)",` +
		`"s227":"0,0","s231":"0","s232":"0","s233":"0","s234":"0","s235":"0","s236":"","s239":"","s240":"1","sde":`
	if !strings.Contains(got, block) {
		t.Fatalf("top-level s2xx block missing/out of order:\n%s", got)
	}
}

// idempotent: running twice must not double-insert (insertGridFieldBefore no-ops on present keys).
func TestScriptGenV2Idempotent(t *testing.T) {
	t.Setenv("GOFAST_GEN1205", "on")
	once := addScriptGenV2Fields(v2TestGrid)
	twice := addScriptGenV2Fields(once)
	if strings.Count(twice, `"s219":`) != 1 {
		t.Fatalf("s219 inserted more than once:\n%s", twice)
	}
}
