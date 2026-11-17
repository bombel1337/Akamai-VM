#!/usr/bin/env node
// sbsdworker.js — WARM, PERSISTENT host for sbsdrun.js (ROADMAP P0, item D1).
//
// serve starts ONE of these node processes (lazily, on the first /sbsd checksum call) and reuses it for every
// later call, instead of spawning a fresh `node sbsdrun.js` per request. Spawning node per body cost node's own
// startup (process create + V8 init + snapshot load) each time — hundreds of ms on Windows; a warm host pays that
// once.
//
// Protocol (newline-delimited JSON, one request per line on stdin, one response per line on stdout):
//   request :  {"id":N, "scriptFile":"<abs path>", "ua":"<ua>", "env":{"SBSD_URL":...}, "timeoutMs":30000}
//   response:  {"id":N, "ok":true,  "stdout":"<sbsdrun stdout incl. SBSD= line>", "stderr":"<sbsdrun stderr>"}
//          or  {"id":N, "ok":false, "error":"<why>", "stderr":"..."}
//
// Each request runs sbsdrun.js UNMODIFIED in a FRESH worker_thread: a worker thread is its own V8 isolate with its
// own `global`, so sbsdrun's heavy global mutation (it deletes navigator, overrides Date/setTimeout, installs an
// Object.prototype accessor, evals the delivery script, …) cannot leak between requests. The output is therefore
// byte-identical to `node sbsdrun.js`, while node itself stays warm. sbsdrun reads its script path + ua from
// process.argv[2]/[3] and its SBSD_* inputs from process.env, so the Worker's `argv` and `env` options feed it with
// no change to sbsdrun. `stdout:true`/`stderr:true` keep the worker's own stdout/stderr OFF this process's stdout
// (which is the protocol channel) and hand them to us as streams to capture.
const path = require('path');
const readline = require('readline');
const { Worker } = require('worker_threads');

const SBSDRUN = path.join(__dirname, 'sbsdrun.js');

function runOnce(req) {
  return new Promise((resolve) => {
    let w;
    try {
      w = new Worker(SBSDRUN, {
        argv: [req.scriptFile, req.ua || ''],                 // -> sbsdrun's process.argv[2], [3]
        env: Object.assign({}, process.env, req.env || {}),   // parent env + this request's SBSD_* additions
        stdout: true, stderr: true,                           // capture, don't forward to our stdout/stderr
      });
    } catch (e) {
      resolve({ ok: false, error: 'worker spawn: ' + String((e && e.stack) || e) });
      return;
    }
    const out = [];
    const err = [];
    let done = false;
    const finish = (r) => { if (done) return; done = true; try { w.terminate(); } catch (e) {} resolve(r); };
    w.stdout.on('data', (d) => out.push(d));
    w.stderr.on('data', (d) => err.push(d));
    const to = setTimeout(() => finish({ ok: false, error: 'worker timeout', stderr: Buffer.concat(err).toString('utf8') }),
      req.timeoutMs > 0 ? req.timeoutMs : 30000);
    w.on('error', (e) => { clearTimeout(to); finish({ ok: false, error: String((e && e.stack) || e), stderr: Buffer.concat(err).toString('utf8') }); });
    w.on('exit', () => { clearTimeout(to); finish({ ok: true, stdout: Buffer.concat(out).toString('utf8'), stderr: Buffer.concat(err).toString('utf8') }); });
  });
}

const rl = readline.createInterface({ input: process.stdin });
// Serialise: run one worker at a time. The Go client already sends one request and waits, so this is just a guard.
let chain = Promise.resolve();
rl.on('line', (raw) => {
  const line = String(raw).trim();
  if (!line) return;
  let req;
  try { req = JSON.parse(line); } catch (e) {
    process.stdout.write(JSON.stringify({ ok: false, error: 'bad request json' }) + '\n');
    return;
  }
  chain = chain.then(() => runOnce(req)).then((r) => {
    r.id = req.id;
    process.stdout.write(JSON.stringify(r) + '\n');
  }).catch((e) => {
    process.stdout.write(JSON.stringify({ id: req.id, ok: false, error: 'host: ' + String((e && e.stack) || e) }) + '\n');
  });
});
rl.on('close', () => process.exit(0));
