# Transpose — ground-truth capture (ghostwire, live accounts.zalando.com, 2026-07-03)

Captured by hooking `String.prototype.split`/`Array.prototype.join` around `bmak.get_telemetry()`
in a real browser. This RESOLVES the transpose (the last login-flow gate).

## Mechanism (CONFIRMED from source, script fn `Bg` @ offset ~68995)
The sensor grid is built as a **clean JSON object** (see canonical below), then:
1. `fp = grid.split(":")`  → array of colon-delimited tokens (n ≈ 219–220, **varies by content**)
2. **Fisher–Yates shuffle** of `fp`, PRNG = the cipher LCG:
   - `rw = (wG>>8)&65535 % fp.length`; `wG=(wG*65793+4282663)&0x7FFFFF`
   - `xf = (wG>>8)&65535 % fp.length`; `wG=(wG*65793+4282663)&0x7FFFFF`
   - `swap(fp[rw], fp[xf])`   — one iteration per element (`for S0=0; S0<fp.length; S0++`)
   - **This is EXACTLY `sensor/transpose.go` (variant A).** sep = `":"`. Confirmed 200–208/220 vs brute
     (misses = duplicate-value tokens only).
3. `wire = fp.join(":")`  → this is the plaintext that `encodeV3`/cipher then encrypts.

So `transpose.go` was correct all along; the two prior bugs were: wrong separator (we used `},{`; it's `:`)
and unknown seed.

## Seed `wG` — OPEN (session-stable, NOT grid-derived)
`wG = Ah[bL]` (a VM operand). Established:
- **Stable across get_telemetry calls AND page navigations within one bm_sz** (P2==P3 seed, diff startTs/n/content).
- **NOT** a function of startTs, grid size, or grid content. It IS a function of the session (bm_sz / section0).
- Brute-forced (LCG variant A, 1 pass) for 4 sessions:

| # | bm_sz hex prefix | cipher seed (bm_sz num1) | section0 (`ver`) | transpose seed |
|---|---|---|---|---|
| P1 | 048F2B3A51E2401B0B7C672463F483A3 | 3487285 | b8+JCJiByBR4bmgXYj9SKG6C0EKbcY7cra6Ui2E5qbY= | 1546887 |
| P2 | 514CE24EEA74990A0796710472CA0109 | 3228723 | OaDDNAcfk0JaXQ2FBwkCfguD6Al5gIxxEwps1Y/g6ms= | 1495215 |
| P3 | (== P2, nav reload) | 3228723 | OaDDNAcfk0JaXQ2FBwkCfguD6Al5gIxxEwps1Y/g6ms= | 1495215 |
| P4 | BDFA98F4098061AEED5E482F00BBD35A | 3486515 | 76JbfjbPKBOW9GhrrAH4Kz+uQ9AKboHLsjbft+myop4= | 4901746 |
| P5 | 477945D27017DEE3ED187A0D9E219D20 | 3356996 | eaZxLJaBWXZLKsojUy3cfgJzQ+7IGA/8kNNKIT45iss= | 1174181 |

**Key constraint:** seed depends ONLY on num1(=cipher seed) and/or section0 — S2==S3 had the SAME num1+section0
but DIFFERENT bm_sz blob → SAME seed 1495215. So seed = f(num1) or f(section0), NOT of the blob/startTs/content.

Tried & REJECTED across all 5 distinct points: linear/affine/multiplicative in num1 (mod 2^23); djb2 / byte-sum /
FNV-1a / MurmurHash3(seed 0/1/0x9747b28c) / LCG-roll over {num1 str, num1 as LE/BE/3-byte int, bm_sz hex, num2,
full bm_sz, section0 str, section0 decoded bytes}; fixed LCG-step and LCG-power `advance^num1(start)` /
`advance^K(num1)` (k per session differs). A tiny num1 change (P1 3487285 → P4 3486515, Δ770) flips the seed by
~3.35M ⇒ HASH-like, and NOT a standard hash. ⇒ Likely akamai's own MH3-VM hash (custom operators; same family
that builds section0 — source saved earlier as ghostwire `_sec0_MH3.js`). This has ALWAYS been the open item
(old product-page RE cont.13: "transpose seed source is the last open question").
NEXT options: (a) port/replay the akamai MH3-VM over num1/section0 and check vs the 5 samples; (b) trace the VM
operand `Ah[bL]` at runtime (`.caller` is strict-mode-blocked → use a CDP breakpoint / gw patch that logs `wG`
plus the values feeding it); (c) test whether akamai even REQUIRES the exact seed (order-independent parse) —
NOTE: the naive in-browser corruption test is CONFOUNDED because `_abck`→~0~ also needs real behavioral data, and
akamai returns `{"success":true}`/201 for every POST (even reversed-order ones), so POST status is not a signal.

Real sensor wire format (from live POST body): `3;0;1;0;<cipherSeed>;<section0>;<meta 6 nums e.g. 13,69,0,1,7,120>;<cipher(transposed colon-grid)>`.

**MH3-VM checked & RULED OUT as the seed hash:** ghostwire `_sec0_MH3.js` decodes to a per-char XOR string
decoder (`rph += fromCharCode(charCode(tableEntry) ^ charCode(key))`, ops V2=&,U03=|,DZh=~ ⇒ XOR) — it produces
section0 (a STRING), not a numeric seed. So the transpose seed's hash is a DIFFERENT routine in the obfuscated
VM. The current akamai script **rotates on every GET** (re-fetch returns different bytes/offsets), so static
offset reading is dead; the seed producer must be found on the LIVE loaded script (stack trace → gw_scripts
source at the live offset → trace the op that fills `Ah[bL]`), or captured via a CDP breakpoint on the shuffle
frame. This is the concrete remaining task.

