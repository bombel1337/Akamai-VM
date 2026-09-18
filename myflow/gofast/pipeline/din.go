package pipeline

import (
	"fmt"
	"math"
)

// din.go predicts a delivery's `din` field order from the script source alone — no browser, no JS
// executed (RE_STATE cont.122-125, verified on 7 captures across 4 deliveries).
//
// The algorithm, every step measured rather than assumed:
//
//  1. Find the integrity accumulator by shape and its declaration's init value (SolveChecks).
//  2. Resolve every check's IF arm — a clean environment passes all of them (cont.112/122).
//  3. Apply the inline checks in source order, then enumerate the nested orderings. Keep whichever
//     lands the accumulator on a value in the program's Aq region. That is SELF-VERIFYING: no oracle
//     is needed, because Aq is a table of the legal end states.
//  4. The matched value's push position gives the index into Ht, the delivery's five baked candidate
//     tables (cont.116), and `din = Ht[idx]`.
//
// Commuting operations leave the ORDER underdetermined, but every ordering in a commuting class yields
// the same accumulator value, so din is unaffected — it was correct on the first ordering for all seven
// captures. dvc is the constant that needs the order pinned; see dvc.go.

// PredictDin derives a delivery's din permutation from its script.
//
// It returns the permutation, the Ht index it came from, and the Z6d value that selected it. An error
// means the delivery does not resolve — callers must NOT substitute another delivery's din, which is
// structurally fatal however good the field values are.
func PredictDin(raw string) ([]int, int, float64, error) {
	s, err := SolveChecks(raw)
	if err != nil {
		return nil, -1, 0, err
	}
	return s.Din()
}

// Din runs step 3-4 on an already-solved check set.
//
// When the delivery computes its accumulator's initialiser rather than stating it, the starting value is
// SOLVED from the Aq keys first (DeriveInits) instead of being assumed. Every derived value already
// reproduces a key exactly, so this widens what can be resolved without weakening what a resolution means.
func (s *CheckSolve) Din() ([]int, int, float64, error) {
	// A DERIVED init is verified only by the Aq landing, so it is accepted only when that landing is
	// UNANIMOUS: every starting value DeriveInits offers that lands must select the same din.
	//
	// ErrInitNotReadable used to refuse this class outright, on the evidence that a derived init had once
	// produced a confidently wrong din (vendor_f3_dump: computed Aq[1], truth Aq[2]). That was the
	// BACKWARD Aq reader dropping the first key and shifting every index by one, not the derivation:
	// with the forward reading offered (checksolve.go) the same delivery derives its true din. The
	// unanimity rule keeps the protection the old guard was reaching for — a coincidental landing that
	// disagrees with another derivation is refused rather than shipped.
	if s.InitAssumed {
		var (
			din   []int
			idx   int
			z6d   float64
			found bool
		)
		for _, init := range s.DeriveInits(64) {
			probe := *s
			probe.Init, probe.InitAssumed, probe.InitLiteralAbsent = init, false, false
			got, gotIdx, gotZ, err := probe.Din()
			if err != nil {
				continue
			}
			if found && gotIdx != idx {
				return nil, -1, 0, fmt.Errorf("%w: derived initialisers disagree (Ht %d and %d)",
					ErrInitNotReadable, idx, gotIdx)
			}
			din, idx, z6d, found = got, gotIdx, gotZ, true
		}
		if found {
			return din, idx, z6d, nil
		}
		if s.InitLiteralAbsent {
			return nil, -1, 0, ErrInitNotReadable
		}
	}
	perms := permutations(s.nestedIndices())
	for _, pt := range s.ProgramTables() {
		var (
			res    []int
			resIdx int
			resZ   float64
			found  bool
		)
		// Enumerate candidate arms (only unresolved divisions have more than one) alongside the nested
		// orderings. The Aq match settles both at once: it is the verification, not a heuristic.
		s.walkArms(func(choice []int) bool {
			for _, perm := range perms {
				v, _ := s.apply(choice, perm)
				if math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				for pos, val := range pt.Aq {
					if val != v && val != -v {
						continue
					}
					// Push position -> Ht index (the outer MKARRAY reverses).
					idx := len(pt.Cands) - 1 - pos
					if idx >= 0 && idx < len(pt.Cands) {
						res, resIdx, resZ, found = pt.Cands[idx], idx, v, true
						return true
					}
				}
			}
			return false
		})
		if found {
			return res, resIdx, resZ, nil
		}
	}
	// Fallback, reached only after the shipped Aq table landed nowhere: re-read its ambiguous entries with
	// the corroborated alignment (aqalign.go, cont.42c). A delivery that resolves has returned above, so this
	// cannot move an existing answer. The landing still has to happen, and on the corpus it turns exactly
	// one refusal (p7H) into that delivery's true din.
	if !s.aqCorroborated && s.altAqDiffers() {
		probe := *s
		probe.aqCorroborated = true
		if din, idx, z6d, err := probe.Din(); err == nil {
			return din, idx, z6d, nil
		}
	}
	if !s.HasAq() {
		return nil, -1, 0, ErrNoAqTable
	}
	return nil, -1, 0, ErrNoMatch
}
