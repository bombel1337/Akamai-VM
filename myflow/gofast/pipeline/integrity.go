package pipeline

import (
	"sort"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// integrity.go finds the script's INTEGRITY ACCUMULATOR and the operations that build it.
//
// The din permutation is chosen by `din = Ht[Aq.indexOf(Z6d)]` (RE_STATE cont.81), where Z6d is an
// accumulator the script threads through a dozen anti-tamper checks, each of this shape:
//
//	try {
//	    if (<environment check>) { Bgd += "+"; Z6d *= 5;  }   // PASS
//	    else                     { Bgd += "m"; Z6d *= 87; }   // FAIL
//	} catch (e)                  { Bgd += "1"; Z6d *= 87; }   // ERROR, repeats FAIL
//
// A tampered or instrumented script lands on a different accumulator value, `indexOf` picks a different
// permutation (or -1 and the builder aborts), and the sensor carries a plausible-but-wrong din. That is why
// mangling din reproduces exactly what akamai expects from a modified script (cont.80).
//
// The accumulator's NAME differs per delivery, so it is identified by shape rather than by name: it is the
// variable that is compound-assigned a numeric literal far more often than any other. In the oracle
// delivery that is `Z6d` with 18 such sites (12 triples, minus the ones whose operand is a table lookup);
// nothing else comes close.

// IntegrityOp is one accumulator mutation: `acc <op>= <value>`.
type IntegrityOp struct {
	Line  int    // 1-based line in the source given to ExtractIntegrityOps
	Op    string // "+", "-", "*", "/"
	Value int    // the literal operand; 0 when the operand is not a literal (Literal == false)
	// Literal reports whether the operand was a plain number. Divisions by a decoded-table lookup or a
	// helper call are NOT literals, and those are exactly the ones that made a first pass at solving the
	// accumulator fail — see RE_STATE cont.82.
	Literal bool
	// TableIndex/IsTableRef capture operands written as `numTable[<index>]`. step04 does not fold those
	// (the table is built by a call, not an array literal), so they arrive here unresolved and look opaque
	// — yet they are ordinary constants: the oracle's `sG[65]` is 333, exactly the literal delivery 2 uses
	// in the matching check. ResolveTableRefs turns them into literals.
	TableIndex int
	IsTableRef bool
}

// IntegrityAccumulator is the recovered accumulator and every mutation of it, in SOURCE order.
//
// Source order is NOT execution order: the sites are spread across cases of a flattened dispatcher, and six
// of the oracle's twelve live inside a regenerator state machine whose order comes from its own state
// assignments. Callers must not assume the slice is a schedule.
type IntegrityAccumulator struct {
	Name string
	Ops  []IntegrityOp
}

type accScan struct {
	ast.NoopVisitor
	src   string
	count map[string]int
	ops   map[string][]IntegrityOp
}

func (s *accScan) VisitAssignExpression(n *ast.AssignExpression) {
	n.VisitChildrenWith(s.V)
	id, ok := n.Left.Expr.(*ast.Identifier)
	if !ok {
		return
	}
	var op string
	switch n.Operator.String() {
	case "+=":
		op = "+"
	case "-=":
		op = "-"
	case "*=":
		op = "*"
	case "/=":
		op = "/"
	default:
		return
	}
	rec := IntegrityOp{Op: op}
	if num, isNum := n.Right.Expr.(*ast.NumberLiteral); isNum {
		rec.Value, rec.Literal = int(toFloat(num.Value)), true
	} else if idx, isRef := numTableIndex(n.Right); isRef {
		rec.TableIndex, rec.IsTableRef = idx, true
	}
	name := string(id.Name)
	s.count[name]++
	s.ops[name] = append(s.ops[name], rec)
}

// ExtractIntegrityOps identifies the accumulator and returns its mutations.
//
// It reports the single best candidate. `ok` is false when no variable stands out, which is the honest
// answer for a script whose shape differs from the two deliveries this was built against.
func ExtractIntegrityOps(src string) (IntegrityAccumulator, bool) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return IntegrityAccumulator{}, false
	}
	s := &accScan{src: src, count: map[string]int{}, ops: map[string][]IntegrityOp{}}
	s.V = s
	prog.VisitWith(s.V)

	type cand struct {
		name    string
		n, muls int
	}
	var cs []cand
	for name, ops := range s.ops {
		muls := 0
		for _, o := range ops {
			if o.Op == "*" {
				muls++
			}
		}
		cs = append(cs, cand{name, len(ops), muls})
	}
	// Rank by MULTIPLICATIONS first, not by total sites.
	//
	// Ranking by total picks the dispatcher's state counter every time: control-flow flattening threads one
	// variable through the whole script with `state += 207` / `state -= 14`, which on the oracle gives 93
	// sites against the accumulator's handful. But a state counter only ever adds and subtracts — it has to,
	// since it indexes cases — while the integrity accumulator MULTIPLIES, which is what lets a dozen small
	// checks fan out to values as far apart as the Aq keys. On both deliveries measured, the counter has
	// zero `*=` sites.
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].muls != cs[j].muls {
			return cs[i].muls > cs[j].muls
		}
		if cs[i].n != cs[j].n {
			return cs[i].n > cs[j].n
		}
		return cs[i].name < cs[j].name
	})
	if len(cs) == 0 || cs[0].muls < minIntegrityMuls {
		return IntegrityAccumulator{}, false
	}
	return IntegrityAccumulator{Name: cs[0].name, Ops: s.ops[cs[0].name]}, true
}

