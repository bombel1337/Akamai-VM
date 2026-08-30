package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestReportBindings prints which table each accessor family resolves to, and what a specific call
// resolves to. Used to chase the transpose seed, which the script derives as
// `E7d = parseInt(Z1()[fP(5)](52, …)…)` (RE_STATE cont.61).
func TestReportBindings(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Skip(err)
	}
	s1, _, err := inlineOperatorsCounted(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	src, _, _, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := reportBindings(src)
	if err != nil {
		t.Fatal(err)
	}
	for fam, bind := range b {
		t.Logf("family %-4s -> table %-6s (%d entries) idxPos=%d score=%d",
			fam, bind.table.Name, len(bind.raw), bind.idxPos, bind.score)
		// what does index 52 give? that is the seed string's index for Z1
		if s, ok := bind.resolve([]int{52, 1053}); ok {
			t.Logf("      [52] = %q", s)
		}
	}
}
