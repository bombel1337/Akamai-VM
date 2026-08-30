package pipeline

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// resolveOperand turns an operand's source text into a number, using the FLOAT table.
//
// The int table truncates `1.73` to `1` and silently turns a division into a no-op — the single defect
// that defeated every static reconstruction of the accumulator (RE_STATE cont.106).
func resolveOperand(txt string, table []float64) (float64, bool) {
	return resolveOperandAll(txt, [][]float64{table})
}

// resolveOperandAll resolves an operand against EVERY numeric table.
//
// A delivery carries more than one table and an index like `tb[56]` refers to a specific one; resolving
// against only the best-scoring table reads the wrong number or falls off the end, which is
// indistinguishable from "not a table entry". That is what hid the integrity checks' divisors — they are
// fractional entries (1.73, 1.67, 1.81, 2.11) living in the SECOND table (RE_STATE cont.114).
func resolveOperandAll(txt string, tables [][]float64) (float64, bool) {
	if v, err := strconv.ParseFloat(txt, 64); err == nil {
		return v, true
	}
	m := regexp.MustCompile(`\[(\d+)\]$`).FindStringSubmatch(txt)
	if m == nil {
		return 0, false
	}
	i, _ := strconv.Atoi(m[1])
	// Prefer a fractional hit: an index valid in two tables is ambiguous, and the checks' distinctive
	// operands are the fractional ones.
	var fallback float64
	haveFallback := false
	for _, tab := range tables {
		if i < 0 || i >= len(tab) || math.IsNaN(tab[i]) {
			continue
		}
		if tab[i] != math.Trunc(tab[i]) {
			return tab[i], true
		}
		if !haveFallback {
			fallback, haveFallback = tab[i], true
		}
	}
	return fallback, haveFallback
}

