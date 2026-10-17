package pipeline

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ajrformat.go reads the ajr head's format from the script source (RE_STATE cont.31, 2026-09-17).
//
// ajr is built by two functions in clear text. The row picker (AtD) splits the mev string on ';', drops a
// trailing empty element, picks a uniform row and keeps its numeric columns — or builds five ZT values
// when there is no row. Its single caller (KAD) returns `[head, rowIndex, row].join('|')`. KAD is the only
// part that differs between deliveries:
//
//	sha256-sum  (Sept 12):  sum += parseInt(col, 10) for truthy cols; head = btoa(hex(sha256(sum)))
//	rotate-tail (Sept 16):  var Q = picked[1];  Q.push.apply(Q, Q.splice(0, R));  head = Q
//	                        (either splice argument can be a getter call; see ajrGetterValue)
//
// Method names are decoder-hidden, so both are recognised by statement SHAPE, anchored on the picker's
// clear-text fingerprint. Anything else is refused: a wrong format is an ajr head the edge rejects.

// AjrFormat is the recovered head format: Kind "sha256-sum", or "rotate-tail" for the script's
// `row.push.apply(row, row.splice(Start, Rotate))`. It is reported exactly as the script states it;
// sensor.NewAjrMove canonicalises it (splice(3, 2) on five columns is rotation 0).
type AjrFormat struct {
	Kind   string
	Rotate int
	Start  int
	// Prepend: the cut segment goes back on with `unshift` (to the front) rather than `push` (to the end).
	Prepend bool
	// Limit and ReducerUnknown are for Kind "divisors": the list LIMIT read from the source, and the fact that
	// the max/min reducer is a decoder-hidden name this reader cannot settle (see ajrdivisors.go).
	Limit          int
	ReducerUnknown bool
	// MethodInferred: push/unshift was not stated in the source but inferred (see AjrFormatFromSource).
	MethodInferred bool
	// StartAssumedZero: the splice start was written as something other than the literal 0 — a getter call
	// or a number-table entry, the same storage variation the check operands show — and did not resolve, so
	// it was taken as 0. That is what the deliveries spelled this way DID (7gKJ8zKs…: our rotate-2 posts
	// cleared live; u85ByCAr…: the script's own payloads are rotate-2), and any other start would not be a
	// rotation at all. A start that DOES resolve is held to 0; a non-zero one is refused.
	StartAssumedZero bool
}

// ajrRowCols is the ajr row's width: five numeric mouse columns, or five fallback values.
const ajrRowCols = 5

// ErrAjrFormatUnknown means the head builder was found but matched no known shape.
var ErrAjrFormatUnknown = errors.New("pipeline: ajr head builder matches no known format")

// PredictAjrFormat deobfuscates raw and reads its ajr head format.
func PredictAjrFormat(raw string) (AjrFormat, error) {
	src, _, err := Deobfuscate(raw)
	if err != nil {
		return AjrFormat{}, err
	}
	return AjrFormatFromSource(src)
}

