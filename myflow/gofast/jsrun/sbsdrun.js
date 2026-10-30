#!/usr/bin/env node
// sbsdrun.js <sbsd-script> [ua]  — RESEARCH ORACLE for akamai's SBSD (the second script, POSTs {"body": ...}).
//
// Runs the delivery's own SBSD script in the same mock browser akrun.js uses and reports every request it makes
// plus the long strings it builds on the way (JSON.stringify / Array.join / btoa), so the (plaintext, ciphertext)
// pairs the SBSD body cipher needs are captured. It is NOT the product — the product is a native Go generator
// (sbsd/); this exists to recover the cipher, key derivation and field model from ground truth.
//
// It deliberately does NOT rewrite the script: akamai's decoders are seeded by a self-hash of the source, and
// rewriting it (akrun's GOFAST_INSTR path) silently changes every decoded string (see akrun.js's STATUS block).
// Hooks wrap GLOBALS the script calls instead.
//
// Inputs (env):  SBSD_URL     the script's own src incl. its query string (?v=<uuid>[&t=<n>])
//                SBSD_PAGE    the page URL
//                SBSD_COOKIE  the cookie header value the page held (bm_so, bm_s, bm_sz, _abck, ak_bmsc ...)
//                SBSD_FULL=1  keep the full text of captured strings (default keeps head/tail only)
// Output (stdout): one line  SBSD=<json {posts:[...], taps:[...], errors:[...]}>
const fs = require('fs');
const _P = process; // private handle: still usable after the mock hides `process` from the script
const _Buffer = Buffer;
try { delete globalThis.navigator; } catch (e) {} // node >= 21: getter-only global, see akrun.js
const SCRIPT_FILE = _P.argv[2];
const UA = _P.argv[3] || 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36';
const SRC = fs.readFileSync(SCRIPT_FILE, 'utf8');
const SCRIPT_URL = _P.env.SBSD_URL || 'https://accounts.zalando.com/Oa9BB/6it4/_Rm7/Vo2M/crj/LcOYwbuL/LhZteg/UA1RJ/w9LTUIP?v=4fb2f296-1160-a860-72d2-27d35df90210';
const PAGE_URL = _P.env.SBSD_PAGE || 'https://accounts.zalando.com/authenticate?redirect_uri=https://www.zalando.pl/sso/callback&client_id=fashion-store-web';
const COOKIE_IN = _P.env.SBSD_COOKIE || '';
const FULL = _P.env.SBSD_FULL === '1';

// ---- taps: the strings the script builds. Wrap globals only; never touch the script source. ----
global.__TAP = [];
const tap = (kind, s) => {
  if (typeof s !== 'string' || s.length < 120 || global.__TAP.length >= 300) return;
  const e = { kind, len: s.length, head: s.slice(0, 200), tail: s.slice(-60) };
  if (FULL && s.length <= 60000) e.full = s;
  // where in the (single-line) script each string was built: the char offsets of the calling frames
  if (FULL) {
    try {
      e.stack = String(new Error().stack).split('\n').slice(2, 10).map(l => {
        const m = l.match(/<anonymous>:1:(\d+)/);
        return m ? +m[1] : l.trim().slice(0, 60);
      });
    } catch (x) {}
  }
  global.__TAP.push(e);
};
global.__CC = [];
{
  const oC = String.prototype.concat;
  String.prototype.concat = function () { const r = oC.apply(this, arguments); try { if (global.__CC.length < 3000 && this.length === 0 && arguments.length === 1) global.__CC.push(String(arguments[0])); } catch (e) {} return r; };
}
global.__PI = [];
{
  const oP = global.parseInt;
  global.parseInt = function (str, radix) { const r = oP.apply(this, arguments); try { if (global.__PI.length < 400) global.__PI.push({ s: String(str).slice(0, 40), radix: radix, r: r }); } catch (e) {} return r; };
}
{
  const oJ = Array.prototype.join, oS = JSON.stringify;
  Array.prototype.join = function () { const r = oJ.apply(this, arguments); try { tap('join', r); } catch (e) {} return r; };
  JSON.stringify = function () { const r = oS.apply(this, arguments); try { tap('stringify', r); } catch (e) {} return r; };
}

