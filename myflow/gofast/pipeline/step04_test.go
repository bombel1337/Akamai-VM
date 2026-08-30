package pipeline

import (
	"github.com/t14raptor/go-fast/parser"
	"strings"
	"testing"
)

// TestFoldConstantsChain pins the real shape: JSFuck digit literals, named constants built from them,
// and an index expression that should end up as a plain number.
func TestFoldConstantsChain(t *testing.T) {
	src := `var cT=+ ! ![];var lJ=+[];var cs=[+ ! +[]]+[+[]]-[];var Qc=cT+cT;var ED=cT+Qc;var p5=ED+cT;` +
		`var out=cN[Qc*p5];var x=p7d[lJ];`
	got, known, changed, err := foldConstantsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("known=%d changed=%d\n%s", known, changed, got)
	if !strings.Contains(got, "cN[8]") {
		t.Errorf("Qc*p5 should fold to 8 (2*4):\n%s", got)
	}
	if !strings.Contains(got, "p7d[0]") {
		t.Errorf("lJ should fold to 0:\n%s", got)
	}
}

// TestFoldConstantsConflictingNamesAreLeftAlone: a name with disagreeing definitions must not be
// substituted. Getting this wrong is silent and poisons everything downstream.
func TestFoldConstantsConflictingNamesAreLeftAlone(t *testing.T) {
	src := `var K=1;var K=2;var z=arr[K];`
	got, _, _, err := foldConstantsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "arr[1]") || strings.Contains(got, "arr[2]") {
		t.Errorf("conflicting constant was substituted anyway:\n%s", got)
	}
}

// TestFoldConstantsNonConstAssignmentPoisons: if a name is ever assigned something non-constant it is
// not a constant, even if it also has a constant assignment somewhere.
func TestFoldConstantsNonConstAssignmentPoisons(t *testing.T) {
	src := `var K=5;K=someCall();var z=arr[K];`
	got, _, _, err := foldConstantsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "arr[5]") {
		t.Errorf("name reassigned from a call was still treated as constant:\n%s", got)
	}
}

// TestFoldConstantsLoopCounterNotFolded is a regression guard for a bug that produced visibly wrong
// output on real scripts: `var i = 0` looked like a constant, so every `i` in the loop body was rewritten
// to 0 and `i++` became the nonsense `0++`. A name mutated by ++/-- or a compound assignment is not a
// constant, whatever its initialiser says.
func TestFoldConstantsLoopCounterNotFolded(t *testing.T) {
	for _, src := range []string{
		`var i=0;while(i<s.length){out+=s.charCodeAt(i);i++;}`,
		`var j=0;for(;;){acc+=arr[j];j+=1;}`,
	} {
		got, _, _, err := foldConstantsCounted(src)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "0++") || strings.Contains(got, "charCodeAt(0)") || strings.Contains(got, "arr[0]") {
			t.Errorf("loop counter was folded to its initial value:\n%s", got)
		}
	}
}

// TestFoldConstantsArrayBindingNotFolded guards two related bugs seen on the real script.
//
//  1. `var rA = []` numifies to 0. Treating that as the constant 0 rewrote every later `rA[i] = x` into
//     `(0)[i] = x`, destroying the VM's program loader in the deobfuscated output.
//  2. `x[i] = v` mutates x, but the left-hand side is a member expression, so the identifier check never
//     saw it and x stayed "constant".
//
// Arrays must still evaluate INSIDE arithmetic — that is how the JSFuck digit constants work — so the
// third case pins that the fix did not over-correct.
func TestFoldConstantsArrayBindingNotFolded(t *testing.T) {
	got, _, _, err := foldConstantsCounted(`var rA=[];var h=0;rA[h]=s.charCodeAt(0);`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "(0)[") || strings.Contains(got, "0[h]") {
		t.Errorf("array binding was folded to 0:\n%s", got)
	}

	got, _, _, err = foldConstantsCounted(`var o={};o.p=1;var z=arr[o];`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "arr[0]") {
		t.Errorf("object binding was folded:\n%s", got)
	}

	// Not over-corrected: an array inside arithmetic still folds.
	got, _, _, err = foldConstantsCounted(`var cs=[+ ! +[]]+[+[]]-[];var z=arr[cs];`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "arr[10]") {
		t.Errorf("JSFuck digit constant should still fold to 10:\n%s", got)
	}
}

// TestFoldConstantsOutputReparses is the guard that catches whole classes of folding bugs at once: if the
// pass emits something that is not valid JavaScript, every later stage silently works on garbage.
//
// It found a real one — assignment TARGETS were being folded, turning `Ep = x` into `148 = x`.
func TestFoldConstantsOutputReparses(t *testing.T) {
	src := `var cT=+ ! ![];var Ep=cT+cT;Ep=Ep+cT;var a=[];var i=0;a[Ep]=1;i++;` +
		`switch(Ep){case cT:{a[i]=2;}break;}`
	got, _, _, err := foldConstantsCounted(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(got); err != nil {
		t.Errorf("folded output does not re-parse: %v\n%s", err, got)
	}
}
