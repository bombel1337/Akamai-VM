package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDumpGetterReturnVars finds how the identifiers returned by single-return getters are assigned.
//
// cont.121: `s9[PYD] = function () { return vmD; }` — resolving an operand needs `vmD`'s value, and it is
// NOT a `var vmD = <number>` declaration (only 0-2 of them resolved that way). Before writing a
// constant-propagation pass, look at what the assignments actually are.
func TestDumpGetterReturnVars(t *testing.T) {
	raw, err := os.ReadFile("../cap2.json")
	if err != nil {
		t.Skip("cap2 absent")
	}
	var cap struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("unusable")
	}
	src, _ := deobfuscate(t, cap.Script)

	// Every `X[Y] = function () { return Z; }` — collect the returned identifiers.
	getRe := regexp.MustCompile(`([A-Za-z0-9_$]{2,6})\[([A-Za-z0-9_$]{1,8})\]\s*=\s*function\s*\([^)]*\)\s*\{\s*return\s+([A-Za-z0-9_$]{1,8})\s*;\s*\}`)
	ms := getRe.FindAllStringSubmatch(src, -1)
	t.Logf("single-return getters found: %d", len(ms))

	seen := map[string]bool{}
	shown := 0
	for _, m := range ms {
		ret := m[3]
		if seen[ret] {
			continue
		}
		seen[ret] = true
		shown++
		if shown > 8 {
			break
		}
		t.Logf("getter %s[%s] returns %q — assignments to %s:", m[1], m[2], ret, ret)
		asg := regexp.MustCompile(`(?:var\s+)?\b` + regexp.QuoteMeta(ret) + `\s*=\s*[^;=][^;]{0,110};`)
		hits := asg.FindAllString(src, -1)
		for i, h := range hits {
			if i >= 3 {
				t.Logf("      (%d more)", len(hits)-3)
				break
			}
			t.Logf("      %s", strings.Join(strings.Fields(h), " "))
		}
		if len(hits) == 0 {
			t.Logf("      (no direct assignment found — likely a parameter or closure binding)")
		}
	}
}
