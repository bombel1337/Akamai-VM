package pipeline

import (
	"math"
	"strconv"
	"strings"
)

// dvc.go predicts a delivery's dvc permutation token from the script source alone.
//
// dvc is the LETTER TRACE of the same twelve integrity checks whose ARITHMETIC trace is Z6d
// (RE_STATE cont.128). Each check appends its letter, then '+' when it passes:
//
//	YU3 = YU3 + "<letter>";
//	if (<probe>) { YU3 = YU3 + "+"; Wr3 *= 875; }   // PASS
//	else         { YU3 = YU3 + "<letter2>"; Wr3 *= 982; }
//
// A clean environment passes every check, so the string is letter+'+' repeated in EXECUTION order.
// That explains every property that defeated eight static searches: dvc is never stored (built by
// straight-line code), its letter SET varies (a check that does not execute contributes nothing), and
// its ORDER varies per delivery (statement order is randomised per delivery).

// dvcLetterOf maps a check to the letter it appends, keyed by the check's PASS operand.
//
// Derived in cont.129/130 by pairing dvc's letters against the SOLVED check order across four
// deliveries and resolving the commuting-group ambiguity by cross-delivery consistency. All twelve
// letters a..l are accounted for, one per check. The operand is delivery-INDEPENDENT — it is one side
// of akamai's fixed check pairs — so the map is a property of the design, not of any one delivery.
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

// knownDivisors are the PASS operands of akamai's three division checks, read straight off the complete
// letter map above: 2 is `e`, 1.67 is `f`, 1.73 is `k`. Every delivery examined uses these three and no
// others, which makes them candidates for a division whose operand is hidden behind a getter call
// (SolveChecks). Note 2 is an INTEGER — a scan for fractional constants cannot find it.
var knownDivisors = []float64{2, 1.67, 1.73}

// nestedExecOrder returns the nested checks' EXECUTION order as indices into the source-ordered set.
//
// MEASURED, not inferred (cont.132): breakpoints on each nested check of delivery kcF recorded the
// accumulator at each hit, and every consecutive pair differs by exactly one check operand, so the
// sequence is forced rather than fitted. In source-rank terms the order is 4,5,1,2,6,3 — confirmed
// independently as the correct ordering on two further deliveries (dump1, dump3).
//
// For five nested checks the analogous pattern 4,5,1,2,3 is dump5's correct ordering. cap2's correct
// ordering was 4,1,2,5,3, which does NOT fit; cont.132 flags that as unresolved, so a caller that gets
// no forced answer must fall back to the candidate list rather than assume.
//
// ok is false for any other count: the rule has only been measured at these two widths, and guessing an
// order ships a wrong permutation, which is structurally fatal.
func nestedExecOrder(n int) ([]int, bool) {
	switch n {
	case 6:
		return []int{3, 4, 0, 1, 5, 2}, true // source ranks 4,5,1,2,6,3
	case 5:
		return []int{3, 4, 0, 1, 2}, true // source ranks 4,5,1,2,3
	}
	return nil, false
}

// PredictDvc derives a delivery's dvc permutation token from its script.
//
// On success it returns the token and no candidates. When the delivery does not fit the measured
// execution order it returns an EMPTY token plus every token consistent with the arithmetic, which
// callers must treat as "not recovered" rather than picking one — the members of a commuting class are
// indistinguishable by any arithmetic, so choosing is a coin flip that silently burns the session.
func PredictDvc(raw string) (string, []string, error) {
	s, err := SolveChecks(raw)
	if err != nil {
		return "", nil, err
	}
	return s.Dvc()
}

// Dvc runs the dvc derivation on an already-solved check set.
//
// The forced order is tried FIRST and short-circuits: enumerating the commuting class costs the full
// nested-permutation × divisor-candidate search, which is the bulk of a delivery's extraction time, and
// on a delivery that fits the rule none of it is needed.
func (s *CheckSolve) Dvc() (string, []string, error) {
	// Same as Din: a computed initialiser is solved from the Aq keys, not assumed. The init that yields
	// din is the one that yields dvc — they are two traces of one run — so this keeps them consistent.
	if s.InitAssumed {
		for _, init := range s.DeriveInits(64) {
			probe := *s
			probe.Init, probe.InitAssumed = init, false
			if tok, cands, err := probe.Dvc(); err == nil {
				return tok, cands, nil
			}
		}
	}
	if seq, ok := s.forcedOrder(); ok {
		if str, ok := dvcString(seq); ok {
			return str, nil, nil
		}
	}
	var cands []string
	for _, seq := range s.AllOrders(400) {
		if str, ok := dvcString(seq); ok {
			cands = append(cands, str)
		}
	}
	if len(cands) == 0 {
		if !s.HasAq() {
			return "", nil, ErrNoAqTable
		}
		return "", nil, ErrNoMatch
	}
	return "", cands, nil
}

// forcedOrder runs the checks in the measured execution order and returns the operand sequence.
//
// The Aq landing is still required: it settles any unresolved divisor AND self-checks the order, since
// the true execution order necessarily ends on a legal Z6d. An order that misses Aq is reported as no
// answer rather than as a string.
func (s *CheckSolve) forcedOrder() ([]float64, bool) {
	order, ok := nestedExecOrder(len(s.Nested))
	if !ok {
		return nil, false
	}
	for _, pt := range s.ProgramTables() {
		var res []float64
		s.walkArms(func(choice []int) bool {
			v, seq := s.apply(choice, order)
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return false
			}
			for _, val := range pt.Aq {
				if val == v || val == -v {
					res = append([]float64(nil), seq...)
					return true
				}
			}
			return false
		})
		if res != nil {
			return res, true
		}
	}
	return nil, false
}

// dvcString renders a check sequence as the dvc token: each check's letter followed by '+'.
func dvcString(seq []float64) (string, bool) {
	var sb strings.Builder
	for _, pv := range seq {
		l, have := dvcLetterOf[strconv.FormatFloat(pv, 'g', -1, 64)]
		if !have {
			return "", false
		}
		sb.WriteString(l)
		sb.WriteString("+")
	}
	return sb.String(), true
}
