package pipeline

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// numconst.go recovers the script's NUMERIC constant table — including the per-delivery transpose seed.
//
// The script keeps its numbers in an array of strings written in a digit-substitution cipher:
//
//	sG = xG(57, [['rQO3GQQQQQQ', 'd', 'h', 'Q', '$3HOx', 'rfOrO$HfO3GQQQQQQ', 'rfhf$$x', …], 0]);
//
// Each character is a digit and 'G' is the exponent marker 'e', so `'$3HOx'` is `65793` and
// `'hxhh$QHGQQQQQQ'` is `8388607e000000`.
//
// The alphabet is per-delivery, but it does not need to be guessed: the transpose LCG constants are FIXED
// and known from our own implementation (sensor/transpose.go), so they act as cribs. Matching entries
// against 65793 / 4282663 / 8388607 / 4294967295 pins the whole mapping, and every other entry then
// decodes for free.
//
// This is what makes the transpose seed statically recoverable: for the oracle delivery `sG[11]` is
// `'rhQHOrx'` -> 4807943, exactly the `key` in sensor/debug.json. No execution, no VM.

// lcgCribs are the fixed constants the transpose LCG uses; see sensor/transpose.go and sensor/cipher.go.
// They appear in every delivery, which is why they can pin the substitution alphabet.
var lcgCribs = []string{"65793", "4282663", "8388607", "4294967295", "65535"}

// digitsOf strips the exponent suffix and returns the significant characters.
//
// The EXPONENT MARKER IS PER-DELIVERY. The oracle uses 'G' ('rQO3GQQQQQQ' = 4e6-ish), a second live
// delivery uses 's' ('DHf8sHHHHHH'). Hardcoding 'G' left every exponent-bearing token in that delivery
// unsplit, so its marker had no digit mapping, the decode rate fell under the acceptance threshold, and
// ExtractNumberTable reported failure on a table whose alphabet had in fact solved correctly
// (RE_STATE cont.89).
func digitsOf(tok string, exp byte) string {
	if i := strings.IndexByte(tok, exp); i >= 0 {
		return tok[:i]
	}
	return tok
}

