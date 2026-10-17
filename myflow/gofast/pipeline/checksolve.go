package pipeline

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// checksolve.go is the shared front half of din and dvc recovery.
//
// Both constants fall out of the SAME twelve integrity checks (RE_STATE cont.128): the checks'
// ARITHMETIC trace is Z6d, which selects din; their LETTER trace is dvc. So everything up to "here are
// the checks, resolved, split into the inline ones and the nested ones" is one computation, done once.
//
// This code was developed and verified in pipeline/*_test.go against seven captures across four
// deliveries (cont.122-132). It is promoted here unchanged in behaviour so the sensor package can call
// it; the research tests now delegate to these functions, which keeps them as parity checks rather than
// as a second copy that can drift.
//
// COST: the four deobfuscation passes over a ~550 KB delivery take ~6s. SolveChecks runs them ONCE and
// reuses the result for both the check extraction and the VM programs — the test helpers ran them twice
// per prediction. Callers should still cache the result per delivery (sensor.ImportScriptData).

// step applies one accumulator mutation the way JavaScript would.
type step struct {
	op  byte    // '+', '-', '*', '/'
	v   float64 // operand
	tag string
}

func (s step) apply(acc float64) float64 {
	switch s.op {
	case '+':
		return acc + s.v
	case '-':
		return acc - s.v
	case '*':
		return acc * s.v
	case '/':
		if s.v == 0 {
			return math.NaN()
		}
		// Math.CEIL, not round. Confirmed against two measured transitions in the 592574 delivery with
		// the divisors resolved (RE_STATE cont.114):
		//   333 / 1.73 = 192.4855 -> ceil 193 (round gives 192)   [measured 193]
		//   193 / 1.67 = 115.569  -> ceil 116 (round gives 116)   [measured 116]
		// The first transition is the discriminating one, and round is wrong there.
		//
		// Re-checked 2026-09-22 when two deliveries refused with "no ordering lands": floor and round land
		// on neither of them, and on a delivery that resolves only ceil lands. Rounding is not what they
		// are missing.
		return math.Ceil(acc / s.v)
	}
	return acc
}

// permutations returns every ordering of in.
func permutations(in []int) [][]int {
	if len(in) <= 1 {
		return [][]int{append([]int{}, in...)}
	}
	var out [][]int
	for i := range in {
		rest := make([]int, 0, len(in)-1)
		rest = append(rest, in[:i]...)
		rest = append(rest, in[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]int{in[i]}, p...))
		}
	}
	return out
}

var (
	// ErrNoAccumulator means the integrity accumulator was not found by shape.
	ErrNoAccumulator = errors.New("pipeline: no accumulator in the deobfuscated source")
	// ErrNoAccumulatorDecl means the accumulator was found but its initialising declaration was not.
	ErrNoAccumulatorDecl = errors.New("pipeline: no accumulator declaration")
	// ErrUnusableChecks means the check set cannot support a solve (no nested checks, or too many to
	// enumerate). Refuse rather than guess: a wrong din or dvc is structurally fatal.
	ErrUnusableChecks = errors.New("pipeline: unusable check set")
	// ErrNoMatch means no ordering of the checks lands the accumulator on an Aq-region value.
	ErrNoMatch = errors.New("pipeline: no ordering lands on an Aq-region value")
	// ErrNoAqTable means the delivery's Aq key table — the set of legal end states that verifies a solve —
	// was not found in any of its VM programs. That is a PARSING failure, not an arithmetic one, and it is
	// worth its own error: with no keys to land on, every ordering fails for a reason that has nothing to
	// do with the checks. Seen on a delivery whose din candidate tables parse fine (5 x 23) while its Aq
	// region reads empty under every opcode.
	ErrNoAqTable = errors.New("pipeline: no Aq key table found in any VM program")

	// ErrInitNotReadable refuses a delivery whose accumulator initialiser is COMPUTED rather than stated.
	//
	// Measured across the 41-capture corpus, split by whether the init could be read from the script:
	//
	//	init read literally:  20 resolved correctly, 8 refused, 0 wrong
	//	init derived:          0 resolved correctly, 11 refused, 1 WRONG
	//
	// Not one delivery with a derived init has ever resolved correctly, and the single one that resolved
	// at all produced a confidently WRONG din: its accumulator landed on a real Aq key that was not its
	// own (computed 2.835357804e9 = Aq[1], truth 6.9945825e7 = Aq[2]), so the Aq landing "verified" a
	// wrong answer. DeriveInits offered exactly one candidate there, so an ambiguity rule cannot catch it.
	//
	// A wrong din permutes the grid so akamai cannot invert it — the session is burned silently. Refusing
	// costs zero working deliveries and restores the invariant corpus_test exists to hold: extraction may
	// refuse, but must never be confidently wrong.
	ErrInitNotReadable = errors.New("pipeline: accumulator initialiser is computed, not stated — " +
		"a derived init has never produced a verified din, so the result cannot be trusted")
)

