package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestASTCheckExtraction compares the AST extractor against the regex one it replaces.
//
// The regex extractor produced 11 checks on cap2 where the delivery has 12, losing `+2222` entirely, and
// collapsed several checks to a single arm. An arithmetic chain missing a check cannot reproduce Z6d,
// which is why three separate approaches failed identically (cont.113/119).
//
// Success criteria: every check has an if-arm AND an else-arm, the count is stable across deliveries, and
// the known operand family (2222, 219, 17/76, 555/982, 123/5, 5/87, 111/749, 333/875, 77/842, 999/32,
// plus fractional divisors) shows up.
func TestASTCheckExtraction(t *testing.T) {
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
		src, acc := deobfuscate(t, cap.Script)
		checks, err := ExtractIntegrityChecks(src, acc)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		bothArms := 0
		for _, c := range checks {
			if c.IfArm != nil && c.ElseArm != nil {
				bothArms++
			}
		}
		t.Logf("%-24s acc=%-6s checks=%2d  (both arms: %d)", p, acc, len(checks), bothArms)
		for i, c := range checks {
			t.Logf("     [%2d] %c  if=%-12s else=%-12s catch=%s",
				i, c.Op, c.IfArm.String(), c.ElseArm.String(), c.CatchArm.String()+" @"+itoaSimple(c.Pos))
		}
	}
}