// ---- the two checksum signals (RE_STATE "2026-10-16 — the SBSD checksum") ----
// The script keeps a context {getCc: bm_so cookie value, getCgs: Date.now() at start, getCv/setCv: Cv, getCd/setCd}.
// Chain 1 folds bm_so hex slices + Cgs digits + browser tests into Cv, which lands in one signal; then a hash over
// every signal value (sorted keys) is handed to setCv as the seed of chain 2, which lands in another signal.
//   SBSD_NOW=<ms>         pin Date.now()/new Date() (= the epoch signal the body will carry)
//   SBSD_TEMPLATE=<file>  JSON {signals:{...}} of the body we will send: chain 2 is re-seeded with the hash of THESE
//                         signals (chain-1 key, epoch key and Cd key take this run's values), so node computes both
//                         checksums for the template under this run's bm_so + epoch.
//   SBSD_CHAIN2_KEY=<k>   the signal chain 2 lands in (excluded from the template hash); default: the template's LAST
//                         key, which is where every real body carries it.
//   SBSD_COOKIE needs only bm_so: the mock jar takes the script's own bm_lso write, and the context reads it back.
//   SBSD_SEED=<n>         force chain 2's seed (tests)
// Output: SBSD=<json> gets a `cfi` object (keys, values, the Cv trace, and a self-check of the seed hash).
const PIN_NOW = _P.env.SBSD_NOW ? +_P.env.SBSD_NOW : null;
const TEMPLATE = _P.env.SBSD_TEMPLATE ? JSON.parse(fs.readFileSync(_P.env.SBSD_TEMPLATE, 'utf8')).signals : null;
const FORCE_SEED = _P.env.SBSD_SEED ? +_P.env.SBSD_SEED : null;
const CHAIN2_KEY = _P.env.SBSD_CHAIN2_KEY || null; // the signal chain 2 lands in (a7c7: cg488); reported as cfi.chain2KeyFound
let HASH_KEYS = null; // the store's keys at hash time: chain-2's key is the one written after
let HASH_VALS = null; // and their values: a signal rewritten after the hash makes a template's final value the wrong input
let HASHED_TEMPLATE = null; // the sorted template keys swapped into the store for the hash (SBSD_TEMPLATE)
const CFI = { trace: [], warnings: [] };
// the seed hash, read off the VM program run per signal key (verified on Chrome's body, 10-16)
const cfiSeed = (sig, keys) => {
  let h = 0;
  for (const k of keys) {
    const v = sig[k];
    if (v === null || v === undefined) continue; // the VM reads v.length and throws: the key adds nothing
    const s = String(v);
    for (let i = 0; i < s.length; i++) { const c = s.charCodeAt(i); if (c >= 32 && c <= 126) h = ((h << 5) - h) % 1234567 + c; }
  }
  return h;
};
if (PIN_NOW !== null) {
  const RD = Date;
  function PD(...a) { if (!new.target) return new RD(PIN_NOW).toString(); return a.length ? new RD(...a) : new RD(PIN_NOW); }
  PD.prototype = RD.prototype; PD.UTC = RD.UTC; PD.parse = RD.parse; PD.now = () => PIN_NOW;
  global.Date = PD;
}
{
  let ctx = null, store = null;
  const def = (name, wrap) => Object.defineProperty(Object.prototype, name, {
    configurable: true, get() { return undefined; },
    set(fn) { const own = this; if (name === 'setCv' && !ctx) ctx = own; Object.defineProperty(this, name, { value: typeof fn === 'function' ? wrap(fn, own) : fn, writable: true, enumerable: true, configurable: true }); },
  });
  // the script builds a fresh context (Cv = 1) per payload, so chain 2's value is the last setCv on the seed's context
  let seedCtx = null;
  def('setCv', (fn, own) => function (v) {
    if (store && CFI.seedNode === undefined) { ctx = own; seedCtx = own; }
    // the first setCv after the signals' keys were sorted is the hash seed (xsH -> setCv(LA)); everything else is a chain step
    if (store && CFI.seedNode === undefined) {
      CFI.seedNode = v;
      const keys = Object.keys(store).sort();
      HASH_KEYS = new Set(keys);
      HASH_VALS = {}; for (const k of keys) HASH_VALS[k] = store[k] == null ? store[k] : String(store[k]);
      CFI.cd = String(ctx.getCd()); CFI.cc = String(ctx.getCc()).slice(0, 80);
      CFI.hashedKeys = keys.length;
      CFI.seedFormula = cfiSeed(store, keys) === v; // our formula on what node hashed gives node's seed
      if (HASHED_TEMPLATE) {
        // node's own hash ran over the template (swapped in when the hash listed the keys): its seed is the template's.
        // The swap is good only if nothing rewrote the store between the listing and the seed.
        CFI.seedSelfCheck = keys.length === HASHED_TEMPLATE.length && keys.every((k, i) => k === HASHED_TEMPLATE[i]);
        if (!CFI.seedSelfCheck) {
          const had = new Set(HASHED_TEMPLATE);
          const added = keys.filter(k => !had.has(k)), lost = HASHED_TEMPLATE.filter(k => !HASH_KEYS.has(k));
          CFI.warnings.push('the store changed between the swap and the hash: added ' + (added.join(',') || '-') + ', lost ' + (lost.join(',') || '-'));
        }
        if (!CFI.seedFormula) CFI.warnings.push("this build's seed hash is not our formula; node's own hash of the template is used");
        CFI.seedTemplate = v;
      } else {
        if (TEMPLATE) CFI.warnings.push('the template was not swapped in (see the swap warning), so this is node\'s own seed');
        CFI.seedSelfCheck = CFI.seedFormula;
        CFI.chain1 = String(ctx.getCv()); CFI.epoch = String(ctx.getCgs());
        CFI.chain1Key = keys.find(k => String(store[k]) === CFI.chain1) || null;
        CFI.epochKey = keys.find(k => String(store[k]) === CFI.epoch) || null;
      }
      if (FORCE_SEED !== null) v = FORCE_SEED;
    }
    CFI.trace.push(v);
    if (seedCtx && own === seedCtx) CFI.chain2 = String(v);
    return fn(v);
  });
  // With SBSD_TEMPLATE, the store is swapped for the template the moment the seed hash lists its keys, so the build's
  // own hash code computes the template's seed (d7b9, 10-27, hashes differently from cfiSeed; ours is then only a
  // cross-check). Chain 1 and the epoch keep this run's values, and chain 2's own key is left out (it is written later).
  const swapInTemplate = o => {
    const own = oKeys(o);
    CFI.chain1 = String(ctx.getCv()); CFI.epoch = String(ctx.getCgs());
    CFI.chain1Key = own.find(k => String(o[k]) === CFI.chain1) || null;
    CFI.epochKey = own.find(k => String(o[k]) === CFI.epoch) || null;
    // node's store usually lacks some of Chrome's signals at hash time (the SharedWorker ones)
    const extra = own.filter(k => !(k in TEMPLATE));
    if (extra.length) CFI.warnings.push('node store keys not in template: ' + extra.join(','));
    // chain 2's signal is written after the sort, so it is the one key out of order at the end of every real body
    // (a7c7 …cg995,cg488; d7d5 …IA989,IA150; the same in all 33 stored builds)
    const tk = oKeys(TEMPLATE);
    CFI.chain2Key = CHAIN2_KEY || (tk.length ? tk[tk.length - 1] : null);
    if (!CFI.chain2Key) CFI.warnings.push('chain-2 key unknown; seedTemplate is wrong — rerun with SBSD_CHAIN2_KEY (a7c7: cg488)');
    const cd = String(ctx.getCd());
    if (cd !== '') for (const k of own) if (String(o[k]) === cd && String(TEMPLATE[k]) !== cd && k !== CFI.chain1Key) CFI.warnings.push('cd-like key differs from template: ' + k);
    const t = Object.assign({}, TEMPLATE);
    delete t[CFI.chain2Key];
    if (CFI.chain1Key) t[CFI.chain1Key] = CFI.chain1;
    if (CFI.epochKey) t[CFI.epochKey] = CFI.epoch;
    for (const k of own) delete o[k];
    Object.assign(o, t);
    HASHED_TEMPLATE = oKeys(o).sort();
  };
  const oKeys = Object.keys;
  Object.keys = function keys(o) {
    const r = oKeys(o);
    if (ctx && !store && r.length >= 50 && o && typeof o === 'object' && !Array.isArray(o)) {
      store = o;
      if (TEMPLATE) {
        try { swapInTemplate(o); return oKeys(o); } catch (e) { CFI.warnings.push('template swap failed: ' + String(e && e.message).slice(0, 120)); }
      }
    }
    return r;
  };
  global.__CFI_STORE = () => store;
  global.__CFI_HASHED = () => HASH_VALS; // the store as it was hashed (for working out a build's seed hash offline)
}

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
// AudioContext: the rotating test of 3720 / 38e7 / 9fae (`decodeAudioData(new ArrayBuffer(4))`) answers "000" in
// Chrome, where 4 bytes are no audio and the promise rejects; without the constructor node threw and sent "e".
global.AudioContext = function AudioContext() {
  this.state = 'running'; this.sampleRate = 48000; this.currentTime = 0; this.baseLatency = 0.01;
  this.destination = { channelCount: 2, maxChannelCount: 2 };
};
global.AudioContext.prototype.decodeAudioData = function () {
  const e = new Error('Unable to decode audio data'); e.name = 'EncodingError';
  return Promise.reject(e);
};
global.AudioContext.prototype.close = function () { this.state = 'closed'; return Promise.resolve(); };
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
  remove() {}, matches() { return false }, getRootNode() { return null }, before() {}, after() {}, append() {}, prepend() {}, replaceWith() {}, replaceChildren() {},
  insertAdjacentHTML() {}, insertAdjacentElement(p, x) { return x }, scrollIntoView() {}, requestFullscreen() { return Promise.resolve() }, animate() { return {} },
  isConnected: true, ownerDocument: null, previousSibling: null, nextSibling: null, previousElementSibling: null, nextElementSibling: null, tagName: 'DIV', id: '', className: '', classList: { add() {}, remove() {}, contains() { return false }, toggle() {} },
  cloneNode() { return el() }, querySelector() { return null }, querySelectorAll() { return [] }, closest() { return null },
  contains() { return false }, getElementsByTagName() { return [] }, getElementsByClassName() { return [] }, focus() {}, blur() {}, click() {},
  offsetWidth: 0, offsetHeight: 0, clientWidth: 0, clientHeight: 0, scrollWidth: 0, scrollHeight: 0,
  children: [], childNodes: [], parentNode: null, firstChild: null, nodeName: 'DIV', nodeType: 1, innerHTML: '', textContent: '', value: '', src: SCRIPT_URL,
}, { get(t, p) { if (p === 'bmak') return global.bmak; return p in t ? t[p] : undefined }, set(t, p, v) { t[p] = v; return true } });

