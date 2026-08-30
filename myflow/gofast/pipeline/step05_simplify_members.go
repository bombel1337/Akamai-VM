package pipeline

import (
	"fmt"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/generator"
	"github.com/t14raptor/go-fast/parser"
	"github.com/t14raptor/go-fast/resolver"
)

// step05: replace decoder-accessor calls with the strings they return.
//
// Around 8800 identifiers in a delivery script are hidden behind accessor calls of the form
//
//	Z1()[fP(11)](133, 645)              LK()[O5(12)].apply(null, [208, 1440, 77])
//	En()[zw(0)].call(null, 564, 98)     Ov()[TU(7)](-386, 0)
//
// Each is a memoising getter over its family's decoder (RE_STATE cont.58/59), and the decoder resolves to
// `table[indexArg]` XORed against the family's key, starting at an offset derived from another argument
// plus a runtime constant.
//
// Two things have to be right or the output is quietly wrong:
//
//  1. WHICH TABLE the family reads. A first version tried every cracked table and took the first
//     identifier-shaped hit; that resolved `":"` as `"s153"` and `"split"` as `"setPrototypeOf"`
//     (RE_STATE cont.61). Families are now bound to a table by evidence — see inferFamilyTables.
//  2. WHICH ARGUMENT is the index. It differs per family, so both candidates are scored.
//
// The offset never needs computing: it is taken modulo a small number (11, 16 or 25), so trying every
// value and keeping the readable one recovers the string.

// accessorCall is one resolved-in-principle call site: the family name and its literal arguments.
type accessorCall struct {
	family string
	args   []int
}

// familyBinding pins everything needed to resolve one family's calls exactly.
//
// The decisive part is `konst`. The script computes the per-call start offset as
// `(offsetArg + runtimeConstant) % modulus`, so the offset is NOT free per entry — it is determined by
// the call's own argument once the family's constant is known. An earlier version ignored the offset
// argument and picked whichever offset made each entry look most printable; that is why `":"` decoded as
// `"s153"` and `"length"` as garbage. Solving for one small constant per family fixes every call at once.
type familyBinding struct {
	table   *StringTable
	raw     []string
	key     string
	idxPos  int
	offPos  int
	konst   int
	modulus int
	score   int
}

// resolve decodes the entry a call refers to.
//
// The start offset is NOT recoverable from the call: the script computes it as
// `(offsetArg - UJ[UJ.length-1]) % M`, and `UJ` is the runtime SCOPE STACK, whose depth differs between
// call sites. Solving for one constant per family was tried and fails badly (381 resolutions vs 6434),
// which is the evidence for this. What saves it is memoisation — each accessor name is decoded ONCE and
// cached — so every entry has a single correct alignment, and the offset that yields readable text for
// that entry is it.
func (b *familyBinding) resolve(args []int) (string, bool) {
	if b.idxPos >= len(args) {
		return "", false
	}
	idx := args[b.idxPos]
	if idx < 0 || idx >= len(b.raw) || b.raw[idx] == "" {
		return "", false
	}
	best, bestScore := "", -1.0
	for f := 0; f < offsetSpan; f++ {
		d := xorStr(b.raw[idx], b.key, f, false)
		sc := printableRatio(d)
		if identLike(d) {
			sc += 1 // an identifier-shaped decode beats a merely printable one
		}
		if knownVocabulary[d] {
			sc += 10 // a known string is decisive, and is the only thing that disambiguates short ones
		}
		if sc > bestScore {
			bestScore, best = sc, d
		}
	}
	return best, best != ""
}

// SimplifyMembers (step 05) rewrites accessor calls to string literals.
func SimplifyMembers(src string) (string, error) {
	out, _, err := simplifyMembersCounted(src)
	return out, err
}

func simplifyMembersCounted(src string) (string, int, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return "", 0, fmt.Errorf("parse: %w", err)
	}
	resolver.Resolve(prog)

	bindings, err := computeBindings(prog, src)
	if err != nil {
		return "", 0, err
	}
	if len(bindings) == 0 {
		return generator.Generate(prog), 0, nil
	}

	p := &memberPass{bindings: bindings}
	p.V = p
	prog.VisitWith(p.V)
	return generator.Generate(prog), p.Rewrites, nil
}

