const d=JSON.parse(require('fs').readFileSync('cfi_20261016_progs_calls.json','utf8'));
const sig=JSON.parse(d.body).signals; const target=1018404;
const keys=Object.keys(sig).filter(k=>k!=='cg488').sort();
const ops={'+':(a,b)=>a+b,'-':(a,b)=>a-b,'*':(a,b)=>a*b,'%':(a,b)=>a%b,'^':(a,b)=>a^b,'|':(a,b)=>a|b,'&':(a,b)=>a&b};
const hits=[];
for (const init of [0,1]) for (const xf of ['a','b']) for (const o1 in ops) for (const s1 of [0,1]) for (const o2 in ops) for (const s2 of [0,1]) for (const filt of ['none','in','out']) for (const cast of [0,1]) {
  let LA=init;
  for (const k of keys) { const v=sig[k]; if (v==null) continue; const s=String(v);
    for (let i=0;i<s.length;i++){ const c=s.charCodeAt(i);
      if (filt==='in' && !(c>=32&&c<=126)) continue; if (filt==='out' && (c>=32&&c<=126)) continue;
      const X = xf==='a' ? (LA<<5)-LA : LA-(LA<<5);
      const Y = s1? ops[o1](1234567,X): ops[o1](X,1234567);
      let Z = s2? ops[o2](c,Y): ops[o2](Y,c); if (cast) Z|=0; LA=Z; } }
  if (LA===target) hits.push({init,xf,o1,s1,o2,s2,filt,cast});
}
console.log(hits.length, JSON.stringify(hits.slice(0,10)));