// Functions that must look built in: their source reads `function name() { [native code] }`, as a browser's do.
const NATIVE = new WeakMap();
{
  const prevTS = Function.prototype.toString;
  const ts = function toString() { return NATIVE.has(this) ? 'function ' + NATIVE.get(this) + '() { [native code] }' : prevTS.call(this); };
  NATIVE.set(ts, 'toString');
  Function.prototype.toString = ts;
}
// The checksum hook (setCv, above) is an accessor on Object.prototype, and a test lists Object.prototype's own names
// against Chrome's twelve and sends the extras (3720's yk620, FZ5(np({})): Chrome "6M", node "setCv" — PLAN N4).
// Chrome has no such name, so the listings do not show it.
{
  const HIDDEN = new Set(['setCv']);
  const oNames = Object.getOwnPropertyNames, oOwnKeys = Reflect.ownKeys;
  const getOwnPropertyNames = function getOwnPropertyNames(o) { const r = oNames(o); return o === Object.prototype ? r.filter(k => !HIDDEN.has(k)) : r; };
  const ownKeys = function ownKeys(o) { const r = oOwnKeys(o); return o === Object.prototype ? r.filter(k => !HIDDEN.has(k)) : r; };
  NATIVE.set(getOwnPropertyNames, 'getOwnPropertyNames'); NATIVE.set(ownKeys, 'ownKeys');
  Object.getOwnPropertyNames = getOwnPropertyNames; Reflect.ownKeys = ownKeys;
}
// navigator's properties live on Navigator.prototype as native getters, as in Chrome: the build tests reading them
// check Object.getOwnPropertyDescriptor(navigator.__proto__, "plugins").get is native (3720's 1V/3d codes), and a
// property of the instance itself is a tell.
const asNavigator = (fields) => {
  const proto = {};
  for (const k of Object.keys(fields)) {
    const get = function () { return fields[k]; };
    NATIVE.set(get, 'get ' + k);
    Object.defineProperty(proto, k, { get, enumerable: true, configurable: true });
  }
  return Object.create(proto);
};
// navigator.userAgentData of the UA's release: SBSD_BRANDS / SBSD_FULL_VERSION_LIST / SBSD_UA_FULL_VERSION from the
// Go side (sensor.chromeUACH, GREASE brand included), so node does not answer for another Chrome than the UA names.
const UACH = (() => {
  const maj = (UA.match(/Chrome\/(\d+)/) || [])[1] || '156';
  const brands = _P.env.SBSD_BRANDS ? JSON.parse(_P.env.SBSD_BRANDS) : [{ brand: 'Chromium', version: maj }, { brand: 'Google Chrome', version: maj }];
  const fullVersionList = _P.env.SBSD_FULL_VERSION_LIST ? JSON.parse(_P.env.SBSD_FULL_VERSION_LIST) : [];
  const uaFullVersion = _P.env.SBSD_UA_FULL_VERSION || maj + '.0.0.0';
  return {
    brands, mobile: false, platform: 'Windows',
    getHighEntropyValues: () => Promise.resolve({ architecture: 'x86', bitness: '64', brands, mobile: false, model: '', platform: 'Windows', platformVersion: '19.0.0', uaFullVersion, fullVersionList, wow64: false }),
    toJSON() { return { brands, mobile: false, platform: 'Windows' }; },
  };
})();
global.navigator = new Proxy(asNavigator({
  userAgent: UA, platform: 'Win32', languages: ['pl-PL', 'pl', 'en-US', 'en'], language: 'pl-PL',
  hardwareConcurrency: 16, deviceMemory: 8, maxTouchPoints: 0, webdriver: false, pdfViewerEnabled: true, vibrate() { return true },
  plugins: { length: 5, refresh() {}, item() { return null }, namedItem() { return null } }, mimeTypes: { length: 2 },
  vendor: 'Google Inc.', vendorSub: '', appVersion: UA.replace('Mozilla/', ''), appName: 'Netscape', appCodeName: 'Mozilla',
  product: 'Gecko', productSub: '20030107', doNotTrack: null, cookieEnabled: true, onLine: true,
  userAgentData: UACH,
  connection: { effectiveType: '4g', rtt: 50, downlink: 10, type: 'wifi', saveData: false, addEventListener() {} },
  permissions: { query: () => Promise.resolve({ state: 'granted', addEventListener() {} }) },
  mediaDevices: { enumerateDevices: () => Promise.resolve([]) }, getBattery: () => Promise.resolve({ charging: true, level: 1, addEventListener() {} }),
  sendBeacon: (u, b) => { capBody(b); return true }, javaEnabled: () => false, clipboard: {}, credentials: {}, storage: {},
}), { get(t, p) { if (p === 'bmak') return global.bmak; const k = String(p); global.__ACC[k] = (global.__ACC[k] || 0) + 1; return p in t ? t[p] : undefined } });
global.__ACC = {};

