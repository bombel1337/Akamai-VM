package pipeline

import (
	"testing"
)

// TestFactorTheAccumulator factors the observed Z6d against the multipliers the delivery's own integrity
// checks use.
//
// Structure (cont.104 + the deobfuscated op dump): each check is an if/else that applies one constant on
// PASS and another on FAIL. The multiplicative pairs recovered from the live 553403-byte delivery are
//
//	*123 / *5      *5 / *87       *111 / *749
//	*333 / *875    *77 / *842
//
// plus additive/subtractive checks (+76, +219, -555, -982, -32, …) and divisions.
//
// An untampered script should take the PASS branch of every check, so Z6d ought to be reachable as a
// product of one constant from each multiplicative pair, adjusted by the additive terms. Factoring the
// observed value says which multipliers are actually in it — this is the first time that question can be
// asked at all, because until cont.104 there was no observed value to factor.
func TestFactorTheAccumulator(t *testing.T) {
	const target = 1946357489427

	// Full prime factorisation.
	n := int64(target)
	var primes []int64
	for p := int64(2); p*p <= n; p++ {
		for n%p == 0 {
			primes = append(primes, p)
			n /= p
		}
	}
	if n > 1 {
		primes = append(primes, n)
	}
	t.Logf("target = %d", target)
	t.Logf("prime factorisation: %v", primes)

	// Which of the checks' own constants divide it?
	consts := []int64{2, 5, 32, 76, 77, 87, 111, 123, 219, 333, 555, 749, 842, 875, 982}
	var divides, doesnt []int64
	for _, c := range consts {
		if int64(target)%c == 0 {
			divides = append(divides, c)
		} else {
			doesnt = append(doesnt, c)
		}
	}
	t.Logf("constants that DIVIDE the target : %v", divides)
	t.Logf("constants that do NOT divide it  : %v", doesnt)

	// The multiplicative pairs, as recovered. For each, report which side divides — that is a direct read
	// of which branch the untampered script took, IF the accumulator is a pure product of them.
	pairs := [][2]int64{{123, 5}, {5, 87}, {111, 749}, {333, 875}, {77, 842}}
	t.Log("multiplicative pairs (which branch divides the target):")
	for _, p := range pairs {
		a, b := int64(target)%p[0] == 0, int64(target)%p[1] == 0
		switch {
		case a && b:
			t.Logf("  *%d / *%d : BOTH divide", p[0], p[1])
		case a:
			t.Logf("  *%d / *%d : only *%d", p[0], p[1], p[0])
		case b:
			t.Logf("  *%d / *%d : only *%d", p[0], p[1], p[1])
		default:
			t.Logf("  *%d / *%d : NEITHER divides", p[0], p[1])
		}
	}

	// Can the target be written as a product of a subset of the multipliers times some remainder?
	// Greedily divide out every multiplier that fits, and report what is left.
	rem := int64(target)
	var used []int64
	for _, c := range []int64{842, 875, 749, 333, 123, 111, 87, 77, 5} {
		for rem%c == 0 {
			rem /= c
			used = append(used, c)
		}
	}
	t.Logf("after dividing out multipliers %v, remainder = %d", used, rem)
	if rem == 1 {
		t.Log(">>> the accumulator is EXACTLY a product of the check multipliers — no additive residue")
	} else {
		t.Log("    a residue remains, so additive/subtractive checks and/or divisions are involved,")
		t.Log("    which means order matters and the value cannot be read off by factoring alone")
	}
}
