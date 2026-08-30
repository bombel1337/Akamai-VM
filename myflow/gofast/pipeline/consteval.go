package pipeline

import (
	"math"
	"strconv"
	"strings"

	"github.com/t14raptor/go-fast/ast"
)

// consteval.go evaluates constant JavaScript expressions with real coercion semantics.
//
// It exists because akamai's delivery scripts write every numeric constant JSFuck-style, and NOT in one
// shape. Two families appear, and they need genuinely different handling:
//
//	+ ! +[]                      -> 1     unary chain over an empty array
//	[+ ! +[]]+[+[]]-[]           -> 10    "1" + "0" as STRINGS, then subtracted as numbers
//
// The second is why pattern-matching fails and why the library's ext.CastToNumber is not enough (it folds
// literals only, which is what pipeline step 04's TODO was pointing at). Rewriting `[]`->0 textually turns
// "1"+"0" = 10 into 1+0 = 1, silently, and every constant derived from it collapses — that mistake cost a
// full prototype run (RE_STATE cont.45/46). Modelling ToPrimitive/ToNumber/ToString properly is both
// simpler to reason about and correct by construction.
//
// Scope is deliberately narrow: literals, arrays, and the unary/binary operators these scripts actually
// use. Anything else returns unknown rather than guessing.

// jsValue is the subset of the JS value domain these constant expressions need.
type jsValue struct {
	kind jsKind
	num  float64
	str  string
	arr  []jsValue
	b    bool
}

type jsKind int

const (
	jsUndefined jsKind = iota
	jsNull
	jsBool
	jsNumber
	jsString
	jsArray
)

// toPrimitive is ToPrimitive with a default hint. Arrays stringify by joining with "," — which is what
// makes `[1]+[0]` produce "10" rather than 1.
func (v jsValue) toPrimitive() jsValue {
	if v.kind != jsArray {
		return v
	}
	parts := make([]string, len(v.arr))
	for i, e := range v.arr {
		if e.kind == jsUndefined || e.kind == jsNull {
			parts[i] = "" // Array.prototype.join renders null/undefined as empty
			continue
		}
		parts[i] = e.toString()
	}
	return jsValue{kind: jsString, str: strings.Join(parts, ",")}
}

func (v jsValue) toString() string {
	switch v.kind {
	case jsString:
		return v.str
	case jsNumber:
		return formatJSNumber(v.num)
	case jsBool:
		if v.b {
			return "true"
		}
		return "false"
	case jsNull:
		return "null"
	case jsArray:
		return v.toPrimitive().str
	default:
		return "undefined"
	}
}

func (v jsValue) toNumber() float64 {
	switch v.kind {
	case jsNumber:
		return v.num
	case jsBool:
		if v.b {
			return 1
		}
		return 0
	case jsNull:
		return 0
	case jsString:
		s := strings.TrimSpace(v.str)
		if s == "" {
			return 0
		}
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return n
	case jsArray:
		return v.toPrimitive().toNumber()
	default:
		return math.NaN()
	}
}

func (v jsValue) toBool() bool {
	switch v.kind {
	case jsBool:
		return v.b
	case jsNumber:
		return v.num != 0 && !math.IsNaN(v.num)
	case jsString:
		return v.str != ""
	case jsArray:
		return true // every object is truthy, including []
	default:
		return false
	}
}

// formatJSNumber renders a float the way JS String(n) does for the integral values these scripts use.
func formatJSNumber(f float64) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	if f == math.Trunc(f) && !math.IsInf(f, 0) && math.Abs(f) < 1e21 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// EvalConstExpr evaluates a constant expression, returning ok=false for anything it cannot resolve
// (identifiers, calls, member access — deliberately, so callers never act on a guess).
func EvalConstExpr(expr *ast.Expression) (float64, bool) {
	v, ok := evalValue(expr)
	if !ok {
		return 0, false
	}
	n := v.toNumber()
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	return n, true
}