// maxNestedChecks caps the nested-ordering enumeration at 8! — beyond that the delivery does not have
// the shape this solve was measured on and the answer would be a guess.
const maxNestedChecks = 8

// deobfuscateSource runs the four static passes that make the delivery readable.
func deobfuscateSource(raw string) (string, error) {
	out, err := Beautify(raw)
	if err != nil {
		return "", err
	}
	if out, err = DecodeHex(out); err != nil {
		return "", err
	}
	if out, err = InlineOperators(out); err != nil {
		return "", err
	}
	if out, err = FoldConstants(out); err != nil {
		return "", err
	}
	return out, nil
}

// Deobfuscate runs the static passes and returns the readable source together with the integrity
// accumulator's identifier, found by shape (ExtractIntegrityOps).
func Deobfuscate(raw string) (src, acc string, err error) {
	out, err := deobfuscateSource(raw)
	if err != nil {
		return "", "", err
	}
	a, ok := ExtractIntegrityOps(out)
	if !ok {
		return out, "", ErrNoAccumulator
	}
	return out, a.Name, nil
}

// DeobfuscatedPrograms recovers every VM program carried by ALREADY-deobfuscated source, cracking each
// string table so the bytecode can be read out of it.
func DeobfuscatedPrograms(src string) ([][]byte, error) {
	tables, err := ExtractStringTables(src)
	if err != nil {
		return nil, err
	}

	// Cracking is by far the most expensive step in a cold extraction — 1.4-4.1s of a 2-7s total,
	// measured per stage in sensor.TestExtractStaticStageTiming — and a delivery carries up to seventeen
	// tables, each cracked independently of the others. So they are cracked CONCURRENTLY.
	//
	// Results land in a slice indexed by table position, never in a shared map, so the outcome cannot
	// depend on which goroutine finishes first: the map below is then filled in table order, exactly as
	// the sequential version filled it. CrackTable and TableIndexHintsAliased both read only their
	// arguments, so there is nothing else to synchronise.
	type crack struct {
		key string
		ok  bool
	}
	cracked := make([]crack, len(tables))
	var wg sync.WaitGroup
	for i := range tables {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tab := tables[i]
			if k, _, ok := CrackTable(tab.Raw, TableIndexHintsAliased(src, tab.Name)); ok {
				cracked[i] = crack{k, true}
			}
		}(i)
	}
	wg.Wait()

	keys := map[string]string{}
	for i, tab := range tables {
		if cracked[i].ok {
			keys[tab.Name] = cracked[i].key
		}
	}
	return FindVMPrograms(tables, func(t StringTable) (string, bool) {
		k, ok := keys[t.Name]
		return k, ok
	}), nil
}

// VMProgramsFromScript deobfuscates a RAW delivery and recovers its VM programs.
func VMProgramsFromScript(raw string) ([][]byte, error) {
	src, err := deobfuscateSource(raw)
	if err != nil {
		return nil, err
	}
	return DeobfuscatedPrograms(src)
}

// SolvedCheck is one integrity check with its operand resolved to concrete candidates.
type SolvedCheck struct {
	Op   byte      // '+', '-', '*', '/'
	Arms []float64 // candidate operands; more than one only for a division whose divisor is a call result
	Pos  int       // source offset of the check's try-statement
}

