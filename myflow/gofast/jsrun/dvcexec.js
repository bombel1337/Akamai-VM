// Faithful executor for the captured Akamai VM bytecode, driven by the matched opcode+symbol bundle.
// Goal: run the 2481-byte program (defines _fR/_E6/_vE/_Xv), extract _Xv, and call it to reproduce dvc.
const fs = require('fs');
const B = JSON.parse(fs.readFileSync(__dirname + '/login_vm_bundle.json', 'utf8'));
const bytes = Buffer.from(B.bytecode_b64, 'base64');

// ---- scope: helpers + slot-number aliases from symbols, plus inferred constants + stubs ----
const scope = {};
for (const name in B.symbols) {
  const s = B.symbols[name];
  if (s.t === 'function' && s.fn) { try { scope[name] = eval('(' + s.fn + ')'); } catch (e) { scope[name] = function () {}; } }
  else if (typeof s.val === 'number') scope[name] = s.val;
}
// inferred constants (seen in handler bodies but not captured as symbols)
Object.assign(scope, {
  HZ: { V: '__PC', p: 102 }, Zd: 0, PL: 1, DZ: 2, rW: 8,  // HZ.p=102 = block/return terminator opcode
  // other small constants used by ops _Xv may hit — guesses, refined on error
  LG: 'object', RP: 0, UN: 12, KJ: 0, KB: 0, pG: 4294967296, rw: 24, qU: 16, wE: 0, ZL: '', jJ: 0,
  gR: 0, VN: 0, CE: 0, hZ: 0, NW: 0, YL: 0, Jw: 0, A: 0, Ep: 0, HJ: 0, nJ: 0, tE: 0,
  IR: [0, 127, 1023], // op 30 exponent-bias table (guess)
});
// missing helper refs -> resolved after vm exists (VZ/mE/AJ = vm); stubs for the rest
['IZ', 'GG', 'Ew', 'BP', 'nX', 'cE', 'UW', 'bL', 'IN', 'xX', 'dg', 'Cw', 'xF', 'zB', 'RX'].forEach(n => { if (!(n in scope)) scope[n] = 0; });
// string-decoder tables: gg()->Id (typeof strings), FF()->tF (empty-string inits), others->'' .
// The REAL field strings ("charCodeAt","toString",the alphabet,...) come from readStr in the bytecode,
// NOT these tables, so returning 'object'/'' for the typeof-checks and init-strings is enough.
global.Id = new Proxy({}, { get: () => (() => 'object') });
global.tF = new Proxy({}, { get: () => (() => '') });
global.rN = new Proxy({}, { get: () => (() => 'length') });  // op116 peek uses kF()[..]() as the stack "length" key
global.Vh = new Proxy({}, { get: () => (() => '') });
global.Jd = new Proxy({}, { get: () => (() => '') });
global.DF = () => new Proxy({}, { get: () => 'k' });

// ---- vm object ----
const vm = {};
vm[scope.JN] = [];                 // stack
vm[scope.Op] = { __PC: 0 };        // registers (PC lives here under HZ.V)
vm[scope.QX] = bytes;              // bytecode
vm[scope.mG] = global;             // "boxes"/global scope object (window/navigator/Math/String live here)
vm[scope.Bd] = { x: null };        // "this"-box
scope.VZ = vm; scope.mE = vm; scope.AJ = vm; scope.NP = 0;
scope.IZ = function () {}; scope.Ew = function () {}; scope.BP = function () { return {}; };
scope.nX = function () {}; scope.cE = function () {};
const REG = {};                                              // name -> value store (op 41 else-branch)
scope.UW = function (nm, v) { REG[nm] = v; };                // store-by-name (this=mG); how _fR/_vE/_Xv get stored
scope.bL = function (cd) { return { x: (cd in REG ? REG[cd] : globalThis[cd]) }; };  // resolve stored name or global, boxed
scope.IN = function () {}; scope.Jp = scope.Jp || function () {};

