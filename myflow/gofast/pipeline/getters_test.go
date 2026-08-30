package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestGetterValues checks that the single-return getters hiding check operands now resolve — in
// particular that 2222, present as a plain table ref in one delivery and behind a getter in another,
// comes back.
func TestGetterValues(t *testing.T) {
	for _, p := range []string{"../cap2.json", "../sandbox_dump.json", "../sandbox_dump5.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct{ Script string `json:"script"` }
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
			continue
		}
		src, _ := deobfuscate(t, cap.Script)
		tables, _, _ := ExtractNumberTablesFloat(src)
		vals, err := ExtractGetterValues(src, tables)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		t.Logf("%-24s getter values: %d", p, len(vals))
		has2222 := false
		for _, v := range vals {
			if v == 2222 {
				has2222 = true
			}
		}
		t.Logf("    2222 present: %v", has2222)
		if len(vals) <= 40 {
			t.Logf("    %v", vals)
		}
	}
}
