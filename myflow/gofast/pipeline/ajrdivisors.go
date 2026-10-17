package pipeline

import (
	"fmt"
	"regexp"
	"strings"
)

// ajrdivisors.go reads the 2026-09-29 ajr head builder, which is neither a rotation nor a checksum:
//
//	var ROW = PICKED[1];
//	var NUMS = ROW.<map>(Number);
//	var M = Math.<max|min>.apply(null, NUMS);           // both names are decoder-hidden
//	var HEAD = 0;
//	if (M != null && !isNaN(M) && M > 0) { HEAD = HELPER(M); }
//	var LIST = [HEAD, PICKED[2], ROW];  ->  LIST.join('|')
//
//	var HELPER = function (N) {
//	  var I = 1; var OUT = []; var S = Math.sqrt(N);
//	  while (I <= S && OUT.length < LIMIT) {
//	    if (N % I === 0) { if (N / I === I) { OUT.push(I); } else { OUT.push(I, N / I); } }
//	    I = I + 1;
//	  }
//	  return OUT;
//	};
//
// Confirmed against a real Chrome 154 browser session: five posts, and the head equals HELPER(max(row)) on
// every one (row 3,1,27,291,158 -> "1,291,3,97"; 4,1,361,513,254 -> "1,513,3,171,9,57", which stops at the
// LIMIT of 6 before 19*27).
//
// What this reader can NOT settle is max versus min: that is a method name behind the string decoder, and
// the family binding that would read it proved unreliable on these scripts (ajrformat.go ajrMethodLiteral).
// So it reports the shape and the LIMIT, and leaves the reducer to the script's own payloads
// (sensor.InferAjrEncoding) — which is a hard fact to check: max and min give different heads on any row.

var (
	// if (M != null && !isNaN(M) && M > T) { HEAD = HELPER(M); }
	ajrDivGuardRe = regexp.MustCompile(`if \(([\w$]+) != null && !.*\(([\w$]+)\) && ([\w$]+) > ([^)]+)\) \{\s*([\w$]+) = ([\w$]+)\(([\w$]+)\);\s*\}`)
	// var HELPER = function (N) { var I = 1; var OUT = []; var S = ...["sqrt"](N); while (I <= S && OUT["length"] < LIMIT) { ... } return OUT; };
	ajrDivHelperTmpl = `var %s = function\(([\w$]+)\) \{\s*var ([\w$]+) = 1;\s*var ([\w$]+) = \[\];\s*var ([\w$]+) = [^;]*\["sqrt"\]\(([\w$]+)\);\s*` +
		`while \(([\w$]+) <= ([\w$]+) && ([\w$]+)\["length"\] < ([^)]+)\) \{\s*if \(([\w$]+) %% ([\w$]+) === 0\) \{\s*` + // %% : this template goes through Sprintf
		`if \(([\w$]+) / ([\w$]+) === ([\w$]+)\) \{\s*([\w$]+)\["push"\]\(([\w$]+)\);\s*\} else \{\s*` +
		`([\w$]+)\["push"\]\(([\w$]+), ([\w$]+) / ([\w$]+)\);\s*\}\s*\}\s*([\w$]+) = ([\w$]+) \+ 1;\s*\}\s*return ([\w$]+);\s*\};`
)

// ajrDivisorsFormat reports (format, true, nil) when the builder has exactly this shape, (_, false, nil)
// when it clearly is not this shape (so the caller tries the others), and an error when it starts to look
// like this shape but a part of it does not check out — that one must not fall through to a guess.
func ajrDivisorsFormat(src, body, picked, head string) (AjrFormat, bool, error) {
	g := ajrDivGuardRe.FindStringSubmatch(body)
	if g == nil || g[5] != head {
		return AjrFormat{}, false, nil
	}
	m, helper := g[1], g[6]
	if g[2] != m || g[3] != m || g[7] != m {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors guard tests different names (%s, %s, %s, %s)", ErrAjrFormatUnknown, g[1], g[2], g[3], g[7])
	}
	if t, err := ajrNumber(src, strings.TrimSpace(g[4])); err != nil || t != 0 {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors guard keeps values above %q, not 0", ErrAjrFormatUnknown, g[4])
	}
	if !regexp.MustCompile(fmt.Sprintf(`var %s = 0;`, regexp.QuoteMeta(head))).MatchString(body) {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors head %s does not start at 0", ErrAjrFormatUnknown, head)
	}

	// M = <Math>.<reducer>.apply(null, NUMS), and NUMS derives from the picked ROW, not from something else.
	red := regexp.MustCompile(fmt.Sprintf(`var %s = .*\.apply\(null, ([\w$]+)\);`, regexp.QuoteMeta(m))).FindStringSubmatch(body)
	if red == nil {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors input %s is not a reducer applied to a list", ErrAjrFormatUnknown, m)
	}
	fromRow := false
	for _, e := range regexp.MustCompile(fmt.Sprintf(ajrElemTmpl, regexp.QuoteMeta(picked))).FindAllStringSubmatch(body, -1) {
		if regexp.MustCompile(fmt.Sprintf(`var %s = %s\[.*\]\(.*\);`, regexp.QuoteMeta(red[1]), regexp.QuoteMeta(e[1]))).MatchString(body) {
			fromRow = true
		}
	}
	if !fromRow {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors list %s is not derived from the picked row", ErrAjrFormatUnknown, red[1])
	}

	h := regexp.MustCompile(fmt.Sprintf(ajrDivHelperTmpl, regexp.QuoteMeta(helper))).FindStringSubmatch(src)
	if h == nil {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors helper %s is not the divisor-pair loop", ErrAjrFormatUnknown, helper)
	}
	// Group numbers: 1 N, 2 I, 3 OUT, 4 S | 5 N | 6 I 7 S 8 OUT 9 LIMIT | 10 N 11 I | 12 N 13 I 14 I | 15 OUT 16 I |
	// 17 OUT 18 I 19 N 20 I | 21 I 22 I | 23 OUT
	n, i, out, s := h[1], h[2], h[3], h[4]
	consistent := h[5] == n && h[6] == i && h[7] == s && h[8] == out && h[10] == n && h[11] == i &&
		h[12] == n && h[13] == i && h[14] == i && h[15] == out && h[16] == i &&
		h[17] == out && h[18] == i && h[19] == n && h[20] == i && h[21] == i && h[22] == i && h[23] == out
	if !consistent {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors helper %s mixes up its variables", ErrAjrFormatUnknown, helper)
	}
	limit, err := ajrNumber(src, strings.TrimSpace(h[9]))
	if err != nil || limit != float64(int(limit)) || limit < 2 || limit > 16 {
		return AjrFormat{}, false, fmt.Errorf("%w: divisors list limit %q is not a small integer", ErrAjrFormatUnknown, h[9])
	}
	return AjrFormat{Kind: "divisors", Limit: int(limit), ReducerUnknown: true}, true, nil
}
