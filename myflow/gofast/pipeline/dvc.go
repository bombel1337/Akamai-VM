package pipeline

import (
	"fmt"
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
//
// The execution ORDER is the whole difficulty, and it is recovered in dvcorder.go — from the call sites
// of the functions the checks live in, not from anything near the checks themselves.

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

// PredictDvc derives a delivery's dvc permutation token from its script.
//
// On success it returns the token and no candidates. When the execution order cannot be recovered from
// the owners' call sites (dvcorder.go) it returns an EMPTY token plus every token consistent with the
// arithmetic, which callers must treat as "not recovered" rather than picking one — the members of a
// commuting class are indistinguishable by any arithmetic, so choosing is a coin flip that silently
// burns the session. CheckSolve.NestedOrderDiagnostic says which check defeated the classification.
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
	// Same as Din: a computed initialiser is solved from the Aq keys, not assumed, and accepted only when
	// every derivation that resolves AGREES. dvc is the letter trace of the same run, so an init that
	// cannot be verified produces an unverifiable dvc too — the unanimity has to hold on both.
	if s.InitAssumed {
		token := ""
		var cands []string
		found := false
		for _, init := range s.DeriveInits(64) {
			probe := *s
			probe.Init, probe.InitAssumed, probe.InitLiteralAbsent = init, false, false
			got, gotCands, err := probe.Dvc()
			if err != nil {
				continue
			}
			if found && got != token {
				return "", nil, fmt.Errorf("%w: derived initialisers disagree (%q and %q)",
					ErrInitNotReadable, token, got)
			}
			token, cands, found = got, gotCands, true
		}
		if found {
			return token, cands, nil
		}
		if s.InitLiteralAbsent {
			return "", nil, ErrInitNotReadable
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
		// Same fallback as Din, same guarantee: only reached when the shipped Aq table landed nowhere.
		if !s.aqCorroborated && s.altAqDiffers() {
			probe := *s
			probe.aqCorroborated = true
			return probe.Dvc()
		}
		if !s.HasAq() {
			return "", nil, ErrNoAqTable
		}
		return "", nil, ErrNoMatch
	}
	return "", cands, nil
}

// forcedOrder runs the checks in the execution order recovered from the script's own call sites
// (nestedExecOrder) and returns the operand sequence.
//
// The Aq landing is still required. It settles any unresolved divisor, and it is a real check on the
// order rather than a formality: the accumulator's ceiling divisions do NOT commute with its additions,
// so most wrong orders end on a value no Aq key matches. What it cannot catch is a swap between two
// checks that genuinely commute — hence nestedExecOrder refusing outright unless every role is
// recovered and distinct, rather than ever falling back to a guess.
func (s *CheckSolve) forcedOrder() ([]float64, bool) {
	order, ok := nestedExecOrder(s)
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

// formatOperand renders an operand the way dvcLetterOf is keyed: shortest exact decimal, so 1.67 and 2
// both round-trip to the strings in the map.
func formatOperand(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// dvcString renders a check sequence as the dvc token: each check's letter followed by '+'.
func dvcString(seq []float64) (string, bool) {
	var sb strings.Builder
	for _, pv := range seq {
		l, have := dvcLetterOf[formatOperand(pv)]
		if !have {
			return "", false
		}
		sb.WriteString(l)
		sb.WriteString("+")
	}
	return sb.String(), true
}
