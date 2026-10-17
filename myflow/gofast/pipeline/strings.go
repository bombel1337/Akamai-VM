package pipeline

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// strings.go recovers a delivery script's obfuscated string table WITHOUT executing anything.
//
// The script keeps its strings in array literals and decodes them with a two-stage cipher (RE_STATE
// cont.50/51):
//
//	stage 1  seed = decode(table[q], table[bootIdx], off, backwards)   -- output is a KEY, i.e. noise
//	stage 2  key  = reverse(seed);  entry i -> out[j] = table[i][j] ^ key[(f+j) % len(key)],  f in [0,11)
//
// Both stages XOR; the script writes it as `~(a&b) & (a|b)` to avoid a literal `^`. The table index of
// the bootstrap key, which entry seeds it, and the offset are all per-delivery, so they are recovered by
// search rather than hardcoded — scoring candidates by how much of the table decodes to plausible
// JavaScript identifiers.
//
// This replaces spawning Node to run akamai's own decoder, which is both slow and self-defeating: the
// script detects the runtime and behaves differently (see sensor/localextract.go).

// StringTable is one recovered table: the raw entries plus, if cracked, the decoded strings.
type StringTable struct {
	Name    string
	Raw     []string
	Decoded []string // nil if not cracked
	Key     string   // the stage-2 key, when cracked
	Score   int      // how many entries decoded to identifier-like strings
}

// ExtractStringTables finds every `<name> = ["...", "...", ...]` array-of-strings in the script.
func ExtractStringTables(src string) ([]StringTable, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, err
	}
	c := &tableCollector{}
	c.V = c
	prog.VisitWith(c.V)
	return c.tables, nil
}

type tableCollector struct {
	ast.NoopVisitor
	tables []StringTable
}

func (c *tableCollector) add(name string, arr *ast.ArrayLiteral) {
	if arr == nil || len(arr.Value) < 5 {
		return
	}
	out := make([]string, 0, len(arr.Value))
	for i := range arr.Value {
		s, ok := arr.Value[i].Expr.(*ast.StringLiteral)
		if !ok {
			return // not a pure string table
		}
		out = append(out, s.Value)
	}
	c.tables = append(c.tables, StringTable{Name: name, Raw: out})
}

