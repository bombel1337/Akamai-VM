#!/usr/bin/env node
// sbsdstatic.js <sbsd-script> <out.json>  — PLAN v5 S1/S3: read an SBSD build's signal writes from its source.
//
// S1, the string decoder: the script decodes every string at run time with decoders seeded by a self-hash of its own
// text (RE_STATE 10-18). Instead of re-implementing the 7 decoder families, this runs the build's OWN decoders: a copy
// of the script gets one statement at the top of its outer function, `globalThis.__E = s => eval(s)`, so any
// expression can be evaluated in that scope, and Function.prototype.toString hides the statement, so the self-hash
// (fn + '') sees the original text. The script is run once through sbsdrun.js so its init has happened.
// Every decoder call site `F()[G(k)](args)` (also `.call(null, …)` / `.apply(null, [ … ])`) is then evaluated with
// the decoder's stack context (`Xq.push(<enclosing push>)`, RE_STATE: the key offset reads Xq's top) and replaced
// by its string. Opaque selectors (`Gq(typeof …, qk('', [][[]])) ? junk : real`) and named numeric constants are
// folded the same way.
//
// S3, the signal writes (RE_STATE 10-19): the decoded source names every signal (`<prefix>\d{3}`) at its write site,
// "direct" (`X[name] = expr`) or "pairs" (`DH(l, [name, expr, …])`). For each one this reports the expression and
// its FEATURES: the decoded strings it uses, including those of the functions / dispatcher cases it calls, a few
// levels deep. Features, not runtime values, are what maps a signal across builds.
//
// Env: SBSDRUN (path of sbsdrun.js; default next to this file), SBSD_* as for sbsdrun.js.
const fs = require('fs');
const path = require('path');
const parser = require('@babel/parser');
const traverse = require('@babel/traverse').default;
const generate = require('@babel/generator').default;
const t = require('@babel/types');

const SCRIPT = process.argv[2];
const OUT = process.argv[3];
if (!SCRIPT || !OUT) { console.error('usage: sbsdstatic.js <sbsd-script> <out.json>'); process.exit(2); }
const SRC = fs.readFileSync(SCRIPT, 'utf8');

