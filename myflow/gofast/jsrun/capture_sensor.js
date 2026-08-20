#!/usr/bin/env node
// capture_sensor.js <script-file> [userAgent]  -> prints every sensor_data body the script tries to POST.
// Same mocked-browser env as extract_section0.js, but instead of reading section0 it captures XHR/fetch
// POST bodies that look like a v3 sensor ("3;0;1;0;..."). Inject bm_sz via GOFAST_BMSZ to control the seed
// (the script reads it from document.cookie). Used OFFLINE to learn the transpose: run twice with two seeds
// on the SAME mocks -> two wire orders of identical values -> align by value -> solve the permutation.
const fs = require('fs'), cp = require('child_process'), os = require('os'), path = require('path');
const SCRIPT_FILE = process.argv[2];
const INSTR = process.env.AK_INSTRUMENT || path.join(__dirname, 'instrument.js');
const BMSZ = process.env.GOFAST_BMSZ || '';
const tmpIn = path.join(os.tmpdir(), 'akc_' + process.pid + '_in.js'), tmpOut = path.join(os.tmpdir(), 'akc_' + process.pid + '_out.js');
fs.writeFileSync(tmpIn, fs.readFileSync(SCRIPT_FILE));
cp.execFileSync('node', [INSTR, tmpIn, tmpOut], { env: { ...process.env, WRAP_ARGS: '1', CAP_NUM: '1', CAP_MAX: '2000000' }, stdio: ['ignore', 'ignore', 'ignore'] });
const SRC = fs.readFileSync(tmpOut, 'utf8');
const SCRIPT_URL = "https://accounts.zalando.com/ksOvSo/CK/Ax/BIvx/3aO7kdNYQHqUk/J1b3fVYXcYDiXcJiOf/VT0bAQ/Hz0NAkk/gXlIB";

const POSTS = [];
const capBody = (b) => { try { const s = typeof b === 'string' ? b : (b && b.toString ? b.toString() : ''); if (s && /(^|=)3;\d;\d;\d;/.test(s) || (s && s.length > 400 && /;\d+;/.test(s))) POSTS.push(s); } catch (e) {} };

