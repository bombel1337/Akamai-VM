package pipeline

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
)

// vmdisasm.go recovers the instruction boundaries of an akamai VM bytecode program whose OPCODE NUMBERING
// is unknown.
//
// Every delivery renumbers the VM's opcodes (RE_STATE cont.66): the same program compiled for two
// deliveries differs only in which byte stands for which instruction, so a decompiler built for one
// delivery reports `unknown op N` for every other. The repo's helper/opcodes.js is one such numbering.
//
// What does NOT change is the SHAPE of the instruction set. From helper/opcodes.js, every handler consumes
// a fixed number of operand bytes, and only these widths occur:
//
//	0 bytes  36 opcodes   (arithmetic, comparisons, stack ops, eof)
//	1 byte    7 opcodes   (30, 34, 61, 90, 118, 126, 144)
//	3 bytes   2 opcodes   (190, 231 — call)
//	4 bytes   3 opcodes   (48, 160 goto, 216 push-int)
//	5 bytes   2 opcodes   (13, 23 — conditional branches: readByte + readInt)
//	6 bytes   1 opcode    (97 — function literal: readByte, argc, entry)
//	string    2 opcodes   (186, 241 — a 2-byte big-endian length then that many chars)
//
// Notably there is NO 2-byte-operand opcode, which prunes hard.
//
// So the numbering can be attacked as a constraint problem rather than by finding the interpreter's
// dispatch (which is not a switch and not a handler array — both were searched for in the deobfuscated
// script and are absent). Assign each distinct byte one width such that a linear decode from offset 0
// lands EXACTLY on the end of the program.
//
// STATUS — read before relying on anything here:
//
//	WORKING   DetectStringOps. It identifies the delivery's two string opcodes from the readable text that
//	          follows them (0x8f and 0xa4 for the oracle delivery), matching a hand reading of the bytes.
//	WORKING   ExtractPermutations / ExtractDinCandidates. These pull the din permutation tables out of a
//	          program without needing any width assignment, and the oracle's real din IS candidate[1] of 5
//	          (TestDinIsAmongTheExtractedCandidates).
//	OBSOLETE  DisassembleUnknown. It solves for operand widths by constraint, which was only ever needed
//	          while the opcode numbering was unknown. cont.68 solved the numbering outright
//	          (vmopmap.go: canonical = (raw - base) mod 256), and the widths can then be READ from the
//	          interpreter's own handler bodies — count the reader calls, remembering that handlers reach
//	          the VM through captured locals as well as `this`, and that [129] is an indirect float64
//	          reader consuming 8 bytes. With that table both oracle programs decode with ZERO unknown
//	          opcodes, ending exactly on their last byte. Nothing needs to guess widths any more.
//
// A second correction to the assumptions above: helper/opcodes.js is an INCOMPLETE dump. It lists 53
// opcodes, several as empty stubs, and was generated from a vm_bundle.json that is not in this repo. This
// program contains `0e 17`, an array build whose length 23 is an IMMEDIATE, while the only array-build
// opcode the dump documents (187) takes its count off the stack. So the real instruction set is larger
// than the table, and the canonical width counts cannot serve as hard limits.

// OperandKind is how many bytes an opcode consumes after itself.
type OperandKind int

const (
	// OpStr marks the two string opcodes: a 2-byte big-endian length followed by that many bytes.
	OpStr OperandKind = -1
)

// canonicalWidths is the operand width of every opcode in helper/opcodes.js's numbering. It is the shape
// the unknown numbering must also have.
var canonicalWidths = map[int]OperandKind{
	2: 0, 11: 0, 20: 0, 39: 0, 41: 0, 52: 0, 58: 0, 69: 0, 70: 0, 73: 0, 74: 0, 77: 0,
	82: 0, 93: 0, 108: 0, 116: 0, 121: 0, 128: 0, 133: 0, 150: 0, 163: 0, 165: 0, 187: 0,
	188: 0, 196: 0, 198: 0, 199: 0, 208: 0, 222: 0, 225: 0, 229: 0, 233: 0, 237: 0, 242: 0,
	252: 0, 255: 0,
	30: 1, 34: 1, 61: 1, 90: 1, 118: 1, 126: 1, 144: 1,
	190: 3, 231: 3,
	48: 4, 160: 4, 216: 4,
	13: 5, 23: 5,
	97:  6,
	186: OpStr, 241: OpStr,
}

// candidateKinds are the widths an unknown opcode may take, most constrained first.
var candidateKinds = []OperandKind{0, 1, OpStr, 4, 5, 3, 6}

// Instruction is one decoded instruction: its opcode byte, its position, and its operand bytes.
type Instruction struct {
	PC     int
	Op     byte
	Kind   OperandKind
	Raw    []byte // operand bytes, excluding the opcode
	StrVal string // populated for OpStr
}

