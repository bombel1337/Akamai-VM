package pipeline

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// dvcorder.go recovers the EXECUTION order of a delivery's nested integrity checks.
//
// WHY THIS IS THE HARD PART OF dvc. dvc is the checks' letter trace in execution order (cont.128). The
// INLINE checks run in source order and need nothing. The NESTED ones do not: each lives inside its own
// run-once function
//
//	var wOH = function() { AQ.push(167); if (!DPH) { try { …probe…; gPH += 2222; … } catch … } … };
//
// and the script never states when those functions are called. Their source ORDER is randomised per
// delivery and is unrelated to their call order, so nothing local to the check reveals it.
//
// WHAT WAS WRONG BEFORE. The order was a lookup on the NUMBER of nested checks — 6 → 3,4,0,1,5,2 and
// 5 → 3,4,0,1,2 — measured with breakpoints on three deliveries (cont.132). That table is a coincidence:
// inverting the RECORDED dvc of six deliveries back into an order (cont.136) shows two of them with five
// nested checks and DIFFERENT orders, sandbox_dump5 at 3,4,0,1,2 and cap2/probe8b at 3,0,1,4,2. A count
// cannot distinguish those, which is why cap2 never resolved and why an 8-check delivery could not.
//
// WHAT IS ACTUALLY GOING ON. Each owner function is called from exactly one place in the sensor's
// build-up, and the CALL SITE'S SHAPE identifies which place. There are six shapes, they are stable
// across every delivery examined, and they always run in the same order. A delivery carries a SUBSET of
// them — that is the whole of the variation. cap2 and dump5 both have five nested checks because they
// are missing different roles, so the count is the wrong thing to key on and the roles are the right one.
//
// This also explains the shape of the problem historically: nothing about a check predicts its position,
// because the answer lives at the call site, hundreds of kilobytes away from the check.

// checkRole identifies a nested check by the shape of its owner function's call site.
//
// THE CONSTANTS ARE DECLARED IN EXECUTION ORDER, and that is the whole ordering rule — a delivery's
// nested checks run in increasing role. Verified against the recorded dvc of all six captured deliveries
// carrying one (12, 12, 11, 11, 8 and 8 checks), exactly, with no delivery-specific tuning. cap2 and
// probe8b are the two the count-based table got wrong: they have five nested checks each, as
// sandbox_dump5 does, but a different order.
//
// The comment on each role is the literal call-site text from a real delivery, with obfuscated names
// left as they are — that is the evidence, and it is what to re-check first when a delivery stops
// classifying.
//
// SIX IS NOT KNOWN TO BE THE MAXIMUM. No capture has yet shown a seventh shape; one that did would leave
// its check unclassified, and nestedExecOrder would refuse the whole delivery rather than order the rest
// around it. That is the intended behaviour — a missing dvc costs a 422, a wrongly ordered one costs the
// session — but it does mean a new shape disables dvc for that delivery class until a role is added here.
type checkRole int

const (
	roleUnknown checkRole = iota

	// roleArgCall — called WITH an argument somewhere: `REH(1); var xh3 …`. Its owner is also referenced
	// from event handlers (`if (FcH !== V13) { REH(); bYH(0); }`), so it has many more mentions than the
	// others. Runs first.
	roleArgCall

	// roleGetterBare — registered behind a thunk (`function() { return BmY; }`) AND called as a bare
	// statement: `var hWY = X2(); BmY(); pK7 = X2(…`.
	roleGetterBare

	// roleBare — no thunk, called as a bare statement: `…} } Xl7(); nr7 = tT7(…`.
	roleBare

	// roleAssigned — no thunk, its result is assigned: `var hS7 = tT7(); var Qd7 = …`.
	roleAssigned

	// roleGetterAssigned — registered behind a thunk AND its result is assigned:
	// `…]); } var KK7 = Sp7(); var jr7 = …`.
	roleGetterAssigned

	// roleArgPos — never called on its own; evaluated inside an argument list as the sensor payload is
	// assembled: `…, J17()]), PT(14, [vT()[c…`. Runs last, which is what being part of the payload
	// expression means.
	roleArgPos
)

