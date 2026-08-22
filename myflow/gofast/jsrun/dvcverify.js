// Verify the full decompiled dvc algorithm against 4 real (inputs -> dvc) triples captured live.
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36";
const ALPHA = "a3cd9efghiYjklm7opqrs1uvwQxyBz2";
let startTs = 1787382591708;

const fR = ua => ua.split("\\").join("").split('"').join("");
function vE(s) { let h = 5381; for (let i = 0; i < s.length; i++) h = ((h * 33) ^ s.charCodeAt(i)); return h >>> 0; }
const E6 = n => (n >>> 0).toString(2);

function dvc(ZE, L6, fb, w5) {
  const cw = fR(UA);
  const UK = String(ZE) + String(startTs) + cw.slice(-32) + String(L6);
  let Gv = vE(UK);
  const Wv = E6(Gv);
  const pI = [];
  for (let F2 = 0; F2 < ALPHA.length; F2++) {
    if (Wv[F2 % Wv.length] === "1") pI.push(ALPHA[F2]);
    else if (F2 % 3 === 0) pI.push(ALPHA[F2]);
  }
  let typeA = 0, typeB = 0, ones = 0;
  for (let F2 = 0; F2 < ALPHA.length; F2++) { const b = Wv[F2 % Wv.length] === "1"; if (b) ones++; if (b) typeA++; else if (F2 % 3 === 0) typeB++; }
  dvc._dbg = { pIlen: pI.length, Gv: Gv, typeA, typeB, ones };
  // JS part
  let JS = "", D6 = String(L6) + String(startTs + fb);
  for (let i = 0; i < D6.length; i++) JS += pI[parseInt(D6.charAt(i), 10) % pI.length];
  // cj part
  const fE = String(fb) + String(w5) + String(L6);
  const G2 = Gv + vE(fE);                 // NO >>>0: _E6 is n.toString(2), and the sum can exceed 32 bits
  let CY = G2.toString(2); while (CY.length < 6) CY += "0";
  let cj = "";
  for (let kK = 0; kK < 6; kK++) {
    const OD = parseInt(CY[kK], 10), DY = pI[kK % pI.length].charCodeAt(0);
    const S5 = (DY << 5) | (DY >> OD);
    const T6 = (DY << (3 * OD)) - (DY * 1);
    const Tb = (7 * OD) ^ (DY + 2);
    const kR = Math.abs((S5 * T6) - Tb) % pI.length;
    cj += pI[Math.abs(kR)];
  }
  return { prefix: JS + cj, pIlen: pI.length, JS, cj };
}

const samples = [
  { ZE: 364157, L6: 14, fb: 181150, w5: "1,1114272,2,557136,3,371424|-1|2,1,24,159,146", dvc: "3e3iji9jdiidjfjqwid9k" },
  { ZE: 133, L6: 14, fb: 271112, w5: "1,14537120,2,7268560,4,3634280|-1|4,1,58,260,241", dvc: "393ikidkckfckcaas3d21" },
  { ZE: 544104, L6: 15, fb: 271124, w5: "1,1936740,2,968370,3,645580|-1|2,1,26,191,195", dvc: "dhdYjYej9ji9je9a9je27" },
  { ZE: 133, L6: 15, fb: 271134, w5: "1,714000,2,357000,3,238000|-1|1,1,30,140,170", dvc: "3e3ikidkckfck9cas3dk1" },
];
// second session: ZE=tovl, fb=delt, w5=ajr, L6=ajt[1]. startTs differs -> override for this block.
const samples2 = [
  { ZE: 102631, L6: 14, fb: 25584, w5: "1,8680140,2,4340070,3,2893380|-1|3,1,70,166,249", dvc: "cfciki9k99agaak17uQi7" },
  { ZE: 120771, L6: 14, fb: 59367, w5: "1,2469600,2,1234800,3,823200|-1|4,1,40,105,147", dvc: "dfdYkYekeeekY7dgvez2w" },
];
let ok = 0, tot = 0;
function run(list, ts) {
  startTs = ts;
  for (const s of list) {
    tot++;
    const r = dvc(s.ZE, s.L6, s.fb, s.w5);
    const full = r.prefix === s.dvc;
    if (full) ok++;
    console.log((full ? 'OK  ' : 'BAD ') + s.dvc + '  got ' + r.prefix);
  }
}
run(samples, 1787382591708);
run(samples2, 1787383279424);
console.log('\n' + ok + '/' + tot + ' FULL MATCHES (inputs: ZE=tovl, L6=ajt[1], fb=delt, w5=ajr)');

// --- n analysis ---
console.log('\n=== n formula hunt ===');
const nsamples = [
  { ZE: 364157, L6: 14, fb: 181150, w5: "1,1114272,2,557136,3,371424|-1|2,1,24,159,146", ts: 1787382591708, n: 5 },
  { ZE: 133, L6: 14, fb: 271112, w5: "1,14537120,2,7268560,4,3634280|-1|4,1,58,260,241", ts: 1787382591708, n: 3 },
  { ZE: 544104, L6: 15, fb: 271124, w5: "1,1936740,2,968370,3,645580|-1|2,1,26,191,195", ts: 1787382591708, n: 3 },
  { ZE: 133, L6: 15, fb: 271134, w5: "1,714000,2,357000,3,238000|-1|1,1,30,140,170", ts: 1787382591708, n: 4 },
  { ZE: 102631, L6: 14, fb: 25584, w5: "1,8680140,2,4340070,3,2893380|-1|3,1,70,166,249", ts: 1787383279424, n: 3 },
  { ZE: 120771, L6: 14, fb: 59367, w5: "1,2469600,2,1234800,3,823200|-1|4,1,40,105,147", ts: 1787383279424, n: 4 },
];
for (const s of nsamples) {
  startTs = s.ts; const r = dvc(s.ZE, s.L6, s.fb, s.w5); const d = dvc._dbg;
  console.log('n=' + s.n, 'pIlen=' + d.pIlen, 'typeA=' + d.typeA, 'typeB=' + d.typeB, 'ones=' + d.ones, 'typeB-?', 'ones%?', 'A%7=' + (d.typeA % 7), 'B?=' + d.typeB);
}