// Disassembly is a consistent decode of a program plus the width assignment that produced it.
type Disassembly struct {
	Widths map[byte]OperandKind
	Instrs []Instruction
}

// widthHistogram counts how many DISTINCT opcodes take each width.
func (d Disassembly) widthHistogram() map[OperandKind]int {
	h := map[OperandKind]int{}
	for _, k := range d.Widths {
		h[k]++
	}
	return h
}

// canonicalHistogram is the same count over helper/opcodes.js.
func canonicalHistogram() map[OperandKind]int {
	h := map[OperandKind]int{}
	for _, k := range canonicalWidths {
		h[k]++
	}
	return h
}

// shapeScore rates how closely an assignment's width histogram matches the canonical one. Lower is better.
// A real program uses only a subset of the instruction set, so an exact match is not expected — but a
// decode that needs, say, twelve distinct 6-byte opcodes is certainly wrong, because there is only one.
func (d Disassembly) shapeScore() int {
	want, got := canonicalHistogram(), d.widthHistogram()
	score := 0
	for _, k := range candidateKinds {
		if excess := got[k] - want[k]; excess > 0 {
			score += excess * 10 // using more distinct opcodes of a width than the VM HAS is impossible
		}
	}
	return score
}

// DisassembleUnknown finds decodes of a program whose opcode numbering is unknown.
//
// DOES NOT WORK YET on real programs — see the STATUS block at the top of this file. It is kept because
// the pieces it is built from are sound and reusable, and because the way it fails is itself the finding:
// no width assignment decodes the oracle program by walking linearly from 0 to len(code), which means the
// instructions are not laid out contiguously. Op 97 carries a function ENTRY OFFSET, so a correct decoder
// has to follow entries and decode reachable regions instead.
//
// The search is bounded by the instruction set's shape (canonicalHistogram plus capSlack). Some bound is
// essential: unbounded, the search collapses onto the degenerate "every byte is zero-operand" decode,
// which parses any input, consumes 92 distinct width-0 opcodes, and means nothing.
//
// It returns every consistent width assignment, best-shaped first, capped at `limit` results.
func DisassembleUnknown(code []byte, limit int) []Disassembly {
	var out []Disassembly
	widths := map[byte]OperandKind{}
	used := map[OperandKind]int{}

	// The caps come from helper/opcodes.js, which is an INCOMPLETE dump: it carries 53 opcodes, several of
	// them empty stubs, and it was generated from a vm_bundle.json that is not in the repo. Evidence that it
	// is partial: this program contains `0e 17` where 23 is an immediate array length, while the only
	// array-build opcode it documents (187) takes its count off the stack. So the real instruction set is
	// larger, and the canonical counts cannot be hard limits — using them as such makes the program
	// undecodable. They are applied with slack instead: enough to keep the degenerate all-zero-operand
	// decode out, loose enough to admit opcodes the dump never saw.
	caps := map[OperandKind]int{}
	for k, v := range canonicalHistogram() {
		caps[k] = v + capSlack[k]
	}

	// Pin the string opcodes before searching. They are the only variable-length instructions, so leaving
	// them free is what makes the search space explode: every wrong guess about where a string ends still
	// admits a shape-perfect decode of the remaining bytes. DetectStringOps identifies them from the
	// readable text that follows them, independently of any width assignment.
	for _, op := range DetectStringOps(code) {
		widths[op] = OpStr
		used[OpStr]++
	}

	var walk func(pc int) bool
	walk = func(pc int) bool {
		if pc == len(code) {
			w := make(map[byte]OperandKind, len(widths))
			for k, v := range widths {
				w[k] = v
			}
			d := Disassembly{Widths: w}
			d.Instrs = decodeWith(code, w)
			out = append(out, d)
			return len(out) >= limit
		}
		if pc > len(code) {
			return false
		}
		op := code[pc]
		if k, ok := widths[op]; ok {
			if next, ok := advance(code, pc, k); ok {
				return walk(next)
			}
			return false
		}
		for _, k := range candidateKinds {
			if used[k] >= caps[k] {
				continue // the VM has no more opcodes of this width to spend
			}
			next, ok := advance(code, pc, k)
			if !ok {
				continue
			}
			widths[op], used[k] = k, used[k]+1
			if walk(next) {
				delete(widths, op)
				used[k]--
				return true
			}
			delete(widths, op)
			used[k]--
		}
		return false
	}
	walk(0)

	// Among shape-perfect decodes, prefer the one that recovers the most string text. A correct width
	// assignment reads the program's real identifiers; a wrong one splits them across instruction
	// boundaries and recovers far fewer characters.
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].shapeScore(), out[j].shapeScore(); a != b {
			return a < b
		}
		return out[i].StringBytes() > out[j].StringBytes()
	})
	return out
}

