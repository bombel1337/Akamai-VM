#!/usr/bin/env node
// akrun.js <script> [ua] [bmsz]  — faithful-enough Node runtime to RUN a fresh akamai script far enough that the
// transpose executes, so we can capture the per-fetch transpose seed (split/join -> __SHUF -> brute). Iterative:
// surface eval errors + trace what the script accesses, and add browser surface until bmak initializes.
const fs = require('fs');
const _P = process; // private handle: akrun keeps using the real process AFTER we hide it from akamai's code
const _Buffer = Buffer; // private handle: akrun's btoa/atob keep working after we hide Buffer from akamai's code
// Node 21+ exposes `navigator` as a GETTER-ONLY global, so the plain `global.navigator = …` below SILENTLY FAILS —
// akamai then reads Node's real `navigator.userAgent` ("Node.js/24"), detects the runtime, and (may) compute the
// WRONG transpose seed. It's configurable, so delete it first; the mock assignment then creates a real writable data
// property akamai actually sees. (We deliberately DON'T touch `crypto`: Node's real WebCrypto is authentic — better
// than akrun's fake digest — and the mock assignment failing leaves the real one in place.)
try { delete globalThis.navigator; } catch (e) {}
const SCRIPT_FILE = _P.argv[2];
const UA = _P.argv[3] || 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36';
const BMSZ = _P.argv[4] || _P.env.GOFAST_BMSZ || '';
let SRC = fs.readFileSync(SCRIPT_FILE, 'utf8');
if (_P.env.GOFAST_INSTR === '1') { // instrument: __cap captures decoded strings (grid -> __CAPG), toString-wrap defeats self-hash
  const cp = require('child_process'), os = require('os'), path = require('path');
  const ti = path.join(os.tmpdir(), 'akr_' + _P.pid + '_in.js'), to = path.join(os.tmpdir(), 'akr_' + _P.pid + '_out.js');
  fs.writeFileSync(ti, SRC);
  cp.execFileSync('node', [path.join(__dirname, 'instrument.js'), ti, to], { env: { ..._P.env, WRAP_ARGS: '1', CAP_NUM: '1', CAP_MAX: '3000000' }, stdio: ['ignore', 'ignore', 'ignore'] });
  SRC = fs.readFileSync(to, 'utf8');
}
const SCRIPT_URL = 'https://accounts.zalando.com/ksOvSo/CK/Ax/BIvx/3aO7kdNYQHqUk/J1b3fVYXcYDiXcJiOf/VT0bAQ/Hz0NAkk/gXlIB';

// ---- transpose (split/join) capture ----
global.__SHUF = []; global.__SPLITS = {};
(function () {
  const LS = {}, oS = String.prototype.split, oJ = Array.prototype.join;
  String.prototype.split = function (se) {
    const r = oS.apply(this, arguments);
    try {
      if (typeof this === 'string' && this.length > (global.__MAXSTR || 0)) { global.__MAXSTR = this.length; global.__MAXSTRSAMPLE = this.slice(0, 80); }
      if (typeof this === 'string' && this.indexOf('"ver"') >= 0 && (!global.__GRID || this.length > global.__GRID.length)) global.__GRID = '' + this;
      if (typeof se === 'string' && se.length >= 1 && r && r.length > 4 && this.length > 50 && this.length < 80000) {
        LS[se] = { a: r.slice(), s: '' + this };
        // TAG the result array with its exact source string. The transpose shuffles this array IN PLACE (swaps), so
        // the tag survives to the join -> we recover the EXACT (pre,post) transpose pair even with interleaved splits.
        if (se === ':' && r.length > 40) { try { Object.defineProperty(r, '__src', { value: '' + this, enumerable: false, configurable: true, writable: true }); } catch (e) {} }
        if (r.length > 30) global.__SPLITS[JSON.stringify(se)] = Math.max(global.__SPLITS[JSON.stringify(se)] || 0, r.length); // track big splits (grid serialization)
      }
    } catch (e) {}
    return r;
  };
  global.__JOINS = {}; global.__SENSOR = null;
  const oStr = JSON.stringify;
  JSON.stringify = function (o) {
    const r = oStr.apply(this, arguments);
    try {
      if (typeof r === 'string' && r.length > (global.__MAXJSON || 0)) { global.__MAXJSON = r.length; global.__MAXJSONSAMPLE = r.slice(0, 90); }
      if (typeof r === 'string' && (r.indexOf('"ver"') >= 0 || r.indexOf('fpt') >= 0) && (!global.__GRID || r.length > global.__GRID.length)) global.__GRID = r;
    } catch (e) {}
    return r;
  };
  Array.prototype.join = function (se) {
    const r = oJ.apply(this, arguments);
    try {
      if (typeof se === 'string' && this && this.length > 8) {
        global.__JOINS[JSON.stringify(se)] = Math.max(global.__JOINS[JSON.stringify(se)] || 0, this.length); // max join width by sep
      }
      if (typeof r === 'string' && r.indexOf('3;0;1;') >= 0 && (!global.__SENSOR || r.length > global.__SENSOR.length)) global.__SENSOR = r; // caught the sensor being assembled
      // EXACT-source transpose pair via the tagged array (survives interleaved splits) — this is the reliable grid pair.
      if (se === ':' && this && this.__src && typeof r === 'string' && r !== this.__src && global.__SHUF.length < 60) global.__SHUF.push([this.__src, r, ':']);
      if (typeof se === 'string' && LS[se] && this.length > 4 && this.length === LS[se].a.length) {
        const x = this.slice().sort(), y = LS[se].a.slice().sort(); let ok = 1;
        for (let i = 0; i < x.length; i++) if (x[i] !== y[i]) { ok = 0; break; }
        if (ok && r !== LS[se].s && global.__SHUF.length < 60) global.__SHUF.push([LS[se].s, r, se]);
      }
    } catch (e) {}
    return r;
  };
})();