global.self = global; global.window = global; global.top = global; global.parent = global; global.globalThis = global;
const H = {}; const reg = (t, f) => { if (typeof f === 'function') (H[t] = H[t] || []).push(f); };
const el = () => new Proxy({ style: {}, dataset: {}, setAttribute() {}, getAttribute() { return null }, removeAttribute() {}, appendChild(x) { return x }, insertBefore(x) { return x }, removeChild() {}, addEventListener: reg, removeEventListener() {}, getContext() { return null }, toDataURL() { return "data:image/png;base64,iVBOR" }, getBoundingClientRect() { return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 } }, cloneNode() { return el() }, querySelector() { return null }, querySelectorAll() { return [] }, contains() { return false }, getElementsByTagName() { return [] }, children: [], childNodes: [], src: SCRIPT_URL, nodeName: "SCRIPT" }, { get(t, p) { return p in t ? t[p] : undefined } });
global.navigator = new Proxy({ userAgent: process.argv[3] || "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Safari/537.36", platform: "Win32", languages: ["pl-PL", "pl", "en-US", "en"], language: "pl-PL", hardwareConcurrency: 16, deviceMemory: 8, plugins: { length: 0, refresh() {}, item() { return null } }, mimeTypes: { length: 0 }, webdriver: false, vendor: "Google Inc.", vendorSub: "", appVersion: "5.0 (Windows NT 10.0; Win64; x64)", appName: "Netscape", product: "Gecko", productSub: "20030107", maxTouchPoints: 0, doNotTrack: null, cookieEnabled: true, onLine: true, userAgentData: { brands: [{ brand: "Chromium", version: "148" }], mobile: false, platform: "Windows", getHighEntropyValues: () => Promise.resolve({ architecture: "x86", bitness: "64", platformVersion: "15.0.0", uaFullVersion: "148.0.0.0" }) }, connection: { effectiveType: "4g", rtt: 50, downlink: 10, type: "wifi", addEventListener() {} }, permissions: { query: () => Promise.resolve({ state: "granted" }) } }, { get(t, p) { return p in t ? t[p] : undefined } });
global.location = Object.assign(new URL("https://accounts.zalando.com/authenticate"), { reload() {}, replace() {}, assign() {} });
const currentScript = el(); currentScript.src = SCRIPT_URL;
const COOKIE = BMSZ ? ("bm_sz=" + BMSZ) : "";
global.document = new Proxy({ cookie: COOKIE, currentScript, scripts: [currentScript], createElement: () => el(), createElementNS: () => el(), getElementById: () => null, getElementsByTagName: t => t === 'script' ? [currentScript] : [], getElementsByClassName: () => [], querySelector: () => null, querySelectorAll: () => [], addEventListener: reg, removeEventListener() {}, documentElement: el(), head: el(), body: el(), location: global.location, referrer: "", title: "", visibilityState: "visible", hidden: false, readyState: "complete", hasFocus: () => true, createEvent: () => ({ initEvent() {} }), dispatchEvent() { return true } }, { get(t, p) { return p in t ? t[p] : undefined } });
global.screen = { width: 2560, height: 1440, availWidth: 2560, availHeight: 1392, colorDepth: 24, pixelDepth: 24, orientation: { type: "landscape-primary", angle: 0 } };
global.history = { length: 1, pushState() {}, replaceState() {} }; global.devicePixelRatio = 1;
global.performance = { now: () => Date.now() % 1e7, timeOrigin: Date.now(), timing: { navigationStart: Date.now() }, navigation: { type: 0 }, getEntriesByType: () => [], getEntries: () => [], mark() {}, measure() {}, memory: { usedJSHeapSize: 1e7, totalJSHeapSize: 2e7, jsHeapSizeLimit: 4e9 } };
global.addEventListener = reg; global.removeEventListener = () => {}; global.dispatchEvent = () => true;
global.setTimeout = (f) => { try { typeof f === 'function' && f() } catch (e) {} return 0 }; global.setInterval = () => 0; global.clearTimeout = () => {}; global.clearInterval = () => {}; global.queueMicrotask = f => { try { f() } catch (e) {} }; global.requestAnimationFrame = f => { try { f(1) } catch (e) {} return 0 }; global.cancelAnimationFrame = () => {}; global.requestIdleCallback = f => { try { f({ timeRemaining: () => 5 }) } catch (e) {} return 0 };
function XHR() { this._u = ""; this.open = (m, u) => { this._u = u }; this.setRequestHeader = () => {}; this.addEventListener = reg; this.send = (b) => { capBody(b); if (/script|aErvS|\.js/.test(this._u)) { this.responseText = fs.readFileSync(SCRIPT_FILE, 'utf8'); this.response = this.responseText } else { this.responseText = ""; this.response = "" } this.status = 200; this.readyState = 4; if (this.onreadystatechange) try { this.onreadystatechange() } catch (e) {} if (this.onload) try { this.onload() } catch (e) {} }; this.getAllResponseHeaders = () => ""; this.getResponseHeader = () => null; this.status = 200; this.readyState = 0 }
global.XMLHttpRequest = XHR;
global.fetch = (u, o) => { if (o && o.body) capBody(o.body); const isS = /script|aErvS|\.js/.test('' + u); return Promise.resolve({ ok: true, status: 200, headers: { get: () => null }, text: () => Promise.resolve(isS ? fs.readFileSync(SCRIPT_FILE, 'utf8') : ""), json: () => Promise.resolve({}), arrayBuffer: () => Promise.resolve(new ArrayBuffer(0)) }) };
global.navigator.sendBeacon = (u, b) => { capBody(b); return true };
global.btoa = s => Buffer.from(s, 'binary').toString('base64'); global.atob = s => Buffer.from(s, 'base64').toString('binary');
global.crypto = { getRandomValues: a => { for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a }, randomUUID: () => "0-0-0-0-0", subtle: { digest: () => Promise.resolve(new ArrayBuffer(32)) } };
global.Worker = function () { this.postMessage = () => {}; this.addEventListener = reg; this.terminate = () => {}; this.port = { postMessage() {}, addEventListener() {}, start() {} } }; global.SharedWorker = global.Worker;
global.MutationObserver = function () { this.observe = () => {}; this.disconnect = () => {}; this.takeRecords = () => [] }; global.IntersectionObserver = global.MutationObserver; global.ResizeObserver = global.MutationObserver;
global.URL = URL; global.URLSearchParams = URLSearchParams; global.Blob = function () { return { size: 0 } }; global.Image = function () { return el() }; global.Event = function () {}; global.CustomEvent = function () {};
global.WebGLRenderingContext = function () {}; global.WebGL2RenderingContext = function () {}; global.OffscreenCanvas = function () { return el() }; global.TextEncoder = require('util').TextEncoder; global.TextDecoder = require('util').TextDecoder;
try { (0, eval)(SRC); } catch (e) {}
const fire = (t, ev) => { (H[t] || []).forEach(f => { try { f(ev) } catch (e) {} }) };
const mev = (x, y) => ({ type: 'mousemove', clientX: x, clientY: y, pageX: x, pageY: y, screenX: x, screenY: y, movementX: 1, movementY: 1, timeStamp: Date.now(), isTrusted: true, target: global.document.body, buttons: 0, preventDefault() {}, stopPropagation() {} });
for (let i = 0; i < 60; i++) { fire('mousemove', mev(200 + i * 7, 150 + i * 5)); fire('pointermove', mev(200 + i * 7, 150 + i * 5)); }
fire('mousedown', mev(300, 300)); fire('mouseup', mev(300, 300)); fire('click', mev(300, 300));
fire('keydown', { type: 'keydown', keyCode: 65, key: 'a', isTrusted: true, timeStamp: Date.now(), preventDefault() {}, stopPropagation() {} });
// give the script's deferred POST paths a chance
for (let i = 0; i < 5; i++) { fire('visibilitychange', {}); fire('blur', {}); fire('focus', {}); }
try { fs.unlinkSync(tmpIn); fs.unlinkSync(tmpOut); } catch (e) {}
if (POSTS.length === 0) { process.stderr.write('no sensor POST captured (__HOOKED=' + (global.__HOOKED || 0) + ')\n'); process.exit(2); }
const uniq = [...new Set(POSTS)];
process.stderr.write('captured ' + POSTS.length + ' body(ies), ' + uniq.length + ' unique\n');
for (const s of uniq) process.stdout.write(s + '\n');
