package sensor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// AjrEncoding describes the head of ajr, which varies between script deliveries. Nine kinds exist:
//
//	divisors    the divisor pairs of max(columns), capped at N entries  2026-09-29 (Chrome 154 browser)
//	sum         btoa(sum of every column)                        older deliveries (cap2, sandbox dumps)
//	product     btoa(product of the columns above 0)             2026-09-02
//	sha256-sum  btoa(hex(sha256(sum of the truthy columns)))      2026-09-12
//	rotate-tail the columns, reordered by a splice-and-push      2026-09-16 on
//	charsum     no row at all: "<sum>|<R>", see CharsumAjr        2026-10-10 (accounts, 8F4dzyG2…)
//	digitops    no row, one number: digit ops on delt % Mod, see DigitOpsAjr  2026-10-13 (accounts, LvaRmD7U…)
//	charsum-bare no row, one number: charsum without R, see CharsumBareAjr  2026-10-19 (accounts, Vk87+6as…)
//	sqrt        no row: "<floor(sqrt(delt*R))>|<R>", see SqrtAjr     2026-10-26 (accounts, 7aTeKmpj…)
//	delt-divisors no row: the divisor pairs of delt itself, capped at N, see DeltDivisorsAjr  2026-11-10 (accounts, XmQ9Y2Q7…)
//	sha256-delt no row, raw hex: hex(sha256(str(delt))), no btoa, no R, see Sha256DeltAjr  2026-11-17 (www, BIk21lWD…)
//	sha256-btoa-delt no row, raw hex: hex(sha256(btoa(str(delt)))), delt base64'd first, no R/UA, see Sha256BtoaDeltAjr  2026-11-30 (accounts, 6YPv4LZ…/WBJZP2qW…)
//
// None is a global default for a newly fetched script.
//
// "rotate-tail" is the script's `row.push.apply(row, row.splice(Start, Rotate))`: the Rotate columns
// starting at Start are cut out and appended. Every delivery up to 2026-09-20 used Start 0, which is a
// left rotation by Rotate; the 2026-09-21 delivery uses splice(3, 2). Encodings are kept CANONICAL (see
// NewAjrMove): any move that amounts to a rotation is stored as Start 0, so a value cached before Start
// existed and one derived today compare equal when they describe the same head.
type AjrEncoding struct {
	Kind   string `json:"kind"`
	Rotate int    `json:"rotate,omitempty"`
	Start  int    `json:"start,omitempty"`
	// Prepend: the cut segment goes back on the FRONT (`unshift`) rather than the end (`push`). The
	// 2026-09-21 delivery's `unshift(splice(3, 2))` is rotation 3; read as a push it would be rotation 0.
	Prepend bool `json:"prepend,omitempty"`
	// Reduce and Limit are for Kind "divisors" (see divisorsHead): which column statistic feeds the
	// divisor listing, and how many list entries it stops at.
	Reduce string `json:"reduce,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	// Mod and Offset are for Kind "digitops" (see DigitOpsAjr): delt is taken modulo Mod, and Offset is
	// subtracted from the digit-ops result.
	Mod    int `json:"mod,omitempty"`
	Offset int `json:"offset,omitempty"`
	// Div is the divisor of the ratemul head: btoa(R * floor(delt/Div)). It is a baked constant of the
	// delivery variant (see RateMulAjr), read off its posts. 0 means the original 60 (so encodings cached
	// before Div existed still mean div 60); the 2026-11-24 variant X6yVtDP… bakes 1 (head = R*delt).
	Div int `json:"div,omitempty"`
}

// ajrCols is the width of the ajr row: a picked mouse row keeps its five numeric columns, and the no-row
// fallback builds five values.
const ajrCols = 5

// NewAjrMove canonicalises the script's `splice(start, count)`-then-push into an AjrEncoding.
//
// count is clamped the way Array.prototype.splice clamps it. The result is stored as a pure rotation
// whenever the move amounts to one — splice(3, 2) on five columns cuts the last two and appends them
// right back, which is rotation 0 — and with Start only when no rotation produces the same order.
func NewAjrMove(start, count int, prepend bool) (AjrEncoding, error) {
	if start < 0 || start >= ajrCols || count < 0 {
		return AjrEncoding{}, fmt.Errorf("ajr splice(%d, %d) is outside a %d-column row", start, count, ajrCols)
	}
	if start+count > ajrCols {
		count = ajrCols - start
	}
	enc := AjrEncoding{Kind: "rotate-tail", Rotate: count, Start: start, Prepend: prepend}
	order := enc.order()
	for r := 0; r < ajrCols; r++ {
		rot := AjrEncoding{Kind: "rotate-tail", Rotate: r}
		if sameOrder(rot.order(), order) {
			return rot, nil
		}
	}
	return enc, nil
}

// order is the column each head position takes, e.g. [2 3 4 0 1] for rotation 2.
func (a AjrEncoding) order() []int {
	s, c := a.Start, a.Rotate
	if s+c > ajrCols {
		c = ajrCols - s
	}
	var rest, cut []int
	for i := 0; i < s; i++ {
		rest = append(rest, i)
	}
	for i := s + c; i < ajrCols; i++ {
		rest = append(rest, i)
	}
	for i := s; i < s+c; i++ {
		cut = append(cut, i)
	}
	if a.Prepend {
		return append(cut, rest...)
	}
	return append(rest, cut...)
}

func sameOrder(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (a AjrEncoding) Valid() error {
	if a.Kind == "divisors" {
		if (a.Reduce == "max" || a.Reduce == "min") && a.Limit >= 2 && a.Limit <= 16 && a.Rotate == 0 && a.Start == 0 && !a.Prepend {
			return nil
		}
		return fmt.Errorf("unsupported ajr divisors encoding (reduce %q, limit %d)", a.Reduce, a.Limit)
	}
	if a.Kind == "delt-divisors" {
		if a.Limit >= 2 && a.Limit <= 16 && a.Reduce == "" && a.Rotate == 0 && a.Start == 0 && !a.Prepend && a.Mod == 0 && a.Offset == 0 {
			return nil
		}
		return fmt.Errorf("unsupported ajr delt-divisors encoding (limit %d)", a.Limit)
	}
	if a.Kind == "digitops" {
		if a.Mod > 0 && a.Rotate == 0 && a.Start == 0 && !a.Prepend && a.Reduce == "" && a.Limit == 0 {
			return nil
		}
		return fmt.Errorf("unsupported ajr digitops encoding (mod %d, offset %d)", a.Mod, a.Offset)
	}
	if a.Kind == "ratemul" {
		if a.Div >= 0 && a.Rotate == 0 && a.Start == 0 && !a.Prepend && a.Mod == 0 && a.Offset == 0 {
			return nil
		}
		return fmt.Errorf("unsupported ajr ratemul encoding (div %d)", a.Div)
	}
	if (a.Kind == "sha256-sum" || a.Kind == "product" || a.Kind == "sum" || a.Kind == "charsum" || a.Kind == "charsum-bare" || a.Kind == "sqrt" || a.Kind == "sha256-delt" || a.Kind == "sha256-btoa-delt" || a.Kind == "sha256-btoa-delt-sts") && a.Rotate == 0 && a.Start == 0 && !a.Prepend && a.Mod == 0 && a.Offset == 0 && a.Div == 0 {
		return nil
	}
	if a.Kind == "rotate-tail" && a.Start >= 0 && a.Start < ajrCols && a.Rotate >= 0 && a.Start+a.Rotate <= ajrCols {
		return nil
	}
	return fmt.Errorf("unsupported ajr encoding %q (splice %d, %d)", a.Kind, a.Start, a.Rotate)
}

func (a AjrEncoding) head(tail []int) string {
	if err := a.Valid(); err != nil {
		panic(err) // never silently emit a guessed encoding
	}
	if a.Rowless() {
		panic(a.Kind + " ajr is not built from a row; use RowlessAjr")
	}
	if a.Kind == "rotate-tail" {
		if len(tail) != ajrCols {
			panic("rotate-tail ajr requires five columns")
		}
		order := a.order()
		cols := make([]string, ajrCols)
		for i := range cols {
			cols[i] = strconv.Itoa(tail[order[i]])
		}
		return strings.Join(cols, ",")
	}
	if a.Kind == "divisors" {
		return a.divisorsHead(tail)
	}
	if a.Kind == "sum" {
		// cap2 and the sandbox dumps: acc = 0; for each column acc += parseInt(col, 10); head = btoa(acc).
		// Every column counts — no truthiness filter, unlike sha256-sum.
		total := 0
		for _, n := range tail {
			total += n
		}
		return base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(total)))
	}
	if a.Kind == "product" {
		// The 2026-09-02 delivery: prod = 1; for each column v = parseInt(col, 10); if (v && v > 0) prod *= v;
		// head = btoa(prod). Multiplied as float64 because that is what the script's Number does, and
		// rendered the way JS stringifies a Number, so a product past 2^53 rounds exactly as the browser's.
		prod := 1.0
		for _, n := range tail {
			if n > 0 {
				prod *= float64(n)
			}
		}
		return base64.StdEncoding.EncodeToString([]byte(strconv.FormatFloat(prod, 'f', -1, 64)))
	}
	sum := 0
	for _, n := range tail {
		sum += n
	}
	h := sha256.Sum256([]byte(strconv.Itoa(sum)))
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(h[:])))
}

// InferAjrEncoding requires a unique rule explaining at least two distinct
// samples from the script's own output. Unknown or ambiguous forms are errors.
func InferAjrEncoding(samples []string, hint ...*AjrEncoding) (*AjrEncoding, error) {
	candidates := ajrCandidates(hint...)
	seen := map[string]bool{}
	for _, sample := range samples {
		if seen[sample] {
			continue
		}
		seen[sample] = true
		var err error
		if candidates, err = filterAjrCandidates(candidates, sample); err != nil {
			return nil, err
		}
	}
	if len(seen) < 2 || len(candidates) != 1 {
		return nil, fmt.Errorf("ajr encoding unresolved: %d distinct samples, %d matching rules", len(seen), len(candidates))
	}
	return &candidates[0], nil
}

// AjrEncodingsExplaining returns every known encoding whose head is the one in this single ajr sample
// (`head|idx|row`). One sample cannot pick a rule, but it can say whether ANY known rule commits to it —
// which is the check a saved sensor needs (postedajr_test.go), and one that must not be restated per kind.
func AjrEncodingsExplaining(sample string) []AjrEncoding {
	out, err := filterAjrCandidates(ajrCandidates(), sample)
	if err != nil {
		return nil
	}
	return out
}

// filterAjrCandidates keeps the candidates whose head for this sample's row equals the sample's head.
func filterAjrCandidates(candidates []AjrEncoding, sample string) ([]AjrEncoding, error) {
	parts := strings.Split(sample, "|")
	if len(parts) == 2 {
		// The two-number forms (charsum, sqrt) commit to delt (and the UA), not to a row, so the sample alone
		// cannot be checked.
		return nil, fmt.Errorf("two-number ajr sample (charsum or sqrt form) needs its grid to check; see AjrEncodingFromPayloads")
	}
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed ajr sample")
	}
	var tail []int
	for _, column := range strings.Split(parts[2], ",") {
		n, err := strconv.Atoi(column)
		if err != nil {
			return nil, fmt.Errorf("non-numeric ajr tail")
		}
		tail = append(tail, n)
	}
	var remaining []AjrEncoding
	for _, candidate := range candidates {
		if candidate.Kind == "rotate-tail" && len(tail) != ajrCols {
			continue
		}
		if candidate.head(tail) == parts[0] {
			remaining = append(remaining, candidate)
		}
	}
	return remaining, nil
}

// ajrCandidates is every head rule this package can express, each once in canonical form. A hint from static
// extraction (the divisors list limit) narrows it.
func ajrCandidates(hint ...*AjrEncoding) []AjrEncoding {
	// Every distinct column order a splice-and-push can produce, each once in canonical form. Deduplicating
	// matters: splice(3, 2) and rotation 0 give the same head, and counting them as two rules would make
	// every sample "ambiguous" when it is not.
	candidates := []AjrEncoding{{Kind: "sha256-sum"}, {Kind: "product"}, {Kind: "sum"}}
	have := map[AjrEncoding]bool{}
	for _, prepend := range []bool{false, true} {
		for start := 0; start < ajrCols; start++ {
			for count := 0; start+count <= ajrCols; count++ {
				enc, err := NewAjrMove(start, count, prepend)
				if err == nil && !have[enc] {
					have[enc] = true
					candidates = append(candidates, enc)
				}
			}
		}
	}
	// divisors: the reducer (max or min) is a decoder-hidden method name, so both are candidates and the
	// samples decide. The list LIMIT is readable from the source, so a static hint pins it — without one, a
	// few samples of numbers with few divisors cannot tell limits apart and inference correctly refuses.
	for _, reduce := range []string{"max", "min"} {
		for _, limit := range []int{2, 4, 6, 8, 10, 12} {
			if len(hint) > 0 && hint[0] != nil && hint[0].Kind == "divisors" && hint[0].Limit > 0 && hint[0].Limit != limit {
				continue
			}
			candidates = append(candidates, AjrEncoding{Kind: "divisors", Reduce: reduce, Limit: limit})
		}
	}
	return candidates
}

// AjrEncodingFromPayloads uses a verified delivery key, preserving the ciphertext
// exactly. It does not infer a rule from gofast-generated reference payloads.
func AjrEncodingFromPayloads(payloads []string, key int, version string, hint ...*AjrEncoding) (*AjrEncoding, error) {
	var samples []string
	twoPart := map[string]map[string]bool{} // kind (charsum, sqrt) -> its distinct two-number samples
	digitops := map[string]int{}            // single-number sample -> its grid's delt
	bare, notBare := 0, 0        // single-number samples that do / do not equal charsum-bare of their own grid
	deltDiv := map[string]bool{} // distinct comma-list samples that are delt's own divisor pairs
	var deltDivLimits map[int]bool // the caps every one of them allows (intersection)
	shaDelt := map[string]bool{}     // distinct 64-hex samples that are hex(sha256(str(delt))) of their own grid
	shaBtoaDelt := map[string]bool{} // distinct 64-hex samples that are hex(sha256(btoa(str(delt)))) of their own grid
	shaBtoaDeltSts := map[string]bool{} // distinct 64-hex samples that are hex(sha256(btoa(str(delt+sts)))) of their own grid
	rmLo, rmHi := 1, rateMulMaxDiv   // intersected divisor range of the ratemul posts (see rateMulDivRange)
	for _, wire := range payloads {
		d := DecodeV3(wire)
		if !d.OK || d.Section0 != version {
			return nil, fmt.Errorf("ajr sample belongs to an unreadable or different delivery")
		}
		grid := InvTransposeGrid(d.Plain, key)
		if !json.Valid([]byte(grid)) {
			return nil, fmt.Errorf("ajr sample does not decode with the delivery key")
		}
		value, ok := GetGridField(grid, "ajr")
		var sample string
		if !ok || json.Unmarshal([]byte(value), &sample) != nil {
			return nil, fmt.Errorf("script output has no ajr field")
		}
		if strings.Count(sample, "|") == 1 {
			kind, err := twoPartKind(sample, grid)
			if err != nil {
				return nil, err
			}
			if twoPart[kind] == nil {
				twoPart[kind] = map[string]bool{}
			}
			twoPart[kind][sample] = true
			if kind == "ratemul" {
				if head, r, delt, ok := rateMulPost(sample, grid); ok {
					if lo, hi, ok2 := rateMulDivRange(head, r, delt); ok2 {
						if lo > rmLo {
							rmLo = lo
						}
						if hi < rmHi {
							rmHi = hi
						}
					}
				}
			}
			continue
		}
		if isCommaInts(sample) {
			// No "|" at all, only a comma list: the divisor pairs of delt itself (delt-divisors). Checked
			// exactly against this grid's delt; the caps that reproduce it are intersected over all samples.
			deltRaw, ok := GetGridField(grid, "delt")
			delt, err := strconv.Atoi(deltRaw)
			if !ok || err != nil {
				return nil, fmt.Errorf("comma-list ajr %q: grid has no readable delt to check it against", sample)
			}
			limits := deltDivisorLimits(sample, delt)
			if len(limits) == 0 {
				return nil, fmt.Errorf("comma-list ajr %q is not the divisor pairs of delt %d (that would be %s)",
					sample, delt, DeltDivisorsAjr(16, delt))
			}
			if deltDivLimits == nil {
				deltDivLimits = limits
			} else {
				for l := range deltDivLimits {
					if !limits[l] {
						delete(deltDivLimits, l)
					}
				}
			}
			deltDiv[sample] = true
			continue
		}
		if _, err := strconv.Atoi(sample); err == nil {
			deltRaw, ok := GetGridField(grid, "delt")
			delt, err := strconv.Atoi(deltRaw)
			if !ok || err != nil {
				return nil, fmt.Errorf("one-number ajr %q: grid has no readable delt to check it against", sample)
			}
			if _, dup := digitops[sample+"@"+deltRaw]; !dup {
				uaRaw, ok := GetGridField(grid, "ua")
				var ua string
				if ok && json.Unmarshal([]byte(uaRaw), &ua) == nil && sample == CharsumBareAjr(delt, ua) {
					bare++
				} else {
					notBare++
				}
			}
			digitops[sample+"@"+deltRaw] = delt
			continue
		}
		if isHex64(sample) {
			// A bare 64-char hex token: hex(sha256(str(delt))), no "|", no comma, no btoa (sha256-delt).
			// Checked exactly against this grid's own delt so a hex row head could never be mistaken for it.
			deltRaw, ok := GetGridField(grid, "delt")
			delt, err := strconv.Atoi(deltRaw)
			if !ok || err != nil {
				return nil, fmt.Errorf("hex ajr %q: grid has no readable delt to check it against", sample)
			}
			// the 2026-12-07 variant folds in the session-start epoch: hex(sha256(btoa(str(delt+sts)))), so the
			// absolute event time is hashed. sts missing/unreadable leaves it 0, which only matches the no-sts form.
			var sts int64
			if stsRaw, ok := GetGridField(grid, "sts"); ok {
				sts, _ = strconv.ParseInt(strings.Trim(strings.TrimSpace(stsRaw), `"`), 10, 64)
			}
			switch sample {
			case Sha256DeltAjr(delt):
				shaDelt[sample] = true
			case Sha256BtoaDeltAjr(delt):
				// the 2026-11-30 variant: hex(sha256(btoa(str(delt)))) — delt base64'd first, no UA
				shaBtoaDelt[sample] = true
			case Sha256BtoaDeltStsAjr(delt, sts):
				// the 2026-12-07 variant: hex(sha256(btoa(str(delt+sts)))) — absolute event epoch, no UA
				shaBtoaDeltSts[sample] = true
			default:
				return nil, fmt.Errorf("hex ajr %q is neither sha256(delt %d), sha256(btoa(delt)) nor sha256(btoa(delt+sts %d))", sample, delt, sts)
			}
			continue
		}
		samples = append(samples, sample)
	}
	if len(shaDelt) > 0 {
		if len(samples) > 0 || len(twoPart) > 0 || len(digitops) > 0 || len(deltDiv) > 0 || len(shaBtoaDelt) > 0 || len(shaBtoaDeltSts) > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: sha256-delt samples beside other forms")
		}
		if len(shaDelt) < 2 {
			return nil, fmt.Errorf("ajr encoding unresolved: %d sha256-delt sample(s), need 2", len(shaDelt))
		}
		return &AjrEncoding{Kind: "sha256-delt"}, nil
	}
	if len(shaBtoaDelt) > 0 {
		if len(samples) > 0 || len(twoPart) > 0 || len(digitops) > 0 || len(deltDiv) > 0 || len(shaBtoaDeltSts) > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: sha256-btoa-delt samples beside other forms")
		}
		if len(shaBtoaDelt) < 2 {
			return nil, fmt.Errorf("ajr encoding unresolved: %d sha256-btoa-delt sample(s), need 2", len(shaBtoaDelt))
		}
		return &AjrEncoding{Kind: "sha256-btoa-delt"}, nil
	}
	if len(shaBtoaDeltSts) > 0 {
		if len(samples) > 0 || len(twoPart) > 0 || len(digitops) > 0 || len(deltDiv) > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: sha256-btoa-delt-sts samples beside other forms")
		}
		if len(shaBtoaDeltSts) < 2 {
			return nil, fmt.Errorf("ajr encoding unresolved: %d sha256-btoa-delt-sts sample(s), need 2", len(shaBtoaDeltSts))
		}
		return &AjrEncoding{Kind: "sha256-btoa-delt-sts"}, nil
	}
	if len(deltDiv) > 0 {
		if len(samples) > 0 || len(twoPart) > 0 || len(digitops) > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: delt-divisors samples beside other forms")
		}
		return deltDivisorsFromSamples(deltDiv, deltDivLimits, hint...)
	}
	if len(digitops) > 0 {
		if len(samples) > 0 || len(twoPart) > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: one-number samples beside other forms")
		}
		// charsum-bare commits to each sample's own delt AND ua, so an exact match on every one (two at least) is
		// the rule; a mix is not read as either kind
		if bare > 0 && notBare == 0 {
			if bare < 2 {
				return nil, fmt.Errorf("ajr encoding unresolved: %d charsum-bare sample(s), need 2", bare)
			}
			return &AjrEncoding{Kind: "charsum-bare"}, nil
		}
		if bare > 0 {
			return nil, fmt.Errorf("ajr encoding unresolved: %d of %d one-number samples are charsum-bare", bare, bare+notBare)
		}
		return digitOpsFromSamples(digitops)
	}
	if len(twoPart) > 0 {
		// Every sample was checked exactly against its own grid's delt (and UA), so the hint (a row-based
		// static reading) cannot outvote the script's own output. One kind for all of them, two samples at least.
		if len(twoPart) > 1 {
			counts := make([]string, 0, len(twoPart))
			for kind, seen := range twoPart {
				counts = append(counts, fmt.Sprintf("%d %s", len(seen), kind))
			}
			sort.Strings(counts)
			return nil, fmt.Errorf("ajr encoding unresolved: two-part samples of different kinds (%s)", strings.Join(counts, ", "))
		}
		for kind, seen := range twoPart {
			if len(samples) > 0 || len(seen) < 2 {
				return nil, fmt.Errorf("ajr encoding unresolved: %d %s samples beside %d row-based ones", len(seen), kind, len(samples))
			}
			if kind == "ratemul" {
				if rmLo > rmHi {
					return nil, fmt.Errorf("ajr encoding unresolved: ratemul posts pin no common divisor")
				}
				return &AjrEncoding{Kind: "ratemul", Div: rateMulDivForRange(rmLo, rmHi)}, nil
			}
			return &AjrEncoding{Kind: kind}, nil
		}
	}
	return InferAjrEncoding(samples, hint...)
}