var (
	// The picker: `var P = function(M) { var I = -1; var R = []; if (!!M && typeof M === 'string' && M["length"] > 0) { var S = M["split"](';');`
	ajrPickerRe = regexp.MustCompile(`var ([\w$]+) = function\(([\w$]+)\) \{\s*var ([\w$]+) = -1;\s*var ([\w$]+) = \[\];\s*` +
		`if \(!!([\w$]+) && typeof ([\w$]+) === 'string' && ([\w$]+)\["length"\] > 0\) \{\s*var ([\w$]+) = ([\w$]+)\["split"\]\(';'\);`)
	// `var S = P(` — the caller's use of the picker.
	ajrCallTmpl = `var ([\w$]+) = %s\(`
	// `var Q = S[<index expr>];` on one line.
	ajrElemTmpl = `(?m)^\s*var ([\w$]+) = %s\[[^\n;]*\];\s*$`
	// `var L = [H, S[<0>], C];` — the join input; the middle element is the picked row index.
	ajrListTmpl = `var ([\w$]+) = \[([\w$]+), %s\[.*\], ([\w$]+)\];`
	// sha: `A = A + B;` inside `if (B) {`, the sum of the truthy columns.
	ajrSumRe = regexp.MustCompile(`if \(([\w$]+)\) \{\s*([\w$]+) = ([\w$]+) \+ ([\w$]+);\s*\}`)
	// sha: `var H = <fn>(<fn>(<fn>(A)));` — btoa(hex(sha256(sum))), in any accessor spelling.
	ajrHashTmpl = `var %s = .*\(([\w$]+)\(([\w$]+)\(%s\)\)\);`
	// sum: `A = A + <parseInt>(ROW[I], RADIX);` on one line — captures A, A, RADIX.
	ajrPlainSumRe = regexp.MustCompile(`(?m)^\s*([\w$]+) = ([\w$]+) \+ .*\([\w$]+\[[\w$]+\], ([^(),]+)\);\s*$`)
	// product: `if (V && V > K) { A = A * V; }`.
	ajrProdRe = regexp.MustCompile(`if \(([\w$]+) && ([\w$]+) > ([^)]+)\) \{\s*([\w$]+) = ([\w$]+) \* ([\w$]+);\s*\}`)
	// product: `var V = <parseInt>(ROW[I], RADIX);` — captures RADIX.
	ajrProdParseTmpl = `var %s = .*\([\w$]+\[[\w$]+\], ([^(),]+)\);`
	// product: `var HEAD = <fn>(ACC);` — ONE call on the accumulator (btoa), not sha256-sum's three.
	ajrProdHeadTmpl = `var %s = [^;(]*(?:\([^;()]*\)[^;(]*)*\(%s\);`
	ajrIntRe    = regexp.MustCompile(`^\d+$`)
	ajrTableRe  = regexp.MustCompile(`^([\w$]+)\[(\d+)\]$`)
	// `UO()[m8(83)]` — the decoder accessor a getter's property name is written with.
	ajrAccessorRe = regexp.MustCompile(`^([\w$]+\(\)\[[^\[\]]*\])`)
	// One call of such an accessor with its argument list, in any of the `.call`, `.apply` and bare
	// spellings the script mixes: `UO()[m8(83)].call(null, 766, 0, 78)`, `.apply(null, [766, 0, 78])`,
	// `(766, 0, 78)`. Arguments never nest here, which is what lets one pattern cover all three.
	ajrDecoderCallRe = regexp.MustCompile(
		`([\w$]+\(\)\[[\w$]+\(\d+\)\])(?:\.call\(null,\s*|\.apply\(null,\s*\[|\()([^()\[\]]*?)[\])]*\)`)
)

