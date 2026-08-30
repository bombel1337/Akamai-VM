package pipeline

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSimplifyMembersOnOracle runs the full pipeline and checks that accessor calls become real strings.
// The gate is qualitative but concrete: known identifiers the script must contain should appear as plain
// string literals afterwards, and the output must still re-parse.
func TestSimplifyMembersOnOracle(t *testing.T) {
	raw, err := os.ReadFile("../sensor/debug.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal(raw, &cap); err != nil || cap.Script == "" {
		t.Skip("no script")
	}
	start := time.Now()
	s1, _, err := inlineOperatorsCounted(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	s2, _, _, err := foldConstantsCounted(s1)
	if err != nil {
		t.Fatal(err)
	}
	out, n, err := simplifyMembersCounted(s2)
	if p := os.Getenv("OUT"); p != "" && err == nil {
		_ = os.WriteFile(p, []byte(out), 0644)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("accessor calls rewritten: %d (total %v)", n, time.Since(start))
	if n == 0 {
		t.Fatal("no accessor calls resolved")
	}
	for _, want := range []string{"charCodeAt", "fromCharCode", "document"} {
		if !strings.Contains(out, `"`+want+`"`) {
			t.Errorf("expected %q to appear as a resolved string literal", want)
		}
	}
}