// exponentCandidates lists the characters that could be the exponent marker: every character in the table.
// The real one is cheap to find by trying each and keeping whichever decodes the most entries.
func exponentCandidates(tokens []string) []byte {
	seen := map[byte]bool{}
	var out []byte
	for _, tk := range tokens {
		for i := 0; i < len(tk); i++ {
			if !seen[tk[i]] {
				seen[tk[i]] = true
				out = append(out, tk[i])
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// SolveDigitCipher recovers the char->digit mapping from a table of encoded numbers, using the known LCG
// constants as cribs. Returns nil when the table does not contain enough of them to pin the alphabet.
// samePattern reports whether a token and a crib have isomorphic digit-repetition patterns — position i
// and j hold the same symbol in one exactly when they do in the other.
//
// This is what makes crib matching reliable. Matching by LENGTH alone picks the first token of the right
// size, which is usually the wrong one and poisons the whole alphabet. `4294967295` repeats 9 three times
// and 4 and 2 twice each, so its pattern is highly distinctive.
func samePattern(tok, crib string) bool {
	if len(tok) != len(crib) {
		return false
	}
	for i := 0; i < len(tok); i++ {
		for j := i + 1; j < len(tok); j++ {
			if (tok[i] == tok[j]) != (crib[i] == crib[j]) {
				return false
			}
		}
	}
	return true
}

// SolveDigitCipher recovers the char->digit mapping from a table of encoded numbers, using the known LCG
// constants as cribs. Returns nil when the table does not pin enough of the alphabet to be trusted.
func SolveDigitCipher(tokens []string, exp byte) map[byte]byte {
	m := map[byte]byte{}
	used := map[byte]bool{}
	merge := func(tok, crib string) bool {
		trial := map[byte]byte{}
		for i := 0; i < len(tok); i++ {
			c, w := tok[i], crib[i]
			if prev, ok := m[c]; ok && prev != w {
				return false
			}
			if prev, ok := trial[c]; ok && prev != w {
				return false
			}
			// A digit must come from exactly one character, or the cipher would be ambiguous.
			if used[w] {
				if prev, ok := m[c]; !ok || prev != w {
					if _, inTrial := trial[c]; !inTrial {
						return false
					}
				}
			}
			trial[c] = w
		}
		for c, w := range trial {
			m[c] = w
			used[w] = true
		}
		return true
	}
	// Longest cribs first: they constrain the most characters, so a wrong pairing is rejected early.
	for _, crib := range []string{"4294967295", "8388607", "4282663", "65793", "65535"} {
		for _, tok := range tokens {
			d := digitsOf(tok, exp)
			if samePattern(d, crib) && merge(d, crib) {
				break
			}
		}
	}
	if len(m) < 8 {
		return nil // not enough of the alphabet pinned to trust the rest
	}
	// The cribs between them cover digits {0,2,3,4,5,6,7,8,9} but never 1, so one character is always left
	// unmapped and a quarter of the table fails to decode. Finish the alphabet by elimination: if exactly
	// one table character and exactly one digit remain, they must correspond.
	remainingChars := map[byte]bool{}
	for _, tok := range tokens {
		d := digitsOf(tok, exp)
		for i := 0; i < len(d); i++ {
			c := d[i]
			if _, ok := m[c]; !ok {
				remainingChars[c] = true
			}
		}
	}
	remainingDigits := []byte{}
	for d := byte('0'); d <= '9'; d++ {
		if !used[d] {
			remainingDigits = append(remainingDigits, d)
		}
	}
	if len(remainingChars) == 1 && len(remainingDigits) == 1 {
		for c := range remainingChars {
			m[c] = remainingDigits[0]
		}
	}
	return m
}

// DecodeNumToken decodes one encoded number, e.g. 'rhQHOrx' -> 4807943.
func DecodeNumToken(tok string, m map[byte]byte, exp byte) (int, bool) {
	d := digitsOf(tok, exp)
	if d == "" {
		return 0, false
	}
	out := make([]byte, 0, len(d))
	for i := 0; i < len(d); i++ {
		w, ok := m[d[i]]
		if !ok {
			return 0, false
		}
		out = append(out, w)
	}
	n, err := strconv.Atoi(string(out))
	if err != nil {
		return 0, false
	}
	return n, true
}

// DecodeNumTokenFloat decodes an encoded numeric token WITHOUT discarding a fractional part.
//
// DecodeNumToken truncates the token at the marker character and Atoi's what is left, which is correct for
// scientific notation but destroys decimals: the integrity checks' divisor 1.73 came back as 1, turning a
// real division into a no-op. That single truncation is what defeated every attempt to reconstruct the
// integrity accumulator statically (RE_STATE cont.106) — the arithmetic was right, the operand was not.
//
// Both readings of the marker are produced, since a table cannot be assumed to use one or the other:
// `decimal` treats it as a decimal point (1.73), `sci` as an exponent (1e73). The caller picks.
func DecodeNumTokenFloat(tok string, m map[byte]byte, exp byte) (decimal, sci float64, ok bool) {
	digits := func(s string) (string, bool) {
		out := make([]byte, 0, len(s))
		for i := 0; i < len(s); i++ {
			w, ok := m[s[i]]
			if !ok {
				return "", false
			}
			out = append(out, w)
		}
		return string(out), true
	}
	head := tok
	tail := ""
	if i := strings.IndexByte(tok, exp); i >= 0 {
		head, tail = tok[:i], tok[i+1:]
	}
	if head == "" {
		return 0, 0, false
	}
	hs, ok1 := digits(head)
	if !ok1 {
		return 0, 0, false
	}
	iv, err := strconv.ParseFloat(hs, 64)
	if err != nil {
		return 0, 0, false
	}
	if tail == "" {
		return iv, iv, true
	}
	ts, ok2 := digits(tail)
	if !ok2 {
		return 0, 0, false
	}
	dv, err := strconv.ParseFloat(hs+"."+ts, 64)
	if err != nil {
		return 0, 0, false
	}
	ev, err := strconv.ParseFloat(hs+"e"+ts, 64)
	if err != nil {
		ev = iv
	}
	return dv, ev, true
}

// ExtractNumberTableFloat is ExtractNumberTable preserving fractional values.
//
// It returns the decimal reading of every token, which is the one the integrity checks use. Entries that
// do not decode come back as NaN so a caller can tell "absent" from a legitimate zero.
func ExtractNumberTableFloat(src string) ([]float64, map[byte]byte, bool) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, nil, false
	}
	c := &numTableCollector{}
	c.V = c
	prog.VisitWith(c.V)
	bestRate := 0.0
	var bestVals []float64
	var bestMap map[byte]byte
	for _, tokens := range c.tables {
		for _, exp := range exponentCandidates(tokens) {
			m := SolveDigitCipher(tokens, exp)
			if m == nil {
				continue
			}
			vals := make([]float64, len(tokens))
			decoded := 0
			for i, tok := range tokens {
				if dec, _, ok := DecodeNumTokenFloat(tok, m, exp); ok {
					vals[i] = dec
					decoded++
				} else {
					vals[i] = math.NaN()
				}
			}
			if rate := float64(decoded) / float64(len(tokens)); rate > bestRate {
				bestRate, bestVals, bestMap = rate, vals, m
			}
		}
	}
	if bestRate >= 0.75 {
		return bestVals, bestMap, true
	}
	return nil, nil, false
}

// ExtractNumberTablesFloat returns EVERY decodable numeric table, fractional values preserved.
//
// A delivery carries several numeric tables sharing one alphabet, and the singular ExtractNumberTableFloat
// keeps only the best-scoring one. That is wrong for resolving an operand written `tb[56]`: the index is
// into a SPECIFIC table, and if that table is not the winner the lookup silently reads the wrong number or
// runs off the end — which looked like "the divisor is not a table entry" when the integrity checks'
// divisors were first traced (RE_STATE cont.113).
func ExtractNumberTablesFloat(src string) ([][]float64, map[byte]byte, bool) {
	tables, alphabet, ok := extractNamedNumberTablesFloat(src)
	var values [][]float64
	for _, table := range tables {
		values = append(values, table.values)
	}
	return values, alphabet, ok
}

type namedNumberTable struct {
	name   string
	values []float64
}

func extractNamedNumberTablesFloat(src string) ([]namedNumberTable, map[byte]byte, bool) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, nil, false
	}
	c := &numTableCollector{}
	c.V = c
	prog.VisitWith(c.V)

	var out []namedNumberTable
	var bestMap map[byte]byte
	for tableIndex, tokens := range c.tables {
		bestRate := 0.0
		var bestVals []float64
		for _, exp := range exponentCandidates(tokens) {
			m := SolveDigitCipher(tokens, exp)
			if m == nil {
				continue
			}
			vals := make([]float64, len(tokens))
			decoded := 0
			for i, tok := range tokens {
				if dec, _, ok := DecodeNumTokenFloat(tok, m, exp); ok {
					vals[i] = dec
					decoded++
				} else {
					vals[i] = math.NaN()
				}
			}
			if rate := float64(decoded) / float64(len(tokens)); rate > bestRate {
				bestRate, bestVals = rate, vals
				if bestMap == nil {
					bestMap = m
				}
			}
		}
		if bestRate >= 0.75 {
			out = append(out, namedNumberTable{c.names[tableIndex], bestVals})
		}
	}
	return out, bestMap, len(out) > 0
}

