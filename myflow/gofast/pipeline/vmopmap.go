package pipeline

// vmopmap.go solves the per-delivery opcode renumbering that blocked every attempt to lift the VM.
//
// THE MECHANISM (read out of the interpreter itself, RE_STATE cont.68).
//
// The VM is `S3 = (function jRSZdHcHUf(){…})` in the deobfuscated script. Its loader is called as
// `vm.load(target, "<base64>", HR)` and does this:
//
//	vm[184] = function (blob, HR) {          // the bytecode "decoder"
//	    var s = atob(blob);
//	    var xor = 0, out = [];
//	    for (var i = 0; i < s.length; i++) { out[i] = s.charCodeAt(i); xor = xor ^ out[i]; }
//	    install(this, (xor + HR) % 256);     // <- the renumbering key
//	    return out;                          // bytes are NOT transformed
//	};
//
// The bytes come back unchanged — `atob` and nothing more. What the third argument actually feeds is a
// key, `base = (xor_of_every_byte + HR) % 256`, and every opcode handler is installed under it:
//
//	vm[216] = function (n) { return (n + base) % 256; };   // the remap
//	SomeObj[SomeObj[216](200)] = function () { … };        // handler for canonical opcode 200
//
// So the numbering is a simple additive shift of a FIXED instruction set:
//
//	canonical_opcode = (raw_byte - base) mod 256
//
// and `base` is computable from the script alone, with nothing executed.
//
// WHY THE THIRD ARGUMENT LOOKED LIKE A DEAD END. The two programs in the oracle delivery are loaded with
// HR = 240 and HR = 0, which is why it first looked like a per-blob opcode bias — yet both programs begin
// with the same opcode byte 0x99. The resolution is that HR is chosen per program to CANCEL that program's
// own checksum: the ZY program has xor = 161 and takes HR = 240, the other has xor = 145 and takes HR = 0,
// and both land on base = 145. One numbering per delivery, exactly as the bytecode suggested.
//
// This also explains why `helper/opcodes.js` fits no bytecode in the repo: it is keyed by the RAW bytes of
// whichever delivery it was dumped from, so it is that delivery's shift of the instruction set, not the
// instruction set itself.

// OpcodeBase returns the delivery's opcode shift for one program: the XOR of every bytecode byte plus the
// loader's third argument, mod 256. Programs of one delivery all yield the same base.
func OpcodeBase(code []byte, hr int) int {
	x := 0
	for _, b := range code {
		x ^= int(b)
	}
	return ((x+hr)%256 + 256) % 256
}

// CanonicalOp converts a raw bytecode byte to its delivery-independent opcode number.
func CanonicalOp(raw byte, base int) int {
	return (int(raw) - base + 256) % 256
}

// RawOp is the inverse: the byte a delivery uses for a canonical opcode.
func RawOp(canonical, base int) byte {
	return byte((canonical + base) % 256)
}