// CheckSolve is a delivery's resolved check set plus the material both predictions need.
//
// The INLINE/NESTED split is by source position relative to the accumulator's declaration (cont.106).
// Inline checks run in source order; the nested ones run in a fixed permutation of theirs that the
// source does not express (cont.100/131), which is why Nested is enumerated rather than trusted.
type CheckSolve struct {
	Src      string
	Acc      string
	Init     float64
	Inline   []SolvedCheck
	Nested   []SolvedCheck
	Tables   [][]float64
	Programs [][]byte
	// InitAssumed records that the delivery computes its accumulator's initialiser rather than stating it,
	// so Init is the measured default rather than a value read from this script. The Aq landing still has
	// to verify it, so this never weakens an answer — it marks one worth knowing about.
	InitAssumed bool
	// InitLiteralAbsent means the SCRIPT carried no initialiser literal, as opposed to InitAssumed which a
	// caller may set to exercise the derivation against a known answer. See ErrInitNotReadable.
	InitLiteralAbsent bool
	// aqCorroborated makes ProgramTables read ambiguous Aq entries with the corroborated alignment rule
	// (aqalign.go). Set only on a probe copy after the shipped table landed nowhere, so it can never change
	// a delivery that resolves today.
	aqCorroborated bool
	// forwardAq reads the Aq table with the forward parser (aqforward.go) instead of the backward scan.
	forwardAq bool
}

// ProgramTables is one VM program's Aq keys (in push order) and Ht candidates (in VM order).
type ProgramTables struct {
	Aq    []float64
	Cands [][]int
}

// findAccumulatorInit locates the integrity accumulator's initialising assignment and returns its value
// and source offset.
//
// The offset is load-bearing, not incidental: the INLINE/NESTED split is "does this check sit after the
// declaration", so a wrong offset silently mis-classifies checks and the solve fails in a way that looks
// like bad arithmetic.
//
// Matched by text rather than by AST because the source here is the GENERATOR's output, so its formatting
// is regular — but not as regular as the first version assumed. It required `ACC = <digits>;` and a live
// delivery had something else, which surfaced as a bare "no accumulator declaration" 17 seconds into a
// request. Three forms are accepted now, in order of confidence:
//
//	ACC = 1;      a statement of its own
//	ACC = 1,      one declarator among several (`var ACC = 1, other = 2;`)
//	ACC = 1       any other terminator, including a newline under ASI
//
// A negative or fractional init is accepted too. Nothing here guesses: if no assignment of a numeric
// literal to that name exists, it reports where the name DOES appear, so the next failure names its own
// cause instead of costing another round trip.
func findAccumulatorInit(src, acc string) (init float64, off int, assumed bool, err error) {
	name := regexp.QuoteMeta(acc)

	// The DECLARATION is what fixes the split point, and it does so whether or not its initialiser is a
	// literal. A live delivery declares `var BJM = WH[…decoder lookup…]`: no number to read, but the
	// position is still exactly right — it splits that delivery's checks 5 nested / 6 inline, the shape
	// cont.132 measured. The first version of this function returned an error here and threw the offset
	// away with it.
	declOff := -1
	if m := regexp.MustCompile(`var\s+` + name + `\s*=`).FindStringIndex(src); m != nil {
		declOff = m[0]
	}

	// A numeric initialiser, preferring one at the declaration itself over an assignment elsewhere (the
	// same name can be a local in an unrelated function — the flat deobfuscated source does not separate
	// scopes, and that shadowing has cost this project sessions before).
	for _, pat := range []string{
		`var\s+` + name + `\s*=\s*(-?\d+(?:\.\d+)?)\s*[;,]`,
		`\b` + name + `\s*=\s*(-?\d+(?:\.\d+)?)\s*[;,]`,
		`\b` + name + `\s*=\s*(-?\d+(?:\.\d+)?)\b`,
	} {
		if m := regexp.MustCompile(pat).FindStringSubmatchIndex(src); m != nil {
			if v, perr := strconv.ParseFloat(src[m[2]:m[3]], 64); perr == nil {
				o := m[0]
				if declOff >= 0 {
					o = declOff
				}
				return v, o, false, nil
			}
		}
	}

	// Declared, but the initialiser is computed. Fall back to the value every delivery that DOES declare
	// one literally uses (cont.122-125), and let the solve verify it: the accumulator's final value has to
	// land on one of the delivery's Aq keys, so a wrong init lands nowhere and the caller is refused. This
	// assumption cannot produce a wrong din or dvc, only a missing one.
	if declOff >= 0 {
		return defaultAccInit, declOff, true, nil
	}

	return 0, 0, false, fmt.Errorf("%w: %q is neither declared with `var` nor assigned a numeric literal; %s",
		ErrNoAccumulatorDecl, acc, describeOccurrences(src, acc, 3))
}