// computeBindings cracks every table and binds each accessor family to the one that best explains its
// own call sites.
//
// Scoring against the family's REAL calls is what separates a correct binding from a coincidence. An
// earlier version accepted the first identifier-shaped hit from any table and produced silent
// mis-resolutions — `":"` came out as `"s153"` (RE_STATE cont.61).
func computeBindings(prog *ast.Program, src string) (map[string]*familyBinding, error) {
	tables, err := ExtractStringTables(src)
	if err != nil {
		return nil, err
	}
	type crackedTable struct {
		tab StringTable
		key string
	}
	var cracked []crackedTable
	for _, tab := range tables {
		hints := TableIndexHintsAliased(src, tab.Name)
		key, _, ok := CrackTable(tab.Raw, hints)
		if !ok {
			continue
		}
		cracked = append(cracked, crackedTable{tab: tab, key: key})
	}
	if len(cracked) == 0 {
		return nil, nil
	}

	obs := &accessorObserver{}
	obs.V = obs
	prog.VisitWith(obs.V)

	bindings := map[string]*familyBinding{}
	for fam, calls := range groupByFamily(obs.calls) {
		var best *familyBinding
		for i := range cracked {
			for idxPos := 0; idxPos < 3; idxPos++ {
				cand := &familyBinding{
					table: &cracked[i].tab, raw: cracked[i].tab.Raw, key: cracked[i].key, idxPos: idxPos,
				}
				score := 0
				for _, c := range calls {
					if s, ok := cand.resolve(c.args); ok && identLike(s) {
						score++
					}
				}
				cand.score = score
				if best == nil || score > best.score {
					best = cand
				}
			}
		}
		// Require the binding to explain a real share of the family's sites. A best-of-nothing binding
		// means the family's table was never cracked, and guessing there is what this rewrite avoids.
		if best != nil && best.score*4 >= len(calls) {
			bindings[fam] = best
		}
	}
	return bindings, nil
}

func groupByFamily(calls []accessorCall) map[string][]accessorCall {
	m := map[string][]accessorCall{}
	for _, c := range calls {
		m[c.family] = append(m[c.family], c)
	}
	return m
}

// accessorFamilyOf returns the family name for a callee of shape `Fam()[Idx(n)]`, optionally wrapped in
// `.call` / `.apply`.
func accessorFamilyOf(e *ast.Expression) (string, bool) {
	if e == nil {
		return "", false
	}
	m, ok := e.Expr.(*ast.MemberExpression)
	if !ok || m.Object == nil {
		return "", false
	}
	if id, ok := m.Property.Prop.(*ast.Identifier); ok && (id.Name == "call" || id.Name == "apply") {
		return accessorFamilyOf(m.Object)
	}
	inner, ok := m.Object.Expr.(*ast.CallExpression)
	if !ok || inner.Callee == nil || len(inner.ArgumentList) != 0 {
		return "", false
	}
	id, ok := inner.Callee.Expr.(*ast.Identifier)
	if !ok {
		return "", false
	}
	return id.Name, true
}

// accessorArgs collects the literal numeric arguments, covering direct, `.call(null, …)` and
// `.apply(null, [ … ])` shapes. `.call`'s leading null is skipped so argument POSITIONS line up across
// the three spellings — otherwise the index would sit at a different position depending on the call form.
func accessorArgs(call *ast.CallExpression) []int {
	var nums []int
	add := func(e *ast.Expression) {
		if e == nil {
			return
		}
		if n, ok := e.Expr.(*ast.NumberLiteral); ok {
			nums = append(nums, int(toFloat(n.Value)))
		}
	}
	for i := range call.ArgumentList {
		if arr, ok := call.ArgumentList[i].Expr.(*ast.ArrayLiteral); ok {
			for j := range arr.Value {
				add(&arr.Value[j])
			}
			continue
		}
		add(&call.ArgumentList[i])
	}
	return nums
}

type accessorObserver struct {
	ast.NoopVisitor
	calls []accessorCall
}

func (o *accessorObserver) VisitExpression(n *ast.Expression) {
	n.VisitChildrenWith(o.V)
	call, ok := n.Expr.(*ast.CallExpression)
	if !ok {
		return
	}
	fam, ok := accessorFamilyOf(call.Callee)
	if !ok {
		return
	}
	if args := accessorArgs(call); len(args) > 0 {
		o.calls = append(o.calls, accessorCall{family: fam, args: args})
	}
}

type memberPass struct {
	ast.NoopVisitor
	bindings map[string]*familyBinding
	Rewrites int
}

func (p *memberPass) VisitExpression(n *ast.Expression) {
	n.VisitChildrenWith(p.V)
	call, ok := n.Expr.(*ast.CallExpression)
	if !ok {
		return
	}
	fam, ok := accessorFamilyOf(call.Callee)
	if !ok {
		return
	}
	b := p.bindings[fam]
	if b == nil {
		return
	}
	s, ok := b.resolve(accessorArgs(call))
	if !ok || s == "" {
		return
	}
	n.Expr = &ast.StringLiteral{Value: s}
	p.Rewrites++
}

// reportBindings exposes the family->table bindings for diagnosis.
func reportBindings(src string) (map[string]*familyBinding, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, err
	}
	resolver.Resolve(prog)
	return computeBindings(prog, src)
}