// AjrFormatFromSource reads the format from already-deobfuscated source.
func AjrFormatFromSource(src string) (AjrFormat, error) {
	var picker string
	for _, m := range ajrPickerRe.FindAllStringSubmatch(src, -1) {
		arg := m[2]
		if m[5] != arg || m[6] != arg || m[7] != arg || m[9] != arg {
			continue
		}
		if picker != "" {
			return AjrFormat{}, fmt.Errorf("pipeline: two ajr row pickers (%s, %s)", picker, m[1])
		}
		picker = m[1]
	}
	if picker == "" {
		return AjrFormat{}, errors.New("pipeline: ajr row picker not found")
	}

	calls := regexp.MustCompile(fmt.Sprintf(ajrCallTmpl, regexp.QuoteMeta(picker))).FindAllStringSubmatchIndex(src, -1)
	if len(calls) != 1 {
		return AjrFormat{}, fmt.Errorf("pipeline: ajr row picker %s has %d callers, want 1", picker, len(calls))
	}
	picked := src[calls[0][2]:calls[0][3]]
	// The builder is the rest of the returned function: it ends at the first `};` line.
	body := src[calls[0][0]:]
	end := regexp.MustCompile(`\n\s*\};`).FindStringIndex(body)
	if end == nil {
		return AjrFormat{}, errors.New("pipeline: ajr head builder has no end")
	}
	body = body[:end[0]]

	list := regexp.MustCompile(fmt.Sprintf(ajrListTmpl, regexp.QuoteMeta(picked))).FindAllStringSubmatch(body, -1)
	if len(list) != 1 {
		return AjrFormat{}, fmt.Errorf("%w: %d [head, row index, row] lists", ErrAjrFormatUnknown, len(list))
	}
	head := list[0][2]

	// rotate-tail: the head is an element of the picked result, rotated in place.
	for _, e := range regexp.MustCompile(fmt.Sprintf(ajrElemTmpl, regexp.QuoteMeta(picked))).FindAllStringSubmatch(body, -1) {
		if e[1] != head {
			continue
		}
		args, methodExpr, ok := ajrSpliceArgs(body, head)
		if !ok {
			return AjrFormat{}, fmt.Errorf("%w: head %s is the row but its rotation is not a single splice", ErrAjrFormatUnknown, head)
		}
		method, methodStated := ajrMethodLiteral(methodExpr)
		// splice(START, COUNT) then push: the COUNT columns from START are cut out and appended. Every
		// delivery up to 2026-09-20 used START 0 (a left rotation); 2026-09-21's uses splice(3, 2).
		start, count := args[0], args[1]
		s, assumed := 0, false
		if start != "0" {
			// The START is written in whichever storage form this delivery chose — a literal (`3`), a
			// table entry (`VU[3]`) or a getter call — and is resolved the same way the COUNT is.
			//
			// A getter or table START that does not resolve is read as 0 rather than refused. That is not
			// a guess: it is what the deliveries spelled that way DID (7gKJ8zKs…, whose rotate-2 posts
			// cleared live, and u85ByCAr…, whose own payloads are rotate-2), and the count is still
			// required to resolve. A bare literal always resolves, so it is never assumed.
			_, isGetter := ajrGetterKey(src, start)
			if !isGetter && !ajrTableRe.MatchString(start) && !ajrIntRe.MatchString(start) {
				return AjrFormat{}, fmt.Errorf(
					"%w: rotation starts at %q, which is not a literal, a table entry or a getter", ErrAjrFormatUnknown, start)
			}
			v, err := ajrNumber(src, start)
			switch {
			case err != nil:
				assumed = true
			case v != float64(int(v)) || v < 0 || v >= ajrRowCols:
				return AjrFormat{}, fmt.Errorf("%w: rotation starts at %v, outside the %d-column row", ErrAjrFormatUnknown, v, ajrRowCols)
			default:
				s = int(v)
			}
		}
		n, err := ajrRotation(src, count)
		if err != nil {
			return AjrFormat{}, err
		}
		// A count past the row's end is clamped by splice itself, but one far past it is not a count the
		// script means — it is a table entry read from the wrong table. Refuse rather than clamp that away.
		if n < 1 || n > ajrRowCols {
			return AjrFormat{}, fmt.Errorf("%w: splice count %d", ErrAjrFormatUnknown, n)
		}
		inferred := false
		if !methodStated {
			// PUSH OR UNSHIFT, when the name is decoder-hidden. Of the two, the script uses the one that
			// actually REORDERS the row. Measured on every delivery with payloads to check against: the eight
			// with splice(0, n) use push (unshift there would put the cut back where it was), and the
			// 2026-09-21 one with splice(3, 2) uses unshift (push there would put it back where it was).
			//
			// Where BOTH would reorder, nothing here can choose, so it refuses — serve then reads the format
			// off the script's own payloads under node. Where neither would (a zero-length cut), the head is
			// the row either way and the choice does not matter. An inferred method is flagged so serve can
			// confirm it against the payloads when node is available.
			pushID, unshiftID := ajrMoveIsIdentity(s, n, false), ajrMoveIsIdentity(s, n, true)
			switch {
			case pushID && unshiftID:
				method = "push"
			case !pushID && unshiftID:
				method, inferred = "push", true
			case pushID && !unshiftID:
				method, inferred = "unshift", true
			default:
				return AjrFormat{}, fmt.Errorf("%w: splice(%d, %d) reorders the row whether it is pushed or unshifted, "+
					"and the method name %q is decoder-hidden", ErrAjrFormatUnknown, s, n, methodExpr)
			}
		}
		return AjrFormat{Kind: "rotate-tail", Rotate: n, Start: s, Prepend: method == "unshift",
			MethodInferred: inferred, StartAssumedZero: assumed}, nil
	}

	// divisors (2026-09-29): the head is the divisor listing of the row's largest column.
	if f, ok, err := ajrDivisorsFormat(src, body, picked, head); ok || err != nil {
		return f, err
	}

	// product (2026-09-02): `var ACC = 1; … var V = parseInt(ROW[I], 10); if (V && V > 0) { ACC = ACC * V; }
	// … var HEAD = btoa(ACC);`. The radix and threshold are read, not assumed — both are table entries in
	// the one delivery seen — and must be exactly 10 and 0.
	if prods := ajrProdRe.FindAllStringSubmatch(body, -1); len(prods) == 1 {
		p := prods[0]
		v, acc := p[1], p[4]
		if p[2] != v || p[6] != v || p[5] != acc {
			return AjrFormat{}, fmt.Errorf("%w: product loop does not multiply its own column", ErrAjrFormatUnknown)
		}
		if k, err := ajrNumber(src, strings.TrimSpace(p[3])); err != nil || k != 0 {
			return AjrFormat{}, fmt.Errorf("%w: product keeps columns above %q, not 0", ErrAjrFormatUnknown, p[3])
		}
		radix := regexp.MustCompile(fmt.Sprintf(ajrProdParseTmpl, regexp.QuoteMeta(v))).FindStringSubmatch(body)
		if radix == nil {
			return AjrFormat{}, fmt.Errorf("%w: product column %s is not a parseInt of the row", ErrAjrFormatUnknown, v)
		}
		if r, err := ajrNumber(src, strings.TrimSpace(radix[1])); err != nil || r != 10 {
			return AjrFormat{}, fmt.Errorf("%w: product parses with radix %q, not 10", ErrAjrFormatUnknown, radix[1])
		}
		if !regexp.MustCompile(fmt.Sprintf(`var %s = 1;`, regexp.QuoteMeta(acc))).MatchString(body) {
			return AjrFormat{}, fmt.Errorf("%w: product accumulator %s does not start at 1", ErrAjrFormatUnknown, acc)
		}
		if !regexp.MustCompile(fmt.Sprintf(ajrProdHeadTmpl, regexp.QuoteMeta(head), regexp.QuoteMeta(acc))).MatchString(body) {
			return AjrFormat{}, fmt.Errorf("%w: product %s is not encoded into head %s", ErrAjrFormatUnknown, acc, head)
		}
		return AjrFormat{Kind: "product"}, nil
	}

	// sum (older deliveries: cap2, the sandbox dumps): `var ACC = 0; … ACC = ACC + parseInt(ROW[I], 10); …
	// var HEAD = btoa(ACC);` — EVERY column added, no filter, then ONE call on the total. The initial
	// value and the radix are table entries on these deliveries and are read, not assumed.
	if adds := ajrPlainSumRe.FindAllStringSubmatch(body, -1); len(adds) == 1 {
		a := adds[0]
		acc := a[1]
		if a[2] != acc {
			return AjrFormat{}, fmt.Errorf("%w: sum does not add to its own accumulator", ErrAjrFormatUnknown)
		}
		if r, err := ajrNumber(src, strings.TrimSpace(a[3])); err != nil || r != 10 {
			return AjrFormat{}, fmt.Errorf("%w: sum parses with radix %q, not 10", ErrAjrFormatUnknown, a[3])
		}
		init := regexp.MustCompile(fmt.Sprintf(`var %s = ([^;]+);`, regexp.QuoteMeta(acc))).FindStringSubmatch(body)
		if init == nil {
			return AjrFormat{}, fmt.Errorf("%w: sum accumulator %s has no initial value", ErrAjrFormatUnknown, acc)
		}
		if v, err := ajrNumber(src, strings.TrimSpace(init[1])); err != nil || v != 0 {
			return AjrFormat{}, fmt.Errorf("%w: sum starts at %q, not 0", ErrAjrFormatUnknown, init[1])
		}
		if !regexp.MustCompile(fmt.Sprintf(ajrProdHeadTmpl, regexp.QuoteMeta(head), regexp.QuoteMeta(acc))).MatchString(body) {
			return AjrFormat{}, fmt.Errorf("%w: sum %s is not encoded into head %s", ErrAjrFormatUnknown, acc, head)
		}
		return AjrFormat{Kind: "sum"}, nil
	}

	// sha256-sum: the head is a triple call on the running sum of the row's truthy columns.
	sums := ajrSumRe.FindAllStringSubmatch(body, -1)
	if len(sums) != 1 || sums[0][2] != sums[0][3] || sums[0][1] != sums[0][4] {
		return AjrFormat{}, fmt.Errorf("%w: %d column sums, no rotation", ErrAjrFormatUnknown, len(sums))
	}
	acc := sums[0][2]
	hashRe := regexp.MustCompile(fmt.Sprintf(ajrHashTmpl, regexp.QuoteMeta(head), regexp.QuoteMeta(acc)))
	if !hashRe.MatchString(body) {
		return AjrFormat{}, fmt.Errorf("%w: sum %s is not hashed into head %s", ErrAjrFormatUnknown, acc, head)
	}
	return AjrFormat{Kind: "sha256-sum"}, nil
}

