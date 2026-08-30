package pipeline

import (
	"strconv"
	"strings"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// integritychecks.go extracts the accumulator's guarded checks from the AST.
//
// WHY THIS REPLACES THE REGEX APPROACH. Every attempt to reconstruct Z6d has failed at the same place: the
// check set came from regex-matching deobfuscated TEXT, which silently
//
//   - dropped checks whose operand is a call result (the "/RZ" divisors),
//   - merged adjacent groups that share an operator (`*123/*5` with `*333/*875` came out as one 5-site
//     group, and the second check was lost),
//   - lost the third arm of some checks, and
//   - produced 11 checks where the delivery has 12 — the `+2222` check vanished entirely on cap2.
//
// An arithmetic chain missing a check cannot reproduce anything, which is why the reconstruction
// (cont.113), the branch enumeration (cont.113) and the Aq synthesis (cont.119) all failed identically.
//
// The checks have one consistent shape, so the AST can capture it exactly:
//
//	try { if (cond) { ACC op= A } else { …; ACC op= B } } catch (e) { …; ACC op= C }
//
// Each arm is recorded separately, with its operand kept as structured data rather than a text fragment.

// Operand is one check arm's right-hand side.
type Operand struct {
	Literal  bool    // a numeric literal
	Value    float64 // set when Literal
	TableRef bool    // a member lookup like tb[56]
	Table    string  // the object name
	Index    int     // the index
	Call     bool    // a call result (the "RZ" divisors) — not statically resolvable
	Text     string  // source-ish rendering, for diagnostics
}

// IntegrityCheck is one guarded mutation of the accumulator.
type IntegrityCheck struct {
	Op       byte // '+', '-', '*', '/'
	IfArm    *Operand
	ElseArm  *Operand
	CatchArm *Operand
	Order    int // document order, assigned on the way down
	// Pos is the try-statement's source offset. It is what separates the checks that run INLINE in the
	// declaring function from the ones in nested functions that run afterwards — the split is by position
	// relative to the accumulator's declaration (RE_STATE cont.106), and without it the execution order
	// cannot be reconstructed at all.
	Pos int
}

type checkScan struct {
	ast.NoopVisitor
	acc    string
	checks []IntegrityCheck
	n      int
}

// ExtractIntegrityChecks returns the accumulator's guarded checks in document order.
//
// `acc` is the accumulator's identifier — use ExtractIntegrityOps to find it by shape first.
func ExtractIntegrityChecks(src, acc string) ([]IntegrityCheck, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, err
	}
	s := &checkScan{acc: acc}
	s.V = s
	prog.VisitWith(s.V)
	return s.checks, nil
}

// VisitTryStatement captures one check: the if/else inside the try body plus the catch arm.
//
// Recording happens on the way DOWN so the slice comes out in document order. Sorting afterwards is not an
// option — the parser leaves position Idx zero on these nodes, which is what made an earlier attempt at
// ordering silently no-op (RE_STATE cont.87).
func (s *checkScan) VisitTryStatement(n *ast.TryStatement) {
	var c IntegrityCheck
	found := false

	if n.Body != nil {
		for i := range n.Body.List {
			if iff := findIf(&n.Body.List[i]); iff != nil {
				if op, o := s.armOperand(iff.Consequent); o != nil {
					c.Op, c.IfArm, found = op, o, true
				}
				if iff.Alternate != nil {
					if op, o := s.armOperand(iff.Alternate); o != nil {
						c.Op, c.ElseArm, found = op, o, true
					}
				}
				break
			}
		}
	}
	if n.Catch != nil && n.Catch.Body != nil {
		var st ast.Statement
		st.Stmt = n.Catch.Body
		if op, o := s.armOperand(&st); o != nil {
			c.Op, c.CatchArm, found = op, o, true
		}
	}
	if found {
		c.Order = s.n
		c.Pos = int(n.Try)
		s.n++
		s.checks = append(s.checks, c)
	}
	n.VisitChildrenWith(s.V)
}

// armOperand finds the accumulator mutation inside one arm and returns its operator and operand.
func (s *checkScan) armOperand(st *ast.Statement) (byte, *Operand) {
	if st == nil {
		return 0, nil
	}
	f := &armScan{acc: s.acc}
	f.V = f
	st.VisitWith(f.V)
	return f.op, f.operand
}

