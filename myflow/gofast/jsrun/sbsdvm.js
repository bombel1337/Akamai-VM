#!/usr/bin/env node
// sbsdvm.js <sbsd-script> [out.json]  — read a build's SBSD VM out of the script (Plan v5 S1 + S2).
//
// Runs the script in sbsdrun.js's mock (no browser, no network) and keeps what the build's own code produces:
//   progs    every base64 program handed to the VM, unique, in first-run order (the script's string decoder is
//            seeded by a self-hash of its source, so letting the script decode them is exact; S1)
//   opcodes  the interpreter's handlers {opcode byte: source}, read off the live VM instances (S2)
//   symbols  the closure values those handlers name (property keys such as `this[t2]`, helper functions), read
//            through the inspector's [[Scopes]] — the same {t,val,fn,arr,len} shape as ghostwire's vm_bundle.json,
//            so ../../../opcodes_from_dump.js lifts it unchanged.
// Nothing here is a template source: the VALUES node's mock produces are never used, only the build's code.
const fs = require('fs');
const path = require('path');
const inspector = require('inspector');
const realTimeout = setTimeout; // the mock queues setTimeout; keep the real one
const TS = Function.prototype.toString;
const oApply = Function.prototype.apply;
const SCRIPT = path.resolve(process.argv[2] || '');
const OUT = process.argv[3] || null;
if (!process.argv[2]) { process.stderr.write('usage: sbsdvm.js <sbsd-script> [out.json]\n'); process.exit(2); }

// The VM instance: an object with many numeric-keyed function properties (its handlers). Every program run calls
// `<run>.apply(instance, ...)`, so Function.prototype.apply sees each instance; handlers are complete by then.
const nHandlers = (t) => { let c = 0; for (const k of Reflect.ownKeys(t)) if (typeof k === 'string' && k.length < 4 && k[0] >= '0' && k[0] <= '9' && typeof t[k] === 'function') c++; return c; };
const insts = new Set();
Function.prototype.apply = function (t, a) {
  if (t && typeof t === 'object' && !Array.isArray(t) && !insts.has(t) && insts.size < 2000) { try { if (nHandlers(t) >= 10) insts.add(t); } catch (e) {} }
  return Reflect.apply(oApply, this, [t, a]);
};

process.argv = [process.argv[0], path.join(__dirname, 'sbsdrun.js'), SCRIPT];
const write = process.stdout.write.bind(process.stdout);
process.stdout.write = () => true; // sbsdrun's own SBSD= line is not wanted here
require('./sbsdrun.js');

const SETTLE_MS = +(process.env.SBSDVM_WAIT_MS || 12000);
realTimeout(() => {
  const out = { script: path.basename(SCRIPT), progs: [], instances: insts.size, opcodes: {}, symbols: {}, errors: [] };
  // programs: atob taps, kept when the VM decodes them (they start with an opcode byte the handlers know)
  const seen = new Set();
  for (const p of global.__PROGS || []) if (!seen.has(p)) { seen.add(p); out.progs.push(p); }
  let ref = null;
  for (const t of insts) {
    for (const k of Reflect.ownKeys(t)) {
      if (typeof k !== 'string' || !/^\d+$/.test(k) || typeof t[k] !== 'function') continue;
      const s = TS.call(t[k]);
      if (out.opcodes[k] !== undefined && out.opcodes[k] !== s) out.errors.push('opcode ' + k + ' differs between instances');
      out.opcodes[k] = s;
      if (!ref) ref = t[k];
    }
  }
  // keep only the base64 strings that parse as programs of this VM (first byte is a handler)
  out.progs = out.progs.filter(p => { try { return out.opcodes[Buffer.from(p, 'base64')[0]] !== undefined; } catch (e) { return false; } });
  if (ref) {
    const s = new inspector.Session(); s.connect();
    const post = (m, p) => { let r, e; s.post(m, p, (er, res) => { e = er; r = res; }); if (e) throw new Error(m + ': ' + e.message); return r; };
    global.__SBSDVM_REF = ref; global.__SBSDVM_TS = TS;
    const fo = post('Runtime.evaluate', { expression: 'globalThis.__SBSDVM_REF' }).result.objectId;
    const internal = post('Runtime.getProperties', { objectId: fo, ownProperties: true }).internalProperties || [];
    const scopes = internal.find(p => p.name === '[[Scopes]]');
    const list = scopes ? post('Runtime.getProperties', { objectId: scopes.value.objectId, ownProperties: true }).result : [];
    const fnSrc = (objectId) => { try { return post('Runtime.callFunctionOn', { objectId, functionDeclaration: 'function(){return globalThis.__SBSDVM_TS.call(this).slice(0,4000)}', returnByValue: true }).result.value; } catch (e) { return null; } };
    // inner scopes first: a name shadowed nearer the handler wins
    for (const sc of list) {
      const d = String(sc.value.description || '');
      if (!/Closure|Script/.test(d)) continue;
      const vars = post('Runtime.getProperties', { objectId: sc.value.objectId, ownProperties: true }).result;
      for (const v of vars) {
        if (out.symbols[v.name] !== undefined) continue;
        const val = v.value || {};
        const e = { t: val.type === 'object' && val.subtype === 'null' ? 'null' : val.type, fn: null, arr: val.subtype === 'array', len: null, val: null };
        if (val.type === 'number' || val.type === 'string' || val.type === 'boolean') e.val = val.value;
        if (val.type === 'function' && val.objectId) e.fn = fnSrc(val.objectId);
        if (e.arr) { const m = /\((\d+)\)/.exec(val.description || ''); if (m) e.len = +m[1]; }
        // small plain objects (the register-index table `cJ = {T, l, f}`): keep their scalar members
        if (val.type === 'object' && !e.arr && val.objectId && val.className === 'Object') {
          try {
            const ps = post('Runtime.getProperties', { objectId: val.objectId, ownProperties: true }).result;
            if (ps.length <= 8) { e.props = {}; for (const p of ps) if (p.value && /^(number|string|boolean)$/.test(p.value.type)) e.props[p.name] = p.value.value; }
          } catch (x) {}
        }
        out.symbols[v.name] = e;
      }
    }
    s.disconnect();
  } else out.errors.push('no VM instance seen');
  const js = JSON.stringify(out, null, 1);
  if (OUT) fs.writeFileSync(OUT, js); else write(js + '\n');
  process.exit(0);
}, SETTLE_MS);