global.location = new Proxy(Object.assign(new URL(PAGE_URL), { reload() {}, replace() {}, assign() {}, ancestorOrigins: { length: 0 } }), { get(t, p) { if (p === 'bmak') return global.bmak; global.__ACC['location.' + String(p)] = 1; return t[p]; } });
const currentScript = el(); currentScript.src = SCRIPT_URL;
// the SBSD script reads its own URL (and the ch/x/v/t params in it) with currentScript.getAttribute("src")
currentScript.getAttribute = (n) => (String(n).toLowerCase() === "src" ? SCRIPT_URL : null);
currentScript.hasAttribute = (n) => String(n).toLowerCase() === "src";
// cookies: the page's real jar, passed in (bm_so, bm_s, bm_sz, _abck, ak_bmsc, ...); SBSD reads bm_so
// document.cookie is a jar, as in a browser: a write sets or deletes ONE cookie. (A plain string property let the
// script's own `bm_lso = <bm_so>~<ms>` write at init replace the whole jar, and the checksum context — which reads
// bm_so back after that write — got "": the NaN pair.)
const JAR = new Map();
for (const c of COOKIE_IN.split(/;\s*/)) { const i = c.indexOf('='); if (i > 0) JAR.set(c.slice(0, i).trim(), c.slice(i + 1)); }
global.__COOKIE_WRITES = [];
const docBase = {
  get cookie() { return [...JAR].map(([k, v]) => k + '=' + v).join('; '); },
  set cookie(s) {
    s = String(s); if (global.__COOKIE_WRITES.length < 50) global.__COOKIE_WRITES.push(s.slice(0, 120));
    const parts = s.split(';'), i = parts[0].indexOf('='); if (i <= 0) return;
    const k = parts[0].slice(0, i).trim(), v = parts[0].slice(i + 1).trim();
    const attrs = parts.slice(1).join(';');
    const ma = attrs.match(/max-age\s*=\s*(-?\d+)/i), ex = attrs.match(/expires\s*=\s*([^;]+)/i);
    if ((ma && +ma[1] <= 0) || (ex && new Date(ex[1]).getTime() < Date.now())) JAR.delete(k); else JAR.set(k, v);
  },
};
global.document = new Proxy(Object.assign(docBase, {
  currentScript, scripts: [currentScript], all: [currentScript],
  createElement: () => el(), createElementNS: () => el(), createTextNode: () => el(), createEvent: () => ({ initEvent() {}, initCustomEvent() {} }),
  getElementById: () => null, getElementsByTagName: t => t === 'script' ? [currentScript] : [], getElementsByClassName: () => [], getElementsByName: () => [],
  querySelector: () => null, querySelectorAll: () => [], addEventListener: reg, removeEventListener() {}, dispatchEvent() { return true },
  documentElement: el(), head: el(), body: el(), location: global.location, URL: PAGE_URL, domain: 'accounts.zalando.com',
  referrer: '', title: '', characterSet: 'UTF-8', contentType: 'text/html', visibilityState: 'visible', hidden: false, readyState: 'complete',
  hasFocus: () => true, elementFromPoint: () => null, getSelection: () => ({ toString: () => '' }), execCommand: () => false,
  // Node / Document members Chrome has: the checksum chain's environment tests read some of them (an undefined one
  // puts `undef#` in Cd and shifts Cv — build f? of here.har tested document.fonts / document.removeChild)
  nodeType: 9, nodeName: '#document', compatMode: 'CSS1Compat', designMode: 'off', dir: '', inputEncoding: 'UTF-8', defaultView: global,
  childNodes: [], children: [], firstChild: null, lastChild: null, parentNode: null, ownerDocument: null, isConnected: true,
  appendChild: x => x, removeChild: x => x, insertBefore: x => x, replaceChild: x => x, contains: () => true, hasChildNodes: () => true,
  cloneNode: () => global.document, getRootNode: () => global.document, adoptNode: x => x, importNode: x => x, normalize() {},
  createRange: () => ({ setStart() {}, setEnd() {}, selectNode() {}, getBoundingClientRect: () => ({ top: 0, left: 0, width: 0, height: 0 }), getClientRects: () => [] }),
  createDocumentFragment: () => el(), createComment: () => el(), createAttribute: () => ({}),
  implementation: { hasFeature: () => true, createHTMLDocument: () => global.document },
  fonts: { ready: Promise.resolve(), status: 'loaded', size: 0, check: () => true, load: () => Promise.resolve([]), addEventListener() {}, forEach() {}, values: () => [][Symbol.iterator]() },
  forms: [], images: [], links: [], embeds: [], plugins: [], anchors: [], styleSheets: [], activeElement: null, fullscreenElement: null, pointerLockElement: null,
  lastModified: '', timeline: { currentTime: 0 }, wasDiscarded: false, prerendering: false,
}), { get(t, p) { if (p === 'bmak') return global.bmak; const k = String(p); global.__ACC['doc.' + k] = (global.__ACC['doc.' + k] || 0) + 1; return p in t ? t[p] : undefined }, set(t, p, v) { t[p] = v; return true } });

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
// The colors Chrome resolves (3fbb, 10-29: a test styles a div `color:AccentColor; outline:3px solid
// -webkit-focus-ring-color` and sends color^outlineColor; Chrome 156 answers "rgb(0, 117, 255)^rgb(16, 16, 16)").
global.getComputedStyle = (e) => {
  const css = String((e && e.style && e.style.cssText) || '');
  const color = /color:\s*AccentColor\b/i.test(css) ? 'rgb(0, 117, 255)' : 'rgb(0, 0, 0)';
  const outlineColor = /-webkit-focus-ring-color/.test(css) ? 'rgb(16, 16, 16)' : color;
  const cs = { color, outlineColor };
  cs.getPropertyValue = (p) => ({ color, 'outline-color': outlineColor }[p] || '');
  return cs;
};

