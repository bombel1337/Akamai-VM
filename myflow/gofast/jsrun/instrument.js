// AST assignment-instrumenter (JSREI ast-hook technique).
// Wraps every `x = RHS` and `var x = RHS` so the assigned value + its ORIGINAL source offset are
// logged into globalThis.__CAP. Offset is the original parse position (stable across rewriting), so we
// can read the producer in the un-instrumented source. Usage: node instrument.js <in.js> <out.js>
const fs = require('fs');
const parser = require('@babel/parser');
const traverse = require('@babel/traverse').default;
const generate = require('@babel/generator').default;
const t = require('@babel/types');

const src = fs.readFileSync(process.argv[2], 'utf8');
let ast;
try {
  ast = parser.parse(src, { errorRecovery: true, allowReturnOutsideFunction: true, sourceType: 'script' });
} catch (e) {
  process.stderr.write('parse fail: ' + e.message + '\n');
  fs.writeFileSync(process.argv[3], src);   // fall back to untouched
  process.exit(2);
}

// Don't wrap things that return functions/objects (waste + hoist risk); __cap only keeps strings anyway.
const NOWRAP = !!process.env.NOWRAP;  // diagnostic: pure babel round-trip, no prelude, no wraps
if (NOWRAP) {
  const out0 = generate(ast, { compact: true, comments: false }).code;
  fs.writeFileSync(process.argv[3], out0);
  process.stderr.write('NOWRAP roundtrip (no instrumentation)\n');
  process.exit(0);
}
// Each module-function self-hashes ITS OWN toString to seed ITS OWN decoder. So EVERY named function
// expression must report its ORIGINAL source via toString. We embed the whole original once
// (__ORIGSRC) and give each fn its [start,end] so toString returns the right slice — no size blowup.

// Only wrap value-types that can yield interesting strings (calls/concats/identifiers/members/
// literals/ternaries). Skipping new/this/object/array/etc. avoids breaking constructor & receiver
// semantics (the `var Dhv=new Q5()` site broke under naive wrapping).
const SKIP = new Set([
  'FunctionExpression', 'ArrowFunctionExpression', 'ClassExpression',
  'NewExpression', 'ThisExpression', 'ObjectExpression', 'ArrayExpression',
  'TaggedTemplateExpression', 'UpdateExpression', 'AwaitExpression', 'YieldExpression', 'Super',
]);
const WMIN = process.env.WRAP_FMIN ? Math.floor(src.length * parseFloat(process.env.WRAP_FMIN)) : parseInt(process.env.WRAP_MIN || '0', 10);
const WMAX = process.env.WRAP_FMAX ? Math.floor(src.length * parseFloat(process.env.WRAP_FMAX)) : parseInt(process.env.WRAP_MAX || '999999999', 10);
let n = 0;
function wrap(node) {
  if (!node || node.__capped || SKIP.has(node.type)) return node;
  const off = (node.start | 0);
  if (off < WMIN || off > WMAX) return node;   // offset-window: avoid the self-hashed region
  const call = t.callExpression(t.identifier('__cap'), [node, t.numericLiteral(off)]);
  call.__capped = true;
  n++;
  return call;
}
const WRAP_ARGS = !!process.env.WRAP_ARGS;  // also capture call arguments (the inline preimage data)
traverse(ast, {
  AssignmentExpression(p) {
    if (p.node.operator !== '=') return;
    p.node.right = wrap(p.node.right);
  },
  VariableDeclarator(p) {
    if (p.node.init) p.node.init = wrap(p.node.init);
  },
  ReturnStatement(p) {
    if (!WRAP_ARGS) return;
    if (p.node.argument && !p.node.argument.__capped && !SKIP.has(p.node.argument.type)) {
      p.node.argument = wrap(p.node.argument);
    }
  },
  CallExpression(p) {
    if (!WRAP_ARGS) return;
    const callee = p.node.callee;
    if (callee && callee.type === 'Identifier' && (callee.name === '__cap' || callee.name === '__setTS')) return;
    const OK = new Set(['CallExpression', 'MemberExpression', 'BinaryExpression', 'Identifier', 'ConditionalExpression']);
    const args = p.node.arguments;
    for (let i = 0; i < args.length; i++) {
      const a = args[i];
      if (a && !a.__capped && OK.has(a.type)) args[i] = wrap(a);
    }
  },
  // capture decoder calls used as COMPUTED PROPERTY names, but ONLY in read positions (not assignment
  // targets / not the property of an update/delete) and not as a call-callee receiver — wrapping those
  // broke execution. Gated by WRAP_PROP so the default (working) capture is unchanged.
  MemberExpression(p) {
    if (!WRAP_ARGS || !process.env.WRAP_PROP) return;
    const pr = p.node.property;
    if (!p.node.computed || !pr || pr.__capped) return;
    if (pr.type !== 'CallExpression' && pr.type !== 'MemberExpression') return;
    // skip if this member is an assignment target or the callee of a call (receiver-sensitive)
    const par = p.parent;
    if (par && ((par.type === 'AssignmentExpression' && par.left === p.node) ||
                (par.type === 'UpdateExpression') ||
                (par.type === 'CallExpression' && par.callee === p.node) ||
                (par.type === 'UnaryExpression' && par.operator === 'delete'))) return;
    p.node.property = wrap(pr);
  },
});
// Wrap EVERY named function expression in __setTS(fn, start, end) so its instance toString returns
// __ORIGSRC.slice(start,end) = its original source — keeping every module's self-hash seed correct.
let tsWrapped = 0;
traverse(ast, {
  FunctionExpression(p) {
    if (!p.node.id || p.node.__ts) return;
    const a = p.node.start | 0, b = p.node.end | 0;
    if (b - a < 200) return;            // tiny fns aren't self-hashed; skip to limit overhead
    p.node.__ts = true;
    p.replaceWith(t.callExpression(t.identifier('__setTS'),
      [p.node, t.numericLiteral(a), t.numericLiteral(b)]));
    tsWrapped++;  // don't skip — nested module fns must get their own toString override too
  },
});
process.stderr.write('toString-wrapped ' + tsWrapped + ' named fns\n');

