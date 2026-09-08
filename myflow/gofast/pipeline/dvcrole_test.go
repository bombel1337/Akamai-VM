package pipeline

import (
	"fmt"
	"strings"
	"testing"
)

// dvcrole_test.go pins the call-site classifier on SYNTHETIC sources, one per role.
//
// dvcexecorder_test.go already proves the rule end to end on real captures, but it cannot say WHICH shape
// broke when a delivery stops classifying — the whole corpus just goes quiet at once. These cases are the
// executable version of the shape table in dvcorder.go: each is a minimal source built around the literal
// call-site text observed in a real delivery, so a failure names the shape directly.
//
// They also pin the SAFETY property, which the corpus cannot demonstrate because every capture currently
// classifies: an unrecognised shape and a duplicate role must both REFUSE. That matters more than the
// happy path. A wrong order among commuting checks reaches the same Z6d, so the arithmetic cannot catch
// it and a wrong dvc would ship silently; refusing costs a 422 instead.

// synthOwner wraps a check body in a function definition plus the call sites that give it its role. The
// check sits at a known offset so classifyCheckRole can be pointed straight at it.
func synthOwner(callSites string) (src string, checkPos int) {
	const def = "var owner = function() { AQ.push(1); if (!flag) { try { "
	head := "var other = function() { return 1; };\n" + def
	body := "acc = acc * 2222; } catch (e) {} } };\n"
	return head + body + callSites, len(head)
}

func TestClassifyCheckRoleShapes(t *testing.T) {
	cases := []struct {
		name  string
		calls string
		want  checkRole
	}{
		{
			// `…, 134, 37, 5)], !!{}); L47(1); var IB7` — called with an argument, and referenced from
			// event handlers. Runs first.
			name:  "arg-call",
			calls: "if (x !== y) { owner(); f(0); }\nreg(1, function() { return owner; });\nowner(1); var q = 2;\n",
			want:  roleArgCall,
		},
		{
			// `var hWY = X2(); BmY(); pK7 = X2(` plus `function() { return BmY; }`
			name:  "thunk + bare",
			calls: "reg(1, function() { return owner; });\nvar a = X2(); owner(); b = X2();\n",
			want:  roleGetterBare,
		},
		{
			// `…} } Xl7(); nr7 = tT7(` — a bare statement call and nothing else.
			name:  "bare, no thunk",
			calls: "if (z) { } owner(); nr7 = tT7();\n",
			want:  roleBare,
		},
		{
			// `var hS7 = tT7(); var Qd7 =` and `Xl7(); nr7 = tT7();` — always assigned, never a statement.
			name:  "assigned, no thunk",
			calls: "var hS7 = owner(); var Qd7 = 1;\nXl7(); nr7 = owner();\n",
			want:  roleAssigned,
		},
		{
			// `…]); } var KK7 = Sp7(); var jr7 =` plus `function() { return Sp7; }`
			name:  "thunk + assigned",
			calls: "reg(2, function() { return owner; });\nvar KK7 = owner(); var jr7 = 3;\n",
			want:  roleGetterAssigned,
		},
		{
			// `…, J17()]), PT(14, [vT()[c` — only ever evaluated inside an argument list. Runs last.
			name:  "argument position only",
			calls: "PT(14, [vT()[c(1)](701, 0), owner()]), PT(15, [q()]);\n",
			want:  roleArgPos,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, pos := synthOwner(tc.calls)
			got, ev, ok := classifyCheckRole(src, pos)
			if !ok {
				t.Fatalf("refused to classify: %s", ev)
			}
			if got != tc.want {
				t.Errorf("role = %d, want %d (%s)", got, tc.want, ev)
			}
		})
	}
}

// TestClassifyCheckRoleRefuses covers the shapes that must NOT be guessed at.
func TestClassifyCheckRoleRefuses(t *testing.T) {
	t.Run("owner never mentioned again", func(t *testing.T) {
		// Defined and never called: no shape at all, so no position in the execution order.
		src, pos := synthOwner("var unrelated = 1;\n")
		if got, ev, ok := classifyCheckRole(src, pos); ok {
			t.Errorf("classified an uncalled owner as role %d (%s); it must refuse", got, ev)
		}
	})

	t.Run("no enclosing function", func(t *testing.T) {
		src := "acc = acc * 2222;\n"
		if got, ev, ok := classifyCheckRole(src, len(src)-1); ok {
			t.Errorf("classified a check with no owner as role %d (%s); it must refuse", got, ev)
		}
	})
}

// TestNestedExecOrderRefusesOnDrift is the safety property: an order is produced only when every nested
// check classifies AND every role is distinct.
func TestNestedExecOrderRefusesOnDrift(t *testing.T) {
	// Two owners with the SAME call-site shape. Their relative order is genuinely unknowable from the
	// source, so returning either one would be a coin flip.
	var sb strings.Builder
	positions := make([]int, 0, 2)
	for _, name := range []string{"ownerA", "ownerB"} {
		head := fmt.Sprintf("var %s = function() { AQ.push(1); if (!f) { try { ", name)
		sb.WriteString(head)
		positions = append(positions, sb.Len())
		sb.WriteString("acc = acc * 2222; } catch (e) {} } };\n")
		sb.WriteString(fmt.Sprintf("var r = %s(); var s = 1;\n", name)) // both "assigned, no thunk"
	}
	s := &CheckSolve{
		Src: sb.String(),
		Nested: []SolvedCheck{
			{Op: '*', Arms: []float64{2222}, Pos: positions[0]},
			{Op: '*', Arms: []float64{333}, Pos: positions[1]},
		},
	}
	if order, ok := nestedExecOrder(s); ok {
		t.Errorf("returned order %v for two checks sharing a role; it must refuse", order)
	}
	why := s.NestedOrderDiagnostic()
	if why == "" {
		t.Error("NestedOrderDiagnostic() is empty on a refusal; the note must name the cause")
	}
	if !strings.Contains(why, "role") {
		t.Errorf("diagnostic does not explain the collision: %q", why)
	}
	t.Logf("diagnostic: %s", why)
}
