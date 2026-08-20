#!/usr/bin/env node
// seed_probe.js <script-file> [userAgent]
// Runs a RAW akamai login script in the mocked-browser Node env (self-hash passes because the source is
// unmodified), hooks String.split/Array.join to catch the ":"-split grid, and calls bmak.get_telemetry() to
// trigger the Fisher-Yates shuffle. Prints whether the shuffle ran + the pre/post grids. Offline, no browser.
const fs = require('fs');
const SCRIPT_FILE = process.argv[2] || require('path').join(__dirname, '..', '..', 'babelflow', 'generator', 'script-accounts.js');
const SRC = fs.readFileSync(SCRIPT_FILE, 'utf8');
const SCRIPT_URL = "https://accounts.zalando.com/ksOvSo/CK/Ax/BIvx/3aO7kdNYQHqUk/J1b3fVYXcYDiXcJiOf/VT0bAQ/Hz0NAkk/gXlIB";

// ---- capture hooks (installed BEFORE running the script; prototype overrides don't change script source) ----
let canon = null, wire = null, N = 0, splitSeps = {};
const oSplit = String.prototype.split, oJoin = Array.prototype.join;
String.prototype.split = function (sep) {
  const r = oSplit.apply(this, arguments);
  try {
    if (Array.isArray(r) && r.length >= 100) { splitSeps[String(sep) + ':' + r.length] = (splitSeps[String(sep) + ':' + r.length] || 0) + 1; }
    if (Array.isArray(r) && String(sep) === ':' && r.length >= 150 && r.length <= 260 && !canon) { canon = String(this); N = r.length; }
  } catch (e) {}
  return r;
};
Array.prototype.join = function (sep) {
  const r = oJoin.apply(this, arguments);
  try { if (this && String(sep) === ':' && this.length === N && N > 0 && !wire) wire = r; } catch (e) {}
  return r;
};