// Rowless reports whether the encoding commits to the post's delt (and UA) instead of a mouse row.
func (a *AjrEncoding) Rowless() bool {
	return a != nil && (a.Kind == "charsum" || a.Kind == "digitops" || a.Kind == "charsum-bare" || a.Kind == "sqrt" || a.Kind == "ratemul" || a.Kind == "delt-divisors" || a.Kind == "sha256-delt" || a.Kind == "sha256-btoa-delt" || a.Kind == "sha256-btoa-delt-sts")
}

// RowlessAjr is the ajr value of an encoding that commits to the post's delt (and UA) instead of a mouse row;
// ok is false for the row-based kinds, which synthAjr builds.
func RowlessAjr(enc *AjrEncoding, rng interface{ Intn(int) int }, delt int, ua string, sts int64) (string, bool) {
	if enc == nil {
		return "", false
	}
	switch enc.Kind {
	case "charsum":
		return CharsumAjr(10000+rng.Intn(100000), delt, ua), true
	case "digitops":
		return DigitOpsAjr(*enc, delt), true
	case "charsum-bare":
		return CharsumBareAjr(delt, ua), true
	case "sqrt":
		return SqrtAjr(10000+rng.Intn(100000), delt), true
	case "ratemul":
		return RateMulAjr(10000+rng.Intn(100000), delt, enc.Div), true
	case "delt-divisors":
		return DeltDivisorsAjr(enc.Limit, delt), true
	case "sha256-delt":
		return Sha256DeltAjr(delt), true
	case "sha256-btoa-delt":
		return Sha256BtoaDeltAjr(delt), true
	case "sha256-btoa-delt-sts":
		return Sha256BtoaDeltStsAjr(delt, sts), true
	}
	return "", false
}

