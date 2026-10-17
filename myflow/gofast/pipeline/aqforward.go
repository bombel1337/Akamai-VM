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

// extractAqTableTight is a third reading for the runs both others mis-read because a key sits BELOW
// aqPlausibleKey's 1e4 floor. EIuHMgXB (2026-10-04) has 2398 as its first key, pushed as a bare int32:
//
//	03 00 00 09 5e | 40 00 | 03 00 16 68 a7 59 | 40 00 | 03 01 26 6a bc | 40 00 | …
//
// With 2398 unreadable, the forward reader started one byte early and accepted `00 03 00 00` (196608)
// with the true operand's low bytes taken as two filler bytes; the backward scan read `03 00 00 09`. Both
// shift nothing else, but entry 0 is the one whose position selects din, so the delivery refused.
//
// So this reading admits any non-zero integer key, and — since a lower floor admits more misaligned
// reads — it chooses by FIT rather than by first match: each entry takes its least-filler parse, and among
// all start offsets that yield `want` entries the run with the least total filler wins. The correct parse
// of every observed run has at most one marker byte per entry; a misalignment has to absorb operand bytes
// as filler to reach the separator. It is offered after the other two readings, and the Aq landing still
// has to verify it.
func extractAqTableTight(code []byte, htOp int, want int) []float64 {
	hits := DelimitPermTable(code, dinPermLen)
	if len(hits) == 0 || want <= 0 {
		return nil
	}
	return aqTightRun(code, byte(htOp), hits[len(hits)-1].Off+4*dinPermLen, want)
}

// aqTightRun tries every start offset in [start, start+64) and returns the `want`-entry run with the least
// total filler.
func aqTightRun(code []byte, htOp byte, start, want int) []float64 {
	var best []float64
	bestFiller := -1
	for from := start; from < len(code)-3 && from < start+64; from++ {
		var keys []float64
		pos, filler := from, 0
		for len(keys) < want {
			v, next, f, ok := aqEntryTight(code, htOp, pos)
			if !ok {
				break
			}
			keys, pos, filler = append(keys, v), next, filler+f
		}
		if len(keys) == want && (bestFiller < 0 || filler < bestFiller) {
			best, bestFiller = keys, filler
		}
	}
	return best
}

// aqEntryTight is aqEntryAt with the small-key window, returning the least-filler parse at pos and its
// filler count (marker bytes before plus after the operand).
func aqEntryTight(code []byte, htOp byte, pos int) (float64, int, int, bool) {
	var (
		bestV      float64
		bestNext   int
		bestFiller = -1
	)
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
			if !aqPlausibleSmallKey(v) {
				continue
			}
			for trail := 0; trail <= aqEntryFiller; trail++ {
				sep := operand + width + trail
				if sep+1 < len(code) && code[sep] == htOp && code[sep+1] == 0 {
					if f := lead - 1 + trail; bestFiller < 0 || f < bestFiller {
						bestV, bestNext, bestFiller = v, sep+2, f
					}
					break
				}
			}
		}
	}
	return bestV, bestNext, bestFiller, bestFiller >= 0
}

// aqPlausibleSmallKey is aqPlausibleKey without the 1e4 floor: any non-zero integer up to 1e13.
func aqPlausibleSmallKey(v float64) bool {
	a := math.Abs(v)
	return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= 1 && a <= 1e13 && v == math.Trunc(v)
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