const POSTS = [];
function capBody(b, meta) { try { const s = typeof b === 'string' ? b : (b && b.toString ? b.toString() : ''); POSTS.push(Object.assign({ len: s.length, body: s }, meta || {})); } catch (e) {} }
function XHR() { this._u = ''; this._m = ''; this._h = {}; this.open = (m, u) => { this._m = m; this._u = String(u) }; this.setRequestHeader = (k, v) => { this._h[k] = v }; this.addEventListener = reg; this.overrideMimeType = () => {}; this.abort = () => {}; this.send = (b) => { capBody(b, { via: 'xhr', method: this._m, url: this._u, headers: this._h }); this.responseText = ''; this.response = ''; this.status = 200; this.readyState = 4; try { this.onreadystatechange && this.onreadystatechange(); } catch (e) {} try { this.onload && this.onload(); } catch (e) {} }; this.getAllResponseHeaders = () => ''; this.getResponseHeader = () => null; this.status = 200; this.readyState = 0 }
global.XMLHttpRequest = XHR;
global.fetch = (u, o) => { capBody(o && o.body, { via: 'fetch', method: (o && o.method) || 'GET', url: String(u), headers: (o && o.headers) || {} }); return Promise.resolve({ ok: true, status: 200, headers: { get: () => null, has: () => false }, text: () => Promise.resolve(''), json: () => Promise.resolve({}), arrayBuffer: () => Promise.resolve(new ArrayBuffer(0)), clone() { return this } }); };
global.__BT = [];
global.btoa = s => { try { tap('btoa', String(s)); if (global.__BT.length < 200) global.__BT.push({ in: _Buffer.from(String(s), 'binary').toString('hex').slice(0, 96), len: String(s).length, out: _Buffer.from(String(s), 'binary').toString('base64').slice(0, 44) }); } catch (e) {} return _Buffer.from(String(s), 'binary').toString('base64'); };
global.__PROGS = [];
global.atob = s => { try { if (typeof s === 'string' && s.length >= 48 && global.__PROGS.length < 400) global.__PROGS.push(s); } catch (e) {} return _Buffer.from(String(s), 'base64').toString('binary'); };
global.crypto = { getRandomValues: a => { for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a }, randomUUID: () => '00000000-0000-4000-8000-000000000000', subtle: { digest: () => Promise.resolve(new ArrayBuffer(32)) } };
global.Worker = function () { this.postMessage = () => {}; this.addEventListener = reg; this.removeEventListener = () => {}; this.terminate = () => {}; this.onmessage = null; this.port = { postMessage() {}, addEventListener() {}, removeEventListener() {}, start() {}, close() {} } }; global.SharedWorker = global.Worker;
global.MutationObserver = function () { this.observe = () => {}; this.disconnect = () => {}; this.takeRecords = () => [] }; global.IntersectionObserver = global.MutationObserver; global.ResizeObserver = global.MutationObserver; global.PerformanceObserver = global.MutationObserver;
global.URL = URL; global.URLSearchParams = URLSearchParams; global.Blob = function (parts) { return { size: 0, type: '', slice() { return {} }, text: () => Promise.resolve('') } }; global.File = global.Blob; global.FileReader = function () { this.readAsText = () => {}; this.addEventListener = reg };
global.Image = function () { const e = el(); setTimeout(() => { e.onload && e.onload(); }, 0); return e }; global.Event = function (t) { this.type = t }; global.CustomEvent = function (t) { this.type = t }; global.MouseEvent = global.CustomEvent; global.KeyboardEvent = global.CustomEvent; global.TouchEvent = global.CustomEvent; global.PointerEvent = global.CustomEvent;
global.WebGLRenderingContext = function () {}; global.WebGL2RenderingContext = function () {}; global.OffscreenCanvas = function () { return el() }; global.TextEncoder = require('util').TextEncoder; global.TextDecoder = require('util').TextDecoder;
global.CSS = { supports: () => false }; global.DOMParser = function () { this.parseFromString = () => el() };