// Sha256DeltAjr is the whole ajr value of the 2026-11-17 www delivery (BIk21lWD…): the lowercase-hex SHA-256
// of the decimal delt string, with no mev row, no btoa and no R — delt is now - bmak.startTs, as every rowless
// kind uses. Confirmed 4/4 against akamai's own wred posts (captures/sandbox/unsettled_BIk21lWD…): delt 25 ->
// b7a5…3569, 3244 -> 3157…8b2d, 67523 -> 54d9…8480, 67910 -> f561…4bd2. It does not read the UA.
func Sha256DeltAjr(delt int) string {
	h := sha256.Sum256([]byte(strconv.Itoa(delt)))
	return hex.EncodeToString(h[:])
}

// Sha256BtoaDeltAjr is the ajr value of the 2026-11-30 accounts variant (section0 6YPv4LZ…/WBJZP2qW…): the
// lowercase-hex SHA-256 of btoa(str(delt)) — the decimal delt base64'd first, then hashed; no mev row, no R, no
// UA. It is sha256-delt with the btoa wrap the charsum kinds also use on delt. Confirmed 6/6 against akamai's own
// wred posts on two deliveries (captures/sandbox/unsettled_6YPv4LZ…, _WBJZP2qW…): delt 25 -> sha256("MjU=") =
// 2d6f…cba5; sha256(btoa(delt)+btoa(din.ua)) matched 0/6, so the UA is not in the preimage.
func Sha256BtoaDeltAjr(delt int) string {
	b := base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(delt)))
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