func evalValue(expr *ast.Expression) (jsValue, bool) {
	if expr == nil || expr.Expr == nil {
		return jsValue{}, false
	}
	switch e := expr.Expr.(type) {
	case *ast.NumberLiteral:
		return jsValue{kind: jsNumber, num: toFloat(e.Value)}, true
	case *ast.StringLiteral:
		return jsValue{kind: jsString, str: e.Value}, true
	case *ast.BooleanLiteral:
		return jsValue{kind: jsBool, b: e.Value}, true
	case *ast.NullLiteral:
		return jsValue{kind: jsNull}, true
	case *ast.ArrayLiteral:
		out := jsValue{kind: jsArray}
		for i := range e.Value {
			ev, ok := evalValue(&e.Value[i])
			if !ok {
				return jsValue{}, false
			}
			out.arr = append(out.arr, ev)
		}
		return out, true
	case *ast.UnaryExpression:
		return evalUnary(e)
	case *ast.BinaryExpression:
		return evalBinary(e)
	}
	return jsValue{}, false
}

func evalUnary(e *ast.UnaryExpression) (jsValue, bool) {
	v, ok := evalValue(e.Operand)
	if !ok {
		return jsValue{}, false
	}
	switch e.Operator.String() {
	case "+":
		return jsValue{kind: jsNumber, num: v.toNumber()}, true
	case "-":
		return jsValue{kind: jsNumber, num: -v.toNumber()}, true
	case "!":
		return jsValue{kind: jsBool, b: !v.toBool()}, true
	case "~":
		return jsValue{kind: jsNumber, num: float64(^toInt32(v.toNumber()))}, true
	case "void":
		return jsValue{kind: jsUndefined}, true
	}
	return jsValue{}, false
}

func evalBinary(e *ast.BinaryExpression) (jsValue, bool) {
	l, ok := evalValue(e.Left)
	if !ok {
		return jsValue{}, false
	}
	r, ok := evalValue(e.Right)
	if !ok {
		return jsValue{}, false
	}
	op := e.Operator.String()
	if op == "+" {
		// The one operator with dual semantics: if either side is a string after ToPrimitive it
		// CONCATENATES. That is the whole trick behind `[1]+[0]` == "10".
		lp, rp := l.toPrimitive(), r.toPrimitive()
		if lp.kind == jsString || rp.kind == jsString {
			return jsValue{kind: jsString, str: lp.toString() + rp.toString()}, true
		}
		return jsValue{kind: jsNumber, num: lp.toNumber() + rp.toNumber()}, true
	}
	ln, rn := l.toNumber(), r.toNumber()
	switch op {
	case "-":
		return jsValue{kind: jsNumber, num: ln - rn}, true
	case "*":
		return jsValue{kind: jsNumber, num: ln * rn}, true
	case "/":
		return jsValue{kind: jsNumber, num: ln / rn}, true
	case "%":
		return jsValue{kind: jsNumber, num: math.Mod(ln, rn)}, true
	case "&":
		return jsValue{kind: jsNumber, num: float64(toInt32(ln) & toInt32(rn))}, true
	case "|":
		return jsValue{kind: jsNumber, num: float64(toInt32(ln) | toInt32(rn))}, true
	case "^":
		return jsValue{kind: jsNumber, num: float64(toInt32(ln) ^ toInt32(rn))}, true
	case "<<":
		return jsValue{kind: jsNumber, num: float64(toInt32(ln) << (toUint32(rn) & 31))}, true
	case ">>":
		return jsValue{kind: jsNumber, num: float64(toInt32(ln) >> (toUint32(rn) & 31))}, true
	}
	return jsValue{}, false
}

func toInt32(f float64) int32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return int32(uint32(int64(math.Trunc(f))))
}

func toUint32(f float64) uint32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return uint32(int64(math.Trunc(f)))
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return math.NaN()
}