// trap bmak assignment on window/self/global
global.__bmakSet = 0; global.__bmakInfo = []; // bmak capture now handled by the universal Object.prototype resolver below


// ---- DOM/BOM constructors the script probes with instanceof / typeof. The mock objects are Proxies over plain
// objects, so make instanceof succeed rather than rebuilding the prototype chain. (oracle only)
for (const n of ["Document","HTMLDocument","XMLDocument","Element","HTMLElement","Node","Window","EventTarget","HTMLScriptElement","HTMLCanvasElement","HTMLIFrameElement","HTMLInputElement","HTMLFormElement","HTMLBodyElement","HTMLHtmlElement","HTMLDivElement","HTMLAnchorElement","HTMLImageElement","Text","Comment","DocumentFragment","ShadowRoot","NodeList","HTMLCollection","DOMTokenList","CSSStyleDeclaration","Storage","Navigator","Screen","Location","History","Performance","XMLHttpRequestEventTarget","XMLHttpRequestUpload"]) {
  if (typeof global[n] === "undefined") { const C = function () {}; Object.defineProperty(C, "name", { value: n }); Object.defineProperty(C, Symbol.hasInstance, { value: () => true }); global[n] = C; }
}
global.window = global; global.self = global; global.frames = global;
global.localStorage = global.sessionStorage = { getItem: () => null, setItem() {}, removeItem() {}, clear() {}, key: () => null, length: 0 };
global.indexedDB = {}; global.caches = {}; global.name = "";

