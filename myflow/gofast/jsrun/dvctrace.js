const { Wred } = require('./wred.js');

// dvc/ajr producer trace (one run):
//  (A) string table: every fromCharCode output len 1-48  -> _stringtable.json  (for static grep of the script)
//  (B) dvc char-index reconstruction: charAt on a 25-char dvc-charset string -> the 20 indices
//  (C) dvc/ajr assembled values via Array.join
const PRELUDE = String.raw`
(function(){
  var CS = "12379BQYacdfghijklmprsvwy";
  var isCSset = function(s){ if(s.length!==25) return false; for(var i=0;i<25;i++){ if(CS.indexOf(s[i])<0) return false; } return true; };
  globalThis.__D = { table:{}, idxTrace:[], dvcVals:[], ajrVals:[], alpha:null };

  var ofc = String.fromCharCode;
  String.fromCharCode = function(){
    var r = ofc.apply(String, arguments);
    try { if (typeof r==='string' && r.length>=1 && r.length<=48) globalThis.__D.table[r]=1; } catch(e){}
    return r;
  };

  var oCharAt = String.prototype.charAt;
  String.prototype.charAt = function(i){
    var r = oCharAt.call(this, i);
    try {
      if (this.length===25 && isCSset(String(this))) {
        if(!globalThis.__D.alpha) globalThis.__D.alpha=String(this);
        if(globalThis.__D.idxTrace.length<400) globalThis.__D.idxTrace.push([i|0, r]);
      }
    } catch(e){}
    return r;
  };

  var oj = Array.prototype.join;
  Array.prototype.join = function(sep){
    var r = oj.apply(this, arguments);
    try {
      if (typeof r==='string' && r.length<70) {
        if (/^[12379BQYacdfghijklmprsvwy]{18,22},\d+,[a-l]\+/.test(r) && globalThis.__D.dvcVals.length<8)
          globalThis.__D.dvcVals.push({ out:r, arr:this.map(String).slice(0,8) });
        if (/^1,\d+,2,\d+,\d+,\d+\|/.test(r) && globalThis.__D.ajrVals.length<8)
          globalThis.__D.ajrVals.push({ out:r, arr:this.map(String).slice(0,12) });
      }
    } catch(e){}
    return r;
  };
})();
`;

(async () => {
  const w = new Wred({ state: 'D:/wre-bin/state' });
  try {
    await w.call('hello');
    const page = require('../sensor/debug.json').url;
    const s = await w.call('open', { target: 'akamai', config: { page_url: page, keep_payloads: true, rounds: 3, behaviour: true, typed: 'a@b.com', live_xhr: false, prelude: PRELUDE } });
    await w.call('solve', { url: page, rounds: 3, post: false }, s.session, 300000);
    const cap = await w.call('eval', { expression: "JSON.stringify({alpha:globalThis.__D.alpha, idxTrace:globalThis.__D.idxTrace, dvcVals:globalThis.__D.dvcVals, ajrVals:globalThis.__D.ajrVals, tableKeys:Object.keys(globalThis.__D.table)})" }, s.session, 30000);
    let v = cap.value !== undefined ? cap.value : cap;
    const o = JSON.parse(v);
    require('fs').writeFileSync('_stringtable.json', JSON.stringify(o.tableKeys||[], null, 0));
    require('fs').writeFileSync('_dvctrace.json', JSON.stringify({alpha:o.alpha, idxTrace:o.idxTrace, dvcVals:o.dvcVals, ajrVals:o.ajrVals}, null, 0));
    console.log('string table size:', (o.tableKeys||[]).length);
    console.log('dvc alphabet seen:', JSON.stringify(o.alpha));
    console.log('idxTrace len:', (o.idxTrace||[]).length, ' first 24:', JSON.stringify((o.idxTrace||[]).slice(0,24)));
    console.log('dvcVals:', JSON.stringify(o.dvcVals));
    console.log('ajrVals:', JSON.stringify(o.ajrVals));
  } catch (e) { console.log('ERR', e.kind || '', e.message); try{console.log(w.tailLogs(15));}catch(_){} } finally { w.close(); }
})();
