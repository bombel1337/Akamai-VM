
---

## Session 13 cont.41 — SHA-256 is TEXTBOOK; the string decoder is the single keystone

Static analysis of the oracle script continues (no execution). Three findings, one of which corrects the
record.

### 1. The hash is standard SHA-256, not a custom one
Around offset ~218.9k: `var Ucd=function(Mcd){var P2d=[0x428a2f98,0x71374491,…]` with IV
`0x6a09e667/0xbb67ae85/0x3c6ef372/0xa54ff53a/0x510e527f/0x9b05688c/0x1f83d9ab/0x5be0cd19` and textbook
padding/block code (`Wzd+=fromCharCode(0x80)`, big-endian length in the last two words).
**Standard constants, standard IV ⇒ Go's `crypto/sha256` reproduces it bit for bit.**

This narrows Session 3's "section0 = custom-base64(32-byte **custom-hash**(fingerprint data))": the hash
is NOT custom. All three call sites are `Rp(Ucd(<input>))`, i.e. **`Rp`(custom base64) ∘ SHA-256**. So of
the three unknowns Session 3 listed, one is now free and one (`Rp`) is a small encoder.

### 2. What is hashed is decoder-hidden — which makes the decoder THE keystone
The inputs read `Nwd[zg()[XM(bL)].apply(null,[Q6,f9,p5,GP,Dp])](zg()[XM(cC)].apply(…))` — the method and
property names are string-decoder calls. Same for the VM's opcode bodies. So the decoder gates
*everything*: section0's ingredient list, the VM's semantics, and therefore key/din/dvc.

It is also a BOUNDED target, unlike the open-ended hunts of Sessions 3-4: two tables
(`cN` 210 entries, longest 1272 chars; `UE` 245 entries, longest 65) plus one keyed transform.

### 3. The transform is keyed — ruled out the cheap shapes
`scratchpad/probe.js` swept all 256 single-byte XOR keys over the first 60 `cN` entries scored by
printable-ASCII ratio (best 0.775 = noise, samples still garbage) and chained XOR `c[i]^c[i-1]`
(scores 0.43-0.60, garbage). Sample entries: `cN[0]` codes 51,74,40; `cN[1]` 66,77,79,57,105. So the key
varies per entry and/or per character — consistent with RE_STATE Session 2's "per-family string decoders
seeded by a reversed…" and with the murmur self-hash feeding it.

### Where to pick up
Crack the keyed decoder. Concretely: find the accessor functions that index `cN`/`UE` (scope-aware — the
name `cN` is shadowed by an unrelated VM-dispatch local at ~75.2k, so name-matching alone is wrong),
recover the per-entry key schedule, and verify by decoding one entry into a known string such as
`"userAgent"` or `"navigator"` (both appear in plaintext elsewhere in the script, so the expected outputs
are known). With the decoder in hand: section0 = `Rp(sha256(ingredients))` becomes readable and testable
against the oracle's `De1NvM9irTknoEji0PiR8q7lR71XF5xPcRX7QpPCCOA=`, and the VM opcodes become nameable.

Tooling (offline, scratchpad, evaluates only array LITERALS — never akamai's code): `dump_tables.js`
extracts the tables to JSON, `probe.js` scores candidate transforms.

---

## Session 13 cont.44 — the decode loop is LIFTED and verified; the `eS1_xor_*` branches are DEAD DECOYS

Real progress on M1. Everything below is static — nothing executed.

### The decoder's inner loop, lifted from `fDd` (@184603) and verified helper by helper
`case Xf` sets up, `case LX` runs it:
```js
case Xf: { k7d=p7d[Sz]; QQd=p7d[U8]; pEd=cN[Ep]; O3d=""; Tcd=cN[QQd]; bId=Tcd.length-1; }
case LX: { while (bId >= 0) {
             h7d = (bId + k7d + UJ[UJ.length-1]) % pEd.length;
             O3d += fromCharCode( (~(Tcd[bId] & pEd[h7d])) & (Tcd[bId] | pEd[h7d]) );
             bId--;
           } }
```
**Every helper confirmed by its definition, not inferred:** `B4=&` @8751, `Sb=~` @57484, `nJ=|` @57784,
`MV=charCodeAt` @9100, `TD=%` @31136, `X4=+` @109803, `Ec=-` @8983, `UQ=>=` @8944. So
`B4(Sb(B4(a,b)),nJ(a,b))` = `(~(a&b))&(a|b)` = **XOR**, and the loop walks the data BACKWARDS with the key
indexed at `(i + k7d + UJtop) % keyLen`. (A plain `XC=function(a,b){return a^b;}` also exists @57784 —
the long form is obfuscation, not a different operation.)

`case Fr` is `reverse(s)`; `case sq` is a key schedule: `XD.nr=reverse(arg); while(len<G8) nr+=nr;` —
matching Session 2's "seeded by a reversed…".

### ★ The `eS1_xor_N_memo_array_init` functions are NEVER DEFINED — they are decoys
All four (`_0.._3`) appear **exactly once each, always as a CALL, with zero definitions** in the script.
Calling one throws ReferenceError, so every branch containing them is unreachable:
```js
case V8:{ XD.nr=cN[Ep]; Jb.call(this,kd,[eS1_xor_0_memo_array_init()]); return ''; }
```
**So `case V8` — the one that looks like it sets the decoder's key — is dead code.** Chasing those four
names, or the `XD.nr=cN[Ep]` assignment inside them, is a trap. This is the same anti-analysis pattern as
the op-126 Proxy and the Math.random decoy in dvc (cont.22). Recording it so nobody burns a session on it.

### Ruled out this session (thorough, not a spot check)
`scratchpad/decode2.js` brutes the lifted loop over: every table entry as key x every offset in
[0,keyLen) x both iteration directions x key-reversed and not, scored by **JS-identifier shape** rather
than a fixed word list. Best result is 26 identifier-shaped decodes that are all letter soup
(`kweU ZO$ gBm RnHoXr`). **The key is not a plain table entry under any of those variants.**

Earlier and also negative: single-byte XOR (256 keys), chained XOR, repeating-key XOR with a fixed
word-list oracle (`probe.js`, `xorkey.js`).

### What is actually left
`Ep` is `Qc*p5+jtd+DP+IT` @210236 — a constant computed from other constants. The remaining work is
resolving that constant chain and the state machine's jump targets (`HDd += jj` etc.) so the REAL key
source (not the dead `case V8` one) is known. That is a flattened-dispatch lift — precisely what this
repo's root `decompiler.js` + `helper/` were built to do, now pointed at the delivery script rather than
at VM bytecode.