// numTableCollector finds array literals of short strings drawn from a small alphabet — the shape of the
// encoded number table. It is kept separate from the string-table collector because the two differ in
// what they look for: numbers are short, repetitive, and share a tiny character set.
type numTableCollector struct {
	ast.NoopVisitor
	tables [][]string
	names  []string
	owner  string
}

func (c *numTableCollector) VisitAssignExpression(n *ast.AssignExpression) {
	previous := c.owner
	c.owner = ""
	if id, ok := n.Left.Expr.(*ast.Identifier); ok && n.Operator.String() == "=" {
		c.owner = string(id.Name)
	}
	n.VisitChildrenWith(c.V)
	c.owner = previous
}

func (c *numTableCollector) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	previous := c.owner
	c.owner = ""
	if id, ok := n.Target.Target.(*ast.Identifier); ok {
		c.owner = string(id.Name)
	}
	n.VisitChildrenWith(c.V)
	c.owner = previous
}

func (c *numTableCollector) VisitFunctionLiteral(n *ast.FunctionLiteral) {
	previous := c.owner
	c.owner = ""
	n.VisitChildrenWith(c.V)
	c.owner = previous
}

func (c *numTableCollector) VisitArrayLiteral(n *ast.ArrayLiteral) {
	n.VisitChildrenWith(c.V)
	if len(n.Value) < 20 {
		return
	}
	out := make([]string, 0, len(n.Value))
	chars := map[byte]bool{}
	for i := range n.Value {
		s, ok := n.Value[i].Expr.(*ast.StringLiteral)
		if !ok || s.Value == "" || len(s.Value) > 24 {
			return
		}
		for j := 0; j < len(s.Value); j++ {
			chars[s.Value[j]] = true
		}
		out = append(out, s.Value)
	}
	// A digit cipher uses ~11 characters (ten digits plus the exponent marker).
	if len(chars) > 16 {
		return
	}
	c.tables = append(c.tables, out)
	c.names = append(c.names, c.owner)
}