// ---- mocked browser env (from extract_section0.js) ----
global.self = global; global.window = global; global.top = global; global.parent = global; global.globalThis = global;
const H = {}; const reg = (t, f) => { if (typeof f === 'function') (H[t] = H[t] || []).push(f); };
const el = () => new Proxy({ style: {}, dataset: {}, setAttribute() {}, getAttribute() { return null }, removeAttribute() {}, appendChild(x) { return x }, insertBefore(x) { return x }, removeChild() {}, addEventListener: reg, removeEventListener() {}, getContext() { return null }, toDataURL() { return "data:image/png;base64,iVBOR" }, getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 } }, cloneNode() { return el() }, querySelector() { return null }, querySelectorAll() { return [] }, contains() { return false }, getElementsByTagName() { return [] }, children: [], childNodes: [], src: SCRIPT_URL, nodeName: "SCRIPT" }, { get(t, p) { return p in t ? t[p] : undefined } });
global.navigator = new Proxy({ userAgent: process.argv[3] || "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36", platform: "Win32", languages: ["pl-PL", "pl", "en-US", "en"], language: "pl-PL", hardwareConcurrency: 16, deviceMemory: 8, plugins: { length: 0, refresh() {}, item() { return null } }, mimeTypes: { length: 0 }, webdriver: false, vendor: "Google Inc.", vendorSub: "", appVersion: "5.0 (Windows NT 10.0; Win64; x64)", appName: "Netscape", product: "Gecko", productSub: "20030107", maxTouchPoints: 0, doNotTrack: null, cookieEnabled: true, onLine: true, userAgentData: { brands: [{ brand: "Chromium", version: "150" }], mobile: false, platform: "Windows", getHighEntropyValues: () => Promise.resolve({ architecture: "x86", bitness: "64", platformVersion: "15.0.0", uaFullVersion: "150.0.0.0" }) }, connection: { effectiveType: "4g", rtt: 50, downlink: 10, type: "wifi", addEventListener() {} }, permissions: { query: () => Promise.resolve({ state: "granted" }) } }, { get(t, p) { return p in t ? t[p] : undefined } });
global.location = Object.assign(new URL("https://accounts.zalando.com/authenticate?client_id=fashion-store-web"), { reload() {}, replace() {}, assign() {} });
const currentScript = el(); currentScript.src = SCRIPT_URL;
global.document = new Proxy({ cookie: "bm_sz=477945D27017DEE3ED187A0D9E219D20~YAAQ~3356996~3159349; _abck=x~-1~x", currentScript, scripts: [currentScript], createElement: () => el(), createElementNS: () => el(), getElementById: () => null, getElementsByTagName: t => t === 'script' ? [currentScript] : [], getElementsByClassName: () => [], querySelector: () => null, querySelectorAll: () => [], addEventListener: reg, removeEventListener() {}, documentElement: el(), head: el(), body: el(), location: global.location, referrer: "", title: "", visibilityState: "visible", hidden: false, readyState: "complete", hasFocus: () => true, createEvent: () => ({ initEvent() {} }), dispatchEvent() { return true } }, { get(t, p) { return p in t ? t[p] : undefined } });
global.screen = { width: 2560, height: 1440, availWidth: 2560, availHeight: 1392, colorDepth: 24, pixelDepth: 24, orientation: { type: "landscape-primary", angle: 0 } };
global.history = { length: 1, pushState() {}, replaceState() {} }; global.devicePixelRatio = 1;
global.performance = { now: () => Date.now() % 1e7, timeOrigin: Date.now(), timing: { navigationStart: Date.now() }, navigation: { type: 0 }, getEntriesByType: () => [], getEntries: () => [], mark() {}, measure() {}, memory: { usedJSHeapSize: 1e7, totalJSHeapSize: 2e7, jsHeapSizeLimit: 4e9 } };
global.addEventListener = reg; global.removeEventListener = () => {}; global.dispatchEvent = () => true;
global.setTimeout = (f) => { try { typeof f === 'function' && f() } catch (e) {} return 0 }; global.setInterval = () => 0; global.clearTimeout = () => {}; global.clearInterval = () => {}; global.queueMicrotask = f => { try { f() } catch (e) {} }; global.requestAnimationFrame = f => { try { f(1) } catch (e) {} return 0 }; global.cancelAnimationFrame = () => {}; global.requestIdleCallback = f => { try { f({ timeRemaining: () => 5 }) } catch (e) {} return 0 };
function XHR() { this._u = ""; this.open = (m, u) => { this._u = u }; this.setRequestHeader = () => {}; this.addEventListener = reg; this.send = (b) => { if (/script|aErvS|\.js/.test(this._u)) { this.responseText = SRC; this.response = this.responseText } else { this.responseText = ""; this.response = "" } this.status = 200; this.readyState = 4; if (this.onreadystatechange) try { this.onreadystatechange() } catch (e) {} if (this.onload) try { this.onload() } catch (e) {} }; this.getAllResponseHeaders = () => ""; this.getResponseHeader = () => null; this.status = 200; this.readyState = 0 }
global.XMLHttpRequest = XHR;
global.fetch = (u, o) => { const isS = /script|aErvS|\.js/.test('' + u); return Promise.resolve({ ok: true, status: 200, headers: { get: () => null }, text: () => Promise.resolve(isS ? SRC : ""), json: () => Promise.resolve({}), arrayBuffer: () => Promise.resolve(new ArrayBuffer(0)) }) };
global.navigator.sendBeacon = () => true;
global.btoa = s => Buffer.from(s, 'binary').toString('base64'); global.atob = s => Buffer.from(s, 'base64').toString('binary');
global.crypto = { getRandomValues: a => { for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a }, randomUUID: () => "0-0-0-0-0", subtle: { digest: () => Promise.resolve(new ArrayBuffer(32)) } };
global.Worker = function () { this.postMessage = () => {}; this.addEventListener = reg; this.terminate = () => {}; this.port = { postMessage() {}, addEventListener() {}, start() {} } }; global.SharedWorker = global.Worker;
global.MutationObserver = function () { this.observe = () => {}; this.disconnect = () => {}; this.takeRecords = () => [] }; global.IntersectionObserver = global.MutationObserver; global.ResizeObserver = global.MutationObserver;
global.URL = URL; global.URLSearchParams = URLSearchParams; global.Blob = function () { return { size: 0 } }; global.Image = function () { return el() }; global.Event = function () {}; global.CustomEvent = function () {};
global.WebGLRenderingContext = function () {}; global.WebGL2RenderingContext = function () {}; global.OffscreenCanvas = function () { return el() }; global.TextEncoder = require('util').TextEncoder; global.TextDecoder = require('util').TextDecoder;