// Sha256BtoaDeltStsAjr is the ajr value of the 2026-12-07 accounts variant (section0 CE8lbWwsjcts7…): the
// lowercase-hex SHA-256 of btoa(str(delt + sts)) — the ABSOLUTE event epoch (the session-start timestamp sts
// plus the per-post delta delt) base64'd first, then hashed; no mev row, no R, no UA. It is sha256-btoa-delt
// with the session base timestamp folded in, so the generator MUST pass the same sts it writes into the grid.
// Confirmed 6/6 against akamai's own wred posts (captures/sandbox/unsettled_CE8lbWwsjcts7…): sts 1796665468081,
// delt 26 -> sha256(btoa("1796665468107")) = 5943…8bef; delt 3212 -> 1029…1431; delt 77538 -> 75ad…1432.
func Sha256BtoaDeltStsAjr(delt int, sts int64) string {
	b := base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(int64(delt)+sts, 10)))
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

// isHex64 reports whether s is a 64-character lowercase-hex token (a raw SHA-256 digest), the shape of the
// sha256-delt ajr. Such a token never parses as an int (it has a–f) and carries no "|" or comma, so it reaches
// the generic bucket in AjrEncodingFromPayloads; this tells it apart from a hex-looking row head before it is
// checked against the grid's own delt.
func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// DeltDivisorsAjr is the whole ajr value of the 2026-11-10 accounts delivery (XmQ9Y2Q7…), which carries no mev
// row: the script's divisor-pair helper (the one the 2026-09-29 divisors head runs on a row's max) applied to
// delt = now - bmak.startTs itself, the Array stringified with commas —
//
//	var Mr = function (n) {
//	  var i = 1; var out = []; var s = Math["sqrt"](n);
//	  while (i <= s && out["length"] < LIMIT) {           // LIMIT 6 in that delivery: DivisorLoopLimit reads it
//	    if (n % i === 0) { if (n / i === i) out["push"](i); else out["push"](i, n / i); }
//	    i = i + 1;
//	  }
//	  return out;
//	};
//
// Read off akamai's own posts in the wred sandbox (captures/sandbox/sandbox_XmQ9Y2Q7….json): every one equals
// this against its own mst.delt — 26 -> "1,26,2,13", 3209 -> "1,3209", 67919 -> "1,67919,23,2953", 68284 ->
// "1,68284,2,34142,4,17071". Pinned in ajrdeltdivisors_test.go.
func DeltDivisorsAjr(limit, delt int) string {
	return strings.Join(divisorPairs(delt, limit), ",")
}