// ExtractNumberTable finds the encoded numeric table and decodes it. Returns the decoded values indexed
// as the script indexes them.
func ExtractNumberTable(src string) ([]int, map[byte]byte, bool) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, nil, false
	}
	c := &numTableCollector{}
	c.V = c
	prog.VisitWith(c.V)
	bestRate := 0.0
	var bestVals []int
	var bestMap map[byte]byte
	for _, tokens := range c.tables {
		// The exponent marker differs per delivery, so try each character and keep whichever decodes most.
		for _, exp := range exponentCandidates(tokens) {
			m := SolveDigitCipher(tokens, exp)
			if m == nil {
				continue
			}
			vals := make([]int, len(tokens))
			decoded := 0
			for i, tok := range tokens {
				if v, ok := DecodeNumToken(tok, m, exp); ok {
					vals[i] = v
					decoded++
				} else {
					vals[i] = -1
				}
			}
			if rate := float64(decoded) / float64(len(tokens)); rate > bestRate {
				bestRate, bestVals, bestMap = rate, vals, m
			}
		}
	}
	// Require most of the table to decode; a partial solve means the wrong table or a bad alphabet.
	if bestRate >= 0.75 {
		return bestVals, bestMap, true
	}
	return nil, nil, false
}

// lcgPermForward / lcgPermReverse build the permutation the transpose LCG produces for a seed at a given
// width — the same construction as sensor/transpose.go, exposed here so hypotheses about other
// per-delivery permutations (din, dvc) can be tested against the script's own constants.
func lcgPermForward(seed, n int) []int { return lcgPerm(seed, n, false) }
func lcgPermReverse(seed, n int) []int { return lcgPerm(seed, n, true) }

func lcgPerm(seed, n int, reverse bool) []int {
	const (
		mul  = 65793
		add  = 4282663
		mask = 8388607
	)
	as, bs := make([]int, n), make([]int, n)
	em := seed
	adv := func(k int) int { return (k*mul + add) & mask }
	for k := 0; k < n; k++ {
		as[k] = ((em >> 8) & 65535) % n
		em = adv(em)
		bs[k] = ((em >> 8) & 65535) % n
		em = adv(em)
	}
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	if reverse {
		for k := n - 1; k >= 0; k-- {
			p[as[k]], p[bs[k]] = p[bs[k]], p[as[k]]
		}
	} else {
		for k := 0; k < n; k++ {
			p[as[k]], p[bs[k]] = p[bs[k]], p[as[k]]
		}
	}
	return p
}

// Selecting the transpose seed out of the decoded table.
//
// Decoding the table is only half the job: the seed has to be identified WITHOUT already knowing it, or
// the extractor is just confirming an answer it was handed. What separates it is that every other large
// constant in the table is *regular* — a duration in milliseconds, a power of two, a bit mask, a repdigit
// sentinel — because those are the numbers real code contains. The per-delivery seed is none of those; it
// is a random 20-to-24-bit value.
//
// Observed seeds (RE_STATE, live deliveries): 4807943, 5198923, 5865660, 6094933, 8551473, 8771719 —
// all irregular and all inside the band below.
const (
	// The lower bound was 1<<20 and that was WRONG. It was fitted to six historical seeds (4807943,
	// 5198923, 5865660, 6094933, 8551473, 8771719) which all happen to exceed 2^20, and a live delivery
	// then turned up with key=330220 — a third of the old bound. A selector tuned to the seeds you have
	// already seen rejects the next real one, which is the whole failure mode this bound has to avoid.
	//
	// 10000 is the floor because below it the table is genuinely crowded with ordinary constants that pass
	// the irregularity filter (5381 is djb2's multiplier, 4999 and 2016 are limits). The oracle table still
	// yields exactly one candidate at this bound, so widening cost no precision there.
	seedBandLo = 10000   // an observed live seed was 330220; the old 1<<20 bound would have rejected it
	seedBandHi = 1 << 24 // 16777216 — above this sit the 32-bit masks and multi-hour millisecond spans
)