// minChecksForTableInit gates the table-read init on the check shape it has been verified on.
//
// Measured 2026-09-16: live delivery u8lZT1bL… (`var rwI = Xr[1]`, 11 checks) resolves to exactly the din
// the wred sandbox solved in a real browser. captures/vendor_f3_dump (`var GIM = B2[1]`, 10 checks)
// lands confidently on the WRONG Aq key with the same init; that is the ten-check class whose check SET
// is incomplete (RE_STATE cont.39), not an init problem. So the ten- and nine-check shapes stay refused.
const minChecksForTableInit = 11

// countRealChecks counts checks the solve uses (it skips the nested try/if artifact the same way).
func countRealChecks(checks []IntegrityCheck) int {
	n := 0
	for _, c := range checks {
		if c.ElseArm != nil || c.CatchArm != nil {
			n++
		}
	}
	return n
}

// tableInit reads an accumulator declared as `var ACC = Tbl[N];` from the decoded number table Tbl.
// Every table carrying that name must agree on the entry, as for check operands.
func tableInit(src, acc string, tables []namedNumberTable) (float64, bool) {
	m := regexp.MustCompile(`var\s+` + regexp.QuoteMeta(acc) + `\s*=\s*([A-Za-z_$][\w$]*)\[(\d+)\]\s*;`).FindStringSubmatch(src)
	if m == nil {
		return 0, false
	}
	idx, _ := strconv.Atoi(m[2])
	var value float64
	have := false
	for _, table := range tables {
		if table.name != m[1] || idx >= len(table.values) || math.IsNaN(table.values[idx]) {
			continue
		}
		if have && value != table.values[idx] {
			return 0, false
		}
		value, have = table.values[idx], true
	}
	return value, have
}

// defaultAccInit is the accumulator's starting value on every delivery that states it literally
// (RE_STATE cont.122-125). Used only when a delivery computes its initialiser, and always verified
// downstream by the Aq landing.
const defaultAccInit = 1

// describeOccurrences renders up to n snippets around a name, for an error that has to explain itself
// without the script in hand.
func describeOccurrences(src, name string, n int) string {
	re, err := regexp.Compile(`\b` + regexp.QuoteMeta(name) + `\s*=[^=]`)
	if err != nil {
		return "could not scan for it"
	}
	locs := re.FindAllStringIndex(src, n)
	if len(locs) == 0 {
		return "it is never assigned anywhere in the deobfuscated source"
	}
	var out []string
	for _, l := range locs {
		lo, hi := l[0], l[1]+24
		if hi > len(src) {
			hi = len(src)
		}
		out = append(out, strconv.Quote(strings.TrimSpace(src[lo:hi])))
	}
	return "assignments seen: " + strings.Join(out, ", ")
}