// ajrRotation resolves the splice count: a literal, an entry of a decoded number table, or a getter call.
func ajrRotation(src, expr string) (int, error) {
	value, err := ajrNumber(src, expr)
	if err != nil {
		return 0, fmt.Errorf("%w: rotation %q: %v", ErrAjrFormatUnknown, expr, err)
	}
	if value != float64(int(value)) {
		return 0, fmt.Errorf("%w: rotation %s is not an integer", ErrAjrFormatUnknown, expr)
	}
	return int(value), nil
}

// ajrNumber resolves a numeric expression as the script's constant storage writes it: a literal, a decoded
// number-table entry, or a single-return getter call. It refuses anything else rather than guessing.
func ajrNumber(src, expr string) (float64, error) {
	if ajrIntRe.MatchString(expr) {
		n, err := strconv.Atoi(expr)
		return float64(n), err
	}
	if m := ajrTableRe.FindStringSubmatch(expr); m != nil {
		idx, _ := strconv.Atoi(m[2])
		tables, _, _ := extractNamedNumberTablesFloat(src)
		have, value := false, 0.0
		for _, t := range tables {
			if t.name != m[1] || idx >= len(t.values) || t.values[idx] != t.values[idx] {
				continue
			}
			if have && value != t.values[idx] {
				return 0, errors.New("table entry is ambiguous")
			}
			have, value = true, t.values[idx]
		}
		if !have {
			return 0, errors.New("table entry does not resolve")
		}
		return value, nil
	}
	return ajrGetterValue(src, expr)
}