// divisorPairs is the script's divisor-pair loop: for i = 1 .. sqrt(n), while fewer than limit entries, each
// divisor i adds (i, n/i), or i once when n/i == i. Empty for n <= 0, as the loop never runs.
func divisorPairs(n, limit int) []string {
	var out []string
	if n <= 0 {
		return out
	}
	for i := 1; float64(i) <= math.Sqrt(float64(n)) && len(out) < limit; i++ {
		if n%i != 0 {
			continue
		}
		if n/i == i {
			out = append(out, strconv.Itoa(i))
		} else {
			out = append(out, strconv.Itoa(i), strconv.Itoa(n/i))
		}
	}
	return out
}

// isCommaInts reports a sample made only of comma-separated integers with at least one comma (no "|" part).
func isCommaInts(s string) bool {
	if !strings.Contains(s, ",") || strings.Contains(s, "|") {
		return false
	}
	for _, p := range strings.Split(s, ",") {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	return true
}

// deltDivisorLimits is every cap in 2..16 under which the divisor pairs of delt are exactly this sample.
func deltDivisorLimits(sample string, delt int) map[int]bool {
	out := map[int]bool{}
	for l := 2; l <= 16; l++ {
		if DeltDivisorsAjr(l, delt) == sample {
			out[l] = true
		}
	}
	return out
}

// deltDivisorsFromSamples settles the cap of a delt-divisors delivery. Two distinct samples at least, as for the
// other rowless kinds. A sample shorter than delt's full pair list proves the cap outright; otherwise several caps
// reproduce every sample, and the one the script's own loop names (DivisorLoopLimit, passed as a hint) decides —
// never a guess, because a wrong cap changes the value only on delts with many divisors, i.e. silently.
func deltDivisorsFromSamples(seen map[string]bool, limits map[int]bool, hint ...*AjrEncoding) (*AjrEncoding, error) {
	if len(seen) < 2 {
		return nil, fmt.Errorf("ajr encoding unresolved: %d delt-divisors sample(s), need 2", len(seen))
	}
	if len(limits) == 0 {
		return nil, fmt.Errorf("ajr encoding unresolved: the delt-divisors samples agree on no single cap")
	}
	if len(limits) == 1 {
		for l := range limits {
			return &AjrEncoding{Kind: "delt-divisors", Limit: l}, nil
		}
	}
	for _, h := range hint {
		if h != nil && (h.Kind == "delt-divisors" || h.Kind == "divisors") && limits[h.Limit] {
			return &AjrEncoding{Kind: "delt-divisors", Limit: h.Limit}, nil
		}
	}
	allowed := make([]int, 0, len(limits))
	for l := range limits {
		allowed = append(allowed, l)
	}
	sort.Ints(allowed)
	return nil, fmt.Errorf("ajr encoding unresolved: delt-divisors cap is one of %v and the script's loop did not name it", allowed)
}

// divisorLoopRe is the divisor-pair loop as the delivered (minified or formatted) script writes it:
//
//	while(I<=S&&OUT["length"]<LIMIT){if(N%I===0){if(N/I===I){OUT["push"](I);}else{OUT["push"](I,N/I);}}
var divisorLoopRe = regexp.MustCompile(`while\s*\(\s*([\w$]+)\s*<=\s*([\w$]+)\s*&&\s*([\w$]+)\["length"\]\s*<\s*(\d+)\s*\)\s*\{\s*` +
	`if\s*\(\s*([\w$]+)\s*%\s*([\w$]+)\s*===\s*0\s*\)\s*\{\s*if\s*\(\s*([\w$]+)\s*/\s*([\w$]+)\s*===\s*([\w$]+)\s*\)\s*\{\s*` +
	`([\w$]+)\["push"\]\(\s*([\w$]+)\s*\);?\s*\}\s*else\s*\{\s*([\w$]+)\["push"\]\(\s*([\w$]+)\s*,\s*([\w$]+)\s*/\s*([\w$]+)\s*\)`)

// DivisorLoopLimit reads LIMIT off the script's divisor-pair loop (see DeltDivisorsAjr). ok is false when the
// script has no such loop, or has several that disagree on the cap.
func DivisorLoopLimit(script string) (int, bool) {
	limit := 0
	for _, m := range divisorLoopRe.FindAllStringSubmatch(script, -1) {
		i, s, out := m[1], m[2], m[3]
		n := m[5]
		consistent := m[6] == i && m[7] == n && m[8] == i && m[9] == i && m[10] == out && m[11] == i &&
			m[12] == out && m[13] == i && m[14] == n && m[15] == i && s != i
		if !consistent {
			continue
		}
		l, err := strconv.Atoi(m[4])
		if err != nil || l < 2 || l > 16 {
			continue
		}
		if limit != 0 && l != limit {
			return 0, false
		}
		limit = l
	}
	return limit, limit != 0
}

// divisorLoopHint is the cap the script's own divisor loop names, as an AjrEncodingFromPayloads hint; nil when the
// script has none.
func divisorLoopHint(script string) *AjrEncoding {
	if l, ok := DivisorLoopLimit(script); ok {
		return &AjrEncoding{Kind: "delt-divisors", Limit: l}
	}
	return nil
}

// SqrtAjr is the whole ajr value of the 2026-10-26 accounts delivery (7aTeKmpj…), which carries no mev row and no
// longer reads the UA:
//
//	function FDN(o) {                                  // o[k] = Ml8 = now - bmak.startTs (= mst.delt)
//	  var r = Math.floor(Math.random() * 100000 + 10000);
//	  var p = o[k] * r;                                // B2: multiply
//	  return [parseInt(Math.sqrt(p), 10), r].join('|');
//	}
//
// Found by tapping Array.prototype.join alone under akrun (wrapping more built-ins makes the script stop building
// sensors): the "H|R" join sits in FDN, which the grid builder K88 calls as BDN()({…, k: Ml8}). Akamai's own six
// posts in the wred sandbox (akm data captures/sandbox/sandbox_7aTeKmpj….json) all match against their own
// mst.delt: delt 26, R 105735 -> "1658|105735"; 78574, 106245 -> "91367|106245". delt*R stays below 2^53, so the
// float64 square root is the one the browser takes, and parseInt of a positive number is its floor.
func SqrtAjr(r, delt int) string {
	return strconv.Itoa(sqrtHead(r, delt)) + "|" + strconv.Itoa(r)
}

func sqrtHead(r, delt int) int {
	if delt <= 0 {
		return 0
	}
	return int(math.Sqrt(float64(delt) * float64(r)))
}

// rateMulDiv is the divisor of the ratemul head (see RateMulAjr). Baked in like sqrt's operation: it is a
// constant of this delivery variant, read off its posts, not a per-session value.
const rateMulDiv = 60

// RateMulAjr is the whole ajr value of the 2026-11-02 accounts delivery (hZGdO0731…), a two-part head like
// sqrt but with the head base64-wrapped and a different operation:
//
//	[btoa(r * parseInt(o[k] / 60, 10)), r].join('|')      // o[k] = delt = now - bmak.startTs
//
// so the head is btoa of R times the truncated quotient delt/60 — NOT a plain number, which is why the
// earlier two-part reader (sqrt, charsum) refused it ("MA==|R" is btoa("0") when delt < 60). Read off akamai's
// own six posts in the wred sandbox (captures/sandbox/unsettled_hZGdO0731…json): every one matches against its
// own mst.delt, e.g. delt 3208, R 44646 -> btoa(44646*53) = "MjM2NjIzOA==|44646", and delt 26 -> "MA==|51077".
// It does not read the UA. Pinned against those posts in ajrratemul_test.go.
func RateMulAjr(r, delt, div int) string {
	return base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(rateMulHead(r, delt, div)))) + "|" + strconv.Itoa(r)
}

