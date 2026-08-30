package pipeline

import (
	"sort"

	"github.com/t14raptor/go-fast/ast"
	"github.com/t14raptor/go-fast/parser"
)

// cfgtrace.go recovers the EXECUTION ORDER of a control-flow-flattened dispatcher.
//
// Why this exists: the din permutation is chosen by `din = Ht[Aq.indexOf(Z6d)]` (RE_STATE cont.81), Z6d is
// an accumulator built by a dozen anti-tamper checks (cont.86/87), and the accumulator's value depends on
// the ORDER those checks run in. Source order is not execution order — the script is flattened into
//
//	for (state; state != 160; state) switch (state) { case N: { …; state = M; } }
//
// so the order is a walk of a state graph. Three attempts to SEARCH for an order that fits the known answer
// all failed (cont.82: 186M combinations; cont.88: 11! x divisor pairs), which is what makes recovering the
// real order the remaining route.
//
// This finds the dispatchers and their state graphs. It does not evaluate the checks' conditions, so where
// a case can branch to more than one successor both edges are reported and the caller decides.

// StateEdge is one possible successor of a dispatcher state.
//
// Transitions come in two forms and BOTH are used heavily. Absolute (`state = 528`) is the obvious one;
// relative (`state += 207`, `state -= 14`) is the one that matters — modelling only absolute assignments
// left 97 of the oracle dispatcher's 186 states with no successor at all, which is most of the graph.
type StateEdge struct {
	To          int // absolute target, or the delta when Relative
	Relative    bool
	Conditional bool // the assignment sits inside an if/else, so the edge is not always taken
}

// resolve returns the successor state of `from` under this edge.
func (e StateEdge) resolve(from int) int {
	if e.Relative {
		return from + e.To
	}
	return e.To
}

// Dispatcher is one flattened state machine: the variable it switches on and its state graph.
type Dispatcher struct {
	Var    string
	States map[int][]StateEdge
	// AccOps holds, per state, the integrity-accumulator mutations that state performs, in source order
	// within the case. Walking the state graph and concatenating these gives the EXECUTION order of the
	// anti-tamper checks — the thing three separate searches failed to guess (RE_STATE cont.82/88).
	AccOps map[int][]IntegrityOp
	// Order is the sequence of states visited from Entry while every step has exactly one successor.
	// It stops at the first state that branches, since past that point the path depends on runtime values.
	Entry int
	Order []int
}

type dispatchScan struct {
	ast.NoopVisitor
	found []*Dispatcher
	acc   string // accumulator variable to record per state; empty to skip
}

// stateVarOf names the variable a switch dispatches on, covering both shapes the script uses:
//
//	switch (nxd)                            a plain identifier
//	switch (j2t["I1dp"] = j2t["dvc"])       regenerator: an assignment over a MEMBER path
//
// The second is where the integrity checks actually live. Handling only identifiers found two dispatchers
// carrying zero accumulator operations between them (RE_STATE cont.94).
func stateVarOf(e *ast.Expression) (string, bool) {
	switch x := e.Expr.(type) {
	case *ast.Identifier:
		return string(x.Name), true
	case *ast.AssignExpression:
		// `j2t["I1dp"] = j2t["dvc"]` — the STATE is the right-hand member, the left is a bookkeeping copy.
		return memberPath(x.Right)
	case *ast.MemberExpression:
		return memberPath(e)
	}
	return "", false
}

// memberPath renders `obj["prop"]` / `obj.prop` as "obj.prop" so it can be compared like a variable name.
func memberPath(e *ast.Expression) (string, bool) {
	m, ok := e.Expr.(*ast.MemberExpression)
	if !ok || m.Object == nil {
		return "", false
	}
	obj, ok := m.Object.Expr.(*ast.Identifier)
	if !ok {
		return "", false
	}
	switch p := m.Property.Prop.(type) {
	case *ast.Identifier:
		return string(obj.Name) + "." + string(p.Name), true
	case *ast.ComputedProperty:
		if p.Expr == nil {
			return "", false
		}
		if lit, ok := p.Expr.Expr.(*ast.StringLiteral); ok {
			return string(obj.Name) + "." + lit.Value, true
		}
	}
	return "", false
}

// nextStates collects `<v> = <int>` assignments inside a statement, noting which are conditional.
type assignScan struct {
	ast.NoopVisitor
	v      string
	edges  []StateEdge
	inCond int
}

func (a *assignScan) VisitIfStatement(n *ast.IfStatement) {
	a.inCond++
	n.VisitChildrenWith(a.V)
	a.inCond--
}

func (a *assignScan) VisitAssignExpression(n *ast.AssignExpression) {
	n.VisitChildrenWith(a.V)
	rel, sign := false, 1
	switch n.Operator.String() {
	case "=":
	case "+=":
		rel = true
	case "-=":
		rel, sign = true, -1
	default:
		return
	}
	name, ok := lhsName(n.Left)
	if !ok || name != a.v {
		return
	}
	num, ok := n.Right.Expr.(*ast.NumberLiteral)
	if !ok {
		return
	}
	a.edges = append(a.edges, StateEdge{
		To: sign * int(toFloat(num.Value)), Relative: rel, Conditional: a.inCond > 0,
	})
}