// ajrGetterValue resolves a zero-argument getter call, e.g. `A2[UO()[m8(83)].call(null, 766, 0, 78)]()`.
//
// WHY THIS IS NEEDED. A delivery hides its small integer constants three ways — as a literal, as an index
// into a decoded number table, and behind a memoised getter installed on one object (getters.go records
// the same three storage forms for the integrity-check operands). The Sept 18 delivery spells the ajr
// rotation the third way, and refusing it is a 422 on every session of that script version.
//
// HOW IT IS RESOLVED, without executing anything. The getter's property name is itself a decoder call, so
// the name says nothing. What does say something is that akamai reuses one getter for every occurrence of
// a constant, and some of those occurrences sit in code whose shape PINS the value. Two such shapes are
// read, both of them ordinary compiler or library output rather than anything akamai chose:
//
//	babel's optional-argument prologue, which emits the same index three times —
//	  arguments.length > N && arguments[N] !== undefined ? arguments[N] : <default>
//	so when two of the three are the getter and the third is a readable number, the getter IS that number.
//	On the Sept 18 delivery the third is `mQ[25]`, which decodes to 2.
//
//	a split-and-destructure guard —
//	  var P = S.split(C); if (P.length >= N) { a = P[0]; b = P[1]; }
//	where the guard admits exactly the elements the block then reads. The Sept 20 delivery guards with the
//	getter and reads P[0] and P[1], so the getter is 2. ajrArrayGuardPin requires the indices read to be
//	EXACTLY 0..max with max >= 1, so a block that reads fewer elements than it guarded — where the guard
//	and the reads no longer agree on a number — pins nothing instead of pinning the wrong thing.
//
// Both landed on 2, which is also the rotation every earlier delivery of this family spelled as a literal
// and the one hyper's cleared payloads carry.
//
// It refuses unless at least one such site exists and every one of them agrees. A wrong ajr head is
// rejected by the edge on every post, so a fast 422 is worth more than a plausible-looking rotation.
func ajrGetterValue(src, expr string) (float64, error) {
	// The decoy map is measured ONCE, over the whole script, and handed to every step below. Re-measuring
	// it on a slice would key the same getter differently there — which it did, silently: the idiom's
	// consequent stopped matching its own condition and a delivery that resolved went back to refusing.
	fixed := ajrFixedArgs(src)
	key, ok := ajrGetterKeyIn(src, expr, fixed)
	if !ok {
		return 0, errors.New("not a literal, a table entry or a getter call")
	}
	have, value := false, 0.0
	for _, site := range ajrGetterCallsWith(src, fixed) {
		if site.key != key {
			continue
		}
		for _, pin := range []func(string, ajrGetterCall, map[string][]string) (float64, bool){
			ajrArgumentIdiom, ajrArrayGuardPin,
		} {
			v, ok := pin(src, site, fixed)
			if !ok {
				continue
			}
			if have && v != value {
				return 0, fmt.Errorf("getter %s is pinned to both %v and %v", key, value, v)
			}
			have, value = true, v
		}
	}
	if !have {
		return 0, fmt.Errorf("getter %s has no use that pins its value", key)
	}
	return value, nil
}

