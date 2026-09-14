package pipeline

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDumpThreeArms prints the complete try/catch block around each check of a refusing delivery, so the
// THIRD (catch) arm's operand can be read rather than guessed. cont.42's write-site count says every
// accumulator write belongs to one of three arms per check, and the solver models only two.
func TestDumpThreeArms(t *testing.T) {
	raw, err := os.ReadFile("../sensor-values-key-fixed.json")
	if err != nil {
		t.Skip(err)
	}
	var c truthCap
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	s, err := SolveChecks(c.Script)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("acc=%s tables=%d", s.Acc, len(s.Tables))
	for i, tb := range s.Tables {
		if len(tb) > 0 {
			t.Logf("  table[%d] len=%d", i, len(tb))
		}
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(s.Acc) + `\s*(?:[-+*/]?=)`)
	for i, ck := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
		lo := ck.Pos - 200
		if lo < 0 {
			lo = 0
		}
		hi := ck.Pos + 1400
		if hi > len(s.Src) {
			hi = len(s.Src)
		}
		blk := s.Src[lo:hi]
		var arms []string
		for _, m := range re.FindAllStringIndex(blk, -1) {
			end := m[1] + 160
			if end > len(blk) {
				end = len(blk)
			}
			seg := blk[m[0]:end]
			if k := strings.Index(seg, ";"); k > 0 {
				seg = seg[:k]
			}
			arms = append(arms, strings.Join(strings.Fields(seg), " "))
		}
		t.Logf("check[%2d] %c%v @%d -> %d accumulator write(s) in block:", i, ck.Op, ck.Arms, ck.Pos, len(arms))
		for _, a := range arms {
			t.Logf("        %s", trimTo(a, 170))
		}
		if i >= 3 {
			break
		}
	}
}