// window surface the program reads (bmak.startTs, navigator.userAgent)
global.window = { bmak: { startTs: 1787320637356 }, navigator: { userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36" } };
global.navigator = global.window.navigator; global.document = { createElement: () => ({ getElementsByTagName: () => [], ATTRIBUTE_NODE: 2, baseURI: '' }) };
scope.window = global.window; scope.document = global.document; scope.Math = Math; scope.String = String; scope.parseInt = parseInt; scope.Proxy = Proxy; scope.Array = Array; scope.Error = Error;

// auto-stub any remaining unknown identifier in the handlers as global 0 (mostly ignored args to the
// stubbed decoder tables). Real logic constants we set explicitly above (Zd/PL/DZ/rW/HZ) win.
const reserved = new Set(['this', 'if', 'for', 'var', 'return', 'new', 'typeof', 'while', 'switch', 'case', 'break', 'default', 'throw', 'function', 'else', 'in', 'of', 'let', 'const', 'void', 'null', 'true', 'false', 'String', 'Math', 'Array', 'Error', 'Proxy', 'parseInt', 'window', 'document', 'navigator', 'undefined', 'JSON', 'Object', 'get', 'set', 'try', 'catch', 'finally', 'delete', 'instanceof', 'do', 'continue']);
for (const op in B.opcodes) for (const m of B.opcodes[op].matchAll(/[A-Za-z_$][\w$]*/g)) {
  const id = m[0];
  if (reserved.has(id) || id in scope || global[id] !== undefined) continue;
  global[id] = 0;
}
// compile handlers into functions bound to scope
const names = Object.keys(scope);
function compile(src) { return new Function(...names, 'return (' + src + ');').apply(null, names.map(n => scope[n])); }
const handlers = {};
for (const op in B.opcodes) { try { handlers[op] = compile(B.opcodes[op]); } catch (e) { handlers[op] = function () { throw new Error('compile op ' + op + ': ' + e.message); }; } }
// install handlers on vm under their numeric keys AND make slot-aliases (this[tX] etc.) resolve to them
for (const op in handlers) vm[op] = handlers[op];
// capture every closure op 97 (function-literal) creates -> these are _fR,_E6,_vE,_Xv
const created = [];
const orig97 = handlers[97];
handlers[97] = function () { orig97.call(this); const st = this[scope.JN]; const top = st[st.length - 1]; if (typeof top === 'function') created.push({ pc: this[scope.Op][scope.HZ.V], f: top }); };
vm[97] = handlers[97];
// optional op tracer for debugging function calls
global.__TR = null;
// override op 126: model the loop counter as a NORMAL incrementing box (post-increment: return old, bump x).
// The real VM wraps it in an increment-on-read Proxy (anti-analysis); if this normal model reproduces the
// helpers/dvc correctly, the Proxy was behaviorally equivalent to i++ here.
handlers[126] = function () {
  const st = this[scope.JN]; const TJ = st.pop(); const Rg = this[198].call(this);
  if (typeof TJ !== 'object') throw new Error('op126 non-object');
  if (Rg > 1) { TJ.x++; return; }
  st.push(new Proxy(TJ, { get(xd, PZ) { if (global.__PLOG && global.__PLOG.length < 40) global.__PLOG.push(PZ + '=' + xd.x); if (Rg) return ++xd.x; return xd.x++; } }));
};
global.__GUARD = 0;
for (const op in handlers) { const h = handlers[op]; vm[op] = function () { if (global.__GUARD && ++global.__GC > global.__GUARD) throw new Error('step guard tripped'); if (global.__TR && global.__TR.length < 5000) global.__TR.push(op); return h.apply(this, arguments); }; }

// ---- run the main loop ----
const PCKEY = scope.HZ.V;
let steps = 0, err = null; const trace = [];
try {
  while (vm[scope.Op][PCKEY] < bytes.length) {
    const pc = vm[scope.Op][PCKEY];
    const op = bytes[vm[scope.Op][PCKEY]++];
    if (trace.length < 60) trace.push(pc + ':' + op);
    const h = vm[op];
    if (typeof h !== 'function') { err = 'no handler for op ' + op + ' at pc ' + pc; break; }
    h.call(vm);
    if (++steps > 2000000) { err = 'step limit'; break; }
  }
} catch (e) { err = e.message + ' @pc ' + vm[scope.Op][PCKEY] + ' step ' + steps; }
console.log('opcode trace:', trace.join(' '));
console.log('ran', steps, 'steps; err:', err, '| final PC:', vm[scope.Op][PCKEY], '/', bytes.length);
// recursively collect all functions reachable in the VM state (stack, registers, boxes)
const found = [], seen = new Set();
function walk(o, path, depth) {
  if (depth > 4 || o == null || seen.has(o)) return;
  if (typeof o === 'function') { found.push({ path, f: o }); return; }
  if (typeof o !== 'object') return;
  seen.add(o);
  const keys = Array.isArray(o) ? o.map((_, i) => i) : Object.keys(o);
  for (const k of keys) { try { walk(o[k], path + '.' + k, depth + 1); } catch (e) {} }
}
console.log('op-97 closures created:', created.length, 'at pcs', created.map(c => c.pc));
if (created[3]) {
  global.__TR = []; let r; try { r = created[3].f(9, 5, 3, 7); } catch (e) { r = 'ERR:' + e.message; }
  const t = global.__TR; global.__TR = null;
  console.log('_Xv(9,5,3,7) =', JSON.stringify(r));
  console.log('  uses op52(in)?', t.includes('52'), 'op118(arr)?', t.includes('118'), 'op190(readStr)?', t.includes('190'), 'op126(proxy)?', t.includes('126'), 'total ops:', t.length);
  console.log('  op231(call)?', t.includes('231'), 'op144(try)?', t.includes('144'));
  // _vE should be djb2-xor: h=5381; h=(h*33)^c; >>>0
  const djb2 = s => { let h = 5381; for (let i = 0; i < s.length; i++) h = ((h * 33) ^ s.charCodeAt(i)); return h >>> 0; };
  const JNk = scope.JN, nRk = scope.nR, Opk = scope.Op, xRk = scope.xR;
  global.__LOG = [];
  const push = (s) => { if (global.__LOG && global.__LOG.length < 40) global.__LOG.push(s); };
  const dumpStack = (st) => '[' + st.map(v => (v && typeof v === 'object' && 'x' in v) ? ('B' + v.x) : (typeof v === 'function' ? 'fn' : (typeof v === 'string' ? '"' + v.slice(0, 3) + '"' : v))).join(',') + ']';
  vm[199] = function () { push('cmp stk=' + dumpStack(this[JNk])); const a = this[nRk](), b = this[nRk](); push('  ' + a + '<' + b); this[JNk].push(scope.CB(a, b)); };
  vm[82] = function () { const NE = arguments[0], dG = arguments[1]; push('setReg[' + NE + ']=' + (typeof dG === 'object' ? 'box' : dG)); this[Opk][NE] = dG; };
  vm[126] = function () { push('inc126 pre stk=' + dumpStack(this[JNk])); const TJ = this[JNk].pop(); const Rg = this[xRk](); const before = TJ && TJ.x; if (Rg > 1) { TJ.x++; this[JNk].push(TJ); } else { this[JNk].push(new Proxy(TJ, { get(xd, PZ) { if (PZ === 'x') return xd.x++; return xd[PZ]; } })); } push('  Rg=' + Rg + ' x:' + before + '->' + (TJ && TJ.x)); };
  for (const bop of [150, 165, 208]) { const hb = handlers[bop]; vm[bop] = function () { const r = hb.apply(this, arguments); push('box' + bop + '(' + Array.from(arguments).map(a => typeof a === 'object' ? 'o' : a).join(',') + ')=' + (r && 'x' in r ? 'B' + r.x : r)); return r; }; }
  const h163 = handlers[163];
  vm[163] = function (hU) { const v = this[Opk][hU]; push('getReg[' + hU + ']=' + (v && typeof v === 'object' ? ('box' + (v.x)) : v)); return v; };
  const _UW = scope.UW, _bL = scope.bL;
  scope.UW = function (nm, v) { push('UW ' + nm + '=' + (v && typeof v === 'object' ? 'box' : v)); _UW.call(this, nm, v); };
  scope.bL = function (cd) { const r = _bL(cd); push('bL ' + cd + '=' + (r && r.x && typeof r.x === 'object' ? 'box' : (r ? r.x : r))); return r; };
  const h13 = handlers[13], h23 = handlers[23];
  vm[13] = function () { const c = this[xRk](); const zR = this[48](); const cond = this[nRk](c); push('jmp13 c=' + c + ' cond=' + cond + ' ->' + zR); if (cond) this[Opk][scope.HZ.V] = zR; };
  vm[23] = function () { const nZ = this[xRk](); const YJ = this[48](); const cond = this[nRk](nZ); push('jmp23 nZ=' + nZ + ' !cond=' + (!cond) + ' ->' + YJ); if (!cond) this[Opk][scope.HZ.V] = YJ; };
  global.__GUARD = 400; global.__GC = 0;
  let rr; try { rr = created[2].f('ab'); } catch (e) { rr = 'ERR:' + e.message.slice(0, 30); }
  global.__GUARD = 0;
  console.log('  _vE("ab") =', rr, ' vs djb2 =', djb2('ab'));
  console.log('  log:', global.__LOG.join(' | '));
}
// _Xv is the last/largest (pc ~2466). Call each created fn with test inputs.
const tries = [[9, 5, 3, 7], [0, 5, 3, 7], [9, 9, 9, 9], [1, 2, 3, 4], [0, 0, 0, 0]];
created.forEach((c, i) => {
  console.log('--- created fn ' + i + ' (pc ' + c.pc + ') ---');
  for (const args of tries) {
    let r; try { r = c.f.apply(null, args); r = (typeof r === 'string') ? JSON.stringify(r) : (typeof r); } catch (e) { r = 'err:' + e.message.slice(0, 60); }
    console.log('  (' + args.join(',') + ') ->', r);
  }
});