// fnHeaderRes are the two ways a delivery writes a function header. Both are needed: the owner is
// whichever header sits CLOSEST before the check, and a delivery that switches forms would otherwise
// have its checks attributed to some enclosing function instead.
var fnHeaderRes = []*regexp.Regexp{
	regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*=\s*function\s*\(`),
	regexp.MustCompile(`function\s+([A-Za-z_$][\w$]*)\s*\(`),
}

// ownerFunction returns the name and header offset of the innermost function containing pos.
func ownerFunction(src string, pos int) (name string, defAt int) {
	if pos <= 0 || pos > len(src) {
		return "", -1
	}
	defAt = -1
	head := src[:pos]
	for _, re := range fnHeaderRes {
		locs := re.FindAllStringSubmatchIndex(head, -1)
		if len(locs) == 0 {
			continue
		}
		m := locs[len(locs)-1] // the last header before pos is the innermost one
		if m[0] > defAt {
			name, defAt = head[m[2]:m[3]], m[0]
		}
	}
	return name, defAt
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func skipSpaceFwd(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func skipSpaceBack(s string, i int) int {
	for i >= 0 && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i--
	}
	return i
}

// roleEvidence is what the source says about one owner function: which call-site shapes it appears in.
//
// It is returned even when classification FAILS, and that is the point. The obfuscation changes; when a
// call-site shape changes with it, the useful output is not "dvc unavailable" but "owner J17 is mentioned
// 1 time and none of the shapes matched" — which names the delivery, the function and the evidence, so
// the next change is to add a checkRole rather than to start another investigation.
type roleEvidence struct {
	Owner    string // the owner function's identifier, or "" if no header was found
	Mentions int    // references to it outside its own definition
	ArgCall  bool   // called with at least one argument
	Getter   bool   // returned from a thunk (`function(){ return X; }`)
	Bare     bool   // called as a statement
	Assigned bool   // its result is assigned
	ArgPos   bool   // evaluated inside an argument list
}

func (e roleEvidence) String() string {
	if e.Owner == "" {
		return "no enclosing function header found"
	}
	var shapes []string
	for _, s := range []struct {
		on   bool
		name string
	}{
		{e.ArgCall, "arg-call"}, {e.Getter, "thunk"}, {e.Bare, "bare"},
		{e.Assigned, "assigned"}, {e.ArgPos, "arg-position"},
	} {
		if s.on {
			shapes = append(shapes, s.name)
		}
	}
	if len(shapes) == 0 {
		shapes = []string{"none"}
	}
	return fmt.Sprintf("owner %s, %d mentions, shapes: %s", e.Owner, e.Mentions, strings.Join(shapes, "+"))
}

// classifyCheckRole reads every mention of a nested check's owner function and derives its role.
//
// ok is false when the owner cannot be found or its mentions do not match any known shape. Callers must
// refuse rather than fall back to a guess: an order that is wrong only among COMMUTING checks still
// reaches a legal Z6d, so the arithmetic cannot catch it and a wrong dvc would ship silently.
func classifyCheckRole(src string, pos int) (checkRole, roleEvidence, bool) {
	name, defAt := ownerFunction(src, pos)
	if name == "" {
		return roleUnknown, roleEvidence{}, false
	}
	ev := roleEvidence{Owner: name}

	// Word-boundary matching by hand rather than with \b: '$' is legal in a JavaScript identifier but is
	// a non-word character to RE2, so \bfoo\b happily matches the tail of `a$foo`.
	var argCall, getter, bare, assigned, argPos bool
	for i := 0; i+len(name) <= len(src); {
		j := indexFrom(src, name, i)
		if j < 0 {
			break
		}
		i = j + len(name)
		if j > 0 && isIdentByte(src[j-1]) {
			continue
		}
		if i < len(src) && isIdentByte(src[i]) {
			continue
		}
		if j == defAt {
			continue // the definition itself
		}
		ev.Mentions++

		after := skipSpaceFwd(src, i)
		before := skipSpaceBack(src, j-1)
		if after >= len(src) || src[after] != '(' {
			// Not a call. A thunk registration (`function() { return BmY; }`) is the mention that matters.
			if before >= 5 && src[before-5:before+1] == "return" {
				getter = true
			}
			continue
		}
		if a := skipSpaceFwd(src, after+1); a < len(src) && src[a] != ')' {
			argCall = true
		}
		if before < 0 {
			continue
		}
		switch src[before] {
		case ';', '{', '}':
			bare = true
		case '=':
			assigned = true
		case ',', '[', '(', ':':
			argPos = true
		}
	}

	ev.ArgCall, ev.Getter, ev.Bare, ev.Assigned, ev.ArgPos = argCall, getter, bare, assigned, argPos

	switch {
	case argCall:
		return roleArgCall, ev, true
	case !bare && !assigned && argPos:
		return roleArgPos, ev, true
	case getter && bare:
		return roleGetterBare, ev, true
	case bare:
		return roleBare, ev, true
	case getter && assigned:
		return roleGetterAssigned, ev, true
	case assigned:
		return roleAssigned, ev, true
	}
	return roleUnknown, ev, false
}

// indexFrom is strings.Index scoped to a suffix, returning an absolute offset.
func indexFrom(s, sub string, from int) int {
	if from >= len(s) {
		return -1
	}
	k := strings.Index(s[from:], sub)
	if k < 0 {
		return -1
	}
	return from + k
}

// nestedExecOrder returns the nested checks' execution order as indices into the source-ordered set.
//
// It refuses — ok false — unless EVERY nested check classifies and every role is distinct. Both
// conditions are load-bearing. An unclassified check has no position; two checks sharing a role means
// the roles are no longer telling call sites apart, so their relative order would be arbitrary. Either
// way the delivery has drifted from the measured shape and the honest answer is "not recovered", which
// costs a 422, rather than a permutation that looks fine and produces an unparseable grid.
func nestedExecOrder(s *CheckSolve) ([]int, bool) {
	order, _, ok := nestedExecOrderWhy(s)
	return order, ok
}

// nestedExecOrderWhy is nestedExecOrder plus, on refusal, a line saying which check defeated it and what
// the source said about its owner.
func nestedExecOrderWhy(s *CheckSolve) ([]int, string, bool) {
	type entry struct {
		idx  int
		role checkRole
	}
	entries := make([]entry, 0, len(s.Nested))
	roleAt := map[checkRole]int{}
	for i, c := range s.Nested {
		r, ev, ok := classifyCheckRole(s.Src, c.Pos)
		if !ok {
			return nil, fmt.Sprintf("nested check %d (source offset %d) matched no known call-site shape: %s",
				i, c.Pos, ev), false
		}
		if prev, dup := roleAt[r]; dup {
			return nil, fmt.Sprintf(
				"nested checks %d and %d both classify as role %d, so the call sites no longer tell them "+
					"apart and their relative order would be arbitrary (%s)", prev, i, r, ev), false
		}
		roleAt[r] = i
		entries = append(entries, entry{i, r})
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].role < entries[b].role })
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.idx
	}
	return out, "", true
}

// NestedOrderDiagnostic explains why the execution order could not be recovered, or "" when it could.
// Callers put it in the note they return to the client so a refusal names its own cause.
func (s *CheckSolve) NestedOrderDiagnostic() string {
	_, why, _ := nestedExecOrderWhy(s)
	return why
}
