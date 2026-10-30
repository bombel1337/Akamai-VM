// sigsites.js <script> : run sbsdrun.js with setters for SIG_NAMES (comma list) on Object.prototype; report write sites
const fs = require('fs');
const names = (process.env.SIG_NAMES || '').split(',').filter(Boolean);
const rec = [];
const stackOf = () => String(new Error().stack).split('\n').slice(3, 9).map(l => { const m = l.match(/<anonymous>:1:(\d+)/) || l.match(/:(\d+):(\d+)\)?$/); return m ? +m[m.length===3?2:1] : l.trim().slice(0, 50); });
for (const n of names) {
  Object.defineProperty(Object.prototype, n, { configurable: true, get() { return undefined; }, set(v) {
    rec.push({ n, v: String(v).slice(0, 60), st: stackOf() });
    Object.defineProperty(this, n, { value: v, writable: true, enumerable: true, configurable: true });
  } });
}
process.on('exit', () => {
  let keys = null; try { const s = global.__CFI_STORE(); keys = s ? Object.keys(s) : null; } catch (e) {}
  fs.writeFileSync(process.env.SIG_OUT, JSON.stringify({ keys, rec }, null, 0));
});
require(process.env.SBSDRUN);
