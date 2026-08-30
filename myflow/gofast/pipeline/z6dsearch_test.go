package pipeline

import (
	"math"
	"testing"
)

// step applies one accumulator mutation the way JavaScript would.
type step struct {
	op  byte    // '+', '-', '*', '/'  ('/' is Math.round(acc / v), the shape the division checks use)
	v   float64 // operand
	tag string
}

func (s step) apply(acc float64) float64 {
	switch s.op {
	case '+':
		return acc + s.v
	case '-':
		return acc - s.v
	case '*':
		return acc * s.v
	case '/':
		if s.v == 0 {
			return math.NaN()
		}
		// Math.CEIL, not round. Confirmed against two measured transitions in the 592574 delivery with
		// the divisors now resolved (RE_STATE cont.114):
		//   333 / 1.73 = 192.4855 -> ceil 193 (round gives 192)   [measured 193]
		//   193 / 1.67 = 115.569  -> ceil 116 (round gives 116)   [measured 116]
		// The first transition is the discriminating one, and round is wrong there.
		return math.Ceil(acc / s.v)
	}
	return acc
}

// TestSolveAccumulator searches for the evaluation that reproduces the observed Z6d.
//
// Everything below is READ from the delivery, not assumed (cont.105):
//
//	init                          C7m = 1
//	nested  (offset < the decl)   +17  -555  *123  *5  *111
//	inline  (offset > the decl)   /RZ1  +RZ2  /2  *333  *77  -999
//
// The PASS branch of each check is its `if` arm, since an untampered script satisfies every check. The six
// inline checks run in source order inside the declaring function. The five nested ones live in functions
// that close over the accumulator and are invoked later, so their relative order is unknown — 5! = 120.
//
// Two operands remain unknown: the divisor and addend supplied by `Fm[…]()` calls (the "RZ" values of
// cont.101). They are searched over a modest range rather than guessed.
//
// This is the search eight earlier attempts could not run: they had no operand values, no init, and above
// all no target to check against.
func TestSolveAccumulator(t *testing.T) {
	const target = 1946357489427.0

	nested := []step{
		{'+', 17, "+17"},
		{'-', 555, "-555"},
		{'*', 123, "*123"},
		{'*', 5, "*5"},
		{'*', 111, "*111"},
	}
	// inline order is fixed by source position; RZ1/RZ2 are filled in by the search.
	inlineWith := func(rz1, rz2 float64) []step {
		return []step{
			{'/', rz1, "/RZ1"},
			{'+', rz2, "+RZ2"},
			{'/', 2, "/2"},
			{'*', 333, "*333"},
			{'*', 77, "*77"},
			{'-', 999, "-999"},
		}
	}

	perms := permutations([]int{0, 1, 2, 3, 4})
	t.Logf("nested orderings: %d", len(perms))

	type solution struct {
		order      []int
		rz1, rz2   float64
		nestedLast bool
	}
	var found []solution

	// The nested block is invoked after the declaring function returns, but nothing proves it runs after
	// ALL six inline checks — the calls could land anywhere in that sequence. Allow the block to be
	// inserted at any of the 7 positions rather than only at the two ends.
	const rzMax = 200
	ns := make([]step, 5)
	seq := make([]step, 0, 11)
	for _, p := range perms {
		for i, k := range p {
			ns[i] = nested[k]
		}
		for insert := 0; insert <= 6; insert++ {
			for rz1 := 1; rz1 <= rzMax; rz1++ {
				for rz2 := 0; rz2 <= rzMax; rz2++ {
					is := inlineWith(float64(rz1), float64(rz2))
					seq = seq[:0]
					seq = append(seq, is[:insert]...)
					seq = append(seq, ns...)
					seq = append(seq, is[insert:]...)
					acc := 1.0
					for _, s := range seq {
						acc = s.apply(acc)
					}
					if acc == target {
						found = append(found, solution{append([]int{}, p...), float64(rz1), float64(rz2), insert == 6})
						t.Logf(">>> HIT: insert=%d rz1=%d rz2=%d", insert, rz1, rz2)
					}
				}
			}
		}
	}

	if len(found) == 0 {
		t.Logf("no exact solution with RZ1,RZ2 <= %d in either block placement", rzMax)
		t.Log("    -> either an operand is still wrong, a check is missing, or the two blocks interleave")
		t.Log("       rather than running as whole units. The trajectory read (breakpoints at each site)")
		t.Log("       settles it directly; see cont.105 for the capture recipe.")
		return
	}
	for i, s := range found {
		if i >= 10 {
			t.Logf("(%d more solutions)", len(found)-10)
			break
		}
		var names []string
		for _, k := range s.order {
			names = append(names, nested[k].tag)
		}
		t.Logf(">>> SOLUTION: nested order %v, RZ1=%.0f, RZ2=%.0f, nestedLast=%v",
			names, s.rz1, s.rz2, s.nestedLast)
	}
}

func permutations(in []int) [][]int {
	if len(in) <= 1 {
		return [][]int{append([]int{}, in...)}
	}
	var out [][]int
	for i := range in {
		rest := make([]int, 0, len(in)-1)
		rest = append(rest, in[:i]...)
		rest = append(rest, in[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]int{in[i]}, p...))
		}
	}
	return out
}