// ---- the scope hook ----
const m = SRC.match(/^\(function (\w+)\(\)\{/);
if (!m) throw new Error('sbsdstatic: the outer function was not found');
const HOOK = 'globalThis.__E=function(__s){return eval(__s)};';
const patched = SRC.slice(0, m[0].length) + HOOK + SRC.slice(m[0].length);
const tmp = path.join(require('os').tmpdir(), 'sbsdstatic_' + process.pid + '.js');
fs.writeFileSync(tmp, patched);
{
  const oTS = Function.prototype.toString;
  const nat = oTS.call(oTS);
  const spoof = function toString() {
    if (this === spoof) return nat;
    const r = oTS.call(this);
    return r.indexOf(HOOK) >= 0 ? r.split(HOOK).join('') : r;
  };
  Function.prototype.toString = spoof;
}
process.argv[2] = tmp;

process.on('exit', () => {
  try { fs.unlinkSync(tmp); } catch (e) {}
  let out;
  try { out = analyse(); } catch (e) { out = { error: String(e && e.stack || e) }; }
  fs.writeFileSync(OUT, JSON.stringify(out, null, 1));
});
require(process.env.SBSDRUN || path.join(__dirname, 'sbsdrun.js'));

// ---- analysis (runs after the script has run) ----
function E(s) { return global.__E(s); }

function analyse() {
  if (typeof global.__E !== 'function') throw new Error('the scope hook did not run');
  // the decoders' context stack (`Xq` in a7c7, `L0` in 3ee9): the array most often popped
  const STK = (() => { const c = {}; for (const mm of SRC.matchAll(/([\w$]+)\.pop\(\)/g)) c[mm[1]] = (c[mm[1]] || 0) + 1; return Object.keys(c).sort((a, b) => c[b] - c[a])[0]; })();
  const ast = parser.parse(SRC, { errorRecovery: true });
  const outerFn = ast.program.body[0].expression.callee; // (function X(){ ... }())
  const outerBody = outerFn.body;
  const text = n => SRC.slice(n.start, n.end);

  // names declared at the outer level (vars and function declarations): the only identifiers __E can see as is
  const outerNames = new Set();
  for (const st of outerBody.body) {
    if (t.isFunctionDeclaration(st) && st.id) outerNames.add(st.id.name);
    if (t.isVariableDeclaration(st)) for (const d of st.declarations) if (t.isIdentifier(d.id)) outerNames.add(d.id.name);
  }

  // 1. Xq.push(<const>) sites, by enclosing function
  const pushes = new Map(); // fn node -> [{pos, arg}]
  const fnOf = p => { const f = p.getFunctionParent(); return f ? f.node : outerFn; };
  traverse(ast, {
    CallExpression(p) {
      const c = p.node.callee;
      if (t.isMemberExpression(c) && t.isIdentifier(c.object, { name: STK }) && t.isIdentifier(c.property, { name: 'push' }) && p.node.arguments.length === 1) {
        const f = fnOf(p);
        if (!pushes.has(f)) pushes.set(f, []);
        pushes.get(f).push({ pos: p.node.start, arg: text(p.node.arguments[0]) });
      }
    },
  });
  const ctxFor = p => {
    const f = fnOf(p);
    const ps = pushes.get(f) || [];
    let best = null;
    for (const x of ps) if (x.pos < p.node.start) best = x;
    return best ? best.arg : null;
  };

  const isDecoderCallee = c => t.isMemberExpression(c) && c.computed && t.isCallExpression(c.object) && t.isIdentifier(c.object.callee) && c.object.arguments.length === 0 && t.isCallExpression(c.property) && t.isIdentifier(c.property.callee) && c.property.arguments.length === 1;
  // a decoder `F()[G(k)]` whose F or G is declared in an inner function: every build nests a second program (35-39
  // sites) with its own decoders under names the outer one also uses. __E sees only the outer scope, so such a site
  // is never evaluated: in c330 (11-08) the inner `OO` is a getter, the outer `OO` a dispatcher whose
  // `while(jr!=Qr)` never ends when called with no arguments — the static read hung until serve's 90 s timeout.
  let nInner = 0;
  const innerBound = (p, c) => [c.object.callee.name, c.property.callee.name].some(n => { const b = p.scope.getBinding(n); return b && b.scope.block !== outerFn; });
  // 2a. opaque selectors first: `Gq/q7(typeof F()[G(k)], <'undefined' | qk('', [][[]])>) ? a : b`. Their test only
  // reads `typeof` of a decoder method, so evaluating it is safe; evaluating the JUNK arm's decoder call is not — those
  // methods run a trap init that rewrites decoder keys (`AYH.dU = …`) before throwing, which corrupts later decodes.
  let nOpaque = 0;
  traverse(ast, {
    ConditionalExpression: {
      exit(p) {
        const test = p.node.test;
        if (test.start === undefined) return;
        // the inline shape: `typeof F()[G(k)] !== 'undefined'` or `!== <x> + [][[]]` (d7b9). x can be a decoder call
        // that is a trap; x + undefined is 'undefined' (x is '' or []), so the test is folded from the `typeof` alone
        // and x is never evaluated. Folding it keeps the junk arm's trap from running too: in d7b9 two of them
        // rewrote the U2 and VW families' keys, which garbled 17 later signal names.
        const undefRight = r => t.isStringLiteral(r, { value: 'undefined' }) || (t.isBinaryExpression(r, { operator: '+' }) && /^\[\]\[\[\]\]$/.test(text(r.right)));
        if (t.isBinaryExpression(test) && ['===', '!==', '==', '!='].includes(test.operator) && t.isUnaryExpression(test.left, { operator: 'typeof' }) && isDecoderCallee(test.left.argument)
          && undefRight(test.right)) {
          if (innerBound(p, test.left.argument)) return;
          let ty;
          try { ty = E('typeof ' + text(test.left.argument)); } catch (e) { return; }
          const same = ty === 'undefined';
          nOpaque++;
          p.replaceWith(same === (test.operator[0] === '=') ? p.node.consequent : p.node.alternate);
          return;
        }
        const code = text(test);
        // shape: <helper>(typeof F()[G(k)], <anything without calls but qk('', [][[]])>) — helper names differ per build
        if (!t.isCallExpression(test) || test.arguments.length !== 2 || !t.isIdentifier(test.callee)) return;
        const a0 = test.arguments[0];
        if (!t.isUnaryExpression(a0, { operator: 'typeof' }) || !isDecoderCallee(a0.argument) || innerBound(p, a0.argument)) return;
        // the second operand is 'undefined' or `qk(<x>, [][[]])` (= x + undefined, where x is '' or [] or a decoder call
        // that returns ''); it is never evaluated here, since x may be a trap method
        const a1 = test.arguments[1];
        const isUndef = (t.isStringLiteral(a1) && a1.value === 'undefined') || (t.isCallExpression(a1) && a1.arguments.length === 2 && /^\[\]\[\[\]\]$/.test(text(a1.arguments[1])));
        if (!isUndef) return;
        let v;
        try { v = E(test.callee.name + '(typeof ' + text(a0.argument) + ", 'undefined')"); } catch (e) { return; }
        if (typeof v !== 'boolean') return;
        nOpaque++;
        p.replaceWith(v ? p.node.consequent : p.node.alternate);
      },
    },
  });

  // 2. decoder call sites -> strings
  const decoded = new Map(); // node.start -> string
  let nDec = 0, nFail = 0;
  const fails = [];
  const shapes = {}, otherShapes = [];
  let nTrap = 0;
  const evalIn = (ctx, expr) => {
    const s = ctx ? STK + '.push(' + ctx + ');try{(' + expr + ')}finally{' + STK + '.pop()}' : '(' + expr + ')';
    return E(s);
  };
  traverse(ast, {
    CallExpression: {
      exit(p) {
        const n = p.node;
        let site = null;
        if (isDecoderCallee(n.callee)) site = n;
        else if (t.isMemberExpression(n.callee) && !n.callee.computed && t.isIdentifier(n.callee.property) && (n.callee.property.name === 'call' || n.callee.property.name === 'apply') && isDecoderCallee(n.callee.object)) site = n;
        if (!site) return;
        const ctx = ctxFor(p);
        // never call a TRAP method: each family has one (index F7 for Dk, QL for qF, …) that re-runs the family's
        // init or rewrites its key (`JcF = []`, `LvH.YF = qYH[VW]`) — the junk arms of opaque selectors call them.
        const member = site.callee.property && t.isIdentifier(site.callee.property) && (site.callee.property.name === 'call' || site.callee.property.name === 'apply') ? site.callee.object : site.callee;
        if (innerBound(p, member)) { nInner++; return; }
        let fsrc;
        try { fsrc = String(E(text(member))); } catch (e) { fsrc = 'ERR'; }
        // d7b9's traps take no arguments and go through a dispatcher: `function(){return zR.apply(this,[xS,arguments]);}`
        const trap = /^function\(\)\{[\w$]+=\[\];[\w$]+\.call\(this,[\w$]+,\[[\w$]+\]\);return '';\}$/.test(fsrc) || /^function\(\)\{return [\w$]+\.apply\(this,\[[\w$]+,arguments\]\);\}$/.test(fsrc);
        const shape = /^function\s*\(\)\s*\{\s*return [\w$]+;\s*\}$/.test(fsrc) ? 'done' : trap || fsrc === 'ERR' ? 'other' : 'memo';
        shapes[shape] = (shapes[shape] || 0) + 1;
        if (shape === 'other') { if (otherShapes.length < 30 && !otherShapes.some(x => x.f === fsrc.slice(0, 160))) otherShapes.push({ f: fsrc.slice(0, 160), src: text(site).slice(0, 80) }); nTrap++; return; }
        let v;
        try { v = evalIn(ctx, text(site)); } catch (e) { nFail++; if (fails.length < 400) fails.push({ pos: site.start, ctx, err: String(e && e.message).slice(0, 80), src: text(site).slice(0, 120) }); return; }
        if (typeof v !== 'string') { nFail++; if (fails.length < 400) fails.push({ pos: site.start, ctx, type: typeof v, src: text(site).slice(0, 120) }); return; }
        nDec++;
        decoded.set(site.start, v);
        p.replaceWith(t.stringLiteral(v));
        p.skip();
      },
    },
  });

  // 3. fold outer numeric constants
  const constCache = new Map();
  const outerConst = name => {
    if (constCache.has(name)) return constCache.get(name);
    let v;
    try { v = E(name); } catch (e) { v = undefined; }
    const r = typeof v === 'number' && isFinite(v) ? v : undefined;
    constCache.set(name, r);
    return r;
  };
  traverse(ast, {
    Identifier(p) {
      if (!outerNames.has(p.node.name)) return;
      if (!p.isReferencedIdentifier()) return;
      if (p.scope.getBinding(p.node.name) && p.scope.getBinding(p.node.name).scope.block !== outerFn) return;
      if (p.parentPath.isCallExpression({ callee: p.node })) return;
      const v = outerConst(p.node.name);
      if (v !== undefined) p.replaceWith(t.numericLiteral(v));
    },
  });
  // 4. signal names and write sites
  const counts = {};
  for (const v of decoded.values()) { const mm = /^([A-Za-z]{2})\d{3}$/.exec(v); if (mm) counts[mm[1]] = (counts[mm[1]] || 0) + 1; }
  const prefix = Object.keys(counts).sort((a, b) => counts[b] - counts[a])[0];
  const isName = n => t.isStringLiteral(n) && new RegExp('^' + prefix + '\\d{3}$').test(n.value);

  // members of outer constant arrays (`Wr[3]` in 3ee9) after the names were folded to numbers
  traverse(ast, {
    MemberExpression: {
      exit(p) {
        const n = p.node;
        if (!n.computed || !t.isIdentifier(n.object) || !outerNames.has(n.object.name) || !t.isNumericLiteral(n.property)) return;
        if (p.scope.getBinding(n.object.name) && p.scope.getBinding(n.object.name).scope.block !== outerFn) return;
        if (p.parentPath.isAssignmentExpression() && p.parentPath.node.left === n) return;
        let v;
        try { v = E(n.object.name + '[' + n.property.value + ']'); } catch (e) { return; }
        if (typeof v === 'number' && isFinite(v)) p.replaceWith(t.numericLiteral(v));
      },
    },
  });

  // Re-parse the folded source so that scopes and bindings are fresh for the feature walk.
  const folded = generate(ast, { comments: false }).code;
  if (process.env.SBSD_FOLDED) fs.writeFileSync(process.env.SBSD_FOLDED, folded);
  const ast2 = parser.parse(folded, { errorRecovery: true });
  let outer2 = null;
  traverse(ast2, { FunctionExpression(p) { outer2 = p.node; p.stop(); } });

  // FEATURES of an expression: every decoded string it uses, following (a few levels deep) the functions it calls,
  // the dispatcher case a `F(<case>, [...])` call selects, and the values its local variables were assigned. Local
  // names and per-build identifiers are left out on purpose: they change per build.
  const caseIn = (fnPath, label) => {
    let found = null;
    fnPath.traverse({
      SwitchCase(p) { if (!found && p.node.test && t.isNumericLiteral(p.node.test) && p.node.test.value === label) { found = p; p.stop(); } },
      Function(p) { p.skip(); },
    });
    return found;
  };
  const fnOfBinding = bpath => {
    if (bpath.isFunctionDeclaration()) return bpath;
    if (bpath.isVariableDeclarator()) { const i = bpath.get('init'); if (i.node && i.isFunction()) return i; }
    return null;
  };
  // A function a VM program defines: `vm.run(env, "<base64>", k); ({A: A, B: B} = env)`. The program's string
  // constants are stored as <op> <u16 length> <bytes>, and each function's name string follows the strings its body
  // uses, so the strings between the previous defined name and this one are this function's (measured 10-19:
  // PushManager … "BN", hasPrivateToken … "QH" in a7c7; the same strings before "nr" / "UK" in 3ee9).
  const vmStrings = new Map();
  const programStrings = b64 => {
    if (vmStrings.has(b64)) return vmStrings.get(b64);
    const b = Buffer.from(b64, 'base64');
    const out = [];
    for (let i = 0; i + 2 < b.length;) {
      const L = (b[i] << 8) | b[i + 1];
      let ok = L >= 1 && L <= 400 && i + 2 + L <= b.length;
      for (let k = 0; ok && k < L; k++) { const c = b[i + 2 + k]; if (c < 0x20 || c > 0x7e) ok = false; }
      if (ok) { out.push(b.slice(i + 2, i + 2 + L).toString('latin1')); i += 2 + L; } else i++;
    }
    vmStrings.set(b64, out);
    return out;
  };
  // byte offset of each string constant in the program (for the span of a defined function)
  const programStringOffsets = b64 => {
    const b = Buffer.from(b64, 'base64');
    const out = [];
    for (let i = 0; i + 2 < b.length;) {
      const L = (b[i] << 8) | b[i + 1];
      let ok = L >= 1 && L <= 400 && i + 2 + L <= b.length;
      for (let k = 0; ok && k < L; k++) { const c = b[i + 2 + k]; if (c < 0x20 || c > 0x7e) ok = false; }
      if (ok) { out.push(i); i += 2 + L; } else i++;
    }
    return out;
  };
  // the binding is called somewhere: `f(...)`, `f.call(...)`, `f.apply(...)`
  const calledBinding = bnd => bnd.referencePaths.some(r => {
    const p = r.parentPath;
    if (p.isCallExpression() && p.node.callee === r.node) return true;
    if (!p.isMemberExpression() || p.node.object !== r.node || !p.parentPath.isCallExpression() || p.parentPath.node.callee !== p.node) return false;
    const k = p.node.property;
    return ['call', 'apply'].includes(t.isIdentifier(k) && !p.node.computed ? k.name : t.isStringLiteral(k) ? k.value : null);
  });
  const vmFunctionStrings = (assignPath, names, nm) => {
    const st = assignPath.getStatementParent();
    if (!st) return [];
    let prog = null;
    for (const sib of st.getAllPrevSiblings()) {
      sib.traverse({
        CallExpression(q) {
          if (prog) return;
          const a = q.node.arguments;
          if (a.length >= 2 && t.isStringLiteral(a[1]) && a[1].value.length > 100 && /^[A-Za-z0-9+/=]+$/.test(a[1].value)) prog = a[1].value;
        },
      });
      if (prog) break;
    }
    if (!prog) return [];
    const strs = programStrings(prog);
    const at = strs.indexOf(nm);
    if (at < 0) return [];
    let from = 0;
    for (let k = at - 1; k >= 0; k--) if (names.includes(strs[k])) { from = k + 1; break; }
    // the function's byte span: tells apart two builds' functions that use the same strings but differ in code
    // (0d2f vs c204: the same document.location strings, 355 vs 361 bytes, results 36 vs true)
    const offs = programStringOffsets(prog);
    const span = offs[at] - (from > 0 ? offs[from - 1] : 0);
    // ROTATING test: the last function a program defines is the one Akamai swaps per build (10-19, 21 builds: plugins /
    // productSub / location / btoa / appCodeName / addEventListener / userAgent / UA-CH tests, and arithmetic variants of
    // the same strings: 36 vs true vs 3204). Its value needs the program's code (S2), not its strings.
    const last = !strs.slice(at + 1).some(x => names.includes(x));
    // FN=: the defined name, so S2a (sbsdrot.py) finds the function's body in the program (VMS:FN= is per-build noise
    // for the S3 matcher, which skips it)
    return (last ? ['ROTATING', 'FN=' + nm] : []).concat(['SPAN=' + span]).concat(strs.slice(from, at).filter(x => !/^[\w$]{1,2}$/.test(x)));
  };
  const featuresOf = (startPath, depth) => {
    const out = [];
    const seen = new Set();
    let walk;
    // the state before `sc` in a regenerator switch: what `ctx.sent` resumes with. With `idx`, and when that state
    // awaits `Promise.all([...])`, only element idx (the code reads `x[idx]` of the result).
    const prevState = (sc, idx, d) => {
      const cases = sc.parentPath.get('cases');
      const i = cases.findIndex(c => c.node === sc.node);
      if (i <= 0) return;
      const prev = cases[i - 1];
      if (idx !== null) {
        let arr = null;
        prev.traverse({
          CallExpression(q) {
            if (arr) return;
            const c = q.node.callee;
            if (t.isMemberExpression(c) && t.isStringLiteral(c.property, { value: 'all' }) && q.node.arguments.length && t.isArrayExpression(q.node.arguments[0])) arr = q.get('arguments.0');
          },
          Function(q) { q.skip(); },
        });
        if (arr && arr.node.elements[idx]) { out.push('ALL#'); walk(arr.get('elements.' + idx), d); return; }
      }
      prev.get('consequent').forEach(c => walk(c, d));
    };
    const onIdent = (p, d) => {
      if (d <= 0 || !p.isReferencedIdentifier()) return;
      const nm = p.node.name;
      if (nm === 'undefined' || nm === 'NaN' || nm === 'Infinity') return;
      const bnd = p.scope.getBinding(nm);
      if (!bnd) { out.push('G:' + nm); return; } // a real global (window, document, Error, …)
      const key = bnd.identifier.start + ':' + nm;
      const call = p.parentPath.isCallExpression() && p.parentPath.node.callee === p.node ? p.parentPath : null;
      if (call && call.node.arguments.length && t.isNumericLiteral(call.node.arguments[0])) {
        const fp = fnOfBinding(bnd.path);
        if (fp) {
          const ck = key + '#' + call.node.arguments[0].value;
          if (seen.has(ck)) return;
          seen.add(ck);
          const cs = caseIn(fp, call.node.arguments[0].value);
          if (cs) { cs.get('consequent').forEach(c => walk(c, d - 1)); return; }
        }
      }
      // a regenerator context's temporary, `ctx["t5"]`: follow what that function stored there (and, for
      // `ctx["sent"]`, the previous state's expression, which is what the generator resumed with)
      const paramTok = () => 'PARAM#' + (bnd.path.listKey === 'params' ? bnd.path.key : '?');
      const memberIdx = p.parentPath.isMemberExpression() && p.parentPath.node.object === p.node && t.isNumericLiteral(p.parentPath.node.property) ? p.parentPath.node.property.value : null;
      if (bnd.kind === 'param' && p.parentPath.isMemberExpression() && p.parentPath.node.object === p.node && t.isStringLiteral(p.parentPath.node.property)) {
        out.push(paramTok());
        const prop = p.parentPath.node.property.value;
        const ck = key + '.' + prop;
        if (seen.has(ck)) return;
        seen.add(ck);
        const fn = bnd.scope.path;
        fn.traverse({
          AssignmentExpression(q) {
            const l = q.node.left;
            if (!t.isMemberExpression(l) || !t.isIdentifier(l.object, { name: nm }) || !t.isStringLiteral(l.property, { value: prop })) return;
            if (q.scope.getBinding(nm) !== bnd) return;
            const r = q.get('right');
            if (r.isMemberExpression() && t.isIdentifier(r.node.object, { name: nm }) && t.isStringLiteral(r.node.property, { value: 'sent' })) {
              const sc = q.findParent(x => x.isSwitchCase());
              if (sc) prevState(sc, null, d - 1);
              return;
            }
            walk(r, d - 1);
          },
        });
        return;
      }
      if (seen.has(key + '@' + memberIdx)) return;
      seen.add(key + '@' + memberIdx);
      if (bnd.kind === 'param') { out.push(paramTok()); return; }
      const fp = fnOfBinding(bnd.path);
      if (fp) {
        if (fp.node.body && fp.node.body.end - fp.node.body.start > 20000) return; // a dispatcher called without a case
        walk(fp.get('body'), d - 1);
        return;
      }
      for (const v of bnd.constantViolations) {
        if (!v.isAssignmentExpression()) continue;
        if (t.isObjectPattern(v.node.left)) {
          // destructured out of a VM-run environment: `({LR: LR} = env)` — a function a VM program defined. A name
          // the code never calls is a local the program only initialises (05ae / 0f79: `xN = new Set(); tX = false`
          // in the UA-CH brand signal, plain JS in every other build), so it is not a VM function.
          if (calledBinding(bnd)) {
            const props = v.node.left.properties;
            const idx = props.findIndex(q => t.isObjectProperty(q) && t.isIdentifier(q.value, { name: nm }));
            out.push('VM#' + idx + '/' + props.length);
            for (const x of vmFunctionStrings(v, props.map(q => q.value && q.value.name), nm)) out.push('VMS:' + x);
          }
          walk(v.get('right'), d - 1);
          continue;
        }
        const r = v.get('right');
        walk(r, d - 1);
        // a regenerator state's `x = ctx.sent`: the value comes from the previous state's expression
        if (r.isMemberExpression() && t.isStringLiteral(r.node.property, { value: 'sent' })) {
          const sc = v.findParent(q => q.isSwitchCase());
          if (sc) prevState(sc, memberIdx, d - 1);
        }
      }
      if (bnd.path.isVariableDeclarator() && bnd.path.node.init) walk(bnd.path.get('init'), d - 1);
    };
    walk = (pth, d) => {
      if (!pth || !pth.node) return;
      if (pth.isStringLiteral()) { out.push(pth.node.value); return; }
      if (pth.isIdentifier()) { onIdent(pth, d); return; }
      pth.traverse({
        StringLiteral(p) { out.push(p.node.value); },
        Identifier(p) { onIdent(p, d); },
      });
    };
    walk(startPath, depth);
    return out;
  };

  const enclosingCtx = p => {
    const f = p.getFunctionParent();
    if (!f) return [];
    const out = [];
    f.traverse({ StringLiteral(q) { out.push(q.node.value); }, Function(q) { q.skip(); } });
    return out;
  };
  // every VM program that defines functions (`vm.run(env, "<b64>", k); ({A: A, …} = env)`): its base64, the env's
  // keys, the defined names in destructuring order, and each name's string-constant offset in the program (S2a)
  const vmDefs = [];
  traverse(ast2, {
    AssignmentExpression(p) {
      if (!t.isObjectPattern(p.node.left)) return;
      const names = p.node.left.properties.map(q => q.value && q.value.name).filter(Boolean);
      const st = p.getStatementParent();
      if (!st) return;
      let prog = null, env = null, entry = null;
      for (const sib of st.getAllPrevSiblings()) {
        sib.traverse({
          CallExpression(q) {
            if (prog) return;
            const a = q.node.arguments;
            if (a.length >= 2 && t.isStringLiteral(a[1]) && a[1].value.length > 100 && /^[A-Za-z0-9+/=]+$/.test(a[1].value)) {
              prog = a[1].value;
              if (a[2] && t.isNumericLiteral(a[2])) entry = a[2].value;
            }
          },
        });
        if (prog) break;
      }
      if (!prog) return;
      const strs = programStrings(prog), offs = programStringOffsets(prog);
      const at = {};
      for (const n of names) { const i = strs.indexOf(n); at[n] = i >= 0 ? offs[i] : null; }
      vmDefs.push({ names, prog, entry, nameAt: at });
    },
  });
  const direct = [], pairs = [], arrDebug = [];
  traverse(ast2, {
    AssignmentExpression(p) {
      const l = p.node.left;
      if (t.isMemberExpression(l) && l.computed && isName(l.property)) {
        direct.push({ name: l.property.value, pos: p.node.start, expr: generate(p.node.right).code.slice(0, 400), features: featuresOf(p.get('right'), 4), ctx: enclosingCtx(p) });
      }
    },
    ArrayExpression(p) {
      const el = p.node.elements;
      if (el.some(isName) && !(el.length % 2 === 0 && el.every((x, i) => i % 2 || isName(x)))) arrDebug.push(generate(p.node).code.slice(0, 600));
      if (el.length < 2 || el.length % 2 || !isName(el[0])) return;
      const grp = { pos: p.node.start, items: [], ctx: enclosingCtx(p) };
      for (let i = 0; i < el.length; i += 2) {
        if (!isName(el[i])) return;
        grp.items.push({ name: el[i].value, expr: generate(el[i + 1]).code.slice(0, 400), features: featuresOf(p.get('elements.' + (i + 1)), 4) });
      }
      pairs.push(grp);
    },
  });
  // signals written by VM programs (ver, Cv, Cd, Cgs, …, chain 2): their names are string constants of a program
  const nameRe = new RegExp('^' + prefix + '\\d{3}$');
  const programs = [];
  for (const v of new Set(decoded.values())) {
    if (v.length < 100 || !/^[A-Za-z0-9+/=]+$/.test(v)) continue;
    const strs = programStrings(v);
    const names = strs.filter(x => nameRe.test(x));
    if (names.length) programs.push({ len: v.length, names, strings: strs.filter(x => !/^[\w$]{1,2}$/.test(x) && !nameRe.test(x)).slice(0, 80) });
  }
  const allNames = new Set();
  for (const v of decoded.values()) if (new RegExp('^' + prefix + '\\d{3}$').test(v)) allNames.add(v);
  return { script: SCRIPT, shapes, otherShapes, nTrap, innerSites: nInner, stack: STK, nOpaque, arrDebug, fails, prefix, decodedSites: nDec, failedSites: nFail, names: [...allNames].sort(), programs, vmDefs, direct, pairs, encoders: valueEncoders(folded) };
}

// The value encoders (10-27, every build since d7b9): the device data a build collects twice, once in the page and
// once in a worker, is sent with each character shifted in a 68-letter alphabet ("Win32" -> "Vhm21" in the page,
// "Uglbm" + ... in the worker, at another shift). sbsdtemplate.py re-encodes a donor's plain values with them, so a
// static template speaks the build's format; plain values are refused at the hard challenge.
// Each encoder is given as {from: PROBE, to: what it makes of PROBE}: a character table, whatever its alphabet.
const PROBE = Array.from({ length: 95 }, (_, i) => String.fromCharCode(32 + i)).join('');
const shifted = (alpha, r) => [...PROBE].map(c => { const i = alpha.indexOf(c); return i < 0 ? c : alpha[((i + r) % alpha.length + alpha.length) % alpha.length]; }).join('');
function valueEncoders(folded) {
  const out = {};
  // the worker's: plain source in a Blob, `l(e,"<dir>","<k>")` over `o="<alphabet>",a=<n>` (dir "0" shifts down)
  let alpha = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890([.:{'"; // f2b6..3720's
  const w = folded.match(/l\(e,\\?"(\d)\\?",\\?"(\d+)\\?"\)\},o=\\?"((?:[^"\\]|\\\\.)+?)\\?",a=(\d+)/);
  if (w && w[3].replace(/\\(.)/g, '$1').length === +w[4]) {
    alpha = w[3].replace(/\\(.)/g, '$1');
    const r = w[1] === '0' ? -Number(w[2]) : Number(w[2]);
    out.worker = { shift: r, from: PROBE, to: shifted(alpha, r) };
  }
  // the page's: a VM-defined function (KA in 3720) that cannot be called from here, so its shift is read off this
  // run: the one under which node's own navigator.platform and userAgent are among the values the script stored
  const store = global.__CFI_STORE && global.__CFI_STORE();
  const nav = global.navigator;
  if (store && nav && nav.platform && nav.userAgent) {
    const vals = new Set(Object.values(store).filter(v => typeof v === 'string'));
    const enc = (s, r) => [...s].map(c => { const i = alpha.indexOf(c); return i < 0 ? c : alpha[((i + r) % alpha.length + alpha.length) % alpha.length]; }).join('');
    for (let r = -alpha.length + 1; r < alpha.length; r++) {
      if (r !== 0 && vals.has(enc(nav.platform, r)) && vals.has(enc(nav.userAgent, r))) { out.page = { shift: r, from: PROBE, to: shifted(alpha, r) }; break; }
    }
  }
  // which signals each encoder wrote: the two results arrive as one array, [page, worker]
  // (`var NYI = DJI[0]; var jmI = DJI[1]; var xjI = NYI["data"]["uad"]; var nnI = jmI["data"]["uad"]`), and every
  // device signal reads one of those four names
  // the build's list separators, for what a plain build joins with "," ";" "|": three one-character constants after
  // the error marker (`var tU = "CustomErrorAfterFunctionCall"; var xI = ""["concat"]("&"); …("$"); …("%")` in 3720,
  // "^" "$" "!" in 38e7 — they change per build)
  const sep = folded.match(/"CustomErrorAfterFunctionCall";\s*var [\w$]+ = ""\["concat"\]\("(.)"\);\s*var [\w$]+ = ""\["concat"\]\("(.)"\);\s*var [\w$]+ = ""\["concat"\]\("(.)"\);/);
  if (sep) out.separators = { ',': sep[1], ';': sep[2], '|': sep[3] };
  // (other statements may sit between them: f2b6 puts a push and `var RzY = {}` in the middle)
  for (const pair of folded.matchAll(/var ([\w$]+) = ([\w$]+)\[0\];\s*var ([\w$]+) = \2\[1\];/g)) {
    const [, page, , worker] = pair;
    const near = folded.slice(pair.index, pair.index + 800);
    const uad = r => (near.match(new RegExp('var ([\\w$]+) = ' + r.replace(/\$/g, '\\$') + '\\["data"\\]\\["uad"\\]')) || [])[1];
    if (uad(page) && uad(worker)) { out.roots = { page: [page, uad(page)], worker: [worker, uad(worker)] }; break; }
  }
  return out;
}