// ---- run the SBSD script, then let its promises, timers and load events fire ----
// The script is promise-based: microtasks only run when synchronous code yields, so the driver is async and hands
// the event loop back between timer drains. (The first version of this driver was synchronous and never got the
// script past building its second-post payload.)
const errors = [];
const tick = () => new Promise(res => setImmediate(res));
async function settle(rounds) { for (let i = 0; i < rounds; i++) { await tick(); global.drainTimers(30); } }
process.on('unhandledRejection', (e) => { errors.push('unhandledRejection: ' + String(e && e.stack ? e.stack.split('\n').slice(0, 6).join(' | ') : e)); });
(async () => {
  global.__SRC = SRC;
  try { (0, eval)(global.__SRC); } catch (e) { errors.push('eval: ' + ((e && e.stack) ? e.stack.split('\n').slice(0, 3).join(' | ') : String(e))); }
  await settle(6);
  for (const t of ['readystatechange', 'DOMContentLoaded', 'load', 'pageshow']) fire(t);
  await settle(6);
  for (let i = 0; i < 60; i++) {
    const x = 200 + i * 6, y = 150 + i * 4;
    fire('mousemove', { type: 'mousemove', clientX: x, clientY: y, pageX: x, pageY: y, screenX: x, screenY: y, timeStamp: performance.now(), isTrusted: true });
    if (i % 20 === 0) await settle(1);
  }
  await settle(10);
  {
    const st = global.__CFI_STORE();
    if (st && CFI.chain1Key) {
      if (HASH_VALS) CFI.changedAfterHash = Object.keys(HASH_VALS).filter(k => (st[k] == null ? st[k] : String(st[k])) !== HASH_VALS[k]).map(k => k + ': ' + String(HASH_VALS[k]).slice(0, 40) + ' -> ' + String(st[k]).slice(0, 40));
      CFI.chain2KeyFound = Object.keys(st).find(k => HASH_KEYS && !HASH_KEYS.has(k) && String(st[k]) === CFI.chain2) || null;
      if (CFI.chain2Key && CFI.chain2KeyFound && CFI.chain2Key !== CFI.chain2KeyFound) CFI.warnings.push('SBSD_CHAIN2_KEY=' + CFI.chain2Key + ' but chain 2 landed in ' + CFI.chain2KeyFound);
      if (!CFI.chain2Key) CFI.chain2Key = CFI.chain2KeyFound;
    }
  }
  _P.stdout.write('SBSD=' + JSON.stringify({ posts: POSTS, taps: global.__TAP, errors: errors.concat(global.__CBERR || []), acc: global.__ACC, cfi: CFI, cookieWrites: global.__COOKIE_WRITES, progs: global.__PROGS }) + '\n');
})();
