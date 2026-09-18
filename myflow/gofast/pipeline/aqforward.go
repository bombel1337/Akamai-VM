package pipeline

import (
	"encoding/binary"
	"math"
)

// aqforward.go reads the Aq key table by walking FORWARD from the permutation tables.
//
// WHY A SECOND READER. ExtractAqTable scans for the `<htOp> 00` separators and reads each entry
// BACKWARDS at a guessed alignment, because a marker byte sits between the operand and the separator on
// some entries and not others. Two alignments are tried and the first plausible read wins, which is a
// coin flip whenever both decode inside the key band — its own KNOWN LIMITATION comment says so. The
// cost is not a missing key but a SHIFTED table: a dropped first entry and a junk one appended moves
// every key one position, and position is exactly what selects the din candidate. Measured:
//
//	vendor_f3_dump  backward [201809366 2835357804 69945825 2450536011 157548]  -> Ht[3], truth is Ht[2]
//	                forward  [15336359 201809366 2835357804 69945825 2450536011] -> Ht[2] = truth
//	7gKJ8zKs…       backward [150613 161593]                (2 of 5 keys)
//	                forward  [4718592 268631 14119858 23651342 5550271] -> Ht[3] = truth
//
// Forward parsing has no alignment to guess: an entry starts where the previous one's separator ended,
// so the operand width is settled by whether the separator actually follows it.

// aqEntryFiller is how many marker bytes may sit between an operand and its separator, or between the
// opcode and its operand. Observed: zero or one on every delivery examined; two is slack.
const aqEntryFiller = 2

// extractAqTableForward returns the delivery's Aq keys in push order, or nil when the run does not
// parse cleanly into exactly `want` contiguous entries.
//
// Contiguity is the whole validation: every byte from the end of the permutation tables to the last
// separator has to belong to an entry. A reader that may skip bytes can silently start mid-table, which
// is the shift this exists to prevent.
func extractAqTableForward(code []byte, htOp int, want int) []float64 {
	hits := DelimitPermTable(code, dinPermLen)
	if len(hits) == 0 || want <= 0 {
		return nil
	}
	start := hits[len(hits)-1].Off + 4*dinPermLen
	if start >= len(code) {
		return nil
	}
	// The run does not always begin at the first byte after the tables: a delivery may emit an array
	// build or a short push first. Try each start offset and keep the first that yields `want`
	// contiguous entries, which pins the run by shape rather than by assuming where it begins.
	for from := start; from < len(code)-3 && from < start+64; from++ {
		if keys := aqRunAt(code, byte(htOp), from, want); keys != nil {
			return keys
		}
	}
	return nil
}

// aqRunAt reads exactly `want` contiguous entries beginning at `pos`, or nil.
func aqRunAt(code []byte, htOp byte, pos int, want int) []float64 {
	var keys []float64
	for len(keys) < want {
		v, next, ok := aqEntryAt(code, htOp, pos)
		if !ok {
			return nil
		}
		keys = append(keys, v)
		pos = next
	}
	return keys
}

// aqEntryAt decodes one entry at pos: an opcode byte, an operand of either width with up to
// aqEntryFiller marker bytes on either side, then the `<htOp> 00` separator.
//
// The float64 reading is tried first: a misaligned float64 lands far outside the key band and rejects
// itself, while a misaligned int32 often stays inside it.
func aqEntryAt(code []byte, htOp byte, pos int) (float64, int, bool) {
	for lead := 1; lead <= 1+aqEntryFiller; lead++ {
		for _, width := range []int{8, 4} {
			operand := pos + lead
			if operand+width > len(code) {
				continue
			}
			var v float64
			if width == 8 {
				v = math.Float64frombits(binary.BigEndian.Uint64(code[operand : operand+width]))
			} else {
				v = float64(int32(binary.BigEndian.Uint32(code[operand : operand+width])))
			}
			if !aqPlausibleKey(v) {
				continue
			}
			for trail := 0; trail <= aqEntryFiller; trail++ {
				sep := operand + width + trail
				if sep+1 < len(code) && code[sep] == htOp && code[sep+1] == 0 {
					return v, sep + 2, true
				}
			}
		}
	}
	return 0, 0, false
}

// sameFloats reports whether have already holds a table equal to want, so one reading is not offered
// twice when both readers agree.
func sameFloats(have [][]float64, want []float64) bool {
	for _, h := range have {
		if len(h) != len(want) {
			continue
		}
		same := true
		for i := range h {
			if h[i] != want[i] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// aqPlausibleKey is ExtractAqTable's magnitude window: keys run from ~1e4 to ~1e13 and are integers.
func aqPlausibleKey(v float64) bool {
	a := math.Abs(v)
	return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1e4 && a <= 1e13 && v == math.Trunc(v)
}
