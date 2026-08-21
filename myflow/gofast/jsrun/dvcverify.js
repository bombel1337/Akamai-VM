// Verify the decompiled dvc prefix algorithm against the real corpus, and brute the 3 inputs (ZE,L6,w5).
const fs = require('fs');
const startTs = 1787320637356;                    // bmak.startTs, captured live with the dvc below (same session)
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36";
const C = { builds: [{ dvc: "d3iYi9dahf3hYia2dY12" }, { dvc: "d3YjYdcaif3Yac7j9lqY" }, { dvc: "93YjYdcaif3Y33akr1yw" }] };
const ALPHA = "a3cd9efghiYjklm7opqrs1uvwQxyBz2";

const fR = ua => ua.split("\\").join("").split('"').join("");
function vE(s) { let h = 5381; for (let i = 0; i < s.length; i++) h = ((h * 33) ^ s.charCodeAt(i)); return h >>> 0; }
const E6 = n => (n >>> 0).toString(2);

function buildPI(ZE, L6) {
  const cw = fR(UA);
  const UK = String(ZE) + String(startTs) + cw.slice(-32) + String(L6);
  const Gv = vE(UK);
  const Wv = E6(Gv);
  const P5 = ALPHA.split("");
  const pI = [];
  for (let F2 = 0; F2 < ALPHA.length; F2++) {
    if (Wv[F2 % Wv.length] === "1") pI.push(P5[F2]);
    else if (F2 % 3 === 0) pI.push(P5[F2]);
  }
  return { pI, Gv };
}
function jsPartVariant(pI, L6, order, step, off) {
  const D6 = order === 0 ? (String(L6) + String(startTs)) : (String(startTs) + String(L6));
  let JS = "";
  for (let i = off; i < D6.length && JS.length < (String(L6).length + 13); i += step)
    JS += pI[parseInt(D6.charAt(i % D6.length), 10) % pI.length];
  return JS;
}
function jsPart(pI, L6) { return jsPartVariant(pI, L6, 0, 1, 0); }
function cjPart(pI, Gv, L6, w5) {
  let G = (Gv + vE(String("") + String(w5) + String(L6))) >>> 0;
  let CY = E6(G); while (CY.length < 6) CY += "0";
  let cj = "";
  for (let kK = 0; kK < 6; kK++) {
    const OD = CY[kK], DY = pI[kK % pI.length].charCodeAt(0), p = parseInt(OD, 10);
    const S5 = (DY << 5) | (DY >> p);
    const T6 = (DY << (3 * p)) - (DY * 1);
    const Tb = (7 * p) ^ (DY + 2);
    const kR = Math.abs((S5 * T6) - Tb) % pI.length;
    cj += pI[Math.abs(parseInt(kR, 10))];
  }
  return cj;
}

const target = C.builds[0].dvc; // e.g. "9c3hihcjhi9idai92BzQ2"
console.log('target prefix:', target, 'len', target.length);
console.log('startTs digits:', String(startTs).length, '=> str(L6) len =', target.length - 6 - String(startTs).length);
const l6len = target.length - 6 - String(startTs).length;
const jsTarget = target.slice(0, target.length - 6);
const cjTarget = target.slice(target.length - 6);
console.log('JS target:', jsTarget, '| cj target:', cjTarget);

// Stage 1: brute ZE,L6 AND the loop-step variant (order/step/off) to match the JS part
let found = null;
const L6lo = l6len === 2 ? 10 : (l6len === 1 ? 0 : 100), L6hi = l6len === 2 ? 99 : (l6len === 1 ? 9 : 999);
outer:
for (const order of [0, 1]) for (const step of [1, 2, 3, 4]) for (const off of [0, 1]) {
  for (let L6 = L6lo; L6 <= L6hi; L6++) {
    for (let ZE = 0; ZE <= 3000; ZE++) {
      const { pI, Gv } = buildPI(ZE, L6);
      if (!pI.length) continue;
      if (jsPartVariant(pI, L6, order, step, off) === jsTarget) { found = { ZE, L6, pI, Gv, order, step, off }; console.log('VARIANT: order=' + order + ' step=' + step + ' off=' + off); break outer; }
    }
  }
}
if (!found) { console.log('STAGE1: no ZE,L6,variant reproduces the JS part'); process.exit(0); }
console.log('STAGE1 MATCH: ZE=' + found.ZE + ' L6=' + found.L6 + ' pI.len=' + found.pI.length + ' pI=' + found.pI.join(''));
// Stage 2: brute w5 to match cj
let w5m = null;
for (let w5 = 0; w5 <= 20000; w5++) { if (cjPart(found.pI, found.Gv, found.L6, w5) === cjTarget) { w5m = w5; break; } }
console.log(w5m === null ? 'STAGE2: no w5 in range reproduces cj' : ('STAGE2 MATCH: w5=' + w5m));
if (w5m !== null) console.log('FULL:', jsPart(found.pI, found.L6) + cjPart(found.pI, found.Gv, found.L6, w5m), '=== target?', (jsPart(found.pI, found.L6) + cjPart(found.pI, found.Gv, found.L6, w5m)) === target);