// StringBytes totals the characters recovered as string operands.
func (d Disassembly) StringBytes() int {
	n := 0
	for _, in := range d.Instrs {
		if in.Kind == OpStr {
			n += len(in.StrVal)
		}
	}
	return n
}

// advance returns the pc after the instruction at pc, given its operand width.
//
// A string payload is NOT required to be printable. The VM's string constants include obfuscated names
// carrying control bytes — the din block alone holds "jYFl4\x14=_b)By" and "fuL]\x1c]WgEa8n\x19=>)-;=B#" —
// so demanding printable text here makes the program undecodable. Printability is still what IDENTIFIES
// the string opcodes (DetectStringOps), it just cannot be a constraint on every instance.
func advance(code []byte, pc int, k OperandKind) (int, bool) {
	if k == OpStr {
		if pc+3 > len(code) {
			return 0, false
		}
		n := int(code[pc+1])<<8 | int(code[pc+2])
		end := pc + 3 + n
		if end > len(code) {
			return 0, false
		}
		return end, true
	}
	end := pc + 1 + int(k)
	if end > len(code) {
		return 0, false
	}
	return end, true
}

// decodeWith produces the instruction list for a known width assignment.
func decodeWith(code []byte, widths map[byte]OperandKind) []Instruction {
	var out []Instruction
	for pc := 0; pc < len(code); {
		op := code[pc]
		k := widths[op]
		next, ok := advance(code, pc, k)
		if !ok {
			break
		}
		in := Instruction{PC: pc, Op: op, Kind: k}
		if k == OpStr {
			in.StrVal = string(code[pc+3 : next])
		} else {
			in.Raw = code[pc+1 : next]
		}
		out = append(out, in)
		pc = next
	}
	return out
}

// String renders one instruction for reading.
func (in Instruction) String() string {
	switch {
	case in.Kind == OpStr:
		return fmt.Sprintf("%5d: op%-3d %q", in.PC, in.Op, in.StrVal)
	case len(in.Raw) == 0:
		return fmt.Sprintf("%5d: op%-3d", in.PC, in.Op)
	default:
		var v int
		for _, b := range in.Raw {
			v = v<<8 | int(b)
		}
		return fmt.Sprintf("%5d: op%-3d %v (=%d)", in.PC, in.Op, in.Raw, v)
	}
}

// DetectStringOps identifies the program's two string opcodes.
//
// This is the anchor the rest of the decode hangs on. A string instruction is `op len_hi len_lo` followed
// by that many printable bytes, and real programs are full of them — "window", "navigator", "indexOf",
// "length", "isArray". Scoring every byte value by how much readable text would follow it under that
// reading makes the two real string opcodes stand out sharply from bytes that only coincidentally line up.
//
// Pinning them first shrinks the width search from tens of thousands of shape-valid decodes to a handful,
// because the string opcodes are the only ones whose operands are variable-length.
func DetectStringOps(code []byte) []byte {
	type cand struct {
		op    byte
		score int
	}
	score := map[byte]int{}
	for pc := 0; pc+3 < len(code); pc++ {
		n := int(code[pc+1])<<8 | int(code[pc+2])
		if n < 3 || n > 128 || pc+3+n > len(code) {
			continue
		}
		ok := true
		letters := 0
		for _, c := range code[pc+3 : pc+3+n] {
			if c < 0x20 || c > 0x7e {
				ok = false
				break
			}
			if c >= 'A' && c <= 'z' {
				letters++
			}
		}
		// Require the payload to be mostly letters: a run of printable punctuation is a coincidence, an
		// identifier is not.
		if ok && letters*4 >= n*3 {
			score[code[pc]] += n
		}
	}
	var cs []cand
	for op, s := range score {
		cs = append(cs, cand{op, s})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].score > cs[j].score })
	var out []byte
	for i := 0; i < len(cs) && i < 2; i++ {
		out = append(out, cs[i].op)
	}
	return out
}

// capSlack is how far past helper/opcodes.js's counts an assignment may go, per width. The dump is known
// partial (see DisassembleUnknown), so every width gets room for opcodes it never recorded — most of all
// the zero-operand class, which is both the largest and the one a real program draws on most heavily.
// OpStr gets none: the two string opcodes are pinned by DetectStringOps before the search starts.
var capSlack = map[OperandKind]int{
	0:     24,
	1:     8,
	3:     3,
	4:     3,
	5:     3,
	6:     2,
	OpStr: 0,
}