// ajrArrayGuardPin reads the value from `if (A[<length>] >= G) { … A[0] … A[1] … }`: the guard admits
// exactly the elements the block goes on to read, so it equals the highest index read plus one.
func ajrArrayGuardPin(src string, site ajrGetterCall, fixed map[string][]string) (float64, bool) {
	before := strings.TrimRight(src[:site.start], " ")
	if !strings.HasSuffix(before, ">=") {
		return 0, false
	}
	// Left of the `>=` is `<array>[<length accessor>]`; the array is the identifier before that bracket.
	at := strings.TrimRight(before[:len(before)-2], " ")
	if !strings.HasSuffix(at, "]") {
		return 0, false
	}
	open := ajrMatchBracketBack(src, len(at)-1)
	if open <= 0 || !ajrIdentByte(src[open-1]) {
		return 0, false
	}
	name := open
	for name > 0 && ajrIdentByte(src[name-1]) {
		name--
	}
	array := src[name:open]

	// The guarded block: from the `{` that follows the condition to its match.
	brace := strings.Index(src[site.end:], "{")
	if brace < 0 || strings.ContainsAny(strings.TrimSpace(src[site.end:site.end+brace]), ";&|?") {
		return 0, false
	}
	body, ok := ajrBraceBlock(src, site.end+brace)
	if !ok {
		return 0, false
	}
	// Which elements the block reads.
	reads := map[int]bool{}
	max := -1
	for _, m := range regexp.MustCompile(regexp.QuoteMeta(array)+`\[(\d+)\]`).FindAllStringSubmatch(body, -1) {
		n, _ := strconv.Atoi(m[1])
		reads[n] = true
		if n > max {
			max = n
		}
	}
	if max < 1 {
		return 0, false
	}
	for i := 0; i <= max; i++ {
		if !reads[i] {
			return 0, false // the guard and the reads do not agree on a number
		}
	}
	return float64(max + 1), true
}

// ajrBraceBlock returns the contents of the block whose `{` is at open.
func ajrBraceBlock(s string, open int) (string, bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[open+1 : i], true
			}
		case '\'', '"':
			q := s[i]
			for i++; i < len(s) && s[i] != q; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		}
	}
	return "", false
}