// SolveChecks extracts and resolves a delivery's integrity checks from the script source alone.
func SolveChecks(raw string) (*CheckSolve, error) {
	src, acc, err := Deobfuscate(raw)
	if err != nil {
		return nil, err
	}
	progs, err := DeobfuscatedPrograms(src)
	if err != nil {
		return nil, err
	}
	namedTables, _, _ := extractNamedNumberTablesFloat(src)
	var tables [][]float64
	for _, table := range namedTables {
		tables = append(tables, table.values)
	}

	init, declOff, initAssumed, derr := findAccumulatorInit(src, acc)
	if derr != nil {
		return nil, derr
	}
	// `var ACC = Tbl[N];` is still a STATED init when Tbl is a decoded number table: the value is read
	// from the script, not derived from the Aq keys. Resolved exactly like a check's table operand, and
	// only trusted on the full check shape (see minChecksForTableInit) — applied after extraction below.
	tableInitValue, tableInitOK := 0.0, false
	if initAssumed {
		tableInitValue, tableInitOK = tableInit(src, acc, namedTables)
	}

	checks, err := ExtractIntegrityChecks(src, acc)
	if err != nil {
		return nil, err
	}
	if tableInitOK && countRealChecks(checks) >= minChecksForTableInit {
		init, initAssumed = tableInitValue, false
	}

	// Candidate divisors for a division check whose arms are both call results. Such a check cannot be
	// completed from the fixed pairs, because the division pairs vary in STORAGE per delivery
	// (1.73/2.11, 2/1.81, 1.67/1.43), so candidates are offered and the correct one is settled by the
	// Aq match — verification, not a heuristic (cont.125).
	//
	// The known divisors come first and are always offered, even when the delivery's tables do not
	// contain them. Reading candidates only off the tables is what made the oracle delivery
	// (sensor/debug.json) unsolvable: BOTH its divisions are getter calls, and their true operands are
	// 2 — an integer, so no fractional scan can see it — and 1.73, which that delivery does not store.
	// Its table scan offered {1.81, 1.67, 1.43}, none of which is right, so no ordering could land.
	//
	// Fractional table entries are still appended, so a delivery using a divisor outside the known set
	// stays solvable.
	fracs := append([]float64(nil), knownDivisors...)
	for _, tab := range tables {
		for _, v := range tab {
			if math.IsNaN(v) || v <= 1 || v >= 4 || v == math.Trunc(v) {
				continue
			}
			dup := false
			for _, f := range fracs {
				if f == v {
					dup = true
				}
			}
			if !dup {
				fracs = append(fracs, v)
			}
		}
	}

	resolve := func(o *Operand) (float64, bool) {
		if o == nil {
			return 0, false
		}
		if o.Literal {
			return o.Value, true
		}
		if o.TableRef {
			// Resolve the actual table identifier. The same index in an unrelated
			// numeric table can name a different check's operand (observed: a
			// division by jc[30] became 111 instead of 2).
			var value float64
			have := false
			for _, table := range namedTables {
				if table.name != o.Table {
					continue
				}
				tab := table.values
				if o.Index < 0 || o.Index >= len(tab) || math.IsNaN(tab[o.Index]) {
					continue
				}
				if have && value != tab[o.Index] {
					return 0, false
				}
				value, have = tab[o.Index], true
			}
			return value, have
		}
		return 0, false
	}

	// InitLiteralAbsent is recorded ONLY here, where it is known whether the script stated a number.
	// Din/Dvc guard on it rather than on InitAssumed, because the validation test
	// (TestDeriveInitsRecoversKnownDeliveries) deliberately sets InitAssumed on a delivery that DOES state
	// its init, to check the derivation against a known answer. That case stays derivable; a delivery with
	// no literal to check against does not.
	out := &CheckSolve{Src: src, Acc: acc, Init: init, InitAssumed: initAssumed,
		InitLiteralAbsent: initAssumed, Tables: tables, Programs: progs}
	for _, c := range checks {
		if c.ElseArm == nil && c.CatchArm == nil {
			continue // the nested try/if artifact
		}
		// Each check contributes its IF arm — a clean environment passes every check (cont.112/122).
		// Where that arm does not resolve directly it is recovered from akamai's fixed pairs
		// ({17,76}, {111,749}, …), which also CORRECT an arm that resolved against the wrong table.
		var arms []float64
		v, ok := resolve(c.IfArm)
		other, ok2 := resolve(c.ElseArm)
		switch {
		case ok && ok2:
			v, _ = CorrectArms(v, other)
			arms = []float64{v}
		case ok:
			arms = []float64{v}
		case ok2:
			if pv, ok3 := CompleteArm(other, false); ok3 {
				arms = []float64{pv}
			}
		}
		if len(arms) == 0 {
			// Neither arm resolved — both operands are getter calls. Offer the operands this OPERATOR can
			// carry and let the Aq landing settle it, exactly as the divisions already did.
			//
			// Dropping the check instead (what this did for every non-division) is silently destructive: the
			// check is then missing from dvc's letter trace AND from the accumulator din is read off, so the
			// delivery either resolves to a short dvc the server rejects, or fails to land at all. Measured
			// on this repo's own cache, 11 of 15 deliveries carried short tokens; one produced a live dvc
			// mismatch missing `c` (operand 123, a `*` check), and a 596 KB delivery lost `77` and `5` —
			// both `*` — which put its accumulator ~110x off every Aq key.
			//
			// Divisions keep their existing candidate list, which also carries fractional entries scanned
			// out of the delivery's own tables, so a divisor outside the known three stays solvable.
			if c.Op == '/' {
				arms = append(arms, fracs...)
			} else {
				arms = append(arms, candidateOperands(c.Op)...)
			}
		}
		if len(arms) == 0 {
			continue
		}
		sc := SolvedCheck{Op: c.Op, Arms: arms, Pos: c.Pos}
		if c.Pos > declOff {
			out.Inline = append(out.Inline, sc)
		} else {
			out.Nested = append(out.Nested, sc)
		}
	}
	if len(out.Nested) == 0 || len(out.Nested) > maxNestedChecks {
		return nil, ErrUnusableChecks
	}
	return out, nil
}

