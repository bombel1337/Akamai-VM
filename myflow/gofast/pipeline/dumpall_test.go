package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestDumpAllTables decodes every crackable table and writes the strings to OUT, so the script's real
// identifiers can be read. Skips unless OUT is set.
func TestDumpAllTables(t *testing.T) {
	out := os.Getenv("OUT")
	if out == "" {
		t.Skip("set OUT")
	}
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatal(err)
	}
	s1, _, err := inlineOperatorsCounted(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	deob, _, _, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := ExtractStringTables(deob)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, tab := range tables {
		hints := TableIndexHintsAliased(deob, tab.Name)
		key, score, ok := CrackTable(tab.Raw, hints)
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "\n===== %s (%d entries, score %d, key %q) =====\n", tab.Name, len(tab.Raw), score, key)
		for i, s := range DecodeTable(tab.Raw, key) {
			fmt.Fprintf(&b, "[%s:%d] %s\n", tab.Name, i, s)
		}
	}
	if err := os.WriteFile(out, []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d bytes to %s", b.Len(), out)
}
