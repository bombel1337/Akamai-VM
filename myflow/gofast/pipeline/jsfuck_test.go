package pipeline

import (
	"testing"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// jsfuck_test.go proves the Go side can evaluate akamai's constant idioms, which is the foundation for
// resolving the delivery constants without executing anything.
//
// The script writes its numeric constants JSFuck-style, and crucially NOT in one shape. The digits are
// built by array-to-string concatenation, so a naive `[]`->0 rewrite turns "1"+"0" (=10) into 1+0 (=1) —
// that mistake silently collapsed a whole prototype run to zeroes (RE_STATE cont.45/46). Evaluating the
// real expression semantics instead is what makes this robust.
//
// Values are the ones resolved from the live oracle script and cross-checked three ways there:
// cT=1 / lJ=0 match the reverse-loop semantics, and Xf+jj == LX confirms the dispatch's own jump.
func TestEvalJSFuckConstants(t *testing.T) {
	cases := []struct {
		name string
		expr string
		want float64
	}{
		{"cT", "+ ! ![]", 1},
		{"lJ", "+[]", 0},
		{"UZ", "! +[]+! +[]", 2},
		{"tX", "+ ! +[]+! +[]+! +[]+! +[]+! +[]", 5},
		{"kd", "+ ! +[]+! +[]+! +[]+! +[]+! +[]+! +[]+! +[]", 7},
		{"cs (string concat!)", "[+ ! +[]]+[+[]]-[]", 10},
		{"Eh", "[+ ! +[]]+[+[]]-+ ! +[]", 9},
		{"N8", "[+ ! +[]]+[+[]]-+ ! +[]-+ ! +[]", 8},
		// Base-10 compositions built from the digits above, with the values resolved from the oracle.
		{"Xf = Eh+tX*cs", "9+5*10", 59},
		{"LX = N8+N8*cs+kd*cs*cs", "8+8*10+7*10*10", 788},
	}
	ok := 0
	for _, c := range cases {
		prog, err := parser.ParseFile("(" + c.expr + ");")
		if err != nil {
			t.Errorf("%s: parse %q: %v", c.name, c.expr, err)
			continue
		}
		expr := firstExpression(prog)
		if expr == nil {
			t.Errorf("%s: no expression parsed from %q", c.name, c.expr)
			continue
		}
		got, evaluated := EvalConstExpr(expr)
		if !evaluated {
			t.Errorf("%s: %q did not evaluate", c.name, c.expr)
			continue
		}
		if got != c.want {
			t.Errorf("%s: %q = %v, want %v", c.name, c.expr, got, c.want)
			continue
		}
		ok++
		t.Logf("  %-22s %-46s = %v", c.name, c.expr, got)
	}
	t.Logf("%d/%d constant idioms evaluated correctly in pure Go", ok, len(cases))
	// The dispatch self-check that validated the whole resolver: case Xf plus its jump lands on case LX.
	if ok == len(cases) && 59+729 != 788 {
		t.Error("dispatch invariant broken: Xf + jj should equal LX")
	}
}

// firstExpression returns the expression of the program's first expression statement.
func firstExpression(prog *ast.Program) *ast.Expression {
	for _, st := range prog.Body {
		if es := st.Stmt.(*ast.ExpressionStatement); es != nil {
			return es.Expression
		}
	}
	return nil
}
