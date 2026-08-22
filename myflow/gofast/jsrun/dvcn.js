// Brute the dvc 'n' field against the hashes (Gv, G2) for the 6 full-input samples.
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36";
const fR = ua => ua.split("\\").join("").split('"').join("");
const djb2 = s => { let h = 5381; for (let i = 0; i < s.length; i++) h = ((h * 33) ^ s.charCodeAt(i)); return h >>> 0; };
const S = [
  { ZE: 364157, L6: 14, fb: 181150, w5: "1,1114272,2,557136,3,371424|-1|2,1,24,159,146", ts: 1787382591708, n: 5 },
  { ZE: 133, L6: 14, fb: 271112, w5: "1,14537120,2,7268560,4,3634280|-1|4,1,58,260,241", ts: 1787382591708, n: 3 },
  { ZE: 544104, L6: 15, fb: 271124, w5: "1,1936740,2,968370,3,645580|-1|2,1,26,191,195", ts: 1787382591708, n: 3 },
  { ZE: 133, L6: 15, fb: 271134, w5: "1,714000,2,357000,3,238000|-1|1,1,30,140,170", ts: 1787382591708, n: 4 },
  { ZE: 102631, L6: 14, fb: 25584, w5: "1,8680140,2,4340070,3,2893380|-1|3,1,70,166,249", ts: 1787383279424, n: 3 },
  { ZE: 120771, L6: 14, fb: 59367, w5: "1,2469600,2,1234800,3,823200|-1|4,1,40,105,147", ts: 1787383279424, n: 4 },
];
for (const s of S) {
  const UK = String(s.ZE) + String(s.ts) + fR(UA).slice(-32) + String(s.L6);
  s.Gv = djb2(UK);
  s.fE = String(s.fb) + String(s.w5) + String(s.L6);
  s.G2 = s.Gv + djb2(s.fE);            // no >>>0
  s.G2u = s.G2 >>> 0;
  s.dj_fe = djb2(s.fE);
}
const feats = { Gv: s => s.Gv, G2: s => s.G2, G2u: s => s.G2u, djfe: s => s.dj_fe,
  GvHi: s => Math.floor(s.Gv / 0x10000000), G2bits: s => s.G2.toString(2).length };
for (const fn in feats) for (let M = 2; M <= 32; M++) for (let O = -1; O <= 3; O++) {
  let ok = true; for (const s of S) { if ((((feats[fn](s) % M) + M) % M) + O !== s.n) { ok = false; break; } }
  if (ok) console.log('MATCH n =', fn, '%', M, '+', O);
}
// dump for eyeballing
for (const s of S) console.log('n=' + s.n, 'Gv%7=' + (s.Gv % 7), 'Gv%6=' + (s.Gv % 6), 'G2bits=' + s.G2.toString(2).length, 'G2%6=' + (s.G2u % 6), 'djfe%6=' + (s.dj_fe % 6), 'djfe%7=' + (s.dj_fe % 7));
console.log('done');