func (d *dispatchScan) VisitForStatement(n *ast.ForStatement) {
	n.VisitChildrenWith(d.V)
	d.consider(n.Body)
}

// VisitWhileStatement catches the regenerator form, `while (1) switch (j2t["I1dp"] = j2t["dvc"])`, which is
// where six of the oracle's twelve integrity checks live.
func (d *dispatchScan) VisitWhileStatement(n *ast.WhileStatement) {
	n.VisitChildrenWith(d.V)
	d.consider(n.Body)
}

func (d *dispatchScan) consider(body *ast.Statement) {
	if body == nil {
		return
	}
	sw := findSwitch(body)
	if sw == nil || sw.Discriminant == nil {
		return
	}
	name, ok := stateVarOf(sw.Discriminant)
	if !ok {
		return
	}
	disp := &Dispatcher{Var: name, States: map[int][]StateEdge{}, AccOps: map[int][]IntegrityOp{}, Entry: -1}
	for _, c := range sw.Body {
		if c.Test == nil {
			continue
		}
		num, ok := c.Test.Expr.(*ast.NumberLiteral)
		if !ok {
			continue
		}
		state := int(toFloat(num.Value))
		as := &assignScan{v: name}
		as.V = as
		for i := range c.Consequent {
			c.Consequent[i].VisitWith(as.V)
		}
		disp.States[state] = as.edges
		if d.acc != "" {
			ops := &accScan{count: map[string]int{}, ops: map[string][]IntegrityOp{}}
			ops.V = ops
			for i := range c.Consequent {
				c.Consequent[i].VisitWith(ops.V)
			}
			if got := ops.ops[d.acc]; len(got) > 0 {
				disp.AccOps[state] = got
			}
		}
	}
	if len(disp.States) >= 4 {
		d.found = append(d.found, disp)
	}
}

// findSwitch returns the first switch statement inside a statement, unwrapping blocks.
func findSwitch(s *ast.Statement) *ast.SwitchStatement {
	switch st := s.Stmt.(type) {
	case *ast.SwitchStatement:
		return st
	case *ast.BlockStatement:
		for i := range st.List {
			if sw := findSwitch(&st.List[i]); sw != nil {
				return sw
			}
		}
	}
	return nil
}

// FindDispatchers locates every flattened state machine in a script.
func FindDispatchers(src, accumulator string) ([]*Dispatcher, error) {
	prog, err := parser.ParseFile(src)
	if err != nil {
		return nil, err
	}
	d := &dispatchScan{acc: accumulator}
	d.V = d
	prog.VisitWith(d.V)
	sort.Slice(d.found, func(i, j int) bool { return len(d.found[i].States) > len(d.found[j].States) })
	return d.found, nil
}

// Walk follows the state graph from `entry` for as long as each state has exactly ONE unconditional
// successor, and returns the states visited in order.
//
// It deliberately stops at the first branch rather than guessing: which way a conditional edge goes depends
// on an environment probe, and picking one would reintroduce exactly the assumption that has already
// produced three wrong answers.
func (d *Dispatcher) Walk(entry int, limit int) []int {
	var order []int
	seen := map[int]bool{}
	for s := entry; !seen[s] && len(order) < limit; {
		edges, ok := d.States[s]
		if !ok {
			break
		}
		seen[s] = true
		order = append(order, s)
		var next []StateEdge
		for _, e := range edges {
			if !e.Conditional {
				next = append(next, e)
			}
		}
		if len(next) != 1 {
			break
		}
		s = next[0].resolve(s)
	}
	return order
}

// OrderedAccOps walks the dispatcher from `entry` and returns the accumulator mutations in EXECUTION order,
// together with the states visited.
//
// This is the whole point of the file. The accumulator's value depends on the order its dozen checks run
// in, source order is not execution order, and three separate searches for an order that fits the known
// answer all failed. Recovering the order from the state graph replaces guessing with reading.
func (d *Dispatcher) OrderedAccOps(entry, limit int) ([]IntegrityOp, []int) {
	states := d.Walk(entry, limit)
	var ops []IntegrityOp
	for _, s := range states {
		ops = append(ops, d.AccOps[s]...)
	}
	return ops, states
}

// EntryCandidates lists states that no other state transitions into — the places a walk can start.
func (d *Dispatcher) EntryCandidates() []int {
	targeted := map[int]bool{}
	for from, edges := range d.States {
		for _, e := range edges {
			targeted[e.resolve(from)] = true
		}
	}
	var out []int
	for s := range d.States {
		if !targeted[s] {
			out = append(out, s)
		}
	}
	sort.Ints(out)
	return out
}

// lhsName renders an assignment target as a comparable name, for identifiers and member paths alike.
func lhsName(e *ast.Expression) (string, bool) {
	if id, ok := e.Expr.(*ast.Identifier); ok {
		return string(id.Name), true
	}
	return memberPath(e)
}
