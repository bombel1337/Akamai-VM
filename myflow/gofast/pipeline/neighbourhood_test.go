package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func loadSolve(t *testing.T, p string) *CheckSolve {
	t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Skip(err)
	}
	var cap struct{ Script string }
	if err := json.Unmarshal(raw, &cap); err != nil {
		t.Fatal(err)
	}
	s, err := SolveChecks(cap.Script)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func universeVals() []float64 {
	out := make([]float64, 0, len(universe))
	for _, u := range universe {
		var v float64
		fmt.Sscan(u, &v)
		out = append(out, v)
	}
	return out
}

// nth returns the n'th check of a solve across the inline||nested concatenation, plus a setter.
func withCheck(base *CheckSolve, n int, c *SolvedCheck) CheckSolve {
	p := *base
	if n < len(base.Inline) {
		in := append([]SolvedCheck{}, base.Inline...)
		if c == nil {
			in = append(in[:n], in[n+1:]...)
		} else {
			in[n] = *c
		}
		p.Inline = in
		return p
	}
	k := n - len(base.Inline)
	ne := append([]SolvedCheck{}, base.Nested...)
	if c == nil {
		ne = append(ne[:k], ne[k+1:]...)
	} else {
		ne[k] = *c
	}
	p.Nested = ne
	return p
}

// TestRefusingNeighbourhood asks how FAR the refusing deliveries are from a delivery that resolves, in
// edits to the extracted check set. Distance 1 covers every way a single extraction mistake could look:
// one check invented, one missed, one op misread, one operand misread. Distance 2 covers two missed checks.
//
// The Aq landing verifies every hit, so this cannot fit a wrong answer; and TestInjectionHarnessPositiveControl
// shows the same machinery recovers a deliberately deleted check 6/6 times, so a zero here is informative
// rather than a silent harness failure.
func TestRefusingNeighbourhood(t *testing.T) {
	vals := universeVals()
	ops := []byte{'+', '-', '*', '/'}
	for _, p := range []string{"../sensor-values-key-fixed.json", "../sensor-values-auth-baseline.json"} {
		base := loadSolve(t, p)
		n := len(base.Inline) + len(base.Nested)
		if _, _, _, err := base.Din(); err == nil {
			// key-fixed resolves since cont.42c (its "refusal" was a misread Aq key).
			t.Logf("%s resolves already — not a refusing fixture, skipped", p)
			continue
		}
		land := func(s CheckSolve) bool {
			_, _, _, err := s.Din()
			return err == nil
		}
		var d1remove, d1op, d1val, d2inject int
		for i := 0; i < n; i++ {
			if land(withCheck(base, i, nil)) {
				d1remove++
			}
			cur := base.Inline
			k := i
			if i >= len(base.Inline) {
				cur, k = base.Nested, i-len(base.Inline)
			}
			for _, o := range ops {
				if o == cur[k].Op {
					continue
				}
				c := SolvedCheck{Op: o, Arms: cur[k].Arms, Pos: cur[k].Pos}
				if land(withCheck(base, i, &c)) {
					d1op++
				}
			}
			for _, v := range vals {
				if v == cur[k].Arms[0] {
					continue
				}
				c := SolvedCheck{Op: cur[k].Op, Arms: []float64{v}, Pos: cur[k].Pos}
				if land(withCheck(base, i, &c)) {
					d1val++
				}
			}
		}
		// Two missed checks, both nested (the permutation search places them at any nested position).
		for _, o1 := range ops {
			for _, v1 := range vals {
				for _, o2 := range ops {
					for _, v2 := range vals {
						probe := *base
						probe.Nested = append(append([]SolvedCheck{}, base.Nested...),
							SolvedCheck{Op: o1, Arms: []float64{v1}},
							SolvedCheck{Op: o2, Arms: []float64{v2}})
						if land(probe) {
							d2inject++
						}
					}
				}
			}
		}
		t.Logf("%s (%d checks)", p, n)
		t.Logf("   remove one check      : %d landing(s) / %d", d1remove, n)
		t.Logf("   change one op         : %d landing(s) / %d", d1op, n*3)
		t.Logf("   change one operand    : %d landing(s) / %d", d1val, n*(len(vals)-1))
		t.Logf("   inject TWO checks     : %d landing(s) / %d", d2inject, len(ops)*len(vals)*len(ops)*len(vals))
	}
}
