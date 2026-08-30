package pipeline

import (
	"fmt"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/generator"
	"github.com/t14raptor/go-fast/parser"
	"github.com/t14raptor/go-fast/resolver"
)

// step04: resolve constant identifiers to their values and fold the arithmetic.
//
// akamai's scripts express every number as a chain of named constants over JSFuck literals:
//
//	cT = + ! ![]            -> 1          Ep = Qc*p5+jtd+DP+IT
//	cs = [+ ! +[]]+[+[]]-[] -> 10         Xf = Eh+tX*cs
//
// so the source reads `cN[Ep]` and `p7d[Sz]` rather than `cN[148]` and `p7d[0]`. Folding turns the
// obfuscated indices into real ones, which is what makes the decoder's table lookups legible.
//
// Run AFTER step 03: inlining the operator aliases is what turns `Ec(a,b)` back into `a-b` and therefore
// exposes these expressions as constant subtrees at all.
//
// SAFETY, same rule as step 03: a name is only substituted when every constant definition of it agrees.
// These scripts reuse identifiers across scopes heavily, and a wrong substitution here would be silent
// and poison everything downstream — as it did once already, when a bad `+ ! ![]` reading resolved cT to
// 0 and collapsed every derived constant (RE_STATE cont.45).

// collectConstants finds names bound to a constant value, dropping any whose definitions disagree or
// which are ever assigned something non-constant.
func collectConstants(prog *ast.Program) map[ast.Id]float64 {
	found := map[ast.Id]float64{}
	poisoned := map[ast.Id]bool{}
	c := &constCollector{found: found, poisoned: poisoned}
	c.V = c
	prog.VisitWith(c.V)
	for name := range poisoned {
		delete(found, name)
	}
	return found
}

type constCollector struct {
	ast.NoopVisitor
	found    map[ast.Id]float64
	poisoned map[ast.Id]bool
}

func (c *constCollector) note(name ast.Id, v float64, ok bool) {
	if !ok {
		// A non-constant assignment to the name means it is not a constant at all.
		c.poisoned[name] = true
		return
	}
	if prev, seen := c.found[name]; seen && prev != v {
		c.poisoned[name] = true
		return
	}
	c.found[name] = v
}