// ---- browser surface ----
const H = {};
const reg = (t, f) => { if (typeof f === 'function') (H[t] = H[t] || []).push(f); };
const fire = (t, ev) => { (H[t] || []).forEach(f => { try { f(ev || { type: t }); } catch (e) {} }); };
global.self = global; global.window = global; global.top = global; global.parent = global; global.globalThis = global;
global.frames = global; global.length = 0; global.closed = false; global.name = '';
global.chrome = { app: { isInstalled: false, InstallState: {}, RunningState: {} }, runtime: {}, csi: () => ({}), loadTimes: () => ({}) };
global.Notification = function () {}; global.Notification.permission = 'default'; global.Notification.requestPermission = () => Promise.resolve('default');
// DeviceOrientation/DeviceMotion support — akamai's `eem` marks them do_dis/dm_dis when absent (a runtime tell that
// feeds detection). A real desktop Chrome reports do_en/dm_en. Provide the constructors + on* window hooks.
global.DeviceOrientationEvent = function () {}; global.DeviceMotionEvent = function () {};
global.ondeviceorientation = null; global.ondevicemotion = null; global.ondeviceorientationabsolute = null;
// WebRTC (adp.wrc) — real Chrome exposes RTCPeerConnection; absence flags wrc:0.
global.RTCPeerConnection = function () { return { createDataChannel() { return {} }, createOffer() { return Promise.resolve({}) }, setLocalDescription() { return Promise.resolve() }, addEventListener() {}, close() {} }; };
global.webkitRTCPeerConnection = global.RTCPeerConnection; global.RTCSessionDescription = function () {}; global.RTCIceCandidate = function () {};

const fakeCtx = (type) => {
  const webgl = /webgl/i.test(type || '');
  const base = {
    canvas: null, fillStyle: '#000', strokeStyle: '#000', font: '10px sans-serif', globalAlpha: 1, globalCompositeOperation: 'source-over', shadowColor: '', lineWidth: 1,
    fillRect() {}, fillText() {}, strokeText() {}, strokeRect() {}, clearRect() {}, beginPath() {}, closePath() {}, moveTo() {}, lineTo() {}, arc() {}, arcTo() {}, rect() {}, bezierCurveTo() {}, quadraticCurveTo() {}, ellipse() {}, fill() {}, stroke() {}, clip() {}, save() {}, restore() {}, translate() {}, rotate() {}, scale() {}, transform() {}, setTransform() {}, resetTransform() {}, drawImage() {}, putImageData() {}, isPointInPath() { return false; },
    measureText() { return { width: 96.5, actualBoundingBoxAscent: 8, actualBoundingBoxDescent: 2, actualBoundingBoxLeft: 0, actualBoundingBoxRight: 96 }; },
    getImageData(x, y, w, h) { const n = ((w || 1) * (h || 1) * 4) | 0; const d = new Uint8ClampedArray(n); for (let i = 0; i < n; i++) d[i] = (i * 131 + 97) & 255; return { data: d, width: w || 1, height: h || 1 }; },
    createImageData(w, h) { return { data: new Uint8ClampedArray(((w || 1) * (h || 1) * 4) | 0), width: w || 1, height: h || 1 }; },
    createLinearGradient() { return { addColorStop() {} }; }, createRadialGradient() { return { addColorStop() {} }; }, createPattern() { return {}; },
    // webgl-ish
    getParameter(p) { if (!webgl) return 0; if (p === 37445 || p === 7936) return 'Google Inc. (NVIDIA)'; if (p === 37446 || p === 7937) return 'ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 (0x00002504) Direct3D11 vs_5_0 ps_5_0, D3D11)'; if (p === 7938) return 'WebGL 1.0 (OpenGL ES 2.0 Chromium)'; if (p === 35724) return 'WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)'; if (p === 3379 || p === 34076 || p === 34921 || p === 36349) return 16384; return 8; },
    getExtension() { return { UNMASKED_VENDOR_WEBGL: 37445, UNMASKED_RENDERER_WEBGL: 37446, loseContext() {}, MAX_TEXTURE_MAX_ANISOTROPY_EXT: 34047 }; },
    getSupportedExtensions() { return ['ANGLE_instanced_arrays', 'EXT_blend_minmax', 'WEBGL_debug_renderer_info', 'OES_texture_float', 'WEBGL_lose_context']; },
    getShaderPrecisionFormat() { return { precision: 23, rangeMin: 127, rangeMax: 127 }; },
    getContextAttributes() { return { alpha: true, antialias: true, depth: true, stencil: false }; },
    createBuffer() { return {}; }, bindBuffer() {}, bufferData() {}, createProgram() { return {}; }, createShader() { return {}; }, shaderSource() {}, compileShader() {}, attachShader() {}, linkProgram() {}, useProgram() {}, getProgramParameter() { return true; }, getShaderParameter() { return true; }, getAttribLocation() { return 0; }, getUniformLocation() { return {}; }, enableVertexAttribArray() {}, vertexAttribPointer() {}, uniform2f() {}, drawArrays() {}, viewport() {}, clearColor() {}, clear() {}, readPixels() {}, activeTexture() {}, createTexture() { return {}; }, bindTexture() {}, texParameteri() {}, texImage2D() {}, framebufferTexture2D() {}, createFramebuffer() { return {}; }, bindFramebuffer() {}, isEnabled() { return false; }, enable() {}, disable() {}, depthFunc() {}, pixelStorei() {},
  };
  return new Proxy(base, { get(t, p) { if (p in t) return t[p]; return typeof p === 'string' ? (() => 0) : undefined; } });
};
const el = () => new Proxy({
  style: {}, dataset: {}, setAttribute() {}, getAttribute() { return null }, removeAttribute() {}, hasAttribute() { return false },
  appendChild(x) { return x }, insertBefore(x) { return x }, removeChild(x) { return x }, replaceChild(x) { return x },
  addEventListener: reg, removeEventListener() {}, dispatchEvent() { return true }, attachShadow() { return el() },
  getContext(type) { return fakeCtx(type); }, toDataURL() { return 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAC0lEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='; }, toBlob(cb) { cb && cb({ size: 100 }); },
  getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 } },
  cloneNode() { return el() }, querySelector() { return null }, querySelectorAll() { return [] }, closest() { return null },
  contains() { return false }, getElementsByTagName() { return [] }, getElementsByClassName() { return [] }, focus() {}, blur() {}, click() {},
  offsetWidth: 0, offsetHeight: 0, clientWidth: 0, clientHeight: 0, scrollWidth: 0, scrollHeight: 0,
  children: [], childNodes: [], parentNode: null, firstChild: null, nodeName: 'DIV', nodeType: 1, innerHTML: '', textContent: '', value: '', src: SCRIPT_URL,
}, { get(t, p) { if (p === 'bmak') return global.bmak; return p in t ? t[p] : undefined }, set(t, p, v) { t[p] = v; return true } });