// minIntegrityMuls is the fewest multiplications a real accumulator shows. The oracle has nine (one per
// PASS/FAIL pair across its multiplying checks); a loop counter or state variable has none.
const minIntegrityMuls = 4

// VisitVariableDeclarator and VisitExpressionStatement also catch the DIVISIONS, which are not compound
// assignments at all: the script writes them as `acc = Math.floor(acc / x)`. A first pass missed every one
// of them and concluded the divisions were no-ops, which is why an exhaustive search over orderings and
// pass/fail profiles found nothing (RE_STATE cont.82).
func (s *accScan) VisitExpressionStatement(n *ast.ExpressionStatement) {
	n.VisitChildrenWith(s.V)
	assign, ok := n.Expression.Expr.(*ast.AssignExpression)
	if !ok || assign.Operator.String() != "=" {
		return
	}
	id, ok := assign.Left.Expr.(*ast.Identifier)
	if !ok {
		return
	}
	// Two shapes reach here, and BOTH are real accumulator mutations:
	//
	//	acc = Math.floor(acc / x)   the divisions
	//	acc = acc + 17              a plain binary assignment
	//
	// Missing the second cost a whole check: the oracle writes one of its twelve as `Z6d = Z6d + 17`
	// instead of `Z6d += 17`, so a scan for compound assignment plus wrapped division found 11 triples
	// where the script has 12 (RE_STATE cont.87).
	var bin *ast.BinaryExpression
	if call, isCall := assign.Right.Expr.(*ast.CallExpression); isCall && len(call.ArgumentList) > 0 {
		bin, _ = call.ArgumentList[0].Expr.(*ast.BinaryExpression)
	} else {
		bin, _ = assign.Right.Expr.(*ast.BinaryExpression)
	}
	if bin == nil {
		return
	}
	switch bin.Operator.String() {
	case "+", "-", "*", "/":
	default:
		return
	}
	lhs, ok := bin.Left.Expr.(*ast.Identifier)
	if !ok || lhs.Name != id.Name {
		return
	}
	rec := IntegrityOp{Op: bin.Operator.String()}
	if num, isNum := bin.Right.Expr.(*ast.NumberLiteral); isNum {
		rec.Value, rec.Literal = int(toFloat(num.Value)), true
	} else if idx, isRef := numTableIndex(bin.Right); isRef {
		rec.TableIndex, rec.IsTableRef = idx, true
	}
	name := string(id.Name)
	s.count[name]++
	s.ops[name] = append(s.ops[name], rec)
}

// IntegrityTriple is one anti-tamper check: the accumulator operation on the PASS branch and on the FAIL
// branch. The catch handler repeats the FAIL value and is not represented separately.
type IntegrityTriple struct {
	Op         string // "+", "-", "*", "/" — the same operator on both branches
	Pass, Fail int
	// PassLiteral/FailLiteral are false when that branch's operand is a helper call (`RZ[…]()`) rather
	// than a number. Those are the divisions that cont.82's search wrongly treated as no-ops.
	PassLiteral, FailLiteral bool
	// PassRef/FailRef are numeric-table indices when the corresponding *IsRef is set.
	PassRef, FailRef     int
	PassIsRef, FailIsRef bool
	// Pos is the source position of the `if`. Triples are SORTED BY IT, because the AST visitor appends
	// nested statements before their parents and the accumulator's value depends on the order the checks
	// run in — a scrambled order is indistinguishable from a wrong one, and cost a whole round of failed
	// solving (RE_STATE cont.94).
	Pos int
}

type tripleScan struct {
	ast.NoopVisitor
	acc     string
	triples []IntegrityTriple
}

// mutationIn returns the single accumulator mutation inside a branch, if there is exactly one.
func mutationIn(acc string, s *ast.Statement) (IntegrityOp, bool) {
	if s == nil {
		return IntegrityOp{}, false
	}
	sc := &accScan{count: map[string]int{}, ops: map[string][]IntegrityOp{}}
	sc.V = sc
	s.VisitWith(sc.V)
	ops := sc.ops[acc]
	if len(ops) != 1 {
		return IntegrityOp{}, false
	}
	return ops[0], true
}

