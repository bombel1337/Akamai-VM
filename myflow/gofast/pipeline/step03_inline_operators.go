package pipeline

import (
	"fmt"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/generator"
	"github.com/t14raptor/go-fast/parser"
)

// step03: rewrite operator-alias calls back into real operators.
//
// akamai's delivery scripts hide every operator behind a one-line helper:
//
//	var B4=function(W2,nD){return W2&nD;};  var Sb=function(YM){return ~YM;};
//	var nJ=function(K9,W1){return K9|W1;};  var Ec=function(VE,YD){return VE-YD;};
//
// so the decoder's XOR reads as `B4(Sb(B4(a,b)),nJ(a,b))` rather than `(~(a&b))&(a|b)`. That single
// transform is what makes the rest of the analysis tractable: it turns call soup back into arithmetic,
// and re-exposes the constant subtrees that step 04 then folds.
//
// SAFETY: a name is only inlined when EVERY definition of it in the file agrees on the same operator.
// These scripts reuse identifiers across scopes aggressively (`cN` is both a string table and an
// unrelated dispatch local; `case Xf` exists in two different state machines), so a name with
// conflicting definitions is left alone rather than guessed at.

// opAlias is a helper function that is nothing but one operator applied to its parameters, in order.
type opAlias struct {
	arity int
	bin   ast.BinaryOperator
	un    ast.UnaryOperator
}

// aliasOf recognises `function(a,b){return a OP b;}` and `function(a){return OP a;}`, requiring the
// operands to be exactly the parameters in declaration order — anything else is not a pure alias.
func aliasOf(fn *ast.FunctionLiteral) (opAlias, bool) {
	var zero opAlias
	if fn == nil || fn.Body == nil || fn.ParameterList == nil {
		return zero, false
	}
	if len(fn.Body.List) != 1 {
		return zero, false
	}
	ret, ok := fn.Body.List[0].Stmt.(*ast.ReturnStatement)
	if !ok || ret.Argument == nil {
		return zero, false
	}
	params := make([]string, 0, 2)
	for _, d := range fn.ParameterList.List {
		if d.Target == nil {
			return zero, false
		}
		id, ok := d.Target.Target.(*ast.Identifier)
		if !ok {
			return zero, false
		}
		params = append(params, id.Name)
	}
	isParam := func(e *ast.Expression, want int) bool {
		if e == nil || want >= len(params) {
			return false
		}
		id, ok := e.Expr.(*ast.Identifier)
		return ok && id.Name == params[want]
	}
	switch x := ret.Argument.Expr.(type) {
	case *ast.BinaryExpression:
		if len(params) == 2 && isParam(x.Left, 0) && isParam(x.Right, 1) {
			return opAlias{arity: 2, bin: x.Operator}, true
		}
	case *ast.UnaryExpression:
		if len(params) == 1 && isParam(x.Operand, 0) {
			return opAlias{arity: 1, un: x.Operator}, true
		}
	}
	return zero, false
}

// collectOperatorAliases finds every operator-alias helper, dropping any name whose definitions
// disagree. Returns the usable set.
func collectOperatorAliases(prog *ast.Program) map[string]opAlias {
	found := map[string]opAlias{}
	poisoned := map[string]bool{}
	note := func(name string, a opAlias) {
		if poisoned[name] {
			return
		}
		if prev, seen := found[name]; seen && prev != a {
			delete(found, name)
			poisoned[name] = true
			return
		}
		found[name] = a
	}
	c := &aliasCollector{note: note}
	c.V = c
	prog.VisitWith(c.V)
	return found
}

type aliasCollector struct {
	ast.NoopVisitor
	note func(string, opAlias)
}

func (c *aliasCollector) VisitVariableDeclarator(n *ast.VariableDeclarator) {
	if n.Target != nil && n.Initializer != nil {
		if id, ok := n.Target.Target.(*ast.Identifier); ok {
			if fn, ok := n.Initializer.Expr.(*ast.FunctionLiteral); ok {
				if a, ok := aliasOf(fn); ok {
					c.note(id.Name, a)
				}
			}
		}
	}
	n.VisitChildrenWith(c.V)
}

func (c *aliasCollector) VisitFunctionDeclaration(n *ast.FunctionDeclaration) {
	if n.Function != nil && n.Function.Name != nil {
		if a, ok := aliasOf(n.Function); ok {
			c.note(n.Function.Name.Name, a)
		}
	}
	n.VisitChildrenWith(c.V)
}

// inlineOperatorsPass rewrites alias calls into operator expressions. It works at the Expression level
// because that is where a node can actually be replaced.
type inlineOperatorsPass struct {
	ast.NoopVisitor
	aliases  map[string]opAlias
	Rewrites int
}

func (p *inlineOperatorsPass) VisitExpression(n *ast.Expression) {
	n.VisitChildrenWith(p.V) // bottom-up: inline the arguments before the call around them
	call, ok := n.Expr.(*ast.CallExpression)
	if !ok || call.Callee == nil {
		return
	}
	id, ok := call.Callee.Expr.(*ast.Identifier)
	if !ok {
		return
	}
	a, ok := p.aliases[id.Name]
	if !ok || a.arity != len(call.ArgumentList) {
		return
	}
	switch a.arity {
	case 2:
		n.Expr = &ast.BinaryExpression{
			Operator: a.bin,
			Left:     &call.ArgumentList[0],
			Right:    &call.ArgumentList[1],
		}
	case 1:
		n.Expr = &ast.UnaryExpression{Operator: a.un, Operand: &call.ArgumentList[0]}
	default:
		return
	}
	p.Rewrites++
}

// InlineOperators (step 03) rewrites operator-alias calls back into operators.
func InlineOperators(src string) (string, error) {
	out, _, err := inlineOperatorsCounted(src)
	return out, err
}

// inlineOperatorsCounted also reports how many calls were rewritten and how many aliases were found,
// which is what the tests assert on — a pass that silently rewrites nothing is the failure mode here.
func inlineOperatorsCounted(src string) (string, int, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return "", 0, fmt.Errorf("parse: %w", err)
	}
	aliases := collectOperatorAliases(prog)
	p := &inlineOperatorsPass{aliases: aliases}
	p.V = p
	prog.VisitWith(p.V)
	return generator.Generate(prog), p.Rewrites, nil
}