// ajrMatchBracketBack returns the index of the bracket opening the one at close, or -1.
func ajrMatchBracketBack(s string, close int) int {
	depth := 0
	for i := close; i >= 0; i-- {
		switch s[i] {
		case ']', ')':
			depth++
		case '[', '(':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// ajrGetterCall is one `OBJ[<key expression>]()` occurrence in the source.
type ajrGetterCall struct {
	key        string // OBJ plus the normalised key expression
	start, end int    // byte range of the whole call
}

// ajrGetterCalls finds every zero-argument getter call in src.
func ajrGetterCalls(src string) []ajrGetterCall {
	return ajrGetterCallsWith(src, ajrFixedArgs(src))
}

// ajrGetterCallsWith is ajrGetterCalls against a decoy map measured over a different (larger) source, so
// a single expression can be keyed the same way the whole script keys it.
func ajrGetterCallsWith(src string, fixed map[string][]string) []ajrGetterCall {
	var out []ajrGetterCall
	for i := 0; i < len(src); i++ {
		if src[i] != '[' || i == 0 || !ajrIdentByte(src[i-1]) {
			continue
		}
		obj := i
		for obj > 0 && ajrIdentByte(src[obj-1]) {
			obj--
		}
		close := ajrMatchBracket(src, i)
		if close < 0 || close+2 >= len(src) || src[close+1] != '(' || src[close+2] != ')' {
			continue
		}
		key, ok := ajrGetterKeyText(src[i+1:close], fixed)
		if !ok {
			continue
		}
		out = append(out, ajrGetterCall{key: src[obj:i] + "[" + key, start: obj, end: close + 3})
	}
	return out
}

// ajrGetterKey normalises a whole `OBJ[<key>]()` expression into the key ajrGetterCalls records. src is
// the source the expression came from, which is what says which of the call's arguments are decoys.
func ajrGetterKey(src, expr string) (string, bool) {
	return ajrGetterKeyIn(src, expr, ajrFixedArgs(src))
}

// ajrGetterKeyIn is ajrGetterKey against a decoy map already measured over src.
func ajrGetterKeyIn(src, expr string, fixed map[string][]string) (string, bool) {
	calls := ajrGetterCallsWith(expr, fixed)
	if len(calls) != 1 || calls[0].start != 0 || calls[0].end != len(expr) {
		return "", false
	}
	return calls[0].key, true
}

// ajrFixedArgs reports, per decoder accessor, the arguments that are the same at every one of its call
// sites in src — the ones that can be selecting the string, as opposed to the decoys that vary.
func ajrFixedArgs(src string) map[string][]string {
	sites := map[string][][]string{}
	for _, m := range ajrDecoderCallRe.FindAllStringSubmatch(src, -1) {
		sites[m[1]] = append(sites[m[1]], ajrSplitArgs(m[2]))
	}
	out := make(map[string][]string, len(sites))
	for accessor, calls := range sites {
		var fixed []string
		for i := 0; i < len(calls[0]); i++ {
			same := true
			for _, c := range calls[1:] {
				if i >= len(c) || c[i] != calls[0][i] {
					same = false
					break
				}
			}
			if same {
				fixed = append(fixed, fmt.Sprintf("%d:%s", i, calls[0][i]))
			}
		}
		// Every argument varying means the accessor is one of the dead `typeof … ? decoy : real` branches,
		// which never names a real property. Nothing identifies it, so it is left out rather than collapsed
		// onto a key it would share with every other such site.
		if len(fixed) > 0 {
			out[accessor] = fixed
		}
	}
	return out
}

// ajrGetterKeyText reduces a decoder call to what identifies it across occurrences.
//
// The same property name is written with different DECOY arguments at every site, so two occurrences of
// one getter are never textually equal. What identifies it is the accessor (`UO()[m8(83)]`) plus the
// arguments that do not vary — and which position those sit in is a property of the delivery, not a
// constant: the Sept 18 script fixes the LAST argument (`m8(83)(766, 0, 78)`, `(697, 79, 78)`) while the
// Sept 20 script fixes the FIRST (`CJ(52)(85, 836)`, `(85, 929)`).
//
// So the decoys are identified by MEASURING them: an argument position that takes more than one value
// across an accessor's call sites cannot be selecting the string. Reading the wrong position is not a
// harmless mismatch — it splits one getter into several keys, and the pins that would have resolved it
// are then attributed to getters that never occur.
func ajrGetterKeyText(inner string, fixed map[string][]string) (string, bool) {
	// Some sites wrap the accessor in a `typeof X === 'undefined' ? decoy : real` guard whose real branch
	// is the last one.
	if strings.Contains(inner, " ? ") {
		if i := strings.LastIndex(inner, " : "); i >= 0 {
			inner = inner[i+3:]
		}
	}
	accessor := ajrAccessorRe.FindStringSubmatch(inner)
	if accessor == nil {
		return "", false
	}
	args, ok := fixed[accessor[1]]
	if !ok {
		return "", false
	}
	return accessor[1] + "#" + strings.Join(args, ","), true
}

// ajrArgumentIdiom reads the value a getter call must have from babel's optional-argument prologue:
// `arguments[<length>] > G && arguments[N] !== undefined ? arguments[G] : <default>`, where the same
// getter G stands in for the index in two of the three positions and N is readable.
func ajrArgumentIdiom(src string, site ajrGetterCall, fixed map[string][]string) (float64, bool) {
	before := strings.TrimRight(src[:site.start], " ")
	if !strings.HasSuffix(before, ">") || strings.HasSuffix(before, "=>") {
		return 0, false
	}
	const mid = " && arguments["
	rest := src[site.end:]
	if !strings.HasPrefix(rest, mid) {
		return 0, false
	}
	open := site.end + len(mid) - 1
	close := ajrMatchBracket(src, open)
	if close < 0 {
		return 0, false
	}
	index := strings.TrimSpace(src[open+1 : close])
	const tail = " !== undefined ? arguments["
	if !strings.HasPrefix(src[close+1:], tail) {
		return 0, false
	}
	// The consequent must read the same getter, not merely some index.
	at := close + 1 + len(tail)
	same := false
	for _, other := range ajrGetterCallsWith(src[at:], fixed) {
		if other.start == 0 {
			same = other.key == site.key
			break
		}
	}
	if !same {
		return 0, false
	}
	v, err := ajrNumber(src, index)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ajrSpliceArgs finds `HEAD[<splice>].apply(HEAD, HEAD[<splice>](<args>));` and returns the splice's two
// arguments. Scanned rather than matched, because both arguments can themselves carry brackets and
// parentheses (a getter call does), which no flat regex survives.
//
// It also returns the OUTER method expression — the `<m>` of `HEAD[<m>].apply(` — because that method is
// not always `push`: the 2026-09-21 delivery prepends the cut segment with `unshift`, and the two produce
// different heads from the same splice.
func ajrSpliceArgs(body, head string) ([2]string, string, bool) {
	var out [2]string
	method := ""
	anchor := "].apply(" + head + ", " + head + "["
	found := false
	for i := 0; ; {
		at := strings.Index(body[i:], anchor)
		if at < 0 {
			break
		}
		at += i
		i = at + len(anchor)
		open := at + len(anchor) - 1
		close := ajrMatchBracket(body, open)
		if close < 0 || close+1 >= len(body) || body[close+1] != '(' {
			continue
		}
		end := ajrMatchBracket(body, close+1)
		if end < 0 {
			continue
		}
		args := ajrSplitArgs(body[close+2 : end])
		if len(args) != 2 {
			continue
		}
		mOpen := ajrMatchBracketBack(body, at)
		if mOpen < len(head) || body[mOpen-len(head):mOpen] != head {
			continue
		}
		if found {
			return out, "", false // two rotations: not a shape this reader claims to understand
		}
		out, method, found = [2]string{args[0], args[1]}, strings.TrimSpace(body[mOpen+1:at]), true
	}
	return out, method, found
}

// ajrMethodLiteral reads the outer method when the source states it: "push" or "unshift". It is almost
// always a decoder call instead, and decoding it was tried and dropped: binding the decoder family costs
// ~4s, and on the 2026-09-21 delivery the family's decoder rewrites its arguments before indexing, so no
// cracked table held the name at any argument. AjrFormatFromSource infers it from the splice instead.
func ajrMethodLiteral(expr string) (string, bool) {
	switch strings.Trim(expr, `"'`) {
	case "push":
		return "push", strings.ContainsAny(expr[:1], `"'`)
	case "unshift":
		return "unshift", strings.ContainsAny(expr[:1], `"'`)
	}
	return "", false
}

// ajrMoveIsIdentity reports whether cutting the count columns at start and putting them back on the end
// (push) or front (unshift) leaves the row as it was. splice clamps count at the row's end.
func ajrMoveIsIdentity(start, count int, prepend bool) bool {
	if start+count > ajrRowCols {
		count = ajrRowCols - start
	}
	if count <= 0 {
		return true
	}
	if prepend {
		return start == 0 // unshifting a prefix puts it back where it was
	}
	return start+count == ajrRowCols // pushing a suffix puts it back where it was
}

// ajrMatchBracket returns the index of the bracket closing the one at open, or -1.
func ajrMatchBracket(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
			if depth == 0 {
				return i
			}
		case '\'', '"':
			q := s[i]
			for i++; i < len(s) && s[i] != q; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		}
	}
	return -1
}

// ajrSplitArgs splits an argument list on its top-level commas.
func ajrSplitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		case '\'', '"':
			q := s[i]
			for i++; i < len(s) && s[i] != q; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

func ajrIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
