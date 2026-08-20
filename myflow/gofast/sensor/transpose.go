package sensor

import "strings"

// transpose applies Akamai's per-POST permutation of the plaintext field grid.
//
// Recovered statically from the de-obfuscated script (GitHub/deob/_deob.js, the
// CFF-dispatched shuffle at `case 961`): the function takes (grid, seed) and does
//
//	zw = grid.split(sep)
//	for VQ in 0..len(zw):
//	    rw = ((Em >> 8) & 65535) % len(zw); Em = advance(Em)
//	    b9 = ((Em >> 8) & 65535) % len(zw); Em = advance(Em)
//	    swap zw[rw], zw[b9]
//	return zw.join(sep)
//
// i.e. a Fisher-Yates-style shuffle whose PRNG is the SAME LCG as the cipher
// keystream — Em = (Em*65793 + 4282663) & 0x7FFFFF — using the identical
// (Em>>8)&65535 extraction. The helpers in-script were Rk(a,b)=a%b, db(a,b)=a&b,
// lD(a,b)=a>>b; the b9 shift is a literal 8 and its mask a literal 65535, and the
// rw branch mirrors it (decoder-hidden Am[6]/shift, confirmed by symmetry + the
// LCG reuse). Generation applies this forward to our canonical grid; no inverse
// is needed.
//
// GROUND TRUTH (2026-07-03, live browser via ghostwire — see _transpose_capture.md + transpose_test.go):
// this algorithm is CONFIRMED byte-for-byte against the real script's shuffle fn `Bg`. The grid is a clean
// JSON object; the shuffle unit is **`sep = ":"`** colon-tokens (n≈219–220, varies with content), one FY
// iteration per token, PRNG = this exact cipher LCG. The remaining unknown is the SEED: it is session-stable
// (a function of bm_sz/section0, NOT of startTs/grid-content) but its derivation is not yet cracked — 4
// (bm_sz→seed) samples are recorded in _transpose_capture.md for the correlation. Until then the seed must be
// supplied (captured) per session; the algorithm/sep here are final.
//
// seed (cv[1]) and sep (B9=":") are supplied by the caller.
func transpose(grid, sep string, seed int) string {
	zw := strings.Split(grid, sep)
	n := len(zw)
	if n < 2 {
		return grid
	}
	em := seed
	for range zw {
		rw := ((em >> 8) & 65535) % n
		em = advance(em)
		b9 := ((em >> 8) & 65535) % n
		em = advance(em)
		zw[rw], zw[b9] = zw[b9], zw[rw]
	}
	return strings.Join(zw, sep)
}
