package pipeline

import (
	"encoding/json"
	"os"
	"testing"
)

// TestCheckArms dumps every integrity check's three arms as the AST gives them, resolving table refs
// against the delivery's numeric tables.
//
// This is the diagnostic to run FIRST when a delivery fails to predict din or dvc, because it separates
// the two failure modes that look identical from the outside: an operand that is genuinely hidden behind
// a getter call, versus one this code simply resolves wrongly. It is what established the division pairs
// {2,1.81}, {1.67,1.43}, {1.73,2.11} (see checkPairs) — the oracle delivery's hidden division has
// `else=1.81`, which pins its if-arm to 2 without any search.
//
// Reading the output: `call()` is an operand behind a getter and cannot be resolved statically; `-` is an
// absent arm, which marks the nested try/if artifact that carries no check.
func TestCheckArms(t *testing.T) {
	for _, p := range []string{"../sensor/debug.json", "../sandbox_dump.json", "../cap2.json"} {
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
		src, acc, err := Deobfuscate(cap.Script)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		tables, _, _ := ExtractNumberTablesFloat(src)
		checks, err := ExtractIntegrityChecks(src, acc)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		show := func(o *Operand) string {
			if o == nil {
				return "-"
			}
			s := o.String()
			if o.TableRef {
				s += " =>"
				for _, tab := range tables {
					if o.Index >= 0 && o.Index < len(tab) {
						s += " " + trimFloat(tab[o.Index])
					}
				}
			}
			return s
		}
		t.Logf("=== %s (acc=%s, %d checks)", p, acc, len(checks))
		for i, c := range checks {
			t.Logf("  [%2d] pos=%-7d %c  if=%-26s else=%-26s catch=%s",
				i, c.Pos, c.Op, show(c.IfArm), show(c.ElseArm), show(c.CatchArm))
		}
	}
}
