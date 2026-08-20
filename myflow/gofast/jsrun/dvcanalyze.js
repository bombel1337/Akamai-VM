// OFFLINE dvc structure probe — no browser. Uses the committed cleared fixture.
const fs = require('fs');
const FX = 'c:/Users/przyg/Desktop/GitHub/Akamai-VM/myflow/gofast/sensor/vendor/p4vjkbMUWA_zL6nGG_yCiB8ySMTDZbv5Wv9bKWC_Q8k_.json';
const fx = JSON.parse(fs.readFileSync(FX, 'utf8'));

const grids = [];
for (const p of fx.posts) {
  let o; try { o = JSON.parse(p.canonical); } catch (e) { continue; }
  const m = {}; (o.mst || []).forEach(e => Object.assign(m, e));
  grids.push({ idx: p.index, dvc: String(m.dvc || ''), m, o });
}
const prefixes = grids.map(g => g.dvc.split(',')[0]);
console.log('=== prefixes ===');
grids.forEach((g, i) => console.log(g.idx, prefixes[i], ' n=' + g.dvc.split(',')[1]));

// 1) position stability across posts (device-only positions vs post-varying)
const L = 20;
console.log('\n=== per-position value set across posts ===');
const stable = [];
for (let p = 0; p < L; p++) {
  const vals = [...new Set(prefixes.map(x => x[p]))];
  if (vals.length === 1) stable.push(p);
  console.log('pos', String(p).padStart(2), vals.join(''));
}
console.log('STABLE positions (same on every post):', stable.join(','));

// 2) sorted charset & index mapping — is the prefix a base-25 number?
const CS = [...new Set(prefixes.join(''))].sort();
console.log('\nsorted charset (' + CS.length + '):', CS.join(''));
const idxOf = {}; CS.forEach((c, i) => idxOf[c] = i);
console.log('=== prefix as base-' + CS.length + ' digit indices ===');
prefixes.forEach((x, i) => console.log(grids[i].idx, x.split('').map(c => idxOf[c]).join(' ')));

// 3) which device fields are stable-vs-varying, to correlate with dvc positions
console.log('\n=== candidate device fields (stable across posts?) ===');
const keys = Object.keys(grids[0].m);
for (const k of keys) {
  const vals = [...new Set(grids.map(g => JSON.stringify(g.m[k])))];
  const varying = vals.length > 1;
  if (varying) console.log('  VARY', k, '=', vals.slice(0, 4).map(v => v.slice(0, 30)).join(' | '));
}
// top-level (non-mst) too
console.log('\n=== top-level fields that VARY across posts ===');
for (const k of Object.keys(grids[0].o)) {
  if (k === 'mst' || k === 'din') continue;
  const vals = [...new Set(grids.map(g => JSON.stringify(g.o[k])))];
  if (vals.length > 1) console.log('  VARY', k, '=', vals.slice(0, 3).map(v => (v || '').slice(0, 40)).join(' | '));
}