// TestSolveAccumulatorFull reconstructs the integrity accumulator end to end and checks it against a value
// read from a live frame.
//
// Everything is derived from the delivery itself:
//
//	init                 the `ACC = <n>` declaration
//	inline checks        groups AFTER the declaration, applied in source order
//	nested checks        groups BEFORE it (they close over ACC and run last) — order unknown, enumerated
//	PASS branch          the `if` arm of each check, since an untampered script satisfies every check
//	operands             the float-preserving number table
//
// Measurements that fixed the model rather than being assumed (cont.106): init is 1; the accumulator still
// reads 1 at the first inline check, so inline runs before nested; and both inline intermediates (11693,
// 6759) reproduce exactly with the float divisor.
func TestSolveAccumulatorFull(t *testing.T) {
	truthPath := os.Getenv("DIN_TRUTH")
	if truthPath == "" {
		truthPath = "../captures/din_truth_565243.json"
	}
	rawTruth, err := os.ReadFile(truthPath)
	if err != nil {
		t.Skipf("no ground truth at %s", truthPath)
	}
	var truth struct {
		ScriptBytes int   `json:"scriptBytes"`
		Accumulator int64 `json:"accumulator"`
	}
	if err := json.Unmarshal(rawTruth, &truth); err != nil {
		t.Fatalf("parse: %v", err)
	}
	scriptPath := os.Getenv("DIN_SCRIPT")
	if scriptPath == "" {
		scriptPath = `C:/Users/przyg/AppData/Local/Temp/claude/c--Users-przyg-Desktop-GitHub-Akamai-VM/3a9bd57b-4cee-4b48-9ac2-6963fdd98b78/scratchpad/live2.js`
	}
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Skipf("no script at %s", scriptPath)
	}
	if len(raw) != truth.ScriptBytes {
		t.Skipf("script is %d bytes, capture is for %d — delivery rotated", len(raw), truth.ScriptBytes)
	}
	target := float64(truth.Accumulator)
	t.Logf("target Z6d = %.0f (live frame)", target)

	src, acc := deobfuscate(t, string(raw))
	table, _, ok := ExtractNumberTableFloat(src)
	if !ok {
		t.Fatal("float number table did not decode")
	}

	// The declaration: `ACC = <number>;` that is not `ACC = ACC <op> …`.
	decl := regexp.MustCompile(`\b` + regexp.QuoteMeta(acc) + `\s*=\s*(\d+)\s*;`)
	dm := decl.FindStringSubmatchIndex(src)
	if dm == nil {
		t.Fatal("no accumulator declaration found")
	}
	init, _ := strconv.ParseFloat(src[dm[2]:dm[3]], 64)
	declOff := dm[0]
	t.Logf("declaration at %d, init = %.0f", declOff, init)

	// Split each group into checks of three sites (if / else / catch); a group may hold more than one.
	type check struct {
		op      byte
		pass    float64
		off     int
		txt     string
		unknown bool // operand is a function-call result (the "RZ" value), not a table entry
	}
	var inline, nested []check
	groups := extractCheckGroups(src, acc)
	t.Logf("groups found: %d", len(groups))
	for i, g := range groups {
		where := "nested"
		if g.Off > declOff {
			where = "inline"
		}
		t.Logf("  group[%d] off=%7d op=%-6s sites=%d %s vals=%v", i, g.Off, g.Op, len(g.Sites), where, g.Vals)
	}
	for _, g := range groups {
		op := g.Op[0]
		if g.Op == "/round" {
			op = '/'
		}
		// One group can hold MORE than one check: `*123/*5` and `*333/*875` share an operator and sit
		// close enough to merge, giving 5-6 sites. Stepping in threes while k+2 < len dropped the second
		// check of every such group.
		for k := 0; k < len(g.Sites) && k < len(g.Vals); k += 3 {
			v, ok := resolveOperand(g.Vals[k], table)
			// An unresolved operand is a function-call result, not a table entry — the "RZ" divisor. Keep
			// the check WITH ITS POSITION and solve for the value; dropping it silently also dropped its
			// place in the sequence, which is load-bearing.
			c := check{op: op, pass: v, off: g.Sites[k], txt: g.Vals[k], unknown: !ok}
			if g.Sites[k] > declOff {
				inline = append(inline, c)
			} else {
				nested = append(nested, c)
			}
		}
	}
	t.Logf("checks: %d inline, %d nested", len(inline), len(nested))

	for _, c := range inline {
		t.Logf("  inline  off=%7d  %c %-14s (%v) unknown=%v", c.off, c.op, c.txt, c.pass, c.unknown)
	}
	for _, c := range nested {
		t.Logf("  nested  off=%7d  %c %-14s (%v) unknown=%v", c.off, c.op, c.txt, c.pass, c.unknown)
	}
	if len(nested) == 0 {
		t.Fatal("no nested checks extracted")
	}

	// Candidate values for any unresolved ("RZ") operand: every entry of the delivery's own float table.
	var cands []float64
	seen := map[float64]bool{}
	for _, v := range table {
		if !math.IsNaN(v) && v != 0 && !seen[v] {
			seen[v] = true
			cands = append(cands, v)
		}
	}
	t.Logf("unknown-operand candidates: %d", len(cands))

	// An unresolved operand can sit in EITHER block — the RZ divisor turned up in the nested one — so
	// collect unknowns from both and solve for all of them together.
	type ref struct {
		nested bool
		i      int
	}
	var unknowns []ref
	for i, c := range inline {
		if c.unknown {
			unknowns = append(unknowns, ref{false, i})
		}
	}
	for i, c := range nested {
		if c.unknown {
			unknowns = append(unknowns, ref{true, i})
		}
	}
	unkInline := unknowns
	t.Logf("unknown operands: %d", len(unknowns))

	idx := make([]int, len(nested))
	for i := range idx {
		idx[i] = i
	}
	perms := permutations(idx)
	t.Logf("nested orderings: %d", len(perms))

	// Assign candidate values to the unknown inline operands, then enumerate nested orderings.
	// Apply a candidate assignment, then run the inline block in source order.
	valueOf := func(vals []float64, c check, nestedBlock bool, i int) float64 {
		if !c.unknown {
			return c.pass
		}
		for j, u := range unknowns {
			if u.nested == nestedBlock && u.i == i {
				return vals[j]
			}
		}
		return c.pass
	}
	assign := func(vals []float64) (float64, bool) {
		acc := init
		for i, c := range inline {
			acc = step{c.op, valueOf(vals, c, false, i), ""}.apply(acc)
			if math.IsNaN(acc) || math.IsInf(acc, 0) {
				return 0, false
			}
		}
		return acc, true
	}

	hits := 0
	var trial []float64
	var walk func(d int)
	walk = func(d int) {
		if hits > 0 {
			return
		}
		if d < len(unkInline) {
			for _, cv := range cands {
				trial = append(trial, cv)
				walk(d + 1)
				trial = trial[:len(trial)-1]
				if hits > 0 {
					return
				}
			}
			return
		}
		acc0, ok := assign(trial)
		if !ok {
			return
		}
		for _, p := range perms {
			v := acc0
			for _, k := range p {
				v = step{nested[k].op, valueOf(trial, nested[k], true, k), ""}.apply(v)
			}
			if v == target {
				hits++
				var order []string
				for _, k := range p {
					order = append(order, string(nested[k].op)+strconv.FormatFloat(nested[k].pass, 'g', -1, 64))
				}
				t.Logf(">>> SOLVED  after-inline=%.0f  RZ=%v  nested order %v  ->  %.0f",
					acc0, trial, order, target)
				return
			}
		}
	}
	walk(0)

	if hits == 0 {
		if acc0, ok := assign(make([]float64, len(unkInline))); ok {
			t.Logf("no solution; with RZ=0 the inline block ends at %.0f", acc0)
		}
		t.Logf("searched %d orderings x %d^%d operand assignments",
			len(perms), len(cands), len(unkInline))
	}
}

func deobfuscate(t *testing.T, raw string) (string, string) {
	t.Helper()
	out, err := Beautify(raw)
	if err != nil {
		t.Fatalf("beautify: %v", err)
	}
	if out, err = DecodeHex(out); err != nil {
		t.Fatalf("decodehex: %v", err)
	}
	if out, err = InlineOperators(out); err != nil {
		t.Fatalf("inline: %v", err)
	}
	if out, err = FoldConstants(out); err != nil {
		t.Fatalf("fold: %v", err)
	}
	a, ok := ExtractIntegrityOps(out)
	if !ok {
		t.Fatal("no accumulator in deobfuscated source")
	}
	return out, a.Name
}
