package pipeline

import "testing"

// TestOpcodeBaseAgreesAcrossPrograms is the finding that unlocked the lift: two programs of one delivery,
// loaded with DIFFERENT third arguments (240 and 0), resolve to the SAME opcode base. The third argument is
// chosen to cancel each program's own XOR checksum.
//
// If this ever fails, the renumbering is not a per-delivery additive shift and every opcode number derived
// from it is meaningless — so it is worth asserting loudly rather than assuming.
func TestOpcodeBaseAgreesAcrossPrograms(t *testing.T) {
	zy := loadBlob(t, "vmblob_zy.b64")
	other := loadBlob(t, "vmblob_other.b64")

	// The loader arguments as they appear in the script: q4t.load(rst, <zy>, 240) and f3t.load(…, 0).
	const zyHR, otherHR = 240, 0
	zyBase := OpcodeBase(zy, zyHR)
	otherBase := OpcodeBase(other, otherHR)

	if zyBase != otherBase {
		t.Fatalf("programs of one delivery disagree on the opcode base: %d vs %d", zyBase, otherBase)
	}
	if zyBase != 145 {
		t.Errorf("oracle delivery base = %d, want 145", zyBase)
	}
	t.Logf("opcode base = %d (zy: xor+%d, other: xor+%d)", zyBase, zyHR, otherHR)
}

// TestCanonicalOpMapsObservedOpcodes checks the shift against opcodes whose meaning was read directly out
// of the interpreter's handler table, so a silent off-by-one cannot pass.
func TestCanonicalOpMapsObservedOpcodes(t *testing.T) {
	const base = 145
	// raw byte -> canonical opcode, from the handler installs in the deobfuscated VM (cont.68).
	want := map[byte]int{
		0x99: 8,   // PC = readInt()  — an unconditional jump; the program STARTS with one
		0x8f: 254, // push(readStr())
		0xa4: 19,  // push(global(readStr()))
		0x59: 200, // push(readByte())
		0x0e: 125, // build array, one-byte immediate count, flag+value popped per element
		0xde: 77,  // store, one-byte operand
		0x97: 6,   // push undefined
		0x28: 151, // no operand
		0x34: 163, // build array from the stack
	}
	for raw, canon := range want {
		if got := CanonicalOp(raw, base); got != canon {
			t.Errorf("CanonicalOp(0x%02x) = %d, want %d", raw, got, canon)
		}
		if got := RawOp(canon, base); got != raw {
			t.Errorf("RawOp(%d) = 0x%02x, want 0x%02x", canon, got, raw)
		}
	}
}