func (c *tableCollector) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	if n.Target != nil && n.Initializer != nil {
		if id, ok := n.Target.Target.(*ast.Identifier); ok {
			if arr, ok := n.Initializer.Expr.(*ast.ArrayLiteral); ok {
				c.add(id.Name, arr)
			}
			// `var J2 = function() { return [...]; }` — a function EXPRESSION holding a table. The Z1
			// family reads one of these, so missing the shape hides 2048 call sites' worth of strings.
			if fn, ok := n.Initializer.Expr.(*ast.FunctionLiteral); ok {
				c.tableFromFunctionBody(id.Name, fn.Body)
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

// VisitFunctionDeclaration catches the MEMOISED table pattern, which is how several families hold their
// strings:
//
//	function Gl() { var tx = ["…", …]; Gl = function() { return tx; }; return tx; }
//
// `Gp = r2()` is one of these, and it is the table the Ov/LK/Zp accessor families read — so without this
// the biggest families are invisible to the extractor.
// tableFromFunctionBody handles the two function-shaped table holders:
//
//	function r2()  { return ["…"]; }                                  direct return
//	function Gl()  { var tx = ["…"]; Gl = function(){return tx}; … }   memoised
//
// Both appear in the same script, alongside the plain `var X = [...]` form, and different accessor
// families use different ones — so all shapes have to be recognised or whole families stay invisible.
func (c *tableCollector) tableFromFunctionBody(name string, body *ast.BlockStatement) {
	if body == nil {
		return
	}
	for _, st := range body.List {
		if ret, ok := st.Stmt.(*ast.ReturnStatement); ok && ret.Argument != nil {
			if arr, ok := ret.Argument.Expr.(*ast.ArrayLiteral); ok {
				c.add(name, arr)
			}
		}
		if vd, ok := st.Stmt.(*ast.VariableDeclaration); ok {
			for i := range vd.List {
				if vd.List[i].Initializer == nil {
					continue
				}
				if arr, ok := vd.List[i].Initializer.Expr.(*ast.ArrayLiteral); ok {
					c.add(name, arr)
				}
			}
		}
	}
}

func (c *tableCollector) VisitFunctionDeclaration(n *ast.FunctionDeclaration) {
	if n.Function != nil && n.Function.Name != nil && n.Function.Body != nil {
		for _, st := range n.Function.Body.List {
			// Shape 2: `function r2() { return ["…", …]; }` — a direct return, no memo var. `Gp = r2()` is one
			// of these and it is the table the two-argument accessor family reads.
			if ret, ok := st.Stmt.(*ast.ReturnStatement); ok && ret.Argument != nil {
				if arr, ok := ret.Argument.Expr.(*ast.ArrayLiteral); ok {
					c.add(n.Function.Name.Name, arr)
				}
			}
			vd, ok := st.Stmt.(*ast.VariableDeclaration)
			if !ok {
				continue
			}
			for i := range vd.List {
				if vd.List[i].Initializer == nil {
					continue
				}
				if arr, ok := vd.List[i].Initializer.Expr.(*ast.ArrayLiteral); ok {
					c.add(n.Function.Name.Name, arr)
				}
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

func (c *tableCollector) VisitAssignExpression(n *ast.AssignExpression) {
	if n.Left != nil && n.Right != nil {
		if id, ok := n.Left.Expr.(*ast.Identifier); ok {
			if arr, ok := n.Right.Expr.(*ast.ArrayLiteral); ok {
				c.add(id.Name, arr)
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

// xorStr is the cipher both stages use. The script spells XOR as `~(a&b) & (a|b)` to keep the operator
// out of the source; it is the same function.
func xorStr(data, key string, off int, backwards bool) string {
	if len(key) == 0 {
		return ""
	}
	d, k := []rune(data), []rune(key)
	var b strings.Builder
	at := func(i int) rune {
		idx := ((i+off)%len(k) + len(k)) % len(k)
		return d[i] ^ k[idx]
	}
	if backwards {
		for i := len(d) - 1; i >= 0; i-- {
			b.WriteRune(at(i))
		}
	} else {
		for i := 0; i < len(d); i++ {
			b.WriteRune(at(i))
		}
	}
	return b.String()
}

func reverseStr(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

// identLike reports whether a decoded string looks like a JavaScript identifier — the signal used to
// score candidate keys. Deliberately strict: a weak test lets noise win the scoring.
func identLike(s string) bool {
	if len(s) < 4 || len(s) > 40 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '$':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// offsetSpan bounds the per-entry start offset the search tries. Families differ: the cN/UE decoder uses
// `% 11`, the Gp family uses `% 25` (BT case 56 / vh case 4). Covering the largest observed modulus costs
// only a linear factor and removes a per-family constant that would otherwise have to be discovered.
const offsetSpan = 25

// scoreKey counts how many entries decode to identifier-like strings under a candidate key, trying each
// per-entry start offset in [0,11) as the script does.
// crackSampleSize is how many entries the pre-filter scores. sampleFloorNum/Den set the share of that
// sample a candidate must decode to earn a full score: 1/8 is far below what a correct key achieves
// (the oracle's keys decode over half the table) and far above what a wrong one reaches.
const (
	crackSampleSize = 16
	sampleFloorNum  = 1
	sampleFloorDen  = 8
)

func scoreKey(entries []string, key string) int {
	if len(key) == 0 {
		return 0
	}
	n := 0
	for _, s := range entries {
		if len(s) < 4 || len(s) > 30 {
			continue
		}
		for f := 0; f < offsetSpan; f++ {
			if identLike(xorStr(s, key, f, false)) {
				n++
				break
			}
		}
	}
	return n
}

// TableIndexHints returns the literal indices the script uses to index `name` directly, e.g. the 148 in
// `pEd = cN[148]`. After step 03 + step 04 those are plain numbers in the source, and one of them is the
// bootstrap key — which turns an O(n^2) search over key candidates into a handful.
func TableIndexHints(src, name string) []int {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil
	}
	c := &indexCollector{table: name, seen: map[int]bool{}}
	c.V = c
	prog.VisitWith(c.V)
	return c.out
}

type indexCollector struct {
	ast.NoopVisitor
	table string
	seen  map[int]bool
	out   []int
}

func (c *indexCollector) VisitMemberExpression(n *ast.MemberExpression) {
	if n.Object != nil && n.Property != nil {
		if id, ok := n.Object.Expr.(*ast.Identifier); ok && id.Name == c.table {
			if cp, ok := n.Property.Prop.(*ast.ComputedProperty); ok && cp.Expr != nil {
				if num, ok := cp.Expr.Expr.(*ast.NumberLiteral); ok {
					v := int(toFloat(num.Value))
					if v >= 0 && !c.seen[v] {
						c.seen[v] = true
						c.out = append(c.out, v)
					}
				}
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

// crackMemo shares one crack per table between the extraction stages. section0, the VM program read and
// the ajr method decode (ajrformat.go) all crack the same tables of the same delivery, several of them
// concurrently; cracking is the expensive step (seconds on a large table), and it is a pure function of
// the entries and hints, so a concurrent second caller waits for the first instead of repeating it.
var (
	crackMemoMu sync.Mutex
	crackMemo   = map[string]*crackEntry{}
)

type crackEntry struct {
	once  sync.Once
	key   string
	score int
	ok    bool
}

// crackMemoMax bounds the memo: each delivery adds a handful of tables, and a long-running server sees a
// new delivery every few sessions.
const crackMemoMax = 512

// CrackTable recovers a table's stage-2 key. bootCandidates narrows which entries are tried as the
// bootstrap key (from TableIndexHints); empty means try them all, which is far slower.
func CrackTable(entries []string, bootCandidates []int) (key string, score int, ok bool) {
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e))
		h.Write([]byte{0})
	}
	memoKey := fmt.Sprintf("%x|%v", h.Sum(nil), bootCandidates)
	crackMemoMu.Lock()
	if len(crackMemo) >= crackMemoMax {
		crackMemo = map[string]*crackEntry{}
	}
	e, found := crackMemo[memoKey]
	if !found {
		e = &crackEntry{}
		crackMemo[memoKey] = e
	}
	crackMemoMu.Unlock()
	e.once.Do(func() { e.key, e.score, e.ok = crackTableUncached(entries, bootCandidates) })
	return e.key, e.score, e.ok
}

func crackTableUncached(entries []string, bootCandidates []int) (key string, score int, ok bool) {
	// Hints are REQUIRED. Without them every entry has to be tried as the bootstrap key, which is
	// O(entries^2 x keyLen x offsets) — minutes per table, and useless on a request path. The hint is
	// always available in practice: the key index appears literally as `<keyholder> = <table>[N]`
	// (cN[148], Gp[10], Qb[178]), which TableIndexHints picks up after step03+step04 fold it to a number.
	if len(bootCandidates) == 0 {
		return "", 0, false
	}

	// A SAMPLE of the table, drawn evenly so it is not biased toward one region, and only from entries
	// scoreKey would actually count. It backs the cheap pre-filter below.
	var sample []string
	if step := len(entries)/crackSampleSize + 1; step > 0 {
		for j := 0; j < len(entries) && len(sample) < crackSampleSize; j += step {
			if e := entries[j]; len(e) >= 4 && len(e) <= 30 {
				sample = append(sample, e)
			}
		}
	}
	if len(sample) < 4 {
		sample = entries // too small to sample; the full score is cheap anyway
	}

	// Pre-convert once: scoring re-walks these tens of thousands of times.
	fullRT, sampleRT := newRuneTable(entries), newRuneTable(sample)
	scoreBuf := make([]rune, 64)

	best, bestScore := "", 0
	for _, boot := range bootCandidates {
		if boot >= len(entries) {
			continue
		}
		bk := entries[boot]
		if len(bk) < 3 || len(bk) > 40 {
			continue
		}

		// SEQUENTIAL, deliberately. Splitting the q loop across runtime.NumCPU() workers was tried and
		// measured SLOWER — 15s -> 31s on delivery 2 — and moving the running best into goroutine-locals
		// (in case it was false sharing) did not recover it. The hot path is xorStr, which allocates a
		// fresh string per entry-and-offset, so more workers mostly buy more GC. The real win here would
		// be removing those allocations, not adding threads.
		for q := 0; q < len(entries); q++ {
			if q == boot || len(entries[q]) < 3 {
				continue
			}
			for off := 0; off < len(bk); off++ {
				for _, back := range []bool{true, false} {
					seed := xorStr(entries[q], bk, off, back)
					if len(seed) < 2 {
						continue
					}
					k := reverseStr(seed)
					// TWO-PHASE SCORING. A full score decodes every entry at every offset; with ~20k
					// candidates that dominates the runtime (55s on delivery 2's 333-entry table). The
					// right key decodes a large share of the table, so it also decodes a small SAMPLE of
					// it — this rejects almost every candidate for a fraction of the work, and wrong keys
					// score near zero on the sample. Measured 55s -> 15s.
					kr := []rune(k)
					if scoreRunes(sampleRT, kr, scoreBuf)*sampleFloorDen < len(sample)*sampleFloorNum {
						continue
					}
					if s := scoreRunes(fullRT, kr, scoreBuf); s > bestScore {
						bestScore, best = s, k
					}
				}
			}
		}
	}
	// A real key decodes a large fraction of the table; chance hits are a handful. Require an absolute
	// floor so noise cannot win.
	return best, bestScore, bestScore >= 20
}

// DecodeTable decodes every entry under a recovered key, choosing per entry the start offset that yields
// the most printable result — which is what the script's own per-call offset amounts to.
func DecodeTable(entries []string, key string) []string {
	out := make([]string, len(entries))
	for i, s := range entries {
		bestScore := -1.0
		best := ""
		for f := 0; f < 11; f++ {
			d := xorStr(s, key, f, false)
			if sc := printableRatio(d); sc > bestScore {
				bestScore, best = sc, d
			}
		}
		out[i] = best
	}
	return out
}

func printableRatio(s string) float64 {
	if s == "" {
		return -1
	}
	good := 0
	for _, r := range s {
		if r >= 32 && r <= 126 {
			good++
		}
	}
	return float64(good) / float64(len([]rune(s)))
}

// section0Re matches a section0 token: 44 base64 characters ending in '='. That shape is distinctive
// enough to pick it out of a decoded string table without knowing its index, which varies per delivery.
var section0Re = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=$`)

// section0Len is how many characters a section0 token has. It is the cheap pre-filter for the offset scan:
// XOR preserves length, so nothing of another length can possibly decode to one.
const section0Len = 44

// ExtractSection0Static recovers a delivery's section0 from the script BYTES — no Node, no execution.
//
// This replaces sensor.ExtractSection0, which spawned Node to run akamai's own decoder. Besides being
// slow, that hands the script a runtime to detect: akrun's own notes record akamai reading Node's
// navigator and behaving differently (sensor/localextract.go). Reading the table instead avoids the
// question entirely.
//
// Verified against sensor/debug.json, whose known scriptData.ver comes out byte-exact.
func ExtractSection0Static(src string) (string, bool) {
	// Deobfuscate first: folding `cN[Ep]` to `cN[148]` is what makes the bootstrap index readable, and
	// that is what keeps the crack fast instead of an O(n^2) search.
	s1, err := InlineOperators(src)
	if err != nil {
		return "", false
	}
	deob, err := FoldConstants(s1)
	if err != nil {
		return "", false
	}
	tables, err := ExtractStringTables(deob)
	if err != nil {
		return "", false
	}
	for _, tab := range tables {
		// Skip tables that CANNOT hold section0 before paying to crack them.
		//
		// Cracking is the expensive step — it searches bootstrap x offset x direction and scores each
		// candidate key across the whole table — and a delivery can carry seventeen tables, most of them
		// five to seven entries of nothing relevant. XOR preserves length, so a table without a
		// 44-character entry cannot possibly contain section0 and never needs decoding at all.
		hasCandidate := false
		for _, raw := range tab.Raw {
			if len(raw) == section0Len {
				hasCandidate = true
				break
			}
		}
		if !hasCandidate {
			continue
		}
		// Aliased hints, not bare ones: a delivery often indexes its table only through an alias, and the
		// bare scan then returns nothing and the table never cracks.
		hints := TableIndexHintsAliased(deob, tab.Name)
		if len(hints) == 0 {
			continue // without a hint the search is too slow to sit on a request path
		}
		key, _, ok := CrackTable(tab.Raw, hints)
		if !ok {
			continue
		}
		// Try EVERY offset rather than trusting DecodeTable's choice.
		//
		// DecodeTable picks each entry's start offset by PRINTABILITY, which is the wrong signal for
		// base64: section0 decoded at the wrong offset looks like binary noise and is skipped, so a table
		// holding it perfectly well yields nothing. That is the same fault that hid the VM programs on a
		// second delivery until FindVMPrograms started scanning all offsets (RE_STATE cont.85), and it is
		// why `ver` looked delivery-specific when it is not.
		for _, raw := range tab.Raw {
			// XOR preserves length, so only an entry of exactly section0's length can decode to one.
			// Without this the all-offset scan walks every entry of every table at every offset and takes
			// 96 seconds on a large delivery — far past what a request path can spend. With it, the scan
			// touches a handful of entries.
			if len(raw) != section0Len {
				continue
			}
			for f := 0; f < len(key); f++ {
				if d := xorStr(raw, key, f, false); section0Re.MatchString(d) {
					return d, true
				}
			}
		}
	}
	return "", false
}

// TableAliases maps a variable to the table-holding function it was assigned from, e.g. `Qb = J2()` and
// `Gp = r2()`.
//
// This matters because the script NEVER indexes the holder directly — it indexes the alias. So the
// bootstrap key index appears as `cV.ms = Qb[178]`, not `J2[178]`, and looking only for the holder's own
// name finds no hints at all and the family cannot be cracked.
func TableAliases(prog *ast.Program) map[string]string {
	c := &aliasCollector2{out: map[string]string{}}
	c.V = c
	prog.VisitWith(c.V)
	return c.out
}

type aliasCollector2 struct {
	ast.NoopVisitor
	out map[string]string
}

func (c *aliasCollector2) note(lhs string, init *ast.Expression) {
	if init == nil {
		return
	}
	call, ok := init.Expr.(*ast.CallExpression)
	if !ok || call.Callee == nil || len(call.ArgumentList) != 0 {
		return
	}
	if id, ok := call.Callee.Expr.(*ast.Identifier); ok {
		c.out[lhs] = id.Name
	}
}

func (c *aliasCollector2) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	if n.Target != nil {
		if id, ok := n.Target.Target.(*ast.Identifier); ok {
			c.note(id.Name, n.Initializer)
		}
	}
	n.VisitChildrenWith(c.V)
}

func (c *aliasCollector2) VisitAssignExpression(n *ast.AssignExpression) {
	if n.Left != nil {
		if id, ok := n.Left.Expr.(*ast.Identifier); ok {
			c.note(id.Name, n.Right)
		}
	}
	n.VisitChildrenWith(c.V)
}

// TableIndexHintsAliased is TableIndexHints plus the alias resolution above: it returns the literal
// indices used on the table under ANY of its names.
func TableIndexHintsAliased(src, tableName string) []int {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil
	}
	names := map[string]bool{tableName: true}
	for alias, holder := range TableAliases(prog) {
		if holder == tableName {
			names[alias] = true
		}
	}
	seen := map[int]bool{}
	var out []int
	for name := range names {
		for _, v := range TableIndexHints(src, name) {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// knownVocabulary is the disambiguator for SHORT decodes.
//
// The per-entry alignment is chosen by scoring, and for a two- or three-character entry no readability
// score can pick the right one — `":"` decoded as `"s153"` and 19 of the 23 din field names were decoded
// at the wrong offset even though the correct alignment was available (RE_STATE cont.65).
//
// These strings are not guesses: the grid field names come from the canonical grid gofast already emits
// (sensor/scriptdata.go's dinBaseOrder and the login canonical), and the JS/DOM names are what any
// browser-fingerprinting script must call. Matching one is strong evidence the alignment is right.
var knownVocabulary = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range []string{
		// din block field names
		"ua", "xag", "nps", "nal", "nap", "npl", "pha", "wdr", "dau", "hz1", "tsd", "asw",
		"ash", "swi", "she", "wiw", "wih", "wow", "adp", "ucs", "ran", "hal", "ibr",
		// other grid keys
		"mst", "din", "dvc", "fpt", "fpc", "ajr", "ajt", "kev", "mev", "dme", "doe", "ffs", "inf",
		"sts", "tid", "ver", "sww", "dsi", "wsl", "fwd", "per", "sde", "pur", "eem",
		// separators and primitives that short entries collapse to
		":", ";", ",", "|", "+", "-", "=", "0", "1",
		"object", "function", "undefined", "string", "number", "boolean", "symbol",
		// JS / DOM surface a fingerprinting script must touch
		"length", "split", "join", "push", "pop", "call", "apply", "slice", "indexOf", "charCodeAt",
		"fromCharCode", "toString", "replace", "concat", "parseInt", "parseFloat", "isNaN", "Math",
		"document", "window", "navigator", "userAgent", "platform", "language", "languages", "screen",
		"cookie", "location", "href", "hostname", "JSON", "stringify", "parse", "Date", "getTime",
		"setTimeout", "addEventListener", "createElement", "appendChild", "prototype", "constructor",
	} {
		m[s] = true
	}
	return m
}()

// --- allocation-free scoring -------------------------------------------------------------------------
//
// Cracking scores ~20k candidate keys, and scoreKey walks every entry at every offset. Written against
// strings, each of those inner steps converts the entry to []rune, converts the key to []rune, and builds
// a fresh output string — millions of allocations, and the reason cracking dominated static extraction
// (55s on one delivery's 333-entry table, RE_STATE cont.91).
//
// Nothing about the cipher requires strings. Pre-converting the table ONCE and XORing into a reusable
// buffer removes the allocations without changing the arithmetic. Runes, not bytes: the cipher XORs
// character codes, and the tables contain characters above 127.

// runeTable pre-converts a table for repeated scoring.
type runeTable struct {
	entries [][]rune
	scored  []bool // whether the entry is in scoreKey's length window, computed once
}

func newRuneTable(entries []string) *runeTable {
	rt := &runeTable{entries: make([][]rune, len(entries)), scored: make([]bool, len(entries))}
	for i, s := range entries {
		rt.entries[i] = []rune(s)
		rt.scored[i] = len(s) >= 4 && len(s) <= 30
	}
	return rt
}

// identLikeRunes is identLike without materialising a string.
func identLikeRunes(r []rune) bool {
	if len(r) < 4 || len(r) > 40 {
		return false
	}
	for i, c := range r {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == '$':
		case c >= '0' && c <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// scoreRunes is scoreKey over a pre-converted table, reusing buf for every decode.
func scoreRunes(rt *runeTable, key []rune, buf []rune) int {
	if len(key) == 0 {
		return 0
	}
	n := 0
	for i, d := range rt.entries {
		if !rt.scored[i] {
			continue
		}
		if cap(buf) < len(d) {
			buf = make([]rune, len(d))
		}
		out := buf[:len(d)]
		for f := 0; f < offsetSpan; f++ {
			for j := range d {
				idx := (j + f) % len(key)
				out[j] = d[j] ^ key[idx]
			}
			if identLikeRunes(out) {
				n++
				break
			}
		}
	}
	return n
}