// Hook the SHA-256 fn (its body contains the round constant 0x428a2f98 = 1116352408) to log its INPUT to
// globalThis.__SHA, so we can pin exactly which bytes each digest is computed over (esp. the behavioral one).
let shaHooked = 0;
traverse(ast, {
  Function(p) {
    if (p.node.__sha || !p.node.params || p.node.params.length < 1 || !p.node.body || !p.node.body.body) return;
    let isSha = false;
    p.traverse({ NumericLiteral(np) { if (np.node.value === 1116352408) isSha = true; } });
    if (!isSha) return;
    p.node.__sha = true;
    const inj = parser.parse(
      "try{var __sa=arguments[0];(globalThis.__SHA=globalThis.__SHA||[]).push(typeof __sa==='string'?__sa:(__sa&&__sa.length!=null?Array.prototype.slice.call(__sa):String(__sa)));}catch(e){}",
      { sourceType: 'script', allowReturnOutsideFunction: true }).program.body;
    p.node.body.body.unshift(...inj);
    shaHooked++;
  },
});
process.stderr.write('SHA-256 fns hooked: ' + shaHooked + '\n');

const out = generate(ast, { compact: true, comments: false }).code;
// Idempotent + never-throwing (script is fetched twice; prelude must survive a 2nd run). __HOOKED
// proves execution. __cap is a plain global property so bare `__cap` resolves in any nested scope.
// toString override: when the instrumented big fn's source is read (self-hash), return the ORIGINAL
// so murmur(self_source) yields the correct decoder seed.
const prelude =
  "globalThis.__CAP=globalThis.__CAP||[];" +
  "try{globalThis.__HOOKED=(globalThis.__HOOKED||0)+1;}catch(e){}" +
  "if(!globalThis.__cap){globalThis.__cap=function(v,o){try{var s=null,t=typeof v;" +
  (process.env.BYTES_ONLY ? "if(false)s=v;" : "if(t==='string'&&v.length>=1&&v.length<=200000)s=v;") +
  (process.env.CAP_NUM ? "else if(t==='number'&&isFinite(v))s='#'+v;" : "") +
  "else if(v&&typeof v==='object'&&typeof v.length==='number'&&v.length>=8&&v.length<=300&&typeof v[0]==='number'&&(v instanceof Uint8Array||Array.isArray(v)))" +
  "{s='@'+Array.prototype.map.call(v,function(x){return ((x&255)+256).toString(16).slice(1);}).join('');}" +
  "else if(" + (process.env.WRAP_WA ? '1' : '0') + "&&v&&typeof v==='object'&&v.words&&typeof v.words.length==='number'&&typeof v.sigBytes==='number'&&v.sigBytes<=512){" +
  "var W=v.words,sb=v.sigBytes,hx='@';for(var bi=0;bi<sb;bi++){hx+=(((W[bi>>>2]>>>(24-(bi%4)*8))&255)+256).toString(16).slice(1);}s=hx;}" +
  "if(s!==null){if(typeof s==='string'&&s.length<=64){var M=globalThis.__CAPM||(globalThis.__CAPM={});if(!(''+o in M))M[''+o]=s;}else if(typeof s==='string'&&s.length>=30&&s.length<=20000&&(s.indexOf('{')>=0||s.indexOf('jsrf')>=0)){var G=globalThis.__CAPG||(globalThis.__CAPG={});if(!(''+o in G))G[''+o]=s;}globalThis.__CAP.push([s,o]);if(globalThis.__CAP.length>" + (process.env.CAP_MAX || '300000') + ")globalThis.__CAP.shift();}}catch(e){}return v;};}" +
  "globalThis.__ORIGSRC=" + JSON.stringify(src) + ";" +
  "if(!globalThis.__setTS){globalThis.__setTS=function(f,a,b){try{Object.defineProperty(f,'toString',{value:function(){return globalThis.__ORIGSRC.slice(a,b);},configurable:true,writable:true});}catch(e){try{f.toString=function(){return globalThis.__ORIGSRC.slice(a,b);};}catch(e2){}}return f;};}" +
  // hook native crypto.subtle.digest (the real SHA-256): log [algo, input-bytes-hex] -> __SHA, so we can
  // match each grid digest to the exact bytes hashed (incl. the behavioral one).
  "if(!globalThis.__SHAH){globalThis.__SHAH=1;globalThis.__SHA=globalThis.__SHA||[];try{if(crypto&&crypto.subtle&&crypto.subtle.digest){var __od=crypto.subtle.digest.bind(crypto.subtle);crypto.subtle.digest=function(al,da){try{var u=new Uint8Array(da&&da.buffer?da.buffer:da);var h='';for(var i=0;i<u.length&&i<60000;i++){h+=((u[i]&255)+256).toString(16).slice(1);}globalThis.__SHA.push([''+((al&&al.name)||al),h]);}catch(e){}return __od(al,da);};}}catch(e){}}" +
  // shuffle I/O capture: a transpose is str.split(sep)->permute->arr.join(sep). Hook native split/join;
  // when a join's array is a PERMUTATION of a recent split's result (same sep) and the joined string differs
  // from the split's source, record [pre, post] = a guaranteed same-call matched pair -> __SHUF.
  "if(!globalThis.__SHUFH){globalThis.__SHUFH=1;globalThis.__SHUF=globalThis.__SHUF||[];globalThis.__SHUFDBG={splits:0,joins:0,lenmatch:0,perm:0,diff:0};globalThis.__SHUFD=[];try{(function(){" +
  "var LS={};var oS=String.prototype.split;String.prototype.split=function(se){var r=oS.apply(this,arguments);" +
  "try{if(typeof se==='string'&&se.length>=1&&r&&r.length>4&&this.length>50&&this.length<40000){globalThis.__SHUFDBG.splits++;LS[se]={a:r.slice(),s:''+this};}}catch(e){}return r;};" +
  "var oJ=Array.prototype.join;Array.prototype.join=function(se){var r=oJ.apply(this,arguments);" +
  "try{if(typeof se==='string'&&LS[se]&&this.length>4){globalThis.__SHUFDBG.joins++;if(this.length===LS[se].a.length){globalThis.__SHUFDBG.lenmatch++;var x=this.slice().sort();var y=LS[se].a.slice().sort();var ok=1;for(var i=0;i<x.length;i++){if(x[i]!==y[i]){ok=0;break;}}if(ok){globalThis.__SHUFDBG.perm++;if(r!==LS[se].s&&globalThis.__SHUF.length<40)globalThis.__SHUF.push([LS[se].s,r,se]);}else{globalThis.__SHUFDBG.diff++;if(globalThis.__SHUFD.length<6)globalThis.__SHUFD.push([LS[se].s.slice(0,80),r.slice(0,80),se,this.length]);}}}}catch(e){}return r;};})();}catch(e){}}";
fs.writeFileSync(process.argv[3], prelude + out);
process.stderr.write('wrapped ' + n + ' sites\n');