// rateMulHead is R * floor(delt/div); div 0 means the original 60 (see rateMulDiv), so encodings cached
// before Div existed keep meaning div 60.
func rateMulHead(r, delt, div int) int {
	if div <= 0 {
		div = rateMulDiv
	}
	if delt <= 0 {
		return 0
	}
	return r * (delt / div)
}

// rateMulMaxDiv caps the open end of a post's divisor range (q==0 is consistent with any div > delt).
const rateMulMaxDiv = 1 << 30

// rateMulDivRange is the set of divisors a single ratemul post (R * floor(delt/div)) is consistent with,
// as an inclusive [lo, hi] range. head must be R times an integer q in [0, delt]; then floor(delt/div)==q
// holds for div in [delt/(q+1)+1, delt/q], or [delt+1, ∞) when q==0. Intersecting the ranges of several
// posts pins the delivery's one baked divisor — a single post rarely does (e.g. delt 100, div 60 and div 100
// both give q 1). Not UA-dependent.
func rateMulDivRange(head, r, delt int) (lo, hi int, ok bool) {
	if r <= 0 || head < 0 || head%r != 0 {
		return 0, 0, false
	}
	q := head / r
	if q < 0 || q > delt {
		return 0, 0, false
	}
	if q == 0 {
		return delt + 1, rateMulMaxDiv, true
	}
	lo, hi = delt/(q+1)+1, delt/q
	if lo < 1 || lo > hi {
		return 0, 0, false
	}
	return lo, hi, true
}

// rateMulPost pulls (head, R, delt) from a two-part base64 sample and its grid, for divisor inference.
func rateMulPost(sample, grid string) (head, r, delt int, ok bool) {
	parts := strings.Split(sample, "|")
	if len(parts) != 2 {
		return 0, 0, 0, false
	}
	r, errR := strconv.Atoi(parts[1])
	dec, errB := base64.StdEncoding.DecodeString(parts[0])
	if errR != nil || errB != nil {
		return 0, 0, 0, false
	}
	head, errH := strconv.Atoi(string(dec))
	deltRaw, okD := GetGridField(grid, "delt")
	delt, errD := strconv.Atoi(deltRaw)
	if errH != nil || !okD || errD != nil {
		return 0, 0, 0, false
	}
	return head, r, delt, true
}