// ExtractPermutations pulls fixed n-element permutation tables out of a VM program.
//
// This needs no width assignment and no opcode semantics, which is why it works while the full decode does
// not. A permutation literal is compiled as a run of one-byte pushes, and in the oracle program the run is
// interleaved with a zero after every element (`op v op 00 op v op 00 …`), so both strides are tried. A
// window qualifies only if it is exactly a permutation of 0..n-1 — for n=23 that is a 1-in-23!/23^23
// coincidence, so a hit is not luck.
//
// This is what found the five 23-element din permutation tables inside the ZY program (RE_STATE cont.66).
func ExtractPermutations(code []byte, n int) [][]int {
	seen := map[string]bool{}
	var out [][]int
	isPerm := func(w []int) bool {
		mark := make([]bool, n)
		for _, v := range w {
			if v < 0 || v >= n || mark[v] {
				return false
			}
			mark[v] = true
		}
		return true
	}
	add := func(w []int) {
		key := fmt.Sprint(w)
		if seen[key] {
			return
		}
		seen[key] = true
		cp := append([]int(nil), w...)
		out = append(out, cp)
	}
	for op := 0; op < 256; op++ {
		var vals []int
		for i := 0; i+1 < len(code); i++ {
			if int(code[i]) == op {
				vals = append(vals, int(code[i+1]))
				i++
			}
		}
		for st := 0; st+n <= len(vals); st++ {
			if w := vals[st : st+n]; isPerm(w) {
				add(w)
			}
			if st+2*n <= len(vals) {
				w := make([]int, n)
				for k := range w {
					w[k] = vals[st+2*k]
				}
				if isPerm(w) {
					add(w)
				}
			}
		}
	}
	return out
}

// ExtractDinCandidates returns the delivery's din permutation table exactly as the VM builds it.
//
// THE MECHANISM (RE_STATE cont.81, read out of a full disassembly of the ZY program):
//
//	Ht = [P5, P4, P3, P2, P1]                       // five 23-element permutations
//	Aq = [k5, k4, k3, k2, k1]                       // five numeric keys
//	qf = Aq.indexOf(Z6d)                            // Z6d is ZY's 2nd argument
//	if (qf === -1) -> abort
//	pY = Ht[qf]                                     // the chosen permutation
//	for (Xt = 0; Xt < pY.length; Xt++) out[Xt] = dRt[pY[Xt]]
//
// That final loop is `din[i] = dinBaseOrder[perm[i]]` — the model sensor/scriptdata.go already used.
//
// THE REVERSAL, which is why cont.66 concluded din was none of the five: the VM's array-build opcode
// (canonical 125) pops its elements off a LIFO stack —
//
//	var Mf = []; var Np = readByte();
//	while (Np--) { switch (pop()) { case 0: Mf.push(pop()); ... } }
//
// so an array comes out REVERSED relative to the order its elements were pushed. Reading the push order as
// the permutation gives five tables none of which is the delivery's din; reversing each one makes the
// oracle's din appear exactly. The outer `MKARRAY 5` reverses too, so the LAST table pushed is Ht[0].
//
// Z6d is an integrity accumulator the script builds as it runs, and the key it lands on picks the
// permutation — so a tampered script selects the wrong din (or -1 and aborts). Computing Z6d statically is
// not solved; what IS solved is that din is one of these five, in this order.
func ExtractDinCandidates(code []byte) [][]int {
	raw := ExtractPermutations(code, dinPermLen)
	if len(raw) == 0 {
		return nil
	}
	// Reverse each table (the LIFO build), then reverse the slice itself (the outer MKARRAY).
	out := make([][]int, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		p := raw[i]
		r := make([]int, len(p))
		for j, v := range p {
			r[len(p)-1-j] = v
		}
		out = append(out, r)
	}
	return out
}

// PermHit is one permutation table with the opcode and code offset it was read at.
type PermHit struct {
	Op   int   // the byte treated as the push opcode
	Off  int   // offset in `code` of the first element
	Vals []int // the permutation, in push order
}

// ExtractPermutationsAt is ExtractPermutations with provenance: which opcode each table was read under and
// where it sits. That provenance is what makes it possible to delimit the real Ht.
func ExtractPermutationsAt(code []byte, n int) []PermHit {
	var out []PermHit
	isPerm := func(w []int) bool {
		mark := make([]bool, n)
		for _, v := range w {
			if v < 0 || v >= n || mark[v] {
				return false
			}
			mark[v] = true
		}
		return true
	}
	for op := 0; op < 256; op++ {
		var vals []int
		var offs []int
		for i := 0; i+1 < len(code); i++ {
			if int(code[i]) == op {
				vals = append(vals, int(code[i+1]))
				offs = append(offs, i)
				i++
			}
		}
		for st := 0; st+n <= len(vals); st++ {
			if w := vals[st : st+n]; isPerm(w) {
				out = append(out, PermHit{op, offs[st], append([]int(nil), w...)})
			}
			if st+2*n <= len(vals) {
				w := make([]int, n)
				for k := range w {
					w[k] = vals[st+2*k]
				}
				if isPerm(w) {
					out = append(out, PermHit{op, offs[st], w})
				}
			}
		}
	}
	return out
}

