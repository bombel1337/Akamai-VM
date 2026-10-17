package pipeline

import (
	"os"
	"strings"
	"testing"
)

// TestLiveDeliveryConsistency inspects the delivery the user's last live run was served (jsrun/debug/script.js),
// which did not clear. serve reported: ver/key recovered by akrun, din static ("Ht candidate 4"), dvc from
// akrun = a+f+j+h+e+d+l+i+c+ (9 letters). The question: are din and that dvc mutually consistent — does the
// checks replayed in that dvc order land on the Aq key that selects Ht candidate 4?
func TestLiveDeliveryConsistency(t *testing.T) {
	raw, err := os.ReadFile("../jsrun/debug/script.js")
	if err != nil {
		t.Skip(err)
	}
	s, err := SolveChecks(string(raw))
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	t.Logf("acc=%s init=%g initAssumed=%v initLiteralAbsent=%v inline=%d nested=%d",
		s.Acc, s.Init, s.InitAssumed, s.InitLiteralAbsent, len(s.Inline), len(s.Nested))
	var ops []string
	for _, c := range append(append([]SolvedCheck{}, s.Inline...), s.Nested...) {
		ops = append(ops, string(c.Op)+formatOperand(c.Arms[0])+"="+dvcLetterOf[formatOperand(c.Arms[0])])
	}
	t.Logf("checks: %s", strings.Join(ops, " "))
	din, idx, z, derr := s.Din()
	t.Logf("static Din: idx=%d z=%g err=%v din=%v", idx, z, derr, din)
	tok, cands, verr := s.Dvc()
	t.Logf("static Dvc: token=%q cands=%d err=%v", tok, len(cands), verr)
	for _, pt := range s.ProgramTables() {
		t.Logf("Aq=%v cands=%d", pt.Aq, len(pt.Cands))
	}
	const akrunDvc = "a+f+j+h+e+d+l+i+c+"
	steps, ok := trueOrderSteps(s, akrunDvc)
	if !ok {
		t.Logf("akrun dvc %s names an operand the extractor did not find", akrunDvc)
		return
	}
	v := s.Init
	for _, st := range steps {
		v = st.apply(v)
	}
	t.Logf("replay in akrun dvc order: %g", v)
	for _, pt := range s.ProgramTables() {
		for pos, k := range pt.Aq {
			if k == v || k == -v {
				t.Logf("  lands on Aq[%d] -> Ht candidate %d", pos, len(pt.Cands)-1-pos)
			}
		}
	}
}