const __before = new Set(Object.keys(global));
let ran = false, evalErr = null;
try { (0, eval)(SRC); ran = true; } catch (e) { evalErr = '' + e; }
const __after = Object.keys(global).filter(k => !__before.has(k));
const __apis = [];
for (const k of Object.keys(global)) { try { const v = global[k]; if (v && (typeof v.get_telemetry === 'function' || typeof v.form_submit === 'function' || typeof v.getTelemetry === 'function')) __apis.push(k); } catch (e) {} }
process.stderr.write('NEWGLOBALS(' + __after.length + '): ' + __after.slice(0, 50).join(',') + '\n');
process.stderr.write('TELEMETRY_APIS: ' + JSON.stringify(__apis) + '\n');
const fire = (t, ev) => { (H[t] || []).forEach(f => { try { f(ev) } catch (e) {} }) };
const mev = (x, y) => ({ type: 'mousemove', clientX: x, clientY: y, pageX: x, pageY: y, screenX: x, screenY: y, movementX: 1, movementY: 1, timeStamp: Date.now(), isTrusted: true, target: global.document.body, buttons: 0, preventDefault() {}, stopPropagation() {} });
for (let i = 0; i < 40; i++) { fire('mousemove', mev(200 + i * 7, 150 + i * 5)); fire('pointermove', mev(200 + i * 7, 150 + i * 5)); }
fire('mousedown', mev(300, 300)); fire('mouseup', mev(300, 300)); fire('click', mev(300, 300));

const b = global.bmak || (__apis.length ? global[__apis[0]] : null);
const bkeys = b ? Object.keys(b) : [];
let telCalls = 0;
if (b) {
  for (let t = 0; t < 6 && !wire; t++) {
    try { if (typeof b.form_submit === 'function') { b.form_submit(); telCalls++; } } catch (e) {}
    try { if (typeof b.get_telemetry === 'function') { b.get_telemetry(); telCalls++; } } catch (e) {}
  }
}
String.prototype.split = oSplit; Array.prototype.join = oJoin;

const out = { ran, evalErr, hasBmak: !!b, bmakKeys: bkeys, telCalls, gotCanon: !!canon, gotWire: !!wire, n: N, splitSeps: Object.keys(splitSeps).slice(0, 12) };
process.stderr.write(JSON.stringify(out) + '\n');
// __CAPM probe: did the instrumented script decode the seed (per-delivery constant) before bailing?
try {
  const CAPM = global.__CAPM || {};
  const keys = Object.keys(CAPM);
  const at = CAPM['434592'];
  const hits = keys.filter(k => String(CAPM[k]) === '1559699').slice(0, 5);
  process.stderr.write('__CAPM size=' + keys.length + '  __CAPM[434592]=' + JSON.stringify(at) + '  offsets-with-1559699=' + JSON.stringify(hits) + '\n');
  // all __CAPM numeric-string values in the valid FY-LCG seed range [1, 2^23)
  const cand = [];
  for (const k of keys) {
    const v = CAPM[k];
    if (typeof v === 'string' && /^[0-9]{1,7}$/.test(v)) {
      const num = parseInt(v, 10);
      if (num >= 1 && num < 8388608) cand.push([k, num]);
    }
  }
  process.stderr.write('SEED-RANGE candidates (' + cand.length + '): ' + JSON.stringify(cand.slice(0, 40)) + '\n');
} catch (e) { process.stderr.write('capm probe err ' + e + '\n'); }
if (canon && wire) {
  fs.writeFileSync(require('path').join(__dirname, '_probe_canon.txt'), canon);
  fs.writeFileSync(require('path').join(__dirname, '_probe_wire.txt'), wire);
  process.stderr.write('WROTE _probe_canon.txt + _probe_wire.txt\n');
}
