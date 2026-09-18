// Rewrites every `a + b` into `__plus(a, b, <source offset>)` so the site that BUILDS a target string
// can be named. Far lighter than instrument.js, which wraps every expression.
//
//   node plushook.js <in.js> <out.js> <target string>
//
// At runtime the prelude prints the first offset whose result contains the target. That offset is the
// position in THIS file, and the surrounding source is what produces the value.
//
// LIMITATION, measured 2026-09-17: a delivery SELF-HASHES its own source to seed its string decoders, so
// rewriting it makes every decoded string wrong and the run dies with `X[...] is not a function` (the
// same failure RE_STATE records for akrun's VM-dump hook). This tool is therefore only usable together
// with instrument.js's toString defeat, which is why the slow full instrumentation exists. Left here
// because the '+' targeting is right — it is the source-hash defence that has to be handled first.
const fs = require('fs');
const parser = require('@babel/parser');
const traverse = require('@babel/traverse').default;
const generate = require('@babel/generator').default;
const t = require('@babel/types');

const src = fs.readFileSync(process.argv[2], 'utf8');
const target = process.argv[4];

const ast = parser.parse(src, { errorRecovery: true, sourceType: 'script' });
let wrapped = 0;
traverse(ast, {
  BinaryExpression(p) {
    if (p.node.operator !== '+' || p.node.__ph) return;
    const off = p.node.start || 0;
    const call = t.callExpression(t.identifier('__plus'), [p.node.left, p.node.right, t.numericLiteral(off)]);
    call.__ph = true;
    p.replaceWith(call);
    p.skip();
    wrapped++;
  },
});

const prelude = `if(!globalThis.__plus){globalThis.__plus=function(a,b,off){var r;try{r=a+b;}catch(e){throw e;}
try{if(typeof r==="string"&&r.length>=${target.length}&&r.indexOf(${JSON.stringify(target)})>=0&&!globalThis.__PHSEEN){
globalThis.__PHSEEN=1;process.stderr.write("PLUSHIT off="+off+" len="+r.length+" left="+JSON.stringify(String(a).slice(0,60))+" right="+JSON.stringify(String(b).slice(0,60))+"\\n");}}catch(e){}
return r;};}
`;
const out = generate(ast, { compact: true, comments: false }).code;
fs.writeFileSync(process.argv[3], prelude + out);
console.error(`plushook: wrapped ${wrapped} '+' expressions`);