## CANONICAL GRID STRUCTURE (the real build order — what the generator must produce)
Clean JSON, then `split(":")`→shuffle→`join(":")`→cipher. `ver`=section0, `ffl`=scriptUrl long segment,
`dvc`=signals-hash `,N,<9-letter key>`, `pur`=pageUrl, `sww`=device block s024–s074. Device = AMD RX 6700 XT here.
Full sample (P4 session, AMD, 220 tokens) — this is the canonical field ORDER + nesting to replicate:

```json
{"ver":"76JbfjbPKBOW9GhrrAH4Kz+uQ9AKboHLsjbft+myop4=","fpt":";-1;dis;,7;true;true;true;-120;true;24;24;true;false;-1","fpc":"4533","ajr":"2350|101103","din":[{"ibr":0},{"asw":2560},{"swi":2560},{"nal":"pl-PL"},{"ran":"0.03128752315"},{"dau":0},{"pha":0},{"nps":"20030107"},{"adp":"cpen:0,i1:0,dm:0,cwen:0,non:1,opc:0,fc:0,sc:0,wrc:1,isc:0,vib:1,bat:1,x11:0,x12:1"},{"hal":891515302109},{"ua":"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"},{"wih":1277},{"wow":1265},{"xag":12147},{"she":1440},{"ucs":"8103"},{"wiw":1249},{"hz1":438710},{"npl":5},{"wdr":0},{"tsd":0},{"nap":"Gecko"},{"ash":1392}],"eem":"do_en,dm_en,t_en","ffs":"","vev":"","inf":"","ajt":"10,0","kev":"","dme":"","mev":"","doe":"","pur":"<PAGE_URL>","pev":"","mst":[{"kevl":1},{"mevl":32},{"tevl":32},{"devl":0},{"dmvl":0},{"pevl":0},{"tovl":0},{"delt":412249},{"it":0},{"sts":1783030604218},{"fct":2},{"dd2":19074},{"kc":0},{"mc":0},{"ww8":3179},{"pc":0},{"tc":0},{"ssts":412250},{"tst":1608324},{"rval":"-1"},{"rcfp":"-1"},{"nfas":30261693},{"jsrf":"PiZtE"},{"jsrf1":30331},{"jsrf2":61},{"signals":"0"},{"mwd":"0"},{"hea":""},{"dvc":"a3iYdad3a3h9hixQQhar,3,f+d+l+g+a+k+j+e+b+"},{"srd":"0"},{"tid":"3587f535-9e48-4542-a8aa-16af83cdfd6b"}],"o9":0,"tev":"","sde":"0,0,0,0,1,0,0","per":"","dsi":[{"get":""},{"set":"0"},{"ico":"070f409b82df3bdd2f51a6415c7895353c153c47fe6dd8a0f87f3d14c46ccb2b"},{"ift":"3"},{"xof":"12,5,1,1,32"},{"xot":"12,5,1,1,32"},{"wev":"Google Inc. (AMD);wev;Google Inc. (AMD)"},{"wre":"Google Inc. (AMD);wre;Google Inc. (AMD)"},{"wdr":"0"},{"iks":""},{"lds":"1"},{"sst":""}],"wsl":"4395630592,31088927,20422675,100,-1,1,1,1,0,1,,,,,,,,,1,1","hls":"-1,,,1,","pde":"","oev":"","if":"","pus":0,"ffl":"J1b3fVYXcYDiXcJiOf","sww":{"s024":0,"ext":"5|0,0,2","swrt":0,"wrt":30,"s025":"<Date str>","s026":"<Date str>","s027":null,"s028":null,"s029":"Europe/Warsaw","s030":"Europe/Warsaw","s031":"pl-PL","s032":"pl-PL","s033":["pl-PL","pl","en-US","en"],"s034":["pl-PL","pl","en-US","en"],"s035":32,"s036":32,"s037":12,"s038":12,"s039":["4g",-1,"null"],"s040":["4g",-1,"null"],"s041":"<UA>","s042":"<UA>","s043":"<UA tail>","s044":"<UA tail>","s045":"Win32","s046":"Win32","s047":[{"brand":"Not;A=Brand","version":"8"},{"brand":"Chromium","version":"150"},{"brand":"Google Chrome","version":"150"}],"s048":[...same...],"s049":false,"s050":false,"s051":"x86","s052":"x86","s053":"64","s054":"64","s055":"","s056":"","s057":"Windows","s058":"Windows","s059":"19.0.0","s060":"19.0.0","s061":"150.0.7871.46","s062":"150.0.7871.46","s063":false,"s064":false,"s065":[{"brand":"Not;A=Brand","version":"8.0.0.0"},{"brand":"Chromium","version":"150.0.7871.46"},{"brand":"Google Chrome","version":"150.0.7871.46"}],"s066":[...same...],"s067":"Google Inc. (AMD)","s068":"Google Inc. (AMD)","s069":"ANGLE (AMD, AMD Radeon RX 6700 XT (0x000073DF) Direct3D11 vs_5_0 ps_5_0, D3D11)","s070":"...","s071":"Google Inc. (AMD)","s072":"Google Inc. (AMD)","s073":"ANGLE (AMD, ...)","s074":"ANGLE (AMD, ...)"},"te":1,"nte":0,"mte":0,"tcd":{"<hex>_k":[1,0,0]},"pnte":0,"pte":1,"pmte":0,"tab":0,"sws":0,"mis":0,"og":"sm","s017":"0,0,0,1","s148":"4044","s151":"9088","s153":"915","s003":"0","s002":"00","s150":"7837","s127":"10.00","s162":"000000","s163":"000","fwd":[{"fmh":""},{"fmz":""},{"ssh":""}]}
```