global.navigator = new Proxy({
  userAgent: UA, platform: 'Win32', languages: ['pl-PL', 'pl', 'en-US', 'en'], language: 'pl-PL',
  hardwareConcurrency: 16, deviceMemory: 8, maxTouchPoints: 0, webdriver: false, pdfViewerEnabled: true, vibrate() { return true },
  plugins: { length: 5, refresh() {}, item() { return null }, namedItem() { return null } }, mimeTypes: { length: 2 },
  vendor: 'Google Inc.', vendorSub: '', appVersion: UA.replace('Mozilla/', ''), appName: 'Netscape', appCodeName: 'Mozilla',
  product: 'Gecko', productSub: '20030107', doNotTrack: null, cookieEnabled: true, onLine: true,
  userAgentData: { brands: [{ brand: 'Chromium', version: '146' }, { brand: 'Google Chrome', version: '146' }], mobile: false, platform: 'Windows', getHighEntropyValues: () => Promise.resolve({ architecture: 'x86', bitness: '64', platformVersion: '15.0.0', uaFullVersion: '146.0.0.0', fullVersionList: [] }) },
  connection: { effectiveType: '4g', rtt: 50, downlink: 10, type: 'wifi', saveData: false, addEventListener() {} },
  permissions: { query: () => Promise.resolve({ state: 'granted', addEventListener() {} }) },
  mediaDevices: { enumerateDevices: () => Promise.resolve([]) }, getBattery: () => Promise.resolve({ charging: true, level: 1, addEventListener() {} }),
  sendBeacon: (u, b) => { capBody(b); return true }, javaEnabled: () => false, clipboard: {}, credentials: {}, storage: {},
}, { get(t, p) { if (p === 'bmak') return global.bmak; const k = String(p); global.__ACC[k] = (global.__ACC[k] || 0) + 1; return p in t ? t[p] : undefined } });
global.__ACC = {};

global.location = new Proxy(Object.assign(new URL('https://accounts.zalando.com/authenticate'), { reload() {}, replace() {}, assign() {}, ancestorOrigins: { length: 0 } }), { get(t, p) { if (p === 'bmak') return global.bmak; global.__ACC['location.' + String(p)] = 1; return t[p]; } });
const currentScript = el(); currentScript.src = SCRIPT_URL;
const ABCK = _P.env.GOFAST_ABCK || '0EECDF9D0CFC3570F97EAFB8063146E0~-1~YAAQhmReaNCMGwefAQAAZCmLNhAA~-1~-1~1783330117';
const COOKIE = (BMSZ ? ('bm_sz=' + BMSZ + '; ') : '') + '_abck=' + ABCK + '; ak_bmsc=x; bm_sv=x';
global.document = new Proxy({
  cookie: COOKIE, currentScript, scripts: [currentScript], all: [currentScript],
  createElement: () => el(), createElementNS: () => el(), createTextNode: () => el(), createEvent: () => ({ initEvent() {}, initCustomEvent() {} }),
  getElementById: () => null, getElementsByTagName: t => t === 'script' ? [currentScript] : [], getElementsByClassName: () => [], getElementsByName: () => [],
  querySelector: () => null, querySelectorAll: () => [], addEventListener: reg, removeEventListener() {}, dispatchEvent() { return true },
  documentElement: el(), head: el(), body: el(), location: global.location, URL: 'https://accounts.zalando.com/authenticate', domain: 'accounts.zalando.com',
  referrer: '', title: '', characterSet: 'UTF-8', contentType: 'text/html', visibilityState: 'visible', hidden: false, readyState: 'complete',
  hasFocus: () => true, elementFromPoint: () => null, getSelection: () => ({ toString: () => '' }), execCommand: () => false,
}, { get(t, p) { if (p === 'bmak') return global.bmak; const k = String(p); global.__ACC['doc.' + k] = (global.__ACC['doc.' + k] || 0) + 1; return p in t ? t[p] : undefined }, set(t, p, v) { t[p] = v; return true } });

global.screen = { width: 1920, height: 1080, availWidth: 1920, availHeight: 1040, colorDepth: 24, pixelDepth: 24, orientation: { type: 'landscape-primary', angle: 0, addEventListener() {} } };
global.history = { length: 2, state: null, scrollRestoration: 'auto', pushState() {}, replaceState() {}, back() {}, forward() {}, go() {} };
global.devicePixelRatio = 1; global.innerWidth = 1920; global.innerHeight = 969; global.outerWidth = 1920; global.outerHeight = 1040; global.screenX = 0; global.screenY = 0; global.pageXOffset = 0; global.pageYOffset = 0; global.scrollX = 0; global.scrollY = 0;
let __pnow = 1200; // monotonic virtual clock: advance ~15-35ms per call so elapsed-time gates pass
const __t0 = Date.now() - 8000;
global.performance = { now: () => (__pnow += 15 + Math.random() * 20), timeOrigin: __t0, timing: { navigationStart: __t0, fetchStart: __t0 + 10, domLoading: __t0 + 200, domInteractive: __t0 + 900, domContentLoadedEventEnd: __t0 + 1000, domComplete: __t0 + 1500, loadEventEnd: __t0 + 1600, responseEnd: __t0 + 300 }, navigation: { type: 0, redirectCount: 0 }, getEntriesByType: () => [], getEntriesByName: () => [], getEntries: () => [], mark() {}, measure() {}, clearMarks() {}, clearMeasures() {}, memory: { usedJSHeapSize: 1.2e7, totalJSHeapSize: 2.4e7, jsHeapSizeLimit: 4.29e9 } };
global.__CBERR = [];
const runCb = (f, arg) => { try { if (typeof f === 'function') f(arg); } catch (e) { if (global.__CBERR.length < 20) global.__CBERR.push((e && e.stack ? e.stack.split('\n').slice(0, 2).join(' | ') : String(e))); } };
// QUEUE timers instead of running them synchronously, so akamai's "collect-then-build" timers fire AFTER we've
// injected mouse events (drainTimers() is called post-interaction). This is what lets a real sensor get built.
global.__TIMERQ = [];
global.addEventListener = reg; global.removeEventListener = () => {}; global.dispatchEvent = () => true;
global.setTimeout = (f, d) => { if (typeof f === 'function') global.__TIMERQ.push({ f, d: +d || 0 }); return global.__TIMERQ.length; };
global.setInterval = () => 0; global.clearTimeout = () => {}; global.clearInterval = () => {};
global.queueMicrotask = f => runCb(f); global.requestAnimationFrame = f => { global.__TIMERQ.push({ f, d: 16, arg: performance.now() }); return 0 }; global.cancelAnimationFrame = () => {}; global.requestIdleCallback = f => { global.__TIMERQ.push({ f, d: 50, arg: { timeRemaining: () => 5, didTimeout: false } }); return 0 }; global.cancelIdleCallback = () => {};
global.drainTimers = (rounds) => { for (let i = 0; i < (rounds || 8); i++) { const q = global.__TIMERQ; global.__TIMERQ = []; if (!q.length) break; q.sort((a, b) => a.d - b.d); for (const t of q) runCb(t.f, t.arg); } };
global.matchMedia = () => ({ matches: false, media: '', addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} });
global.getComputedStyle = () => ({ getPropertyValue: () => '' });

