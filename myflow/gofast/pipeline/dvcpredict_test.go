package pipeline

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

// dvcLetterOf maps a check to the letter it appends to dvc, keyed by the check's PASS operand.
//
// Derived in cont.129/130 by pairing dvc's letters against the SOLVED check order across four deliveries
// and resolving the commuting-group ambiguity by cross-delivery consistency. All twelve letters a..l are
// accounted for, one per check, and the map agrees on every capture.
//
// The operand is delivery-independent (it is one side of akamai's fixed check pairs), so the map is a
// property of the design rather than of any one delivery.
var dvcLetterOf = map[string]string{
	"17":   "a",
	"77":   "b",
	"123":  "c",
	"5":    "d",
	"2":    "e",
	"1.67": "f",
	"111":  "g",
	"2222": "h",
	"999":  "i",
	"333":  "j",
	"1.73": "k",
	"555":  "l",
}

// TestPredictDvc derives dvc from the delivery script alone and compares it with what the capture used.
//
// dvc is the LETTER TRACE of the same checks whose ARITHMETIC trace is Z6d (cont.128): each check appends
// its letter, then '+' when the check passes. A clean environment passes every check, so the string is
// letter+'+' repeated in execution order.
//
// Several orderings can satisfy the arithmetic when operations commute, and those differ in dvc. This
// reports every ordering's prediction, so it is visible whether the correct dvc is among them and whether
// a canonical choice exists.
func TestPredictDvc(t *testing.T) {
	for _, p := range []string{"../sandbox_dump.json", "../sandbox_dump3.json", "../sandbox_dump5.json", "../cap2.json"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cap struct {
			Script string `json:"script"`
			Dvc    string `json:"dvc"`
		}
		if json.Unmarshal(raw, &cap) != nil || cap.Script == "" || cap.Dvc == "" {
			continue
		}
		orders := allSolvedOrders(t, cap.Script, 400)
		if len(orders) == 0 {
			t.Logf("%-24s no solved ordering", p)
			continue
		}
		matchAt := -1
		var preds []string
		for i, ord := range orders {
			var sb strings.Builder
			ok := true
			for _, pv := range ord {
				l, have := dvcLetterOf[strconv.FormatFloat(pv, 'g', -1, 64)]
				if !have {
					ok = false
					break
				}
				sb.WriteString(l)
				sb.WriteString("+")
			}
			if !ok {
				continue
			}
			preds = append(preds, sb.String())
			if sb.String() == cap.Dvc && matchAt < 0 {
				matchAt = i
			}
		}
		switch {
		case matchAt == 0:
			t.Logf("%-24s MATCH on the FIRST ordering   %s", p, cap.Dvc)
		case matchAt > 0:
			t.Logf("%-24s match on ordering %d of %d (first was %s)", p, matchAt, len(preds), preds[0])
		default:
			t.Logf("%-24s NO MATCH among %d orderings", p, len(preds))
			t.Logf("     want %s", cap.Dvc)
			for i, pr := range preds {
				if i >= 3 {
					break
				}
				t.Logf("     got  %s", pr)
			}
		}
	}
}