// HasAq reports whether any program yielded Aq keys. Callers use it to tell a parsing failure apart from
// an arithmetic one when nothing solves.
func (s *CheckSolve) HasAq() bool {
	for _, pt := range s.ProgramTables() {
		if len(pt.Aq) > 0 {
			return true
		}
	}
	return false
}

// ProgramTables returns the Aq keys and Ht candidates of every VM program that carries a delimited
// permutation table. Callers try them in order and keep the first that yields a result.
func (s *CheckSolve) ProgramTables() []ProgramTables {
	var out []ProgramTables
	for _, code := range s.Programs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		// Aq in push order, offered as CANDIDATE readings rather than one answer.
		//
		// The forward reader (aqforward.go, 2026-09-17) parses the run as contiguous entries, so it cannot
		// drop the first key and append a junk one — the shift that made vendor_f3_dump select Ht[3] where
		// its truth is Ht[2]. It is tried FIRST because where both readings land, it is the one that lands
		// correctly. But it is not universally better: on probe8b it finds no run at all while the backward
		// scan resolves that delivery, so replacing the scan outright trades one delivery for another.
		//
		// Both are therefore offered, and the Aq LANDING decides — the same self-verifying mechanism the
		// check arms already use. Din/Dvc walk these in order and keep the first that lands.
		var candidates [][]float64
		if fwd := extractAqTableForward(code, hits[0].Op, len(hits)); fwd != nil {
			candidates = append(candidates, fwd)
		}
		if back := ExtractAqTable(code, hits[0].Op); back != nil && !sameFloats(candidates, back) {
			candidates = append(candidates, back)
		}
		// Keys below 1e4 (EIuHMgXB): neither reading above can see them, see extractAqTableTight. Last, so a
		// delivery either of them resolves keeps its answer.
		if tight := extractAqTableTight(code, hits[0].Op, len(hits)); tight != nil && !sameFloats(candidates, tight) {
			candidates = append(candidates, tight)
		}
		if s.aqCorroborated {
			// The corroborated alignment is a LAST resort (cont.42c), so it goes after the others.
			if alt := extractAqTableCorroborated(code, hits[0].Op); alt != nil && !sameFloats(candidates, alt) {
				candidates = append(candidates, alt)
			}
		}
		// Ht in the VM's order (the outer MKARRAY reverses, hence both loops run backwards). The same
		// candidate list serves every Aq reading: only the keys are in question, never the permutations.
		var cands [][]int
		for i := len(hits) - 1; i >= 0; i-- {
			pv := hits[i].Vals
			r := make([]int, len(pv))
			for j, v := range pv {
				r[len(pv)-1-j] = v
			}
			cands = append(cands, r)
		}
		for _, aq := range candidates {
			out = append(out, ProgramTables{Aq: aq, Cands: cands})
		}
	}
	return out
}