// rateMulDivForRange picks the baked divisor from the intersected [lo, hi]: the original 60 when it still
// fits (stored as Div 0 for back-compat), else 1 (the 2026-11-24 head = R*delt), else the low end.
func rateMulDivForRange(lo, hi int) int {
	switch {
	case lo <= 60 && 60 <= hi:
		return 0
	case lo <= 1 && 1 <= hi:
		return 1
	default:
		return lo
	}
}

// CharsumBareAjr is the whole ajr value of the 2026-10-19 accounts delivery (Vk87+6as…): CharsumAjr's head
// without the random R, and without the "|R" part —
//
//	charSum(btoa(o.delt)) + charSum(btoa(navigator.userAgent.replace(/\\|"/g, '')))
//
// Read off akamai's own six posts in the wred sandbox (captures/sandbox/sandbox_Vk87_6as2s7ffMsSo13nsRA5l9Bprr_
// wAlGdFuxn4IA_.json): every one equals this against its own mst.delt and din ua (delt 26 -> "13672",
// 3215 -> "14012").
func CharsumBareAjr(delt int, ua string) string {
	return strconv.Itoa(charsumHead(0, delt, ua))
}

// DigitOpsAjr is the whole ajr value of the 2026-10-13 accounts delivery (LvaRmD7U…), one number and no row:
//
//	function (o) {                                    // o[k] = dWE = now - bmak.startTs (= mst.delt)
//	  var c = o[k] % Wf[27];                          // Mod: 1000
//	  var z = c;
//	  var K = parseInt(String.fromCharCode(Wf[28]), Wf[26]);  // Offset: fromCharCode(51) = "3"
//	  for (var i = 0; i < 5; i++) {
//	    var d = parseInt(c / Math.pow(10, i), 10) % 10;
//	    z = DJ(d)(z, d + 1);                          // DJ: d % 4 -> 0 multiply, 1 add, 2 and 3 subtract
//	  }
//	  return (z - K).toString();
//	}
//
// Found by trapping the `ajr` property set under akrun (the grid builder NEC passes it zhC = XcE()(…)), then
// tapping parseInt, Math.pow and String.fromCharCode inside it. Node's own posts reproduce exactly with dWE =
// delt (42 -> "192", 34 -> "163", 4 -> "17"); Mod 1000 was read by pushing Date.now far enough that c wrapped.
// Bypass's posts on the same delivery do NOT follow it (11 of 12 values are unreachable) and still clear, so
// the edge does not seem to check it strictly — this sends what the real script sends.
func DigitOpsAjr(enc AjrEncoding, delt int) string {
	if err := enc.Valid(); err != nil || enc.Kind != "digitops" {
		panic(fmt.Sprintf("DigitOpsAjr with %+v", enc)) // never silently emit a guessed encoding
	}
	c := ((delt % enc.Mod) + enc.Mod) % enc.Mod
	return strconv.Itoa(digitOps(c) - enc.Offset)
}

func digitOps(c int) int {
	z, p := c, 1
	for i := 0; i < 5; i++ {
		d := (c / p) % 10
		p *= 10
		switch d % 4 {
		case 0:
			z *= d + 1
		case 1:
			z += d + 1
		default:
			z -= d + 1
		}
	}
	return z
}

// digitOpsMod is the modulus the one delivery of this kind uses. Node posts come seconds-free (delt < Mod), so
// they cannot reveal it; it was read off that delivery by forcing the clock forward (DigitOpsAjr).
const digitOpsMod = 1000

// digitOpsFromSamples reads the Offset off the script's own one-number samples and requires every distinct
// sample to agree on it — two at least, as for charsum, so a coincidence is not taken for a rule.
func digitOpsFromSamples(samples map[string]int) (*AjrEncoding, error) {
	if len(samples) < 2 {
		return nil, fmt.Errorf("ajr encoding unresolved: %d one-number sample(s), need 2", len(samples))
	}
	offset, first := 0, true
	for key, delt := range samples {
		v, _ := strconv.Atoi(key[:strings.Index(key, "@")])
		off := digitOps(((delt%digitOpsMod)+digitOpsMod)%digitOpsMod) - v
		if first {
			offset, first = off, false
		} else if off != offset {
			return nil, fmt.Errorf("one-number ajr samples match no single digit-ops rule (offsets %d and %d)", offset, off)
		}
	}
	return &AjrEncoding{Kind: "digitops", Mod: digitOpsMod, Offset: offset}, nil
}

// CharsumAjr is the whole ajr value of the 2026-10-10 accounts delivery (8F4dzyG2…), which carries no mev
// row at all:
//
//	function (o) {                                         // o carries delt = now - bmak.startTs
//	  var g = btoa(o.delt);                                // the decoded name is btoa, NOT String —
//	  var u = btoa(navigator.userAgent.replace(/\\|"/g, '')); // a deobfuscated read of it says String
//	  var r = Math.floor(Math.random() * 100000 + 10000);
//	  return [charSum(g) + r + charSum(u), r].join('|');  // charSum: sum of charCodeAt over the string
//	}
//
// Read off akamai's own posts in the wred sandbox (captures/sandbox/sandbox_8F4dzyG2….json): all six match
// against their own mst.delt and din ua, e.g. delt 26 -> "50865|37193". The btoa was found by tapping
// charCodeAt under akrun ("Mw==" = btoa("3")), because String() calls never reached the head.
func CharsumAjr(r, delt int, ua string) string {
	return strconv.Itoa(charsumHead(r, delt, ua)) + "|" + strconv.Itoa(r)
}

func charsumHead(r, delt int, ua string) int {
	ua = strings.NewReplacer("\\", "", "\"", "").Replace(ua)
	return charCodeSum(base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(delt)))) + r +
		charCodeSum(base64.StdEncoding.EncodeToString([]byte(ua)))
}

// charCodeSum is the script's sum of charCodeAt; base64 output is ASCII, so bytes are code units.
func charCodeSum(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n += int(s[i])
	}
	return n
}