func (t *tripleScan) VisitIfStatement(n *ast.IfStatement) {
	// Record BEFORE recursing. The visitor walks siblings in order, so appending on the way DOWN yields
	// document order; appending on the way up (after VisitChildrenWith) puts nested checks ahead of the
	// ones that enclose them. The accumulator's value depends on the order the checks run in, so a
	// scrambled list is indistinguishable from a wrong one — which cost a full round of failed solving
	// (RE_STATE cont.94).
	t.record(n)
	n.VisitChildrenWith(t.V)
}

func (t *tripleScan) record(n *ast.IfStatement) {
	if n.Alternate == nil {
		return
	}
	pass, ok1 := mutationIn(t.acc, n.Consequent)
	fail, ok2 := mutationIn(t.acc, n.Alternate)
	if !ok1 || !ok2 || pass.Op != fail.Op {
		return
	}
	t.triples = append(t.triples, IntegrityTriple{
		Pos: int(n.If),
		Op:  pass.Op, Pass: pass.Value, Fail: fail.Value,
		PassLiteral: pass.Literal, FailLiteral: fail.Literal,
		PassRef: pass.TableIndex, FailRef: fail.TableIndex,
		PassIsRef: pass.IsTableRef, FailIsRef: fail.IsTableRef,
	})
}

// ExtractIntegrityTriples groups the accumulator's mutations into their if/else checks.
//
// Each check is `if (<environment probe>) { acc op= A } else { acc op= B }`, with a catch that repeats B.
// Pairing the branches is what turns a flat list of sites into something solvable: the accumulator's value
// is then a function of twelve binary choices plus an ORDER, rather than of 33 loose operations.
//
// The order is NOT recovered here and cannot be read off the source — the checks are spread across cases of
// a flattened `for (state; state != N; state) switch (state)` dispatcher at three different nesting depths,
// and six of the oracle's sit inside a regenerator state machine. What makes the order attackable anyway is
// that the CHECKS ARE THE SAME ACROSS DELIVERIES (same generator, different constants), so one ordering has
// to explain every delivery whose true accumulator value is known.
func ExtractIntegrityTriples(src string) (string, []IntegrityTriple, bool) {
	acc, ok := ExtractIntegrityOps(src)
	if !ok {
		return "", nil, false
	}
	prog, err := parser.ParseFile(src)
	if err != nil {
		return "", nil, false
	}
	t := &tripleScan{acc: acc.Name}
	t.V = t
	prog.VisitWith(t.V)
	// Already in document order: tripleScan records each `if` on the way down. Sorting by node position was
	// tried and does nothing — the parser leaves Idx zero on these nodes.
	return acc.Name, t.triples, len(t.triples) > 0
}

// numTableIndex matches an operand written as `<identifier>[<int>]` and returns the index.
//
// The script's numeric constants live in a table built by a call (`sG = xG(57, [[…tokens…], 0])`), so
// step04 cannot fold `sG[65]` to 333 the way it folds a plain array literal. Every such operand therefore
// reaches the integrity scan looking like an opaque expression, which is why cont.87 saw nine of the
// oracle's twenty-two branch operands as `<call>`.
func numTableIndex(e *ast.Expression) (int, bool) {
	m, ok := e.Expr.(*ast.MemberExpression)
	if !ok || m.Object == nil {
		return 0, false
	}
	if _, ok := m.Object.Expr.(*ast.Identifier); !ok {
		return 0, false
	}
	comp, ok := m.Property.Prop.(*ast.ComputedProperty)
	if !ok || comp.Expr == nil {
		return 0, false
	}
	num, ok := comp.Expr.Expr.(*ast.NumberLiteral)
	if !ok {
		return 0, false
	}
	return int(toFloat(num.Value)), true
}

// ResolveTableRefs turns numeric-table operands into literals using the delivery's decoded constant table.
//
// A delivery has exactly one such table in practice, so an index resolves unambiguously. Anything still
// unresolved after this is a genuine helper call (`RZ[…]()`, the memoized constant factory of cont.82) and
// stays marked non-literal rather than being guessed at.
func ResolveTableRefs(trips []IntegrityTriple, vals []int) []IntegrityTriple {
	out := make([]IntegrityTriple, len(trips))
	copy(out, trips)
	get := func(i int) (int, bool) {
		if i < 0 || i >= len(vals) || vals[i] < 0 {
			return 0, false
		}
		return vals[i], true
	}
	for i := range out {
		if !out[i].PassLiteral && out[i].PassIsRef {
			if v, ok := get(out[i].PassRef); ok {
				out[i].Pass, out[i].PassLiteral = v, true
			}
		}
		if !out[i].FailLiteral && out[i].FailIsRef {
			if v, ok := get(out[i].FailRef); ok {
				out[i].Fail, out[i].FailLiteral = v, true
			}
		}
	}
	return out
}
