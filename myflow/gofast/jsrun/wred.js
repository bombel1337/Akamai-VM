// Minimal client for wred's sidecar protocol.
// Framing: u32be json_len | u32be bin_len | json | bin
const { spawn } = require('child_process');

const WRED = process.env.WRED || 'D:/wre-bin/wred.exe';

class Wred {
  constructor(opts = {}) {
    const args = ['--stdio'];
    if (opts.state) args.push('--state', opts.state);
    this.p = spawn(WRED, args, { stdio: ['pipe', 'pipe', opts.stderr === 'inherit' ? 'inherit' : 'pipe'] });
    if (this.p.stderr && opts.stderr !== 'inherit') {
      this.logs = [];
      this.p.stderr.on('data', d => { this.logs.push(String(d)); if (this.logs.length > 400) this.logs.shift(); });
    }
    this.buf = Buffer.alloc(0);
    this.pending = new Map();
    this.events = [];
    this.nextId = 1;
    this.p.stdout.on('data', d => this._onData(d));
    this.p.on('exit', (c) => {
      for (const [, { reject }] of this.pending) reject(new Error('wred exited with code ' + c));
      this.pending.clear();
    });
  }
  _onData(d) {
    this.buf = Buffer.concat([this.buf, d]);
    for (;;) {
      if (this.buf.length < 8) return;
      const jl = this.buf.readUInt32BE(0), bl = this.buf.readUInt32BE(4);
      if (this.buf.length < 8 + jl + bl) return;
      const json = JSON.parse(this.buf.subarray(8, 8 + jl).toString('utf8'));
      this.buf = this.buf.subarray(8 + jl + bl);
      if (json.t === 'res') {
        const w = this.pending.get(json.id);
        if (w) { this.pending.delete(json.id); json.ok ? w.resolve(json.result) : w.reject(Object.assign(new Error(json.error?.message || 'error'), { kind: json.error?.kind, detail: json.error })); }
      } else if (json.t === 'evt') {
        this.events.push(json);
      }
    }
  }
  call(op, params = {}, session, deadline_ms) {
    const id = this.nextId++;
    const env = { t: 'req', v: 1, id, op, params };
    if (session) env.session = session;
    if (deadline_ms) env.deadline_ms = deadline_ms;
    const j = Buffer.from(JSON.stringify(env), 'utf8');
    const head = Buffer.alloc(8);
    head.writeUInt32BE(j.length, 0); head.writeUInt32BE(0, 4);
    this.p.stdin.write(Buffer.concat([head, j]));
    return new Promise((resolve, reject) => this.pending.set(id, { resolve, reject }));
  }
  close() { try { this.p.stdin.end(); this.p.kill(); } catch (e) {} }
  tailLogs(n = 25) { return (this.logs || []).join('').split('\n').slice(-n).join('\n'); }
}

module.exports = { Wred };
