package pipeline

import (
	"math"
	"sort"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// getters.go resolves the single-return getter functions that hide some integrity-check operands.
//
// The last unresolved operands are call results (RE_STATE cont.120): cap2's `+2222` arm reads `call()`
// where another delivery had the same constant as a plain table ref. The calls turn out to be trivial
// getters installed on one object:
//
//	s9[PYD] = function () { return vmD; };
//
// so a value is reachable in two hops — getter -> returned variable -> its constant. Both the key (`PYD`)
// and the returned identifier (`vmD`) are themselves variables, which is why a text search for the
// operand's value finds nothing.
//
// For enumerating check outcomes the exact getter identity is not needed: a `call()` operand ranges over
// the set of values the getters can return, and that set is small.

// checkPairs are the if/else operand pairs the integrity checks use.
//
// These are fixed across every delivery examined — only their STORAGE varies: a constant appears as a
// numeric literal in one delivery, a numeric-table index in another, and behind a single-return getter in
// a third (RE_STATE cont.121). Resolving the getter form statically would need an interpreter, since the
// returned variable is itself computed (`var vmD = QZD(VJD(ESD));`).
//
// Completing a check from its partner sidesteps that entirely: if one arm resolves and its partner does
// not, the pair supplies the missing value. That is sound precisely because the pairing is a property of
// akamai's check design rather than of any one delivery.
var checkPairs = [][2]float64{
	{5, 87},
	{123, 5},
	{111, 749},
	{333, 875},
	{77, 842},
	{17, 76},
	{555, 982},
	{999, 32},
	{2222, 219},
	// The three DIVISION pairs. cont.125 recorded these as varying per delivery, which is why they were
	// left out and a division with an unresolved arm fell back to scanning the numeric tables for
	// fractional candidates. Dumping every check's three arms shows what actually varies is only their
	// STORAGE, exactly as for the pairs above — the pairings themselves are identical across deliveries:
	//
	//	sandbox_dump  [3] if=call() else=1.43   [4] if=1.73 else=2.11   [9] if=2 else=1.81
	//	debug         [0] if=1.67  else=1.43    [3] if=call() else=1.81
	//
	// This matters beyond tidiness: debug's hidden division is completed to 2 by its else arm, and 2 is
	// an INTEGER, so no fractional-candidate scan could ever have offered it.
	{2, 1.81},
	{1.67, 1.43},
	{1.73, 2.11},
}

// operandOperator maps each check's PASS operand to the operator it is applied with.
//
// Measured across eight deliveries (operandop_test.go): all twelve operands appear, and NO operand is
// ever seen with two different operators. Like checkPairs, this is a property of akamai's check design
// rather than of any one delivery — only the operand's STORAGE varies.
//
// It exists so an unresolved check can be offered the operands that fit its operator instead of all
// twelve, which keeps the candidate search small enough that an accidental Aq landing stays implausible.
var operandOperator = map[float64]byte{
	17: '+', 2222: '+',
	555: '-', 999: '-',
	111: '*', 123: '*', 333: '*', 5: '*', 77: '*',
	2: '/', 1.67: '/', 1.73: '/',
}

// candidateOperands returns the PASS operands a check using op can carry, lowest first for determinism.
//
// This is the general form of the fractional-divisor fallback: a check whose arms are BOTH unresolvable
// getter calls used to be dropped outright unless it was a division, and a dropped check corrupts both
// constants — it is missing from dvc's letter trace and from the accumulator din is read off. Offering
// the operator's operands and letting the Aq landing decide is the same self-verifying mechanism the
// divisions already used, not a guess.
func candidateOperands(op byte) []float64 {
	var out []float64
	for v, o := range operandOperator {
		if o == op {
			out = append(out, v)
		}
	}
	sort.Float64s(out)
	return out
}

// CorrectArms fixes a mis-resolved arm using its partner.
//
// A table index can exist in more than one of a delivery's numeric tables with different values, and
// picking the wrong table silently yields a wrong operand — one delivery resolved a check to `[11 76]`
// where the pair is `{17, 76}`. Because the pairs are fixed by akamai's check design, a correctly resolved
// arm identifies what its sibling must be, so the ambiguity is resolvable without knowing which table was
// meant.
//
// Only one side is corrected, and only when the other side's partner is unambiguous — if neither arm names
// a known pair the values are returned untouched rather than forced.
func CorrectArms(a, b float64) (float64, float64) {
	for _, p := range checkPairs {
		if a == p[0] && b == p[1] || a == p[1] && b == p[0] {
			return a, b // already a valid pair
		}
	}
	if want, ok := CompleteArm(a, false); ok {
		return a, want
	}
	if want, ok := CompleteArm(b, false); ok {
		return want, b
	}
	return a, b
}

// CompleteArm returns the partner of a known check operand, and whether one exists.
//
// `op` disambiguates the two pairs that share the value 5 ({5,87} multiplies, {123,5} also multiplies) —
// they cannot be told apart by value alone, so a 5 with no other information stays ambiguous and is
// reported as unresolved rather than guessed.
func CompleteArm(known float64, ambiguousOK bool) (float64, bool) {
	var found []float64
	for _, p := range checkPairs {
		switch known {
		case p[0]:
			found = append(found, p[1])
		case p[1]:
			found = append(found, p[0])
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	if len(found) > 1 && ambiguousOK {
		return found[0], true
	}
	return 0, false
}

type getterScan struct {
	ast.NoopVisitor
	// returns maps a getter's returned identifier name -> true.
	returns map[string]bool
	// consts maps an identifier name -> its numeric value, from `var x = <number>`.
	consts map[string]float64
	// tableRefs maps an identifier name -> (table, index) from `var x = tb[7]`.
	tableRefs map[string][2]any
}

// VisitAssignExpression catches `OBJ[KEY] = function () { return VAR; }`.
func (g *getterScan) VisitAssignExpression(n *ast.AssignExpression) {
	n.VisitChildrenWith(g.V)
	if n.Operator.String() != "=" {
		return
	}
	if _, ok := n.Left.Expr.(*ast.MemberExpression); !ok {
		return
	}
	fn, ok := n.Right.Expr.(*ast.FunctionLiteral)
	if !ok || fn.Body == nil {
		return
	}
	if name, ok := singleReturnIdent(fn.Body); ok {
		g.returns[name] = true
	}
}

// VisitVariableDeclaration records `var x = <number>` and `var x = tb[i]`.
func (g *getterScan) VisitVariableDeclaration(n *ast.VariableDeclaration) {
	n.VisitChildrenWith(g.V)
	for i := range n.List {
		d := &n.List[i]
		id, ok := d.Target.Target.(*ast.Identifier)
		if !ok || d.Initializer == nil {
			continue
		}
		switch x := d.Initializer.Expr.(type) {
		case *ast.NumberLiteral:
			g.consts[string(id.Name)] = toFloat(x.Value)
		case *ast.MemberExpression:
			if obj, ok := x.Object.Expr.(*ast.Identifier); ok {
				if p, ok := x.Property.Prop.(*ast.ComputedProperty); ok && p.Expr != nil {
					if num, ok := p.Expr.Expr.(*ast.NumberLiteral); ok {
						g.tableRefs[string(id.Name)] = [2]any{string(obj.Name), int(toFloat(num.Value))}
					}
				}
			}
		}
	}
}

// singleReturnIdent reports the identifier a `function () { return X; }` body returns.
func singleReturnIdent(b *ast.BlockStatement) (string, bool) {
	if b == nil || len(b.List) != 1 {
		return "", false
	}
	ret, ok := b.List[0].Stmt.(*ast.ReturnStatement)
	if !ok || ret.Argument == nil {
		return "", false
	}
	id, ok := ret.Argument.Expr.(*ast.Identifier)
	if !ok {
		return "", false
	}
	return string(id.Name), true
}

// ExtractGetterValues returns the distinct numeric values reachable through single-return getters.
//
// `tables` supplies the delivery's numeric tables so getters returning a table entry resolve too. Values
// that cannot be resolved are skipped rather than guessed.
func ExtractGetterValues(src string, tables [][]float64) ([]float64, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, err
	}
	g := &getterScan{
		returns:   map[string]bool{},
		consts:    map[string]float64{},
		tableRefs: map[string][2]any{},
	}
	g.V = g
	prog.VisitWith(g.V)

	seen := map[float64]bool{}
	var out []float64
	add := func(v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	for name := range g.returns {
		if v, ok := g.consts[name]; ok {
			add(v)
			continue
		}
		if ref, ok := g.tableRefs[name]; ok {
			idx, _ := ref[1].(int)
			for _, tab := range tables {
				if idx >= 0 && idx < len(tab) && !math.IsNaN(tab[idx]) {
					add(tab[idx])
				}
			}
		}
	}
	return out, nil
}
