#!/usr/bin/env node
// extract_seed.js <script-file> <num1>  ->  prints the per-delivery TRANSPOSE SEED to stdout.
// The transpose seed is a baked per-delivery string-table constant (RE_STATE Session 7). Instrument the akamai
// script (toString-wrap defeats the self-hash), run it in a mocked browser in Node, and read __CAPM: the seed is
// the large numeric string in [1, 2^23) that is NOT num1 (the bm_sz cipher seed). Offline, no browser.
const fs = require('fs'), cp = require('child_process'), os = require('os'), path = require('path');
const SCRIPT_FILE = process.argv[2];
const NUM1 = parseInt(process.argv[3] || '0', 10);
const UA = process.argv[4] || "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36";
const INSTR = process.env.AK_INSTRUMENT || path.join(__dirname, 'instrument.js');
const tmpIn = path.join(os.tmpdir(), 'aks_' + process.pid + '_in.js'), tmpOut = path.join(os.tmpdir(), 'aks_' + process.pid + '_out.js');
fs.writeFileSync(tmpIn, fs.readFileSync(SCRIPT_FILE));
cp.execFileSync('node', [INSTR, tmpIn, tmpOut], { env: { ...process.env, WRAP_ARGS: '1', CAP_NUM: '1', CAP_MAX: '2000000' }, stdio: ['ignore', 'ignore', 'ignore'] });
const SRC = fs.readFileSync(tmpOut, 'utf8');
const SCRIPT_URL = "https://accounts.zalando.com/ksOvSo/CK/Ax/BIvx/3aO7kdNYQHqUk/J1b3fVYXcYDiXcJiOf/VT0bAQ/Hz0NAkk/gXlIB";

global.self = global; global.window = global; global.top = global; global.parent = global; global.globalThis = global;
const H = {}; const reg = (t, f) => { if (typeof f === 'function') (H[t] = H[t] || []).push(f); };
const el = () => new Proxy({ style: {}, dataset: {}, setAttribute() {}, getAttribute() { return null }, removeAttribute() {}, appendChild(x) { return x }, insertBefore(x) { return x }, removeChild() {}, addEventListener: reg, removeEventListener() {}, getContext() { return null }, toDataURL() { return "data:image/png;base64,iVBOR" }, getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 } }, cloneNode() { return el() }, querySelector() { return null }, querySelectorAll() { return [] }, contains() { return false }, getElementsByTagName() { return [] }, children: [], childNodes: [], src: SCRIPT_URL, nodeName: "SCRIPT" }, { get(t, p) { return p in t ? t[p] : undefined } });
global.navigator = new Proxy({ userAgent: UA, platform: "Win32", languages: ["pl-PL", "pl", "en-US", "en"], language: "pl-PL", hardwareConcurrency: 16, deviceMemory: 8, plugins: { length: 0, refresh() {}, item() { return null } }, mimeTypes: { length: 0 }, webdriver: false, vendor: "Google Inc.", vendorSub: "", appVersion: "5.0 (Windows NT 10.0; Win64; x64)", appName: "Netscape", product: "Gecko", productSub: "20030107", maxTouchPoints: 0, doNotTrack: null, cookieEnabled: true, onLine: true, userAgentData: { brands: [{ brand: "Chromium", version: "150" }], mobile: false, platform: "Windows", getHighEntropyValues: () => Promise.resolve({ architecture: "x86", bitness: "64", platformVersion: "15.0.0", uaFullVersion: "150.0.0.0" }) }, connection: { effectiveType: "4g", rtt: 50, downlink: 10, type: "wifi", addEventListener() {} }, permissions: { query: () => Promise.resolve({ state: "granted" }) } }, { get(t, p) { return p in t ? t[p] : undefined } });
global.location = Object.assign(new URL("https://accounts.zalando.com/authenticate?client_id=fashion-store-web"), { reload() {}, replace() {}, assign() {} });
const currentScript = el(); currentScript.src = SCRIPT_URL;
global.document = new Proxy({ cookie: "", currentScript, scripts: [currentScript], createElement: () => el(), createElementNS: () => el(), getElementById: () => null, getElementsByTagName: t => t === 'script' ? [currentScript] : [], getElementsByClassName: () => [], querySelector: () => null, querySelectorAll: () => [], addEventListener: reg, removeEventListener() {}, documentElement: el(), head: el(), body: el(), location: global.location, referrer: "", title: "", visibilityState: "visible", hidden: false, readyState: "complete", hasFocus: () => true, createEvent: () => ({ initEvent() {} }), dispatchEvent() { return true } }, { get(t, p) { return p in t ? t[p] : undefined } });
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
try { (0, eval)(SRC); } catch (e) {}
const fire = (t, ev) => { (H[t] || []).forEach(f => { try { f(ev) } catch (e) {} }) };
const mev = (x, y) => ({ type: 'mousemove', clientX: x, clientY: y, pageX: x, pageY: y, movementX: 1, movementY: 1, timeStamp: Date.now(), isTrusted: true, target: global.document.body, buttons: 0, preventDefault() {}, stopPropagation() {} });
for (let i = 0; i < 40; i++) { fire('mousemove', mev(200 + i * 7, 150 + i * 5)); }
try { fs.unlinkSync(tmpIn); fs.unlinkSync(tmpOut); } catch (e) {}

// seed = the large __CAPM numeric string in [1, 2^23) that is NOT num1 (cipher seed). Report all candidates.
const CAPM = global.__CAPM || {};
const cand = [];
for (const k in CAPM) {
  const v = CAPM[k];
  if (typeof v === 'string' && /^[0-9]{1,7}$/.test(v)) {
    const num = parseInt(v, 10);
    if (num >= 10000 && num < 8388608 && num !== NUM1) cand.push(num);
  }
}
const uniq = [...new Set(cand)].sort((a, b) => b - a);
if (uniq.length === 1) { process.stdout.write(String(uniq[0])); process.exit(0); }
if (uniq.length === 0) { process.stderr.write('no seed candidate (__CAPM=' + Object.keys(CAPM).length + ')'); process.exit(2); }
// ambiguous: emit all (largest first) so the caller can try each against the live loop
process.stdout.write(uniq.join(','));
process.stderr.write('AMBIGUOUS(' + uniq.length + '): ' + uniq.join(','));
process.exit(0);
