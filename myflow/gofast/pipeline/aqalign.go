package pipeline

import (
	"encoding/binary"
	"math"
)

// aqalign.go resolves ExtractAqTable's KNOWN LIMITATION — two plausible operand alignments at one entry —
// on corroborated evidence, as a FALLBACK only (RE_STATE cont.42c).
//
// Each Aq entry is followed by `<htOp> 00`. On some entries a marker byte sits between the operand and that
// separator, shifting the operand one byte earlier. Where both alignments decode to a plausible key the
// shipped reader takes the unshifted one, which is wrong on p7H's second key:
//
//	sep@543  unshifted -1167179732 (op byte 102)   shifted 1723493952 (op byte 190)   byte before sep = 44
//
// 1723493952 is exactly the accumulator the delivery's checks produce in its own dvc order, and at that
// position it names the delivery's TRUE din, read from the payload the session posted.
//
// Rule: read an ambiguous entry shifted only when BOTH hold —
//   - the byte before its separator is a marker byte seen on an UNAMBIGUOUS shifted entry (float64 entries
//     are never ambiguous, and the marker is width-independent, so they can teach it), and
//   - the shifted read's push-opcode byte also occurs on a different entry of the same width.
//
// Scored against every delivery with a known true din (aqalign_test.go): it keeps every true din the
// shipped reader gets and adds p7H. It is NOT a replacement, because it also moves keys on two resolving
// deliveries (NN7, wk7) at positions no ground truth covers — so it is consulted only after the shipped
// table has landed nowhere, where it cannot change an answer that exists today.
func extractAqTableCorroborated(code []byte, htOp int) []float64 {
	hits := DelimitPermTable(code, dinPermLen)
	if len(hits) == 0 {
		return nil
	}
	plausible := func(v float64) bool {
		a := math.Abs(v)
		return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
	}
	// Same anchoring as ExtractAqTable. Tables with no float64 anchor use its contiguity fallback, which
	// this rule does not cover, so they get no alternative reading.
	start := hits[len(hits)-1].Off + 4*dinPermLen
	anchor := -1
	for k := start; k+9 <= len(code); k++ {
		if plausible(math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))) {
			anchor = k
			break
		}
	}
	if anchor < 0 {
		return nil
	}
	if start = anchor - 4; start < 0 {
		start = 0
	}
	type cand struct {
		v     float64
		opAt  int
		isF64 bool
		d, s  int
	}
	var entries [][]cand
	for s := start; s+1 < len(code) && len(entries) < len(hits); s++ {
		if int(code[s]) != htOp || code[s+1] != 0 {
			continue
		}
		var cs []cand
		for _, d := range []int{0, 1} {
			if s-9-d >= 0 {
				if v := math.Float64frombits(binary.BigEndian.Uint64(code[s-8-d : s-d])); plausible(v) {
					cs = append(cs, cand{v, s - 9 - d, true, d, s})
				}
			}
		}
		if len(cs) == 0 {
			for _, d := range []int{0, 1} {
				if s-5-d >= 0 {
					if v := float64(int32(binary.BigEndian.Uint32(code[s-4-d : s-d]))); plausible(v) {
						cs = append(cs, cand{v, s - 5 - d, false, d, s})
					}
				}
			}
		}
		if len(cs) > 0 {
			entries = append(entries, cs)
		}
	}
	markers := map[byte]bool{}
	for _, cs := range entries {
		if len(cs) == 1 && cs[0].d == 1 {
			markers[code[cs[0].s-1]] = true
		}
	}
	out := make([]float64, 0, len(entries))
	for _, cs := range entries {
		v := cs[0].v
		if len(cs) > 1 {
			for _, c := range cs {
				if c.d != 1 || !markers[code[c.s-1]] {
					continue
				}
				for _, other := range entries {
					if other[0].s == c.s {
						continue
					}
					for _, o := range other {
						if o.isF64 == c.isF64 && code[o.opAt] == code[c.opAt] {
							v = c.v
						}
					}
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// altAqDiffers reports whether any program's corroborated Aq reading differs from the shipped one — the only
// case in which the fallback could change a result, so the only case worth a second solve.
func (s *CheckSolve) altAqDiffers() bool {
	for _, code := range s.Programs {
		hits := DelimitPermTable(code, dinPermLen)
		if len(hits) == 0 {
			continue
		}
		alt := extractAqTableCorroborated(code, hits[0].Op)
		if alt == nil {
			continue
		}
		ship := ExtractAqTable(code, hits[0].Op)
		if len(alt) != len(ship) {
			return true
		}
		for i := range alt {
			if alt[i] != ship[i] {
				return true
			}
		}
	}
	return false
}
