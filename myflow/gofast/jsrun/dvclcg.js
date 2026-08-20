// Test whether the dvc prefix is LCG-generated. The VM's LCG is k=(k*65793+4282663)&0x7FFFFF.
// If dvc[i] = ALPHA[ g(k_i) % 25 ] for some per-char state k_i derived from a seed, brute the seed.
const fs = require('fs');
const FX = 'c:/Users/przyg/Desktop/GitHub/Akamai-VM/myflow/gofast/sensor/vendor/p4vjkbMUWA_zL6nGG_yCiB8ySMTDZbv5Wv9bKWC_Q8k_.json';
const fx = JSON.parse(fs.readFileSync(FX, 'utf8'));
const prefixes = [];
for (const p of fx.posts) { try { const o = JSON.parse(p.canonical); const m = {}; (o.mst||[]).forEach(e=>Object.assign(m,e)); prefixes.push(String(m.dvc||'').split(',')[0]); } catch(e){} }
const uniq = [...new Set(prefixes)];

const CS = "12379BQYacdfghijklmprsvwy"; // sorted charset (alphabet ORDER unknown; try sorted first)
const idx = {}; [...CS].forEach((c,i)=>idx[c]=i);
const adv = k => (k*65793+4282663) & 0x7FFFFF;

// Confirm palindrome invariant precisely across all posts
console.log('=== palindrome check (all posts) ===');
let pal = true;
for (const x of prefixes) { const d = [...x].map(c=>idx[c]); if (d[1]!==d[5]||d[2]!==d[4]) pal=false; }
console.log('d1==d5 && d2==d4 for every post:', pal);
// broaden: find ALL position pairs equal in every post
const L = 20; const pairs = [];
for (let a=0;a<L;a++) for (let b=a+1;b<L;b++){ if (prefixes.every(x=>{const d=[...x].map(c=>idx[c]); return d[a]===d[b];})) pairs.push([a,b]); }
console.log('position pairs equal in EVERY post:', JSON.stringify(pairs));

// LCG hypothesis: index[i] = (state>>SH & M) % 25, state advances per char. Brute seed+extraction.
function tryLCG(target){
  const d = [...target].map(c=>idx[c]);
  // extraction variants
  const exts = [ k=>k%25, k=>((k>>8)&0xFFFF)%25, k=>(k>>8)%25, k=>((k>>16)&0x7F)%25, k=>(k&0xFF)%25, k=>((k>>4)&0xFFFF)%25 ];
  for (let e=0;e<exts.length;e++){
    const ex = exts[e];
    for (let seed=0; seed<0x800000; seed++){
      let k=seed, ok=true;
      for (let i=0;i<20;i++){ if (ex(k)!==d[i]){ ok=false; break; } k=adv(k); }
      if (ok) return {seed, ext:e};
    }
  }
  return null;
}
console.log('\n=== LCG brute on first unique prefix ('+uniq[0]+') ===');
console.time('brute');
const r = tryLCG(uniq[0]);
console.timeEnd('brute');
console.log('result:', r ? JSON.stringify(r) : 'NO LCG seed found (any of 6 extractions)');