func (c *constCollector) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	if n.Target != nil {
		if id, ok := n.Target.Target.(*ast.Identifier); ok {
			if n.Initializer != nil {
				v, ok := EvalConstExpr(n.Initializer)
				// An array or object initialiser is NOT a constant binding, however cleanly it coerces.
				// `var rA = []` numifies to 0, and treating that as the constant 0 rewrites every later
				// `rA[i] = x` into `(0)[i] = x` — silently destroying the code. Arrays still evaluate
				// fine INSIDE a larger arithmetic expression (that is how the JSFuck digits work); what is
				// rejected here is binding a NAME to one.
				switch n.Initializer.Expr.(type) {
				case *ast.ArrayLiteral, *ast.ObjectLiteral:
					ok = false
				}
				c.note(id.ToId(), v, ok)
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

func (c *constCollector) VisitAssignExpression(n *ast.AssignExpression) {
	if n.Left != nil && n.Right != nil {
		// `x[i] = v` or `x.p = v` MUTATES x, so x is not a constant. The left-hand side is a member
		// expression here, not an identifier, so the plain check below never sees it.
		if m, ok := n.Left.Expr.(*ast.MemberExpression); ok && m.Object != nil {
			if oid, ok := m.Object.Expr.(*ast.Identifier); ok {
				c.poisoned[oid.ToId()] = true
			}
		}
		if id, ok := n.Left.Expr.(*ast.Identifier); ok {
			// Only a PLAIN `=` defines a value. A compound assignment (`x += y`) makes x depend on its own
			// previous value, so it is not a constant however constant the right-hand side looks.
			if n.Operator.String() == "=" {
				v, ok2 := EvalConstExpr(n.Right)
				c.note(id.ToId(), v, ok2)
			} else {
				c.poisoned[id.ToId()] = true
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

// VisitUpdateExpression poisons anything touched by ++ or --.
//
// Without this, a loop counter declared `var i = 0` is collected as the constant 0 and every `i` in the
// loop body is rewritten to 0 — producing `MV(rc, 0)` and the nonsense `0++`. It was visible in the
// deobfuscated output of three real decoder loops before this guard existed.
func (c *constCollector) VisitUpdateExpression(n *ast.UpdateExpression) {
	if n.Operand != nil {
		if id, ok := n.Operand.Expr.(*ast.Identifier); ok {
			c.poisoned[id.ToId()] = true
		}
	}
	n.VisitChildrenWith(c.V)
}

// constFoldPass substitutes known constant identifiers and folds the arithmetic that exposes.
type constFoldPass struct {
	ast.NoopVisitor
	consts    map[ast.Id]float64
	Subs      int
	Folds     int
	inBinding bool
}

// VisitAssignExpression must not rewrite the assignment TARGET. Folding `Ep = …` into `148 = …` is
// invalid JavaScript, and the generated source then fails to re-parse — which is exactly how this was
// found. The target's CHILDREN are still folded when it is a member expression, so `a[Ep] = x` becomes
// `a[148] = x` as intended.
func (p *constFoldPass) VisitAssignExpression(n *ast.AssignExpression) {
	if n.Left != nil {
		if _, isIdent := n.Left.Expr.(*ast.Identifier); !isIdent {
			n.Left.VisitWith(p.V)
		}
	}
	if n.Right != nil {
		n.Right.VisitWith(p.V)
	}
}

// VisitUpdateExpression leaves `i++` alone for the same reason: `5++` is not valid.
func (p *constFoldPass) VisitUpdateExpression(n *ast.UpdateExpression) {}

// VisitVariableDeclarator avoids rewriting a declaration into `var 5 = 5`.
func (p *constFoldPass) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	if n.Initializer != nil {
		n.Initializer.VisitWith(p.V)
	}
}

func (p *constFoldPass) VisitExpression(n *ast.Expression) {
	n.VisitChildrenWith(p.V)
	switch e := n.Expr.(type) {
	case *ast.Identifier:
		if v, ok := p.consts[e.ToId()]; ok {
			n.Expr = &ast.NumberLiteral{Value: v}
			p.Subs++
		}
	case *ast.BinaryExpression, *ast.UnaryExpression:
		if v, ok := EvalConstExpr(n); ok {
			n.Expr = &ast.NumberLiteral{Value: v}
			p.Folds++
		}
		_ = e
	}
}

// FoldConstants (step 04) resolves constant identifiers and folds constant arithmetic.
func FoldConstants(src string) (string, error) {
	out, _, _, err := foldConstantsCounted(src)
	return out, err
}

// foldConstantsCounted also reports how many constants were known and how many nodes changed — a fold
// that silently does nothing is the failure mode worth asserting against.
func foldConstantsCounted(src string) (out string, known, changed int, err error) {
	prog, perr := parser.ParseFile(src)
	if perr != nil {
		return "", 0, 0, fmt.Errorf("parse: %w", perr)
	}
	// Scope-resolve FIRST. Without it every binding is keyed by bare name, and these scripts reuse names
	// aggressively across scopes — `LX` is arithmetic in one function and `Ll[O5]` in another, `cN` is both
	// a string table and an unrelated dispatch local. Keyed by name alone those collide, the conflicting
	// definitions poison each other, and genuinely-constant names go unresolved. resolver.Resolve stamps
	// each identifier with its ScopeContext so ToId() distinguishes them.
	resolver.Resolve(prog)
	var consts map[ast.Id]float64
	// Iterate to a fixpoint. The constants form a DAG — `ED=cT+Qc` only becomes constant once cT and Qc
	// have been substituted and the arithmetic folded — so one pass resolves only the leaves. Each round
	// makes the next layer visible; the script's chains are shallow, so this converges quickly.
	const maxRounds = 20
	for round := 0; round < maxRounds; round++ {
		consts = collectConstants(prog)
		p := &constFoldPass{consts: consts}
		p.V = p
		prog.VisitWith(p.V)
		if p.Subs+p.Folds == 0 {
			break
		}
		changed += p.Subs + p.Folds
	}
	return generator.Generate(prog), len(consts), changed, nil
}