// DeriveInits computes the starting values that would make this delivery's checks land exactly on one of
// its Aq keys, for a delivery whose initialiser is computed rather than stated.
//
// The chain is INVERTIBLE, so this is solved rather than searched. Running one ordering backwards from a
// target undoes `+v`/`-v`/`*v` exactly; the only lossy step is the ceiling division, and `y = ceil(x/v)`
// simply means `x` lies in `(v(y-1), v·y]`, so the pass carries an interval instead of a point. Each
// division widens it by a factor of v and every multiplication narrows it again, so it stays a handful of
// integers rather than exploding — and every candidate is then verified FORWARD against the exact target,
// so an interval that is too wide costs time, never correctness.
//
// This is strictly better than sweeping candidate values: it is complete (no reachable init is missed) and
// it cannot manufacture a landing, because a candidate that does not reproduce the target is discarded.
func (s *CheckSolve) DeriveInits(limit int) []float64 {
	seen := map[float64]bool{}
	var out []float64
	perms := permutations(s.nestedIndices())
	for _, pt := range s.ProgramTables() {
		for _, key := range pt.Aq {
			// BOTH SIGNS. The forward match accepts `val == v || val == -v` because a delivery's Z6d can be
			// negative while its Aq entry is stored positive (sandbox_dump's is -3569261943). Inverting from
			// the positive key alone silently misses every such delivery — which is exactly how this was
			// caught: two of three known deliveries recovered their init and the negative-Z6d one found
			// nothing.
			for _, target := range [2]float64{key, -key} {
				for _, perm := range perms {
					s.walkArms(func(choice []int) bool {
						for _, cand := range s.backSolve(choice, perm, target) {
							if seen[cand] {
								continue
							}
							seen[cand] = true
							out = append(out, cand)
						}
						return len(out) >= limit
					})
					if len(out) >= limit {
						return out
					}
				}
			}
		}
	}
	return out
}

// maxBackSolveWidth caps how many integers one backward interval may yield. A pathological interval means
// the ordering is not the right one anyway, and forward verification would reject every member.
const maxBackSolveWidth = 4096

// backSolve runs one ordering backwards from target and returns the integer starting values that
// reproduce it exactly. Every candidate is confirmed by a forward run before being returned.
func (s *CheckSolve) backSolve(choice []int, nestedOrder []int, target float64) []float64 {
	// The forward order is inline (source order) then nested (permuted), so undo nested first.
	type opv struct {
		op byte
		v  float64
	}
	var chain []opv
	for i, c := range s.Inline {
		chain = append(chain, opv{c.Op, c.Arms[choice[i]]})
	}
	for _, k := range nestedOrder {
		chain = append(chain, opv{s.Nested[k].Op, s.Nested[k].Arms[choice[len(s.Inline)+k]]})
	}

	lo, hi := target, target
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		switch c.op {
		case '+':
			lo, hi = lo-c.v, hi-c.v
		case '-':
			lo, hi = lo+c.v, hi+c.v
		case '*':
			if c.v == 0 {
				return nil
			}
			lo, hi = lo/c.v, hi/c.v
			if c.v < 0 {
				lo, hi = hi, lo
			}
		case '/':
			if c.v <= 0 {
				return nil
			}
			// y = ceil(x/v)  =>  x in (v(y-1), v*y]
			lo, hi = c.v*(lo-1), c.v*hi
		}
		if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
			return nil
		}
	}
	first, last := math.Ceil(lo), math.Floor(hi)
	if last < first || last-first > maxBackSolveWidth {
		return nil
	}
	var out []float64
	for v := first; v <= last; v++ {
		acc := v
		for _, c := range chain {
			acc = step{op: c.op, v: c.v}.apply(acc)
		}
		if acc == target || acc == -target {
			out = append(out, v)
		}
	}
	return out
}

// apply runs one ordering of the checks and returns the resulting accumulator value along with the
// operand sequence in execution order. choice selects each check's arm; nestedOrder indexes s.Nested.
func (s *CheckSolve) apply(choice []int, nestedOrder []int) (float64, []float64) {
	v := s.Init
	seq := make([]float64, 0, len(s.Inline)+len(s.Nested))
	for i, c := range s.Inline {
		a := c.Arms[choice[i]]
		v = step{op: c.Op, v: a}.apply(v)
		seq = append(seq, a)
	}
	for _, k := range nestedOrder {
		a := s.Nested[k].Arms[choice[len(s.Inline)+k]]
		v = step{op: s.Nested[k].Op, v: a}.apply(v)
		seq = append(seq, a)
	}
	return v, seq
}

// nestedIndices returns [0,1,…,len(Nested)-1] — the nested checks in source order.
func (s *CheckSolve) nestedIndices() []int {
	idx := make([]int, len(s.Nested))
	for i := range idx {
		idx[i] = i
	}
	return idx
}

