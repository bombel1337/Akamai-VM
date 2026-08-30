package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestExportRawTables writes the extracted RAW tables to OUT as JSON, for offline experiments that need
// the ciphertext rather than the decoded strings.
func TestExportRawTables(t *testing.T) {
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
	m := map[string][]string{}
	for _, tab := range tables {
		m[tab.Name] = tab.Raw
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(out, b, 0644); err != nil {
		t.Fatal(err)
	}
	t.Logf("exported %d tables", len(m))
}