type armScan struct {
	ast.NoopVisitor
	acc     string
	op      byte
	operand *Operand
}

func (a *armScan) VisitAssignExpression(n *ast.AssignExpression) {
	if a.operand != nil {
		return // first mutation in the arm is the check's own
	}
	id, ok := n.Left.Expr.(*ast.Identifier)
	if !ok || string(id.Name) != a.acc {
		n.VisitChildrenWith(a.V)
		return
	}
	switch n.Operator.String() {
	case "+=":
		a.op = '+'
	case "-=":
		a.op = '-'
	case "*=":
		a.op = '*'
	case "/=":
		a.op = '/'
	case "=":
		// The expanded form `ACC = ACC <op> X`, and the rounding form `ACC = round(ACC / X)`.
		// InlineOperators rewrites compound assignments into the first of these, so matching only the
		// compound form loses most checks after deobfuscation.
		if op, rhs := unwrapSelfOp(n.Right, a.acc); rhs != nil {
			a.op = op
			a.operand = operandOf(rhs)
			return
		}
		n.VisitChildrenWith(a.V)
		return
	default:
		n.VisitChildrenWith(a.V)
		return
	}
	a.operand = operandOf(n.Right)
}

// unwrapSelfOp matches `ACC <op> X` and `<anything>(ACC / X)`, returning the operator and X.
func unwrapSelfOp(e *ast.Expression, acc string) (byte, *ast.Expression) {
	if e == nil {
		return 0, nil
	}
	switch x := e.Expr.(type) {
	case *ast.BinaryExpression:
		if id, ok := x.Left.Expr.(*ast.Identifier); ok && string(id.Name) == acc {
			switch x.Operator.String() {
			case "+":
				return '+', x.Right
			case "-":
				return '-', x.Right
			case "*":
				return '*', x.Right
			case "/":
				return '/', x.Right
			}
		}
	case *ast.CallExpression:
		// A rounding call wrapping the division: Math.ceil(ACC / X).
		for i := range x.ArgumentList {
			if op, rhs := unwrapSelfOp(&x.ArgumentList[i], acc); rhs != nil {
				return op, rhs
			}
		}
	}
	return 0, nil
}

// operandOf renders an arm's right-hand side as structured data.
func operandOf(e *ast.Expression) *Operand {
	if e == nil {
		return nil
	}
	switch x := e.Expr.(type) {
	case *ast.NumberLiteral:
		return &Operand{Literal: true, Value: toFloat(x.Value), Text: "literal"}
	case *ast.MemberExpression:
		o := &Operand{Text: "member"}
		if obj, ok := x.Object.Expr.(*ast.Identifier); ok {
			o.Table = string(obj.Name)
		}
		if p, ok := x.Property.Prop.(*ast.ComputedProperty); ok && p.Expr != nil {
			if num, ok := p.Expr.Expr.(*ast.NumberLiteral); ok {
				o.TableRef = true
				o.Index = int(toFloat(num.Value))
				return o
			}
		}
		return o
	case *ast.CallExpression:
		return &Operand{Call: true, Text: "call"}
	}
	return &Operand{Text: "expr"}
}

// findIf returns the first if-statement in a statement, unwrapping blocks.
func findIf(st *ast.Statement) *ast.IfStatement {
	switch x := st.Stmt.(type) {
	case *ast.IfStatement:
		return x
	case *ast.BlockStatement:
		for i := range x.List {
			if f := findIf(&x.List[i]); f != nil {
				return f
			}
		}
	}
	// Deliberately NOT recursing into a nested TryStatement: that try is its own check and
	// VisitTryStatement will reach it independently. Recursing made the outer try capture the inner
	// try's `if`, emitting the same check twice — once complete and once with no else/catch arm.
	return nil
}

// String renders an operand compactly for logs.
func (o *Operand) String() string {
	if o == nil {
		return "-"
	}
	switch {
	case o.Literal:
		return trimFloat(o.Value)
	case o.TableRef:
		return o.Table + "[" + itoaSimple(o.Index) + "]"
	case o.Call:
		return "call()"
	}
	return o.Text
}

func itoaSimple(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func trimFloat(f float64) string {
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(f, 'f', -1, 64), "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}