const POSTS = [];
function capBody(b) { try { const s = typeof b === 'string' ? b : (b && b.toString ? b.toString() : ''); if (/(^|=)3;\d;\d;\d;/.test(s) || (s.length > 400 && /;\d+;/.test(s))) POSTS.push(s); } catch (e) {} }
function XHR() { this._u = ''; this.open = (m, u) => { this._u = u }; this.setRequestHeader = () => {}; this.addEventListener = reg; this.overrideMimeType = () => {}; this.abort = () => {}; this.send = (b) => { capBody(b); const isS = /script|aErvS|\.js/.test(this._u); this.responseText = isS ? SRC : ''; this.response = this.responseText; this.status = 200; this.readyState = 4; try { this.onreadystatechange && this.onreadystatechange(); } catch (e) {} try { this.onload && this.onload(); } catch (e) {} fire.call(this, 'load'); }; this.getAllResponseHeaders = () => ''; this.getResponseHeader = () => null; this.status = 200; this.readyState = 0 }
global.XMLHttpRequest = XHR;
global.fetch = (u, o) => { if (o && o.body) capBody(o.body); const isS = /script|aErvS|\.js/.test('' + u); return Promise.resolve({ ok: true, status: 200, headers: { get: () => null, has: () => false }, text: () => Promise.resolve(isS ? SRC : ''), json: () => Promise.resolve({}), arrayBuffer: () => Promise.resolve(new ArrayBuffer(0)), clone() { return this } }); };
global.btoa = s => _Buffer.from(String(s), 'binary').toString('base64');
global.__PROGS = [];
global.atob = s => { try { if (typeof s === 'string' && s.length >= 48 && global.__PROGS.length < 400) global.__PROGS.push(s); } catch (e) {} return _Buffer.from(String(s), 'base64').toString('binary'); };
global.crypto = { getRandomValues: a => { for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a }, randomUUID: () => '00000000-0000-4000-8000-000000000000', subtle: { digest: () => Promise.resolve(new ArrayBuffer(32)) } };
global.Worker = function () { this.postMessage = () => {}; this.addEventListener = reg; this.removeEventListener = () => {}; this.terminate = () => {}; this.onmessage = null; this.port = { postMessage() {}, addEventListener() {}, removeEventListener() {}, start() {}, close() {} } }; global.SharedWorker = global.Worker;
global.MutationObserver = function () { this.observe = () => {}; this.disconnect = () => {}; this.takeRecords = () => [] }; global.IntersectionObserver = global.MutationObserver; global.ResizeObserver = global.MutationObserver; global.PerformanceObserver = global.MutationObserver;
global.URL = URL; global.URLSearchParams = URLSearchParams; global.Blob = function (parts) { return { size: 0, type: '', slice() { return {} }, text: () => Promise.resolve('') } }; global.File = global.Blob; global.FileReader = function () { this.readAsText = () => {}; this.addEventListener = reg };
global.Image = function () { const e = el(); setTimeout(() => { e.onload && e.onload(); }, 0); return e }; global.Event = function (t) { this.type = t }; global.CustomEvent = function (t) { this.type = t }; global.MouseEvent = global.CustomEvent; global.KeyboardEvent = global.CustomEvent; global.TouchEvent = global.CustomEvent; global.PointerEvent = global.CustomEvent;
global.WebGLRenderingContext = function () {}; global.WebGL2RenderingContext = function () {}; global.OffscreenCanvas = function () { return el() }; global.TextEncoder = require('util').TextEncoder; global.TextDecoder = require('util').TextDecoder;
global.CSS = { supports: () => false }; global.DOMParser = function () { this.parseFromString = () => el() };
// Capital-letter DOM interface constructors. The 2026-11-17 www delivery (BIk21lWD…) reads `Document` as a value;
// without it (0,eval) threw `ReferenceError: Document is not defined` BEFORE bmak initialised, so node built 0
// sensors and the ajr/din/ver resolvers had nothing to read. Real Chrome defines all of these as globals, so the
// stubs make the mock more faithful, not less.
global.EventTarget = function EventTarget() {}; global.Node = function Node() {}; global.Element = function Element() {};
global.HTMLElement = function HTMLElement() {}; global.Document = function Document() {}; global.HTMLDocument = function HTMLDocument() {};
global.Window = function Window() {}; global.Navigator = function Navigator() {}; global.Location = function Location() {};

// trap bmak assignment on window/self/global
global.__bmakSet = 0; global.__bmakInfo = []; // bmak capture now handled by the universal Object.prototype resolver below

// ---- run: surface the FIRST error instead of swallowing it ----
// UNIVERSAL bmak resolver: akamai stores bmak on a window-ref that an env branch resolves to; in the mock that ref
// may be an object without .bmak, crashing get_telemetry at `DF[key].bmak.startTs=…`. Make .bmak resolve to the
// real bmak for ANY object (own value wins; else the shared bmak). Also log the first foreign holder = DF[key].
try {
  Object.defineProperty(Object.prototype, 'bmak', {
    configurable: true,
    get() {
      if (Object.prototype.hasOwnProperty.call(this, '__b')) return this.__b;
      if (this !== global && !global.__dfkey) { try { global.__dfkey = (this && this.constructor && this.constructor.name) + ' keys=' + Object.keys(this || {}).slice(0, 10).join(','); } catch (e) {} }
      return global.__bmakStore;
    },
    set(v) {
      Object.defineProperty(this, '__b', { value: v, writable: true, configurable: true });
      global.__bmakStore = v; global.__bmakSet++;
      try { if (v && (typeof v === 'object' || typeof v === 'function') && (typeof v.get_telemetry === 'function' || typeof v.form_submit === 'function')) global.__realBmak = v; } catch (e) {}
    },
  });
} catch (e) {}

