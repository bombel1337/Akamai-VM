const c = require('./corpus_live_40HB.json');
const B = c.builds;
// sorted charset; true alphabet order unknown but equality/structure is order-independent
const CS = "12379BQYacdfghijklmprsvwy";
const idx = {}; [...CS].forEach((ch,i)=>idx[ch]=i);

console.log('=== prefix invariants ===');
B.forEach((b,i)=>{ const d=[...b.dvc]; console.log(i, b.dvc, 'len'+d.length, 'pos3==pos5:', d[3]===d[5], 'n='+b.n); });

// which prefix positions are constant across all builds?
const L = Math.min(...B.map(b=>b.dvc.length));
const constPos=[];
for(let p=0;p<L;p++){ const s=new Set(B.map(b=>b.dvc[p])); if(s.size===1) constPos.push(p+':'+[...s][0]); }
console.log('\nconstant positions across all 8 builds:', constPos.join(' ')||'(none)');

// n vs fields
console.log('\n=== n vs candidate fields ===');
console.log('n     :', B.map(b=>b.n).join(' '));
console.log('jsrf2 :', B.map(b=>b.jsrf2).join(' '));
console.log('jsrf2%?:', B.map(b=>b.jsrf2%B.length).join(' '));
console.log('nte   :', B.map(b=>b.nte).join(' '));

// try: does base-25 decode of a prefix slice equal jsrf1 / kevl / tst / (tst-tstprev)?
function b25(slice){ let v=0; for(const ch of slice){ v=v*25+(idx[ch]); } return v; }
console.log('\n=== base-25 decodes of leading slices vs fields ===');
B.forEach((b,i)=>{
  const p=b.dvc;
  console.log(i,'jsrf1='+b.jsrf1, 'kevl='+b.kevl, 'tst='+b.tst,
    ' b25(0..3)='+b25(p.slice(0,4)), ' b25(0..4)='+b25(p.slice(0,5)), ' b25(6..10)='+b25(p.slice(6,11)));
});

// per-position value change vs which field changed most — correlation heatmap (crude)
console.log('\n=== per-position distinct-value count (variability) ===');
let line='';
for(let p=0;p<L;p++){ line += p+':'+new Set(B.map(b=>b.dvc[p])).size+' '; }
console.log(line);