// repdigit reports whether every digit of v is the same (8888888, 999999) — a sentinel, never a seed.
func repdigit(v int) bool {
	s := strconv.Itoa(v)
	for i := 1; i < len(s); i++ {
		if s[i] != s[0] {
			return false
		}
	}
	return len(s) > 1
}

// regularConstant reports whether v looks like a constant a programmer wrote rather than a random seed.
func regularConstant(v int) bool {
	if v%100 == 0 { // 3600000, 21600000: durations and round limits
		return true
	}
	if v&(v-1) == 0 { // exact power of two
		return true
	}
	if v&(v+1) == 0 { // 2^k - 1: 8388607, 65535, 4294967295 — bit masks
		return true
	}
	return repdigit(v)
}

// SelectTransposeSeed picks the delivery's transpose seed out of a decoded constant table.
//
// It returns every value that survives the filter alongside the chosen one. A caller that gets more than
// one candidate must NOT guess: a wrong seed makes akamai unable to inverse-transpose the grid, so the
// whole sensor is wasted. Report the ambiguity instead.
func SelectTransposeSeed(vals []int) (seed int, candidates []int, ok bool) {
	seen := map[int]bool{}
	for _, v := range vals {
		if v < seedBandLo || v >= seedBandHi || regularConstant(v) || seen[v] {
			continue
		}
		for _, crib := range lcgCribs {
			if strconv.Itoa(v) == crib {
				v = 0
				break
			}
		}
		if v == 0 {
			continue
		}
		seen[v] = true
		candidates = append(candidates, v)
	}
	if len(candidates) != 1 {
		return 0, candidates, false
	}
	return candidates[0], candidates, true
}

// ExtractNumberTables decodes EVERY numeric table a delivery carries, under the one alphabet they share.
//
// A delivery does not keep its constants in a single table. The oracle's seed sits in the big one; a second
// live delivery's sits in a 27-entry table that CANNOT be solved on its own — it holds too few of the LCG
// cribs to pin an alphabet, so SolveDigitCipher refuses it. Decoded with the alphabet recovered from the
// delivery's OTHER table it comes out 27/27, seed included.
//
// That is why cont.89 concluded static `key` recovery did not generalise: the constant was there all along,
// in a table the decoder had given up on. The alphabet is a property of the DELIVERY, not of a table.
//
// Returns one slice per table, positionally aligned with the tables as found, so index-based lookups
// (`sG[65]`) stay meaningful.
func ExtractNumberTables(src string) ([][]int, map[byte]byte, bool) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, nil, false
	}
	c := &numTableCollector{}
	c.V = c
	prog.VisitWith(c.V)
	if len(c.tables) == 0 {
		return nil, nil, false
	}

	// Recover the alphabet from whichever table carries enough cribs, keeping the best decode rate.
	bestRate := 0.0
	var alphabet map[byte]byte
	var exp byte
	for _, tokens := range c.tables {
		for _, e := range exponentCandidates(tokens) {
			m := SolveDigitCipher(tokens, e)
			if m == nil {
				continue
			}
			decoded := 0
			for _, tok := range tokens {
				if _, ok := DecodeNumToken(tok, m, e); ok {
					decoded++
				}
			}
			if rate := float64(decoded) / float64(len(tokens)); rate > bestRate {
				bestRate, alphabet, exp = rate, m, e
			}
		}
	}
	if alphabet == nil || bestRate < 0.75 {
		return nil, nil, false
	}

	out := make([][]int, len(c.tables))
	for i, tokens := range c.tables {
		vals := make([]int, len(tokens))
		for j, tok := range tokens {
			if v, ok := DecodeNumToken(tok, alphabet, exp); ok {
				vals[j] = v
			} else {
				vals[j] = -1
			}
		}
		out[i] = vals
	}
	return out, alphabet, true
}

// AllNumberConstants flattens every decoded table into one slice, for callers that search by VALUE rather
// than by index — SelectTransposeSeed above being the one that matters.
func AllNumberConstants(src string) ([]int, bool) {
	tables, _, ok := ExtractNumberTables(src)
	if !ok {
		return nil, false
	}
	var all []int
	for _, t := range tables {
		all = append(all, t...)
	}
	return all, true
}