// DelimitPermTable recovers the ACTUAL permutation table a program builds, rather than every
// permutation-shaped byte run in it.
//
// Why this exists. ExtractPermutations tries all 256 bytes as the push opcode and slides a window at every
// offset, deduping only by content. The real table is built by ONE opcode and its entries are contiguous;
// anything else is an artifact. The symptom was that the candidate COUNT varied across deliveries (5, 6,
// 7) for what is a fixed-size array, and a spurious entry at either end shifts every index — which is how
// the observed din came out at index 0 on some clean captures and index n-1 on others (RE_STATE cont.115).
//
// Selection: take the opcode yielding the most NON-OVERLAPPING tables, then keep those in offset order.
func DelimitPermTable(code []byte, n int) []PermHit {
	byOp := map[int][]PermHit{}
	for _, h := range ExtractPermutationsAt(code, n) {
		byOp[h.Op] = append(byOp[h.Op], h)
	}
	bestOp, bestCount := -1, 0
	best := []PermHit(nil)
	for op, hits := range byOp {
		sort.Slice(hits, func(i, j int) bool { return hits[i].Off < hits[j].Off })
		// Greedily keep non-overlapping tables: a window starting inside the previous one is a slide
		// artifact, not a separate entry.
		var keep []PermHit
		lastEnd := -1
		for _, h := range hits {
			if h.Off <= lastEnd {
				continue
			}
			keep = append(keep, h)
			lastEnd = h.Off + 2*n // both strides observed; the wider bound is the safe one
		}
		keep = realignPermTables(keep, hits)
		if len(keep) > bestCount || (len(keep) == bestCount && op < bestOp) {
			bestOp, bestCount, best = op, len(keep), keep
		}
	}
	return best
}