// twoPartKind holds a "<head>|<R>" sample to the two-number rules against the delt (and, for charsum, the UA)
// of the grid it came from, and names the one it follows. The head is a plain number (sqrt, charsum) or a
// base64-wrapped one (ratemul: akamai serves it alongside sqrt on the same endpoint). Anything else two-part is
// refused rather than guessed.
func twoPartKind(sample, grid string) (string, error) {
	parts := strings.Split(sample, "|")
	if len(parts) != 2 {
		return "", fmt.Errorf("two-part ajr %q is not head|R", sample)
	}
	r, errR := strconv.Atoi(parts[1])
	if errR != nil {
		return "", fmt.Errorf("two-part ajr %q is not two numbers", sample)
	}
	if r < 10000 || r >= 110000 {
		return "", fmt.Errorf("two-part ajr %q: R is outside floor(random*100000+10000)", sample)
	}
	deltRaw, ok1 := GetGridField(grid, "delt")
	delt, errD := strconv.Atoi(deltRaw)
	if !ok1 || errD != nil {
		return "", fmt.Errorf("two-part ajr %q: grid has no readable delt to check it against", sample)
	}
	uaRaw, okUA := GetGridField(grid, "ua")
	var ua string
	uaReadable := okUA && json.Unmarshal([]byte(uaRaw), &ua) == nil

	// Plain-number head: sqrt (no UA) or charsum (needs UA).
	if head, err := strconv.Atoi(parts[0]); err == nil {
		if !uaReadable {
			return "", fmt.Errorf("two-part ajr %q: grid has no readable ua to check it against", sample)
		}
		charsum, sqrt := head == charsumHead(r, delt, ua), head == sqrtHead(r, delt)
		switch {
		case charsum && !sqrt:
			return "charsum", nil
		case sqrt && !charsum:
			return "sqrt", nil
		case sqrt && charsum:
			return "", fmt.Errorf("two-part ajr %q fits both charsum and sqrt for delt %d", sample, delt)
		}
		return "", fmt.Errorf("two-part ajr %q matches no known rule (charsum would be %d, sqrt %d for delt %d)",
			sample, charsumHead(r, delt, ua), sqrtHead(r, delt), delt)
	}

	// Base64-wrapped head: ratemul (btoa(R * floor(delt/Div))), does not read the UA. The divisor is a baked
	// constant of the variant (60 originally, 1 for the 2026-11-24 X6yVtDP… delivery where head = R*delt); it
	// is inferred per post from head/R and pinned across posts by AjrEncodingFromPayloads.
	if dec, err := base64.StdEncoding.DecodeString(parts[0]); err == nil {
		if head, err := strconv.Atoi(string(dec)); err == nil {
			if _, _, ok := rateMulDivRange(head, r, delt); ok {
				return "ratemul", nil
			}
			return "", fmt.Errorf("two-part ajr %q: base64 head %d is not R*floor(delt/div) for any div (delt %d, R %d)",
				sample, head, delt, r)
		}
	}
	return "", fmt.Errorf("two-part ajr %q is not two numbers", sample)
}

// ResolveAjrEncoding runs the exact supplied script locally once per session.
// The resulting rule is carried in Context through ScriptData. Running with the
// caller's inputs avoids assuming a rule inferred for some other session.
func ResolveAjrEncoding(script, bmsz, ua, abck string, delivery ScriptData) (*AjrEncoding, error) {
	if strings.TrimSpace(script) == "" {
		return nil, fmt.Errorf("script is required to resolve ajr encoding")
	}
	run, err := runAkrun(script, bmsz, ua, abck)
	if err != nil {
		return nil, err
	}
	return AjrEncodingFromPayloads(run.Sensors, delivery.Key, delivery.Ver, divisorLoopHint(script))
}

// divisorsHead is the 2026-09-29 head, read off the delivery and confirmed against a real Chrome 154
// browser session (five posts, five exact matches):
//
//	var row  = picked[1];                          // the row's columns, as strings
//	var nums = row.map(Number);
//	var m    = Math.<max|min>.apply(null, nums);   // the method name is decoder-hidden
//	var head = 0;  if (m != null && !isNaN(m) && m > 0) head = divisors(m);
//
//	divisors = function (n) {                      // i = 1; out = []; s = Math.sqrt(n)
//	  while (i <= s && out.length < LIMIT) {
//	    if (n % i === 0) { if (n / i === i) out.push(i); else out.push(i, n / i); }
//	    i = i + 1;
//	  }
//	  return out;
//	};
//
// so 291 (= 3*97) gives "1,291,3,97", the prime 523 gives "1,523", and 513 stops at "1,513,3,171,9,57"
// because the LIMIT of 6 is reached before 19*27. The list is the head verbatim (an Array becomes a
// string joined with commas), and 0 stands in when there is no positive maximum.
func (a AjrEncoding) divisorsHead(tail []int) string {
	if len(tail) == 0 {
		return "0"
	}
	m := tail[0]
	for _, v := range tail[1:] {
		if (a.Reduce == "max" && v > m) || (a.Reduce == "min" && v < m) {
			m = v
		}
	}
	if m <= 0 {
		return "0"
	}
	return strings.Join(divisorPairs(m, a.Limit), ",")
}

// HeadFor renders the ajr head an encoding produces for a row, for callers outside the package (tests,
// diagnostics) that need to check a served sensor against the rule.
func HeadFor(enc AjrEncoding, row []int) string { return enc.head(row) }

// Describe is a one-line human description for logs.
func (a AjrEncoding) Describe() string {
	switch a.Kind {
	case "rotate-tail":
		return fmt.Sprintf("rotate-tail splice(%d, %d) %s", a.Start, a.Rotate, map[bool]string{false: "push", true: "unshift"}[a.Prepend])
	case "divisors":
		return fmt.Sprintf("divisors of the row's %s, limit %d", a.Reduce, a.Limit)
	case "charsum":
		return "charsum of btoa(delt) and btoa(ua), plus R"
	case "digitops":
		return fmt.Sprintf("digit ops on delt %% %d, minus %d", a.Mod, a.Offset)
	case "charsum-bare":
		return "charsum of btoa(delt) and btoa(ua), no R"
	case "sqrt":
		return "floor(sqrt(delt*R)), two-part"
	case "ratemul":
		div := a.Div
		if div <= 0 {
			div = rateMulDiv
		}
		return fmt.Sprintf("btoa(R * floor(delt/%d)), two-part", div)
	case "delt-divisors":
		return fmt.Sprintf("divisor pairs of delt, limit %d", a.Limit)
	case "sha256-delt":
		return "hex(sha256(delt)), rowless"
	case "sha256-btoa-delt":
		return "hex(sha256(btoa(delt))), rowless"
	case "sha256-btoa-delt-sts":
		return "hex(sha256(btoa(delt+sts))), rowless"
	}
	return a.Kind
}