// walkArms enumerates every assignment of candidate arms and calls fn with each. fn reports whether to
// stop. Only unresolved divisions contribute more than one candidate, so this is usually a single call.
//
// An operand is never used TWICE in one delivery. akamai's design gives each check its own operand out of
// the fixed twelve — that is exactly what makes dvcLetterOf a one-to-one map — so an assignment handing an
// unresolved check an operand another check already owns describes a delivery that cannot exist. Before
// this rule a live delivery (2026-09-20) had a hidden divisor enumerated as 1.67 while another check was
// already a resolved 1.67; the arithmetic landed, and the dvc came out `f+a+f+…`, refused downstream for
// repeating a letter with no indication of which check was wrong.
//
// The rule only PRUNES: whenever it would rule out every assignment — a delivery that really does repeat
// an operand, which none seen so far does — the enumeration is redone without it, so nothing that
// resolves today can stop resolving.
func (s *CheckSolve) walkArms(fn func(choice []int) bool) {
	if s.walkArmsDistinct(fn) {
		return
	}
	s.walkArmsAll(fn)
}

// walkArmsDistinct is walkArms with the one-operand-per-check rule applied. It reports whether any
// assignment survived it.
func (s *CheckSolve) walkArmsDistinct(fn func(choice []int) bool) bool {
	// Operands owned by checks that resolved on their own. A check with one candidate IS its operand, so
	// these are not up for negotiation; the ambiguous ones have to fit around them.
	taken := map[float64]bool{}
	s.eachArms(func(a []float64) {
		if len(a) == 1 {
			taken[a[0]] = true
		}
	})
	any := false
	s.walk(func(d, j int) bool {
		a := s.armsAt(d)
		if len(a) == 1 {
			return true
		}
		return !taken[a[j]]
	}, func(d, j int, enter bool) {
		if a := s.armsAt(d); len(a) > 1 {
			taken[a[j]] = enter // claimed while inside this branch, released on the way out
		}
	}, func(choice []int) bool {
		any = true
		return fn(choice)
	})
	return any
}

func (s *CheckSolve) walkArmsAll(fn func(choice []int) bool) {
	s.walk(nil, nil, fn)
}

// walk is the shared enumerator. allow, when non-nil, rejects a candidate; mark, when non-nil, is called
// as the walk enters and leaves each accepted candidate.
func (s *CheckSolve) walk(allow func(d, j int) bool, mark func(d, j int, enter bool), fn func(choice []int) bool) {
	all := len(s.Inline) + len(s.Nested)
	choice := make([]int, all)
	var walk func(d int) bool
	walk = func(d int) bool {
		if d == all {
			return fn(choice)
		}
		for j := range s.armsAt(d) {
			if allow != nil && !allow(d, j) {
				continue
			}
			choice[d] = j
			if mark != nil {
				mark(d, j, true)
			}
			stop := walk(d + 1)
			if mark != nil {
				mark(d, j, false)
			}
			if stop {
				return true
			}
		}
		return false
	}
	walk(0)
}

// armsAt returns the candidate operands of the check at enumeration depth d.
func (s *CheckSolve) armsAt(d int) []float64 {
	if d < len(s.Inline) {
		return s.Inline[d].Arms
	}
	return s.Nested[d-len(s.Inline)].Arms
}

func (s *CheckSolve) eachArms(fn func([]float64)) {
	for d := 0; d < len(s.Inline)+len(s.Nested); d++ {
		fn(s.armsAt(d))
	}
}

// AllOrders returns EVERY check ordering that lands the accumulator on one of the delivery's Aq keys,
// each as the operand sequence in execution order.
//
// Commuting operations make several orderings satisfy the arithmetic; they produce the same Z6d (hence
// the same din) but DIFFERENT dvc, which is why dvc needs the ordering rule and din does not.
func (s *CheckSolve) AllOrders(limit int) [][]float64 {
	perms := permutations(s.nestedIndices())
	for _, pt := range s.ProgramTables() {
		var out [][]float64
		seen := map[string]bool{}
		s.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, seq := s.apply(choice, perm)
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for _, val := range pt.Aq {
					if val != v && val != -v {
						continue
					}
					key := ""
					for _, x := range seq {
						key += "|" + strconv.FormatFloat(x, 'g', -1, 64)
					}
					if !seen[key] {
						seen[key] = true
						out = append(out, append([]float64(nil), seq...))
					}
					break
				}
				if len(out) >= limit {
					return true
				}
			}
			return false
		})
		if len(out) > 0 {
			return out
		}
	}
	return nil
}
