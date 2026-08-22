// Verify the dvc algorithm reproduces a REAL cleared session's dvc from its own grid fields.
const fs = require('fs');
const FX = 'c:/Users/przyg/Desktop/GitHub/Akamai-VM/myflow/gofast/sensor/vendor/p4vjkbMUWA_zL6nGG_yCiB8ySMTDZbv5Wv9bKWC_Q8k_.json';
const fx = JSON.parse(fs.readFileSync(FX, 'utf8'));
const ALPHA = "a3cd9efghiYjklm7opqrs1uvwQxyBz2";
const fR = ua => ua.split("\\").join("").split('"').join("");
const djb2 = s => { let h = 5381; for (let i = 0; i < s.length; i++) h = ((h * 33) ^ s.charCodeAt(i)); return h >>> 0; };

function dvcPrefix(ZE, L6, fb, w5, startTs, UA) {
  const cw = fR(UA);
  const UK = String(ZE) + String(startTs) + cw.slice(-32) + String(L6);
  const Gv = djb2(UK), Wv = (Gv >>> 0).toString(2);
  const pI = [];
  for (let F2 = 0; F2 < ALPHA.length; F2++) { if (Wv[F2 % Wv.length] === "1") pI.push(ALPHA[F2]); else if (F2 % 3 === 0) pI.push(ALPHA[F2]); }
  let JS = "", D6 = String(L6) + String(startTs + fb);
  for (let i = 0; i < D6.length; i++) JS += pI[parseInt(D6[i], 10) % pI.length];
  const fE = String(fb) + String(w5) + String(L6);
  let CY = (Gv + djb2(fE)).toString(2); while (CY.length < 6) CY += "0";
  let cj = "";
  for (let k = 0; k < 6; k++) { const OD = +CY[k], DY = pI[k % pI.length].charCodeAt(0); const S5 = (DY << 5) | (DY >> OD), T6 = (DY << (3 * OD)) - DY, Tb = (7 * OD) ^ (DY + 2); cj += pI[Math.abs((S5 * T6) - Tb) % pI.length]; }
  return JS + cj;
}

for (const p of fx.posts) {
  const o = JSON.parse(p.canonical); const m = {}; (o.mst || []).forEach(e => Object.assign(m, e));
  const ua = (o.din || []).map(x => x.ua).find(Boolean);
  const ajt = String(o.ajt || "").split(",");
  const realDvc = String(m.dvc || "").split(",")[0];
  // try L6 = ajt[1], startTs = sts. also try startTs variants.
  for (const [L6label, L6] of [["ajt1", +ajt[1]]]) {
    for (const [tsLabel, ts] of [["sts", +m.sts]]) {
      const got = dvcPrefix(+m.tovl, L6, +m.delt, o.ajr, ts, ua);
      console.log('post' + p.index, 'real=' + realDvc, 'got=' + got, got === realDvc ? 'MATCH' : ('DIFF (tovl=' + m.tovl + ' delt=' + m.delt + ' ajt=' + o.ajt + ' sts=' + m.sts + ')'));
    }
  }
}