let evalErr = null;
try {
  // HIDE Node globals from akamai's env-detection. The old new Function(...) shadow was INEFFECTIVE: the script runs
  // via indirect (0,eval) in GLOBAL scope, where `process`/`Buffer`/`require` resolve to the real globals regardless
  // of the wrapper's params — so akamai read process.versions.node and stamped `mwd:"Node.js/24"` into the grid
  // (real browser mwd=="0"), and later builds embedded a jse/eem error report -> malformed, un-decodable sensor.
  // A real browser has NONE of these globals, so null them on the global object (akrun already captured _P/_Buffer/
  // fs/util it needs). Keep `global` itself (akrun's own code binds it everywhere; revisit if akamai probes it).
  try { global.require = undefined; global.Buffer = undefined; global.module = undefined; global.exports = undefined; global.__dirname = undefined; global.__filename = undefined; global.setImmediate = undefined; global.clearImmediate = undefined; global.gc = undefined; } catch (e) {}
  // TRAP process: log any access akamai makes AFTER we hide it, to find the surface that still yields "Node.js/24".
  try { global.__procAccess = {}; global.process = new Proxy({}, { get(t, p) { const k = String(p); global.__procAccess[k] = (global.__procAccess[k] || 0) + 1; return undefined; }, has() { return false; } }); } catch (e) {}
  // VM DUMP HOOK: expose the VM instance via its byte-reader so we can dump the matched opcode table.
  // The byte-reader is `function(){return this[BYTES][this[PTR][K]++]}` — inject __VM capture into it.
  //
  // OPT-IN (AKRUN_VM_DUMP=1), because it REWRITES THE SCRIPT and that is not free: akamai's per-family
  // string decoders are seeded by a self-hash of the script source (RE_STATE: B() = 122783220 -
  // murmur3(self_source, 875960)). Change one byte of SRC and every decoded string comes out wrong, so a
  // decoded method name resolves to nothing and the script dies with `X[...] is not a function` before
  // bmak is ever built — no telemetry, no V3SENSORS, no shuffle pairs. A debugging aid must not corrupt
  // the run it is observing.
  // _P, not `process` — the real process object was replaced by a logging Proxy a few lines above, so
  // reading process.env here would always come back undefined.
  if (_P.env.AKRUN_VM_DUMP === '1') {
    SRC = SRC.replace(/return this\[([A-Za-z0-9_$]+)\]\[this\[([A-Za-z0-9_$]+)\]\[([A-Za-z0-9_$.]+)\]\+\+\]/,
      'return (globalThis.__VM=this,this[$1][this[$2][$3]++])');
  }
  // SHA-256 TAP (AKRUN_SHA_TAP=1). The script carries its own SHA-256 — findable by the K table, which
  // sits in the source as plain hex — as `var <fn>=function(<arg>){var <k>=[0x428a2f98,…]`. Tapping its
  // ARGUMENT is how to learn what `ajr` hashes: that field is base64(sha256hex) of something the server
  // can independently verify, and it matches no field in the grid (RE_STATE Session 12 cont.2).
  //
  // Same caveat as the VM dump above — this REWRITES THE SCRIPT, so it may break the source-hash-seeded
  // decoders. Whether it does depends on which function's source the hash covers, which is why it is
  // opt-in and why the caller must check evalErr/V3SENSORS before trusting a run made with it.
  if (_P.env.AKRUN_SHA_TAP === '1') {
    const before = SRC.length;
    SRC = SRC.replace(/var ([A-Za-z0-9_$]+)=function\(([A-Za-z0-9_$]+)\)\{var ([A-Za-z0-9_$]+)=\[0x428a2f98,/,
      'var $1=function($2){try{globalThis.__SHA&&globalThis.__SHA($2)}catch(e){};var $3=[0x428a2f98,');
    _P.stderr.write('SHA TAP: ' + (SRC.length !== before ? 'installed' : 'PATTERN NOT FOUND') + '\n');
    global.__SHAIN = [];
    global.__SHASTACK = [];
    global.__SHA = v => {
      try {
        if (!global.__SHAIN.length) _P.stderr.write('SHA TAP: first call, arg type ' + typeof v + '\n');
        global.__SHAIN.push(typeof v === 'string' ? v : JSON.stringify(v));
        // The delivery is ONE minified line evaluated with (0,eval), so a stack frame's COLUMN is the
        // byte offset of the call site in the source. That turns "which call produced this digest" into
        // an exact offset to read, instead of a search over three statically-enumerated call sites.
        global.__SHASTACK.push(String(new Error().stack || '').split('\n').slice(1, 5).join(' | '));
      } catch (e) { _P.stderr.write('SHA TAP: capture threw ' + e.message + '\n'); }
    };
  }
  // STRING TAP: report where a wanted string is first produced, for tracing a constant back to its source.
  //
  // Unlike SHA TAP this does NOT rewrite the delivery — it wraps globals the script calls — so the
  // self-hash its string decoders are seeded by stays intact and the run stays comparable to an untapped
  // one. Set AKRUN_STR_TAP to the string to watch (or a regexp with AKRUN_STR_RE=1).
  if (_P.env.AKRUN_STR_TAP) {
    const want = _P.env.AKRUN_STR_TAP;
    const re = _P.env.AKRUN_STR_RE === '1' ? new RegExp(want) : null;
    const hit = s => typeof s === 'string' && (re ? re.test(s) : s.indexOf(want) >= 0);
    global.__STRHITS = [];
    const note = (where, s) => {
      if (!hit(s) || global.__STRHITS.length >= 40) return;
      global.__STRHITS.push(where + ' :: ' + String(s).slice(0, 80) + ' :: ' +
        String(new Error().stack || '').split('\n').slice(2, 6).join(' | '));
    };
    const fcc = String.fromCharCode;
    String.fromCharCode = function () { const r = fcc.apply(String, arguments); note('fromCharCode', r); return r; };
    const join = Array.prototype.join;
    Array.prototype.join = function () { const r = join.apply(this, arguments); note('join', r); return r; };
    const concat = String.prototype.concat;
    String.prototype.concat = function () { const r = concat.apply(this, arguments); note('concat', r); return r; };
    const slice = String.prototype.slice;
    String.prototype.slice = function () { const r = slice.apply(this, arguments); note('slice', r); return r; };
    const repl = String.prototype.replace;
    String.prototype.replace = function () { const r = repl.apply(this, arguments); note('replace', r); return r; };
    _P.stderr.write('STR TAP: watching ' + JSON.stringify(want) + '\n');
  }
  global.__SRC = SRC;
  (0, eval)(globalThis.__SRC);
} catch (e) { evalErr = (e && e.stack) ? e.stack.split('\n').slice(0, 3).join(' | ') : String(e); }
_P.stderr.write('DF[key] (foreign bmak holder) = ' + global.__dfkey + '\n');
global.drainTimers(); // let init/load timers run
for (const t of ['readystatechange', 'DOMContentLoaded', 'load', 'pageshow']) fire(t);
global.drainTimers();
const mev = (x, y, type) => ({ type: type || 'mousemove', clientX: x, clientY: y, pageX: x, pageY: y, screenX: x, screenY: y + 90, movementX: 1, movementY: 1, timeStamp: performance.now(), isTrusted: true, target: global.document.body, buttons: type === 'mousedown' ? 1 : 0, button: 0, preventDefault() {}, stopPropagation() {} });
for (let i = 0; i < 80; i++) { const x = 200 + i * 6 + (i % 3), y = 150 + i * 4; fire('mousemove', mev(x, y)); fire('pointermove', mev(x, y, 'pointermove')); if (i % 20 === 0) global.drainTimers(2); }
fire('mousedown', mev(300, 300, 'mousedown')); fire('mouseup', mev(300, 300, 'mouseup')); fire('click', mev(300, 300, 'click'));
for (const kc of [72, 69, 76, 76, 79]) { fire('keydown', { type: 'keydown', keyCode: kc, which: kc, key: String.fromCharCode(kc), isTrusted: true, timeStamp: performance.now(), preventDefault() {}, stopPropagation() {} }); fire('keyup', { type: 'keyup', keyCode: kc, which: kc, isTrusted: true, timeStamp: performance.now() }); }
fire('input', { type: 'input', isTrusted: true }); fire('submit', { type: 'submit', isTrusted: true, preventDefault() {} });
global.drainTimers(12);
// akamai commonly flushes the sensor on visibility/unload transitions (sendBeacon). Fire those.
fire('visibilitychange', { type: 'visibilitychange' });
fire('pagehide', { type: 'pagehide' }); fire('beforeunload', { type: 'beforeunload' }); fire('unload', { type: 'unload' }); fire('blur', { type: 'blur' });
global.drainTimers(12);
_P.stderr.write('post-unload: POSTS=' + POSTS.length + ' __SHUF=' + global.__SHUF.length + ' bigSplits=' + JSON.stringify(global.__SPLITS) + '\n');

// hunt for the telemetry object and force a sensor build (runs the transpose)
const found = [];
for (const k of Object.getOwnPropertyNames(global)) {
  try {
    const v = global[k];
    if (!v || typeof v !== 'object') continue;
    for (const m of ['get_telemetry', 'form_submit', 'getTelemetry']) if (typeof v[m] === 'function') { found.push(k + '.' + m); for (let t = 0; t < 3; t++) { try { v[m](1); } catch (e) {} try { v[m](); } catch (e) {} } }
  } catch (e) {}
}
const acc = Object.entries(global.__ACC).sort((a, b) => b[1] - a[1]).slice(0, 25).map(x => x[0] + ':' + x[1]);
_P.stderr.write('evalErr=' + evalErr + '\n');
_P.stderr.write('bmak=' + (typeof global.bmak) + ' telemetry=' + JSON.stringify(found) + ' POSTS=' + POSTS.length + ' __SHUF=' + global.__SHUF.length + '\n');
_P.stderr.write('accessed(top): ' + JSON.stringify(acc) + '\n');
_P.stderr.write('CALLBACK ERRORS (' + global.__CBERR.length + '): ' + JSON.stringify(global.__CBERR.slice(0, 8)) + '\n');
// scan globals for ANY object exposing telemetry-ish methods under any key name
const tele = [];
for (const k of Object.getOwnPropertyNames(global)) { try { const v = global[k]; if (v && typeof v === 'object') { const ms = Object.keys(v).filter(m => /telemetry|sensor|form_submit|track|bmak/i.test(m)); if (ms.length) tele.push(k + '->' + ms.slice(0, 6).join(',')); } } catch (e) {} }
_P.stderr.write('objs-with-telemetry-ish keys: ' + JSON.stringify(tele.slice(0, 10)) + '\n');
_P.stderr.write('bmakSet=' + global.__bmakSet + ' info=' + JSON.stringify(global.__bmakInfo) + '\n');
try {
  const bm = global.__realBmak || global.bmak;
  _P.stderr.write('realBmak=' + typeof bm + '  registered events=' + JSON.stringify(Object.keys(H)) + '\n');
  if (bm && (typeof bm === 'object' || typeof bm === 'function')) {
    const fns = Object.keys(bm).filter(k => typeof bm[k] === 'function');
    _P.stderr.write('bmak FUNCTIONS: ' + JSON.stringify(fns) + '\n');
    try { if (typeof bm.listFunctions === 'function') _P.stderr.write('listFunctions: ' + JSON.stringify(bm.listFunctions()).slice(0, 600) + '\n'); } catch (e) { _P.stderr.write('listFunctions err ' + e + '\n'); }
    try { fs.writeFileSync('_gettel.js', String(bm.get_telemetry)); _P.stderr.write('wrote _gettel.js (' + String(bm.get_telemetry).length + ' chars)\n'); } catch (e) {}
    // also: does get_telemetry build if we call it repeatedly / with the real return checked?
    try { global.__SHUF.length = 0; var gr = bm.get_telemetry(); _P.stderr.write('get_telemetry() -> len=' + (typeof gr === 'string' ? gr.length : typeof gr) + ' __SHUF=' + global.__SHUF.length + ' head=' + (''+gr).slice(0, 20) + '\n'); } catch (e) { _P.stderr.write('get_tel call ERR ' + e + '\nSTACK: ' + (e.stack||'').split('\n').slice(0,4).join(' | ') + '\n'); }
    // build the sensor: get_telemetry usually RETURNS the sensor_data string (transpose happens inside).
    const rets = [];
    if (!_P.env.GOFAST_INSTR) for (let round = 0; round < 4; round++) {
      for (const f of ['form_submit', 'firstLoad', 'get_telemetry']) {
        if (typeof bm[f] === 'function') { for (const a of [undefined, 1, 0, true, {}]) { try { const r = bm[f](a); if (typeof r === 'string' && r.length > 40) rets.push(r); } catch (e) {} } }
      }
    }
    // brute the internal-function dispatcher: applyFunc(id[, args]) — one id builds the sensor (runs the transpose)
    if (!_P.env.GOFAST_INSTR && typeof bm.applyFunc === 'function' && global.__SHUF.length === 0) {
      for (let id = 0; id < 400 && global.__SHUF.length === 0; id++) {
        for (const args of [[], [1], [{}]]) {
          try { const r = bm.applyFunc(id, args); if (typeof r === 'string' && r.length > 40) rets.push(r); } catch (e) {}
          try { const r = bm.applyFunc(id); if (typeof r === 'string' && r.length > 40) rets.push(r); } catch (e) {}
        }
        if (id % 50 === 0) global.drainTimers(2);
      }
      _P.stderr.write('applyFunc brute done: __SHUF=' + global.__SHUF.length + ' returns=' + rets.length + '\n');
    }
    const sensor = rets.find(r => /^3;\d;\d;\d;/.test(r)) || rets.sort((a, b) => b.length - a.length)[0];
    const uniqRets = [...new Set(rets)].sort((a, b) => b.length - a.length);
    _P.stderr.write('applyFunc RETS (top 4 by len): ' + JSON.stringify(uniqRets.slice(0, 4).map(r => r.length + ':' + r.slice(0, 40))) + '\n');
    _P.stderr.write('after telemetry: POSTS=' + POSTS.length + ' __SHUF=' + global.__SHUF.length + ' bigSplits=' + JSON.stringify(global.__SPLITS) + '\n');
    _P.stderr.write('JOINS(max width by sep): ' + JSON.stringify(global.__JOINS) + '\n');
    _P.stderr.write('SENSOR assembled? ' + (global.__SENSOR ? ('YES len=' + global.__SENSOR.length + ' head=' + global.__SENSOR.slice(0, 50)) : 'no') + '\n');
    _P.stderr.write('MAXSTR split=' + global.__MAXSTR + ' sample=' + JSON.stringify(global.__MAXSTRSAMPLE) + '\n');
    _P.stderr.write('GRID (has "ver")? ' + (global.__GRID ? ('YES len=' + global.__GRID.length + ' head=' + global.__GRID.slice(0, 120)) : 'no') + '\n');
    _P.stderr.write('MAXJSON=' + global.__MAXJSON + ' sample=' + JSON.stringify(global.__MAXJSONSAMPLE) + '\n');
    try {
      const G = global.__CAPG || {}, gv = Object.values(G);
      _P.stderr.write('__CAPG entries=' + gv.length + ' (large decoded strings)\n');
      const gridish = gv.filter(s => typeof s === 'string' && (s.indexOf('"ver"') >= 0 || s.indexOf('fpt') >= 0 || s.indexOf('"mst"') >= 0 || s.indexOf('"din"') >= 0));
      if (gridish.length) { const g = gridish.sort((a, b) => b.length - a.length)[0]; fs.writeFileSync('_grid.json', g); _P.stderr.write('__CAPG grid-like=' + gridish.length + ' len=' + g.length + '\nGRID FULL: ' + g.slice(0, 900) + '\n'); } else _P.stderr.write('__CAPG grid-like=0\n');
      const capm = global.__CAPM || {}; const fields = ['fpt', 'din', 'mst', 'mev', 'ver', 'ssts', 'jsrf'].filter(f => Object.values(capm).includes(f));
      _P.stderr.write('__CAPM has grid field-names: ' + JSON.stringify(fields) + ' (of __CAPM size ' + Object.keys(capm).length + ')\n');
    } catch (e) { _P.stderr.write('capg err ' + e + '\n'); }
    if (sensor) _P.stderr.write('SENSOR RETURNED (len ' + sensor.length + '): ' + sensor.slice(0, 60) + '\n');
    // CLEAN OUTPUT for the Go extractor: the real v3 sensors this run POSTed (one decodes -> transpose seed).
    _P.stdout.write('V3SENSORS=' + JSON.stringify(v3 || []) + '\n');
    if (global.__SHUF.length) {
      // pick the GRID transpose pair: pre is the colon-JSON grid (starts {"ver"), else the widest pair
      const p = global.__SHUF.find(x => x[0].indexOf('{"ver"') === 0 || x[0].indexOf('"ver"') >= 0 && x[0].indexOf('{') === 0) || global.__SHUF.slice().sort((a, b) => b[0].length - a[0].length)[0];
      fs.writeFileSync('_shuf_pair.json', JSON.stringify({ pre: p[0], post: p[1], sep: p[2] }));
      _P.stderr.write('WROTE _shuf_pair.json n=' + p[0].split(p[2]).length + ' preHead=' + p[0].slice(0, 30) + '\n');
    }
    const v3 = POSTS.map(b => { try { const j = JSON.parse('' + b); if (typeof j.sensor_data === 'string') return j.sensor_data; } catch (e) {} const s = '' + b; const i = s.indexOf('3;0;1;'); return i >= 0 ? s.slice(i) : null; }).filter(s => typeof s === 'string' && s.indexOf('3;0;1;') === 0).sort((a, b) => b.length - a.length);
    if (v3.length) { fs.writeFileSync('_posts.json', JSON.stringify(v3.slice(0, 3))); _P.stderr.write('WROTE _posts.json: ' + v3.length + ' v3 sensors, longest len=' + v3[0].length + '\n'); }
  }
} catch (e) { _P.stderr.write('bmak inspect err: ' + e + '\n'); }
// ROBUST module-scope output for the Go extractor/generator (in case the inspect block bailed).
// extractSD: normalize a captured POST body -> the bare `3;d;d;d;...` sensor_data string (or null).
const extractSD = b => { try { const j = JSON.parse('' + b); if (typeof j.sensor_data === 'string') return j.sensor_data; } catch (e) {} const s = '' + b; const i = s.indexOf('3;0;1;'); return i >= 0 ? s.slice(i) : null; };
_P.stderr.write('PROCACCESS=' + JSON.stringify(global.__procAccess || {}) + '\n');
try {
  // V3SENSORS (back-compat, seed extraction): dedup + LENGTH-sorted; order doesn't matter for the brute.
  const v3all = [...new Set(POSTS.map(extractSD).filter(s => typeof s === 'string' && s.indexOf('3;0;1;') === 0))].sort((a, b) => b.length - a.length);
  _P.stdout.write('V3SENSORS=' + JSON.stringify(v3all.slice(0, 6)) + '\n');
  // SHA-256 preimages captured by the tap, newest last. Written to a file rather than stdout because
  // there are thousands and they are long; the stdout line just says how many.
  if (global.__STRHITS) {
    _P.stderr.write('STRHITS=' + global.__STRHITS.length + '\n');
    for (const h of global.__STRHITS) _P.stderr.write('  STRHIT ' + h + '\n');
  }
  if (global.__SHAIN && global.__SHAIN.length) {
    const p = require('path').join(__dirname, '_sha_inputs.json');
    try {
      require('fs').writeFileSync(p, JSON.stringify(global.__SHAIN));
      _P.stdout.write('SHAINPUTS=' + global.__SHAIN.length + ' -> ' + p + '\n');
    } catch (e) { _P.stdout.write('SHAINPUTS=' + global.__SHAIN.length + ' (write failed: ' + e.message + ')\n'); }
    // The captured preimages are only useful NEXT TO THE GRID THIS RUN BUILT: matching an input to a
    // digest means hashing each input and looking for the grid's own `ajr`. Dumping the grid here keeps
    // both halves from one run, so no cross-session alignment (which cannot be right) is ever needed.
    try {
      const gp = require('path').join(__dirname, '_sha_grid.json');
      require('fs').writeFileSync(gp, JSON.stringify({ grid: global.__GRID || '', stacks: global.__SHASTACK || [] }));
      _P.stdout.write('SHAGRID=' + ((global.__GRID || '').length) + ' -> ' + gp + '\n');
    } catch (e) { _P.stdout.write('SHAGRID write failed: ' + e.message + '\n'); }
  }
  // Unconditional dump of the clean PRE-TRANSPOSE grid (global.__GRID, caught by the split/join hooks before
  // akamai's node-detection can corrupt the transposed wire). Survives even when V3SENSORS won't decode, so it is
  // the one reliable place to read raw field VALUES (e.g. s222) for the delivery this run built.
  if (global.__GRID) {
    try {
      const gfp = require('path').join(__dirname, '_grid_full.json');
      require('fs').writeFileSync(gfp, global.__GRID);
      _P.stdout.write('GRIDFULL=' + global.__GRID.length + ' -> ' + gfp + '\n');
    } catch (e) { _P.stdout.write('GRIDFULL write failed: ' + e.message + '\n'); }
  }
  // V3POSTS (generator): the real sensors in POST/TIME order (dedup preserving first occurrence), each with its
  // field3 state flag (the `3;0;1;<field3>;` token: 0 on page-load posts, 32768 on the clearing/submit post).
  const seen = new Set(), v3posts = [];
  for (const b of POSTS) { const sd = extractSD(b); if (typeof sd !== 'string' || sd.indexOf('3;0;1;') !== 0 || seen.has(sd)) continue; seen.add(sd); const t = sd.split(';'); v3posts.push({ sensor_data: sd, field3: t[3] || '0', len: sd.length }); }
  _P.stdout.write('V3POSTS=' + JSON.stringify(v3posts) + '\n');
  // SHUFPAIRS (robust seed extraction): ALL distinct wide split(":")->shuffle->join(":") pairs from the transpose
  // hook. The per-version transpose SEED is content-INDEPENDENT, so Go can brute it (s: transpose(pre,s)==post) from
  // whichever pair is the real grid transpose — even when akamai's Node-detection corrupts the grid into invalid JSON
  // (ver replaced, eem unquoted-key section) so V3SENSORS won't decode. Emit widest-first, deduped by pre.
  const colon = (global.__SHUF || []).filter(p => p[2] === ':' && p[0].split(':').length > 40);
  const seenPre = new Set(), pairs = [];
  for (const p of colon.sort((a, b) => b[0].split(':').length - a[0].split(':').length)) {
    if (seenPre.has(p[0])) continue; seenPre.add(p[0]);
    pairs.push({ pre: p[0], post: p[1] });
    if (pairs.length >= 12) break;
  }
  _P.stdout.write('SHUFPAIRS=' + JSON.stringify(pairs) + '\n');
} catch (e) { _P.stderr.write('V3POSTS out err: ' + e + '\n'); }
// ---- VM DUMP: matched opcode table + captured bytecode programs (for offline lift of the dvc encoder) ----
try {
  const vm = globalThis.__VM;
  const outdir = require('path').join(__dirname, '_dvc_corpus');
  try { fs.mkdirSync(outdir, { recursive: true }); } catch (e) {}
  if (vm) {
    const ops = {}, slots = {};
    for (const k of Object.getOwnPropertyNames(vm)) {
      try {
        const v = vm[k];
        if (/^[0-9]+$/.test(k) && typeof v === 'function') ops[k] = String(v).slice(0, 900);
        else if (!/^[0-9]+$/.test(k)) slots[k] = { t: (v === null ? 'null' : typeof v), fn: (typeof v === 'function' ? String(v).slice(0, 200) : null), arr: Array.isArray(v), len: (v && typeof v.length === 'number') ? v.length : null, val: (typeof v === 'number' || typeof v === 'string' || typeof v === 'boolean') ? v : null };
      } catch (e) {}
    }
    fs.writeFileSync(require('path').join(outdir, 'vm_dump.json'), JSON.stringify({ opcodes: ops, symbols: slots, nops: Object.keys(ops).length }, null, 0));
    _P.stderr.write('VM DUMP: ' + Object.keys(ops).length + ' opcodes, ' + Object.keys(slots).length + ' slots -> _dvc_corpus/vm_dump.json\n');
  } else _P.stderr.write('VM DUMP: no __VM exposed\n');
  const progs = global.__PROGS || [];
  fs.writeFileSync(require('path').join(outdir, 'progs.json'), JSON.stringify(progs));
  _P.stderr.write('VM DUMP: ' + progs.length + ' atob programs -> _dvc_corpus/progs.json\n');
} catch (e) { _P.stderr.write('VM dump err: ' + e + '\n'); }
_P.exit(0);