// realignPermTables moves a kept table onto the program's regular table spacing when an equally valid
// window sits exactly there.
//
// Why (2026-10-13, delivery Cxwx3kk8, PLAN.md Plan v3). The tables are built at a fixed spacing (96 bytes:
// 37, 133, 229, 325, 421), each element followed by a `push 0` pad. The last table ended in the value 0, so
// the window starting on the PREVIOUS table's trailing pad (415) was a permutation too — the real table
// rotated by one — and the greedy pass, keeping the earliest window, took it. Static din came out as Ht[0]
// rotated (ua last instead of first) with full confidence; our clone failed there while bypass, with the
// unrotated order, cleared. Only an existing hit at exactly the spacing replaces a kept one, so a delivery
// whose tables are not evenly spaced keeps today's reading.
func realignPermTables(keep, hits []PermHit) []PermHit {
	if len(keep) < 3 {
		return keep
	}
	step := keep[1].Off - keep[0].Off
	if keep[2].Off-keep[1].Off != step {
		return keep // no spacing two tables agree on: nothing to align to
	}
	at := map[int]PermHit{}
	for _, h := range hits {
		if _, dup := at[h.Off]; !dup {
			at[h.Off] = h
		}
	}
	out := append([]PermHit(nil), keep...)
	for i := 1; i < len(out); i++ {
		want := out[i-1].Off + step
		if out[i].Off == want {
			continue
		}
		if h, ok := at[want]; ok && abs(want-out[i].Off) < step/2 {
			out[i] = h
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// FloatHit is one float64 constant with the opcode and offset it was read at.
type FloatHit struct {
	Op  int
	Off int
	Val float64
}

// DelimitFloatTable recovers the Aq key table the way DelimitPermTable recovers Ht.
//
// A naive scan for any 8 bytes that decode to a plausible float64 is unreliable: it returned 1, 2, 3 and 5
// entries across four deliveries whose Ht is a constant 5 (RE_STATE cont.117), because misaligned windows
// decode to huge bogus values (2.3e17) and overlapping reads double-count. The real entries are pushed by
// ONE opcode and do not overlap.
//
// `lo`/`hi` bound the magnitude: Aq keys observed so far run from ~8.6e9 to ~6.7e11, and the accumulator
// can be NEGATIVE (cont.111), so the bound is on |v|.
func DelimitFloatTable(code []byte, lo, hi float64) []FloatHit {
	byOp := map[int][]FloatHit{}
	for i := 0; i+9 <= len(code); i++ {
		op := int(code[i])
		v := math.Float64frombits(binary.BigEndian.Uint64(code[i+1 : i+9]))
		a := math.Abs(v)
		if math.IsNaN(v) || math.IsInf(v, 0) || a < lo || a > hi || v != math.Trunc(v) {
			continue
		}
		byOp[op] = append(byOp[op], FloatHit{op, i, v})
	}
	bestCount := 0
	var best []FloatHit
	for _, hits := range byOp {
		sort.Slice(hits, func(i, j int) bool { return hits[i].Off < hits[j].Off })
		var keep []FloatHit
		lastEnd := -1
		for _, h := range hits {
			if h.Off <= lastEnd {
				continue
			}
			keep = append(keep, h)
			lastEnd = h.Off + 8
		}
		if len(keep) > bestCount {
			bestCount, best = len(keep), keep
		}
	}
	return best
}

// ExtractAqTable recovers the Aq key table — the values `Aq.indexOf(Z6d)` searches — in PUSH order.
//
// Why a scan does not work. Aq's entries use TWO encodings within one delivery, chosen by magnitude: a
// value that fits a signed int32 is pushed as `<op4> <4 bytes big-endian>`, anything larger as
// `<op8> <8 bytes IEEE-754>`. Scanning for float64s therefore finds only the large keys — 1 to 3 of 5 on
// most deliveries — which looked like the table being absent (RE_STATE cont.118) and blocked cold-start
// din for every capture except the one whose keys happened to all be large (cont.122).
//
// What makes a clean parse possible: consecutive entries are separated by `<htOp> 00`, where htOp is the
// Ht push opcode DelimitPermTable already identifies. The distance to the next separator gives each
// entry's width, so the two push opcodes need not be known in advance — they are read off the data.
//
// Both opcodes are per-delivery (the VM renumbers), so nothing here may be hard-coded: cap2 uses 0x88 for
// float64, another delivery 0xce with 0x07 for int32, another 0x29 with 0x2e.
func ExtractAqTable(code []byte, htOp int) []float64 {
	hits := DelimitPermTable(code, dinPermLen)
	if len(hits) == 0 {
		return nil
	}
	// Start past the last permutation table. Each element is FOUR bytes (`op v op 00`), so the table spans
	// 4*n — using 2*n leaves the scan inside Ht, where `op 00 op 00` reads as an int32 near 1.34e8 and
	// swamps the real keys.
	i := hits[len(hits)-1].Off + 4*dinPermLen
	if i >= len(code) {
		return nil
	}
	// Separators sit AFTER each entry, not before, so a "separator then entry" loop loses the first key.
	// Derive the two push opcodes from the data instead and read entries in offset order.
	//
	// Magnitude window for telling a real key from a byte coincidence.
	//
	// The floor was 1e6, taken from "keys observed span ~3.8e6 to ~6.8e11" — an assumption from the
	// deliveries available at the time, and WRONG. A later delivery's keys include 179846 and 59438, so
	// the filter silently discarded two of its five and left the run looking like three, which is why
	// every attempt to find that table failed. A magnitude window is exactly the kind of assumption that
	// rots as the target changes, so it is kept as loose as the other constraints allow: the run must be
	// contiguous, same-opcode, and exactly len(hits) long, and those do the real discriminating.
	const lo, hi = 1e4, 1e13
	plausible := func(v float64) bool {
		a := math.Abs(v)
		return !math.IsNaN(v) && !math.IsInf(v, 0) && a >= lo && a <= hi && v == math.Trunc(v)
	}
	// Anchor on real data: every delivery encodes at least one key as float64, and a float64 read is
	// unambiguous where an int32 read is not. Begin just before the first one.
	// The anchored read below is tried FIRST and the contiguity reading is only a fallback, because a new
	// strategy must not change deliveries the old one already handles. Running contiguity first was tried
	// and it silently replaced a correct table on a delivery whose keys are MIXED (three float64 under one
	// opcode plus two int32 under another), breaking a delivery that had been resolving for weeks in order
	// to fix two that never had. Order matters more than elegance here.


	anchor := -1
	for k := i; k+9 <= len(code); k++ {
		if plausible(math.Float64frombits(binary.BigEndian.Uint64(code[k+1 : k+9]))) {
			anchor = k
			break
		}
	}
	if anchor < 0 {
		// No float64 in the region: this delivery's keys all fit signed int32 and use the compact push.
		// The anchored read cannot see such a table at all, so fall back to the contiguity finder, which
		// locates the run by shape instead. It is a FALLBACK and not the primary path because running it
		// first replaced a correct table on a delivery with mixed-width keys.
		return aqContiguousRun(code, htOp, i, len(hits), plausible)
	}
	if i = anchor - 4; i < 0 {
		i = 0
	}

	// Each entry is FOLLOWED by `<htOp> 00`, so read backwards from every separator. Deriving the two push
	// opcodes by frequency instead does not work: with a wide plausibility window many bytes qualify by
	// coincidence and the most common one is noise.
	//
	// Offsets relative to a separator at s, confirmed against three deliveries' bytes:
	//   float64 operand at [s-9, s-1)   (a type byte sits at s-1)
	//   int32   operand at [s-4, s)
	// Collect separator positions first: the operand layout is resolved in two passes.
	var seps []int
	for s := i; s+1 < len(code); s++ {
		if int(code[s]) == htOp && code[s+1] == 0 {
			seps = append(seps, s)
		}
	}

	var out []float64
	want := len(hits)
	for _, s := range seps {
		if len(out) >= want {
			break
		}
		// A marker byte sits between the operand and its separator on SOME entries but not others — in
		// cap2 it follows entries 0 and 3 and is absent after 1, 2 and 4. A fixed backward offset
		// therefore reads some entries correctly and others off by one, which is what left positions
		// 1, 2 and 4 wrong. Try both alignments and take the first plausible read; a misaligned float64
		// lands far outside the key magnitude band (~1e17), so it self-rejects.
		// PASS 2 — read each entry, requiring the preceding byte to be the learned push opcode. A marker
		// byte sits between the operand and the separator on some entries and not others, so both
		// alignments must be tried; the opcode check is what makes the choice correct rather than lucky.
		// A marker byte sits between the operand and the separator on some entries and not others, so both
		// alignments are tried and the first plausible read wins.
		//
		// KNOWN LIMITATION. Where BOTH alignments decode plausibly this picks the wrong one. It happens at
		// one separator in two of four deliveries: `[s-4,s)` gives 0x47c5b874 = 1204140148 and
		// `[s-5,s-1)` gives 0x1747c5b8 = 390153656, both inside the key band. Gating the choice on the
		// push opcode preceding the operand was tried and REVERTED — the opcode is mis-learned on some
		// deliveries, which dropped one capture from 5 keys to 3 and broke another that had been
		// predicting din correctly. Settling it needs the entry layout pinned properly, not a better
		// heuristic.
		got := false
		for _, d := range []int{0, 1} {
			if s-8-d < 0 {
				continue
			}
			if v := math.Float64frombits(binary.BigEndian.Uint64(code[s-8-d : s-d])); plausible(v) {
				out = append(out, v)
				got = true
				break
			}
		}
		if got {
			continue
		}
		for _, d := range []int{0, 1} {
			if s-4-d < 0 {
				continue
			}
			if v := float64(int32(binary.BigEndian.Uint32(code[s-4-d : s-d]))); plausible(v) {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// dinPermLen is the number of device fields the din block carries.
const dinPermLen = 23

// FindVMPrograms recovers every VM bytecode program a delivery carries.
//
// The programs are NOT source literals: each is a STRING-TABLE ENTRY, so it only exists as base64 once its
// table is decoded. Two things make finding them harder than it sounds, and both cost a delivery before
// they were understood (RE_STATE cont.84):
//
//  1. Scanning the deobfuscated OUTPUT for base64 only works when step05 happened to substitute that entry
//     at a call site. On a delivery where it did not, the blob is simply absent from the output even though
//     its table cracked perfectly.
//  2. DecodeTable picks each entry's offset by PRINTABILITY, which is the wrong signal for base64 — a blob
//     decoded at the wrong offset looks like binary noise and gets skipped. The oracle's own second
//     delivery hid a 1288-character blob this way while `Qx[142]` in the same script decoded cleanly to the
//     literal base64 alphabet, proving the key was right all along.
//
// So: decode every long entry of every cracked table at EVERY offset, and keep what is valid base64.
func FindVMPrograms(tables []StringTable, keyOf func(StringTable) (string, bool)) [][]byte {
	var out [][]byte
	seen := map[string]bool{}
	for _, tab := range tables {
		key, ok := keyOf(tab)
		if !ok || key == "" {
			continue
		}
		for _, raw := range tab.Raw {
			if len(raw) < minVMBlobChars {
				continue
			}
			for f := 0; f < len(key); f++ {
				d := strings.TrimSpace(xorStr(raw, key, f, false))
				if !looksBase64(d) {
					continue
				}
				code, err := base64.StdEncoding.DecodeString(d)
				if err != nil || len(code) < 64 || seen[string(code)] {
					continue
				}
				seen[string(code)] = true
				out = append(out, code)
			}
		}
	}
	return out
}

// minVMBlobChars is the shortest table entry worth testing as a program. The smallest real one observed is
// 1288 characters; 200 leaves a wide margin without inviting short-string coincidences.
const minVMBlobChars = 200

func looksBase64(s string) bool {
	if len(s) < minVMBlobChars {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/', c == '=':
		default:
			return false
		}
	}
	return true
}

// ExtractDinCandidates2 is ExtractDinCandidates for an arbitrary permutation width, so the same machinery
// can be aimed at `dvc` (11 or 12 letters) as well as `din` (23 fields).
func ExtractDinCandidates2(code []byte, n int) [][]int {
	raw := ExtractPermutations(code, n)
	if len(raw) == 0 {
		return nil
	}
	out := make([][]int, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		p := raw[i]
		r := make([]int, len(p))
		for j, v := range p {
			r[len(p)-1-j] = v
		}
		out = append(out, r)
	}
	return out
}

// maxKeyGap bounds how far apart consecutive Aq keys may sit and still count as one run. Observed gaps are
// 7-8 bytes for int32 keys and 11-12 for float64 ones; the bound is generous enough for a marker byte and
// an encoding change mid-table, tight enough that scattered coincidences cannot form a run.
const maxKeyGap = 20

// aqContiguousRun finds Aq as a single tight run of same-opcode pushes, or reports nothing.
//
// Each key is the complete shape `<pushOp> <operand> [marker] <htOp> 00`, where the marker byte is present
// on some entries and absent on others. The push opcode is per-delivery (the VM renumbers) and a delivery
// may use two of them — one per operand width — so the run is sought per (opcode, width) and the two
// widths are then merged if neither covers the table alone.
//
// It returns nil unless it finds exactly `want` keys, because a partial table is indistinguishable from a
// wrong one, and a wrong Aq makes the din solve validate Z6d against garbage and emit a confidently wrong
// din — the one outcome that must never ship.
func aqContiguousRun(code []byte, htOp, from, want int, plausible func(float64) bool) []float64 {
	if want <= 0 {
		return nil
	}
	type hit struct {
		off int
		val float64
	}
	// matches lists every position where `op` pushes a `w`-byte operand that is followed by a separator.
	matches := func(op, w int) []hit {
		var out []hit
		for p := from; p+w+3 < len(code); p++ {
			if int(code[p]) != op {
				continue
			}
			var v float64
			if w == 8 {
				v = math.Float64frombits(binary.BigEndian.Uint64(code[p+1 : p+9]))
			} else {
				v = float64(int32(binary.BigEndian.Uint32(code[p+1 : p+5])))
			}
			if !plausible(v) {
				continue
			}
			for _, d := range []int{0, 1} { // optional marker byte before the separator
				q := p + 1 + w + d
				if q+1 < len(code) && int(code[q]) == htOp && code[q+1] == 0 {
					out = append(out, hit{p, v})
					break
				}
			}
		}
		return out
	}
	// longestRun keeps the entries that form one tight cluster.
	longestRun := func(hs []hit) []hit {
		var best, cur []hit
		for _, h := range hs {
			if len(cur) > 0 && h.off-cur[len(cur)-1].off > maxKeyGap {
				if len(cur) > len(best) {
					best = cur
				}
				cur = nil
			}
			cur = append(cur, h)
		}
		if len(cur) > len(best) {
			best = cur
		}
		return best
	}

	// spread is the difference between the largest and smallest gap in a run. Every key is the same shape,
	// so a real table is EVENLY spaced — one delivery's is 7,7,8,7 — while a coincidental opcode's run is
	// ragged (15,7,15,7 on the same delivery). Two runs of the right length both occur in practice, so
	// without this the tie falls to whichever opcode is numerically lower, which picked 0x00 over the real
	// 0x0e and produced a table of pure noise.
	spread := func(hs []hit) int {
		if len(hs) < 3 {
			return 1 << 30
		}
		lo, hi := 1<<30, 0
		for i := 1; i < len(hs); i++ {
			g := hs[i].off - hs[i-1].off
			if g < lo {
				lo = g
			}
			if g > hi {
				hi = g
			}
		}
		return hi - lo
	}
	// better prefers a run of exactly the wanted length, then the most evenly spaced, then the longest.
	better := func(a, b []hit) bool {
		aExact, bExact := len(a) == want, len(b) == want
		if aExact != bExact {
			return aExact
		}
		if aExact && bExact {
			return spread(a) < spread(b)
		}
		return len(a) > len(b)
	}

	var byWidth [2][]hit // [0] = 8-byte, [1] = 4-byte
	for wi, w := range []int{8, 4} {
		for op := 0; op < 256; op++ {
			if op == htOp { // a key is never pushed by the separator opcode
				continue
			}
			if r := longestRun(matches(op, w)); len(r) > 0 && better(r, byWidth[wi]) {
				byWidth[wi] = r
			}
		}
	}
	// A delivery may encode every key at one width, or split by magnitude across both.
	merged := append(append([]hit{}, byWidth[0]...), byWidth[1]...)
	sort.Slice(merged, func(a, b int) bool { return merged[a].off < merged[b].off })
	for _, c := range [][]hit{byWidth[0], byWidth[1], longestRun(merged)} {
		if len(c) != want {
			continue
		}
		out := make([]float64, 0, want)
		for _, h := range c {
			out = append(out, h.val)
		}
		return out
	}
	return nil
}
