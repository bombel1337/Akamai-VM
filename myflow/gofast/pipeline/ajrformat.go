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
//	                        (the 0 is sometimes a getter call; see AjrFormat.StartFromGetter)
//
// Method names are decoder-hidden, so both are recognised by statement SHAPE, anchored on the picker's
// clear-text fingerprint. Anything else is refused: a wrong format is an ajr head the edge rejects.

// AjrFormat is the recovered head format: Kind "sha256-sum" or "rotate-tail" with Rotate in 1..4.
type AjrFormat struct {
	Kind   string
	Rotate int
	// StartFromGetter: the splice start is a getter call rather than the literal 0. Getter keys are
	// computed at runtime, so the value is not read; it is 0 on both deliveries seen with this spelling
	// (7gKJ8zKs…: our rotate-2 posts cleared live; u85ByCAr…: the script's own payloads are rotate-2),
	// the same storage variation the check operands show. Any other start would not be a rotation at all.
	StartFromGetter bool
}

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
	// `Q[<m>].apply(Q, Q[<m>](S, N));` where S is the literal 0 or a zero-argument getter call `G[<k>]()`.
	ajrRotTmpl = `(?m)^\s*%[1]s\[.*\]\.apply\(%[1]s, %[1]s\[.*\]\((0|[\w$]+\[.*\]\(\)), ([^(),]+)\)\);\s*$`
	// `var L = [H, S[<0>], C];` — the join input; the middle element is the picked row index.
	ajrListTmpl = `var ([\w$]+) = \[([\w$]+), %s\[.*\], ([\w$]+)\];`
	// sha: `A = A + B;` inside `if (B) {`, the sum of the truthy columns.
	ajrSumRe = regexp.MustCompile(`if \(([\w$]+)\) \{\s*([\w$]+) = ([\w$]+) \+ ([\w$]+);\s*\}`)
	// sha: `var H = <fn>(<fn>(<fn>(A)));` — btoa(hex(sha256(sum))), in any accessor spelling.
	ajrHashTmpl = `var %s = .*\(([\w$]+)\(([\w$]+)\(%s\)\)\);`
	ajrIntRe    = regexp.MustCompile(`^\d+$`)
	ajrTableRe  = regexp.MustCompile(`^([\w$]+)\[(\d+)\]$`)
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
		rots := regexp.MustCompile(fmt.Sprintf(ajrRotTmpl, regexp.QuoteMeta(head))).FindAllStringSubmatch(body, -1)
		if len(rots) != 1 {
			return AjrFormat{}, fmt.Errorf("%w: head %s is the row but has %d rotations", ErrAjrFormatUnknown, head, len(rots))
		}
		n, err := ajrRotation(src, strings.TrimSpace(rots[0][2]))
		if err != nil {
			return AjrFormat{}, err
		}
		if n < 1 || n > 4 {
			return AjrFormat{}, fmt.Errorf("%w: rotation %d", ErrAjrFormatUnknown, n)
		}
		return AjrFormat{Kind: "rotate-tail", Rotate: n, StartFromGetter: rots[0][1] != "0"}, nil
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

// ajrRotation resolves the splice count: a literal, or an entry of a decoded number table.
func ajrRotation(src, expr string) (int, error) {
	if ajrIntRe.MatchString(expr) {
		return strconv.Atoi(expr)
	}
	m := ajrTableRe.FindStringSubmatch(expr)
	if m == nil {
		return 0, fmt.Errorf("%w: rotation %q is neither a literal nor a table entry", ErrAjrFormatUnknown, expr)
	}
	idx, _ := strconv.Atoi(m[2])
	tables, _, _ := extractNamedNumberTablesFloat(src)
	have, value := false, 0.0
	for _, t := range tables {
		if t.name != m[1] || idx >= len(t.values) || t.values[idx] != t.values[idx] {
			continue
		}
		if have && value != t.values[idx] {
			return 0, fmt.Errorf("%w: rotation %s is ambiguous", ErrAjrFormatUnknown, expr)
		}
		have, value = true, t.values[idx]
	}
	if !have || value != float64(int(value)) {
		return 0, fmt.Errorf("%w: rotation %s does not resolve to an integer", ErrAjrFormatUnknown, expr)
	}
	return int(value), nil
}
