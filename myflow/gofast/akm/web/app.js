'use strict';
// akm admin frontend: plain JS on kubap.css, no build step. Every value from the server is escaped before it
// reaches the DOM (page URLs, error text and key names come from callers).

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];

// ---------- icons (lucide, 24px grid) ----------

const ICONS = {
  download: '<path d="M12 15V3"/><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/>',
  shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>',
  dashboard: '<rect width="7" height="9" x="3" y="3" rx="1"/><rect width="7" height="5" x="14" y="3" rx="1"/><rect width="7" height="9" x="14" y="12" rx="1"/><rect width="7" height="5" x="3" y="16" rx="1"/>',
  list: '<path d="M3 12h.01"/><path d="M3 18h.01"/><path d="M3 6h.01"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M8 6h13"/>',
  key: '<path d="M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z"/><circle cx="16.5" cy="7.5" r=".5" fill="currentColor"/>',
  layers: '<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/><path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/><path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>',
  terminal: '<polyline points="4 17 10 11 4 5"/><line x1="12" x2="20" y1="19" y2="19"/>',
  server: '<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><line x1="6" x2="6.01" y1="6" y2="6"/><line x1="6" x2="6.01" y1="18" y2="18"/>',
  search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
  plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><polyline points="16 17 21 12 16 7"/><line x1="21" x2="9" y1="12" y2="12"/>',
  ok: '<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>',
  err: '<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/>',
  alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
  loader: '<path d="M21 12a9 9 0 1 1-6.219-8.56"/>',
  x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
  copy: '<rect width="14" height="14" x="8" y="8" rx="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>',
  trash: '<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>',
  play: '<polygon points="6 3 20 12 6 21 6 3"/>',
};

function icon(name, cls = 'i', stroke = 2) {
  return `<svg class="${cls}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${stroke}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICONS[name] || ''}</svg>`;
}
function hydrateIcons(root = document) {
  $$('svg[data-icon]', root).forEach(el => {
    el.outerHTML = icon(el.dataset.icon, el.getAttribute('class') || 'i', el.dataset.stroke || 2);
  });
}

// ---------- helpers ----------

const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const num = n => Number(n || 0).toLocaleString();
const pct = (a, b) => (b > 0 ? Math.round((1000 * a) / b) / 10 + '%' : '–');
const short = (s, n = 14) => { s = String(s || ''); return s.length > n ? s.slice(0, n) + '…' : s; };
const qs = o => Object.entries(o).filter(([, v]) => v !== '' && v != null).map(([k, v]) => encodeURIComponent(k) + '=' + encodeURIComponent(v)).join('&');

function ago(t) {
  if (!t) return '–';
  const s = Math.round((Date.now() - new Date(t)) / 1000);
  if (s < 45) return 'just now';
  if (s < 3600) return Math.round(s / 60) + ' min ago';
  if (s < 86400) return Math.round(s / 3600) + ' h ago';
  return new Date(t).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
}
function stamp(t) {
  if (!t) return '–';
  return new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
}
function clock(t) {
  return new Date(t).toLocaleTimeString(undefined, { hour12: false });
}
function dur(sec) {
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return (d ? d + 'd ' : '') + (h || d ? h + 'h ' : '') + m + 'm';
}

async function api(path, opts = {}) {
  const r = await fetch('/admin/api/' + path, {
    method: opts.method || 'GET',
    headers: opts.body ? { 'Content-Type': 'application/json' } : {},
    body: opts.body ? JSON.stringify(opts.body) : undefined,
    credentials: 'same-origin',
  });
  if (r.status === 401 && path !== 'login') { showLogin(); throw new Error('Signed out'); }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || 'Request failed (HTTP ' + r.status + ')');
  return data;
}

function toast(msg, kind = 'success', ms = 3200) {
  const el = document.createElement('div');
  el.className = 'toast ' + kind;
  el.setAttribute('role', kind === 'error' ? 'alert' : 'status');
  el.innerHTML = icon(kind === 'error' ? 'err' : 'ok') + `<div>${esc(msg)}</div>`;
  $('#toaster').appendChild(el);
  setTimeout(() => { el.classList.add('leaving'); setTimeout(() => el.remove(), 300); }, ms);
}

async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast('Copied'); }
  catch { toast('Copy failed. Select it and copy by hand.', 'error'); }
}

// ---------- outcomes ----------

const OUTCOME = {
  cleared: ['success', 'Cleared'], passed: ['success', 'Passed'],
  not_cleared: ['warning', 'Not cleared'], failed: ['danger', 'Failed'],
  error: ['danger', 'Refused'], unknown: ['', 'Unknown'], pending: ['', 'Pending'],
};
function outcomeBadge(o) {
  const [cls, label] = OUTCOME[o] || ['', o || '–'];
  return `<span class="badge ${cls}">${esc(label)}</span>`;
}
function resultCell(a) {
  return outcomeBadge(a.outcome) + (a.httpStatus !== 200 ? ` <span class="badge danger">${esc(a.httpStatus)}</span>` : '');
}

// ---------- dialogs & drawer ----------

const OVERLAYS = ['#drawer', '#keyDialog', '#confirmDialog'];
let lastFocus = null;
function openLayer(id) {
  lastFocus = document.activeElement;
  const d = $(id);
  d.hidden = false;
  d.hidden = false;
  const first = $$('input, .btn-destructive, .btn:not([data-close])', d).find(x => x.offsetParent);
  (first || $('.dialog, .drawer', d)).focus?.();
}
function closeLayer(id) {
  $(id).hidden = true;
  if (lastFocus && document.contains(lastFocus)) lastFocus.focus();
}
const openLayerId = () => OVERLAYS.find(id => !$(id).hidden);
document.addEventListener('click', e => {
  const c = e.target.closest('[data-close]');
  if (c) closeLayer('#' + c.closest(OVERLAYS.join(',')).id);
});
document.addEventListener('keydown', e => {
  const open = openLayerId();
  if (!open) return;
  if (e.key === 'Escape') { closeLayer(open); return; }
  if (e.key !== 'Tab') return; // keep Tab inside the open layer
  const f = $$('button, input, select, a[href]', $(open)).filter(x => !x.disabled && x.offsetParent);
  if (!f.length) return;
  const [first, last] = [f[0], f[f.length - 1]];
  if (e.shiftKey && document.activeElement === first) { last.focus(); e.preventDefault(); }
  else if (!e.shiftKey && document.activeElement === last) { first.focus(); e.preventDefault(); }
});

// confirmAction resolves true (or the entered number with `input`) when confirmed, false when dismissed.
function confirmAction({ title, desc, ok, danger = false, input = null }) {
  return new Promise(resolve => {
    $('#confirmTitle').textContent = title;
    $('#confirmDesc').textContent = desc;
    $('#confirmOk').textContent = ok;
    $('#confirmOk').className = 'btn' + (danger ? ' btn-destructive' : '');
    $('#confirmInput').hidden = input == null;
    if (input != null) $('#confirmValue').value = input;
    const done = v => { $('#confirmOk').onclick = null; obs.disconnect(); resolve(v); };
    $('#confirmOk').onclick = () => {
      const v = input != null ? Number($('#confirmValue').value) : true;
      closeLayer('#confirmDialog');
      done(v);
    };
    const obs = new MutationObserver(() => { if ($('#confirmDialog').hidden) done(false); });
    obs.observe($('#confirmDialog'), { attributes: true, attributeFilter: ['hidden'] });
    openLayer('#confirmDialog');
    if (input != null) $('#confirmValue').focus();
  });
}

// ---------- sign in ----------

function showLogin() {
  stopStream();
  $('#app').hidden = true;
  $('#login').hidden = false;
  $('#loginToken').focus();
}

$('#loginForm').addEventListener('submit', async e => {
  e.preventDefault();
  $('#loginErr').hidden = true;
  $('#loginBtn').disabled = true;
  try {
    await api('login', { method: 'POST', body: { token: $('#loginToken').value } });
    $('#loginToken').value = '';
    start();
  } catch (err) {
    $('#loginErr').textContent = err.message;
    $('#loginErr').hidden = false;
  } finally {
    $('#loginBtn').disabled = false;
  }
});

$('#logoutBtn').addEventListener('click', async () => {
  await api('logout', { method: 'POST' }).catch(() => {});
  showLogin();
});

// ---------- live stream ----------

const state = {
  tab: '', params: {}, stream: null, refresh: 0, overviewTimer: 0, hours: 24, attempts: [], logs: [], logLevel: '', logQuery: '',
  runStatus: '', runQuery: '', drawerRun: '', // drawerRun: the run the side panel shows, refreshed live
};
const LIVE_ROWS = 300; // live views keep this many rows; "Load older" pages further back

function startStream() {
  stopStream();
  const es = new EventSource('/admin/api/events');
  state.stream = es;
  es.onopen = () => setLive(true);
  es.onerror = () => setLive(false); // EventSource reconnects by itself
  es.onmessage = m => { try { onEvent(JSON.parse(m.data)); } catch {} };
}
function stopStream() {
  if (state.stream) state.stream.close();
  state.stream = null;
  setLive(false);
}
function setLive(on) {
  $('#live').classList.toggle('on', on);
  $('#live').title = on ? 'Live updates on' : 'Live updates reconnecting';
}

function prependLive(box, html) {
  if (!box) return;
  box.insertAdjacentHTML('afterbegin', html);
  while (box.children.length > LIVE_ROWS) box.lastElementChild.remove();
}
function later(fn, ms) {
  clearTimeout(state.refresh);
  state.refresh = setTimeout(fn, ms);
}

function onEvent(ev) {
  const t = state.tab;
  if (ev.type === 'attempt' && t === 'attempts' && matchesFilters(ev.data)) {
    state.attempts.unshift(ev.data);
    state.attempts.length = Math.min(state.attempts.length, LIVE_ROWS);
    $('#attemptEmpty').hidden = true;
    prependLive($('#attemptRows'), attemptRow(ev.data, true));
  } else if (ev.type === 'outcome' && t === 'attempts') {
    later(() => loadAttempts(true), 1500);
  } else if ((ev.type === 'attempt' || ev.type === 'outcome') && t === 'overview') {
    later(() => loadOverview(true), 4000);
  } else if (ev.type === 'log' && t === 'logs' && matchesLog(ev.data)) {
    prependLive($('#logRows'), logRow(ev.data));
  }
  if (ev.type === 'run') {
    if (t === 'runs') later(() => loadRuns(), 1500);
    if (state.drawerRun && ev.data && ev.data.id === state.drawerRun && !$('#drawer').hidden) openRun(state.drawerRun);
  }
}

// ---------- routing ----------

const TABS = { overview: 'Overview', runs: 'Runs', attempts: 'Attempts', keys: 'Keys', builds: 'Builds', logs: 'Logs', system: 'System' };
const LOADERS = {
  overview: () => loadOverview(),
  runs: () => { // #runs?q=… (a "Where runs fail" bar) presets the search
    if (state.params.q != null) { state.runQuery = state.params.q; $('#runQuery').value = state.params.q; }
    loadRuns();
  },
  attempts: () => loadAttempts(), keys: () => loadKeys(),
  builds: () => loadBuilds(), logs: () => loadLogs(), system: () => loadSystem(),
};

function route() {
  const [name, query] = location.hash.slice(1).split('?');
  const tab = TABS[name] ? name : 'overview';
  state.tab = tab;
  state.params = Object.fromEntries(new URLSearchParams(query || ''));
  clearInterval(state.overviewTimer);
  $$('.tab').forEach(a => (a.dataset.tab === tab ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current')));
  $$('[data-view]').forEach(v => { v.hidden = v.dataset.view !== tab; });
  document.title = TABS[tab] + ' · akm';
  LOADERS[tab]();
}
window.addEventListener('hashchange', route);

function linkRows(root) {
  $$('tr[data-href]', root).forEach(tr => tr.addEventListener('click', () => { location.hash = tr.dataset.href; }));
}

// ---------- overview ----------

$$('#ovWindow button').forEach(b => b.addEventListener('click', () => {
  state.hours = Number(b.dataset.hours);
  $$('#ovWindow button').forEach(x => x.setAttribute('aria-pressed', String(x === b)));
  loadOverview();
}));

async function loadOverview(quiet) {
  let d;
  try { d = await api('overview?' + qs({ hours: state.hours })); }
  catch (err) { if (!quiet) $('#ovMeta').textContent = err.message; return; }
  if (state.tab !== 'overview') return;
  const k = d.kpi;
  const sensorDecided = k.sensorSessions - k.sensorUndecided;
  const chDecided = k.challengePassed + k.challengeFailed;
  const label = { 1: 'last hour', 24: 'last 24 hours', 168: 'last 7 days', 720: 'last 30 days' }[state.hours];
  $('#ovMeta').textContent = `${num(k.requests)} calls in the ${label} · updates live`;
  const kpi = (label, value, sub) => `<div class="kpi"><div class="kpi-label">${esc(label)}</div><div class="kpi-value">${value}</div><div class="kpi-sub">${sub}</div></div>`;
  const runsDecided = k.runsPassed + k.runsFailed;
  $('#kpis').innerHTML =
    kpi('Runs passed', pct(k.runsPassed, runsDecided), `${num(k.runsPassed)} of ${num(runsDecided)} finished · ${num(k.runsTotal - runsDecided)} running`) +
    kpi('Sensor sessions cleared', pct(k.sensorCleared, sensorDecided), `${num(k.sensorCleared)} of ${num(sensorDecided)} decided · ${num(k.sensorUndecided)} open`) +
    kpi('SBSD challenges passed', pct(k.challengePassed, chDecided), `${num(k.challengePassed)} of ${num(chDecided)} decided`) +
    kpi('Requests', num(k.requests), `${num(k.errors)} refused · ${num(k.sbsdCalls)} SBSD posts`) +
    kpi('Answer time', Math.round(k.p50Ms) + ' ms', `p95 ${Math.round(k.p95Ms)} ms`);
  // the hourly `gofast flow --canary` (Plan v6 N3): each step's rate in its last round, and over 24 h; a step under
  // its bar is shown red, and so is a check that has not run for over 2 h
  const c = d.canary || {};
  $('#canaryCard').hidden = !c.last;
  if (c.last) {
    const stale = Date.now() - new Date(c.last).getTime() > 2 * 3600e3;
    $('#canaryMeta').innerHTML = `last round ${esc(ago(c.last))}` + (stale ? ' · <span class="danger-text">not run for over 2 h</span>' : '');
    const bar = { sensor: 0.8, lookup: 0.8, challenge: 0.5 };
    const name = { sensor: 'Sensor cleared', lookup: 'Username-lookup 200', challenge: 'Hard challenge accepted' };
    $('#canarySteps').innerHTML = (c.steps || []).map(s => {
      const low = s.lastAll > 0 && s.lastOk / s.lastAll < (bar[s.step] || 0.8);
      return kpi(name[s.step] || s.step, `<span class="${low ? 'danger-text' : ''}">${pct(s.lastOk, s.lastAll)}</span>`,
        `last round ${num(s.lastOk)} of ${num(s.lastAll)} · 24 h ${pct(s.dayOk, s.dayAll)}`);
    }).join('');
  }
  state.ov = d;
  renderCharts();
  $('#buildRows').innerHTML = d.builds.map(b => `<tr class="clickable" data-href="#attempts?${esc(qs({ endpoint: b.endpoint, q: b.build }))}">
      <td class="cell-main"><span class="badge ${b.endpoint === 'sbsd' ? 'info' : 'primary'}">${esc(b.endpoint)}</span></td>
      <td class="t-build" title="${esc(b.build)}">${esc(short(b.build, 22)) || '–'}</td><td>${esc(b.host)}</td>
      <td class="num">${num(b.requests)}</td><td class="num">${num(b.errors)}</td><td class="num">${num(b.good)}</td><td class="num">${num(b.bad)}</td>
      <td class="num">${pct(b.good, b.good + b.bad)}</td><td class="t-time">${esc(ago(b.last))}</td></tr>`).join('') ||
    '<tr><td colspan="9" class="muted">No calls in this window.</td></tr>';
  linkRows($('#buildRows'));
  clearInterval(state.overviewTimer); // one timer only
  state.overviewTimer = setInterval(() => loadOverview(true), 60000);
}

// ---------- charts ----------
// Built to the dataviz method: one colour per entity across the dashboard (sensor, SBSD, runs; see akm.css),
// thin marks on a hairline grid, one tooltip per time bucket listing every series, a table view for each chart,
// and every chart scoped by the window switch above them.

const CHART_H = 220;
const PAD = { l: 44, r: 12, t: 8, b: 26 };
const chartModes = {}; // chart name -> 'chart' | 'table'
const tipFor = {};     // chart name -> i -> { title, rows }

const compact = n => {
  const a = Math.abs(n);
  if (a >= 1e6) return (n / 1e6).toFixed(a < 1e7 ? 1 : 0).replace(/\.0$/, '') + 'M';
  if (a >= 1e3) return (n / 1e3).toFixed(a < 1e4 ? 1 : 0).replace(/\.0$/, '') + 'K';
  return String(Math.round(n));
};
function niceMax(v) {
  if (!(v > 0)) return 1;
  const e = 10 ** Math.floor(Math.log10(v));
  return [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10].map(m => m * e).find(m => v <= m + 1e-9);
}
// linear and log y scales: frac maps a value to 0..1 of the plot height, ticks are [frac, label] grid lines
const linScale = (max, fmt) => ({ frac: v => v / max, ticks: [0, 0.5, 1].map(f => [f, fmt(max * f)]) });
function logScale(vals, fmt) { // one grid line per decade; values at or under the floor sit on it
  const pos = vals.filter(v => v > 0);
  let lo = 10 ** Math.floor(Math.log10(Math.max(1, Math.min(...pos)))), hi = 10 ** Math.ceil(Math.log10(Math.max(...pos)));
  if (!pos.length) { lo = 1; hi = 10; }
  if (hi <= lo) hi = lo * 10;
  const a = Math.log10(lo), span = Math.log10(hi) - a, ticks = [];
  for (let e = a; e <= a + span + 1e-9; e++) ticks.push([(e - a) / span, fmt(10 ** e)]);
  return { frac: v => (Math.log10(Math.max(lo, v)) - a) / span, ticks };
}
// bucketLabel names a bucket on the axis (short) or in the tooltip and table (long).
function bucketLabel(at, sec, long) {
  const d = new Date(at);
  const day = d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  const hm = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
  if (sec >= 86400) return day;
  if (!long) return sec >= 21600 ? `${day} ${hm}` : hm;
  const end = new Date(d.getTime() + sec * 1000).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
  return `${day}, ${hm}–${end}`;
}
const rate = (a, b) => (b > 0 ? a / b : null);
// plotWidth is the drawable width of a chart body: its box minus its padding (the card body is padded).
function plotWidth(el) {
  const cs = getComputedStyle(el);
  return Math.max(240, el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
}

// timeTicks: the buckets to label, at most six and on round clock steps (00:00, 06:00, 12:00 — not 18:00, 23:00)
function timeTicks(pts, sec) {
  const steps = sec >= 86400 ? [1, 2, 7, 14] : sec >= 21600 ? [1, 2, 4, 8] : [1, 2, 3, 4, 6, 12, 24, 48];
  const step = steps.find(s => pts.length / s <= 6) || Math.ceil(pts.length / 6);
  const slot = at => { const t = new Date(at).getTime(); return Math.floor((t - new Date(t).getTimezoneOffset() * 60000) / (sec * 1000)); };
  return pts.map((_, i) => i).filter(i => slot(pts[i].at) % step === 0);
}

// axes: hairline grid at the scale's ticks with their labels, and the time labels under the plot
function axes(W, H, scale, pts, sec) {
  const ph = H - PAD.t - PAD.b, pw = W - PAD.l - PAD.r;
  let out = scale.ticks.map(([f, label]) => {
    const y = PAD.t + ph - ph * f;
    return `<line class="grid" x1="${PAD.l}" x2="${W - PAD.r}" y1="${y}" y2="${y}"/><text class="tick" x="${PAD.l - 8}" y="${y + 4}" text-anchor="end">${label}</text>`;
  }).join('');
  const band = pw / pts.length;
  timeTicks(pts, sec).forEach(i => {
    out += `<text class="tick" x="${PAD.l + band * (i + 0.5)}" y="${H - 6}" text-anchor="middle">${esc(bucketLabel(pts[i].at, sec))}</text>`;
  });
  return out;
}

// roundTop is a column segment with a 4px rounded data end and a square base.
function roundTop(x, y, w, h) {
  const r = Math.min(4, h, w / 2);
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}

// hitLayer: one focusable, full-height target per bucket (bigger than any mark), which drives the tooltip.
function hitLayer(W, H, n) {
  const band = (W - PAD.l - PAD.r) / n;
  return Array.from({ length: n }, (_, i) =>
    `<rect class="hit" data-i="${i}" tabindex="0" x="${PAD.l + band * i}" y="${PAD.t}" width="${band}" height="${H - PAD.t - PAD.b}"/>`).join('');
}

function legend(items) {
  return `<div class="legend">${items.map(([k, label, shape]) => `<span><i class="key-${shape} k-${k}"></i>${esc(label)}</span>`).join('')}</div>`;
}

// columnChart: stacked columns (<= 24px, 2px surface gap between segments), one stack per bucket.
function columnChart(el, pts, sec, series) {
  const W = plotWidth(el), H = CHART_H, n = pts.length;
  const ph = H - PAD.t - PAD.b, band = (W - PAD.l - PAD.r) / n, bw = Math.max(2, Math.min(24, band * 0.62));
  const max = niceMax(Math.max(0, ...pts.map(p => series.reduce((s, c) => s + c.val(p), 0))));
  const cols = pts.map((p, i) => {
    const x = PAD.l + band * i + (band - bw) / 2;
    let base = PAD.t + ph, marks = '';
    const vals = series.map(s => s.val(p));
    const top = vals.reduce((t, v, j) => (v > 0 ? j : t), -1);
    vals.forEach((v, j) => {
      if (v <= 0) return;
      const h = Math.max(1, (ph * v) / max) - (j < top ? 2 : 0); // the gap sits under the next segment
      const y = base - h;
      marks += j === top ? `<path class="seg-mark m-${series[j].key}" d="${roundTop(x, y, bw, h)}"/>`
        : `<rect class="seg-mark m-${series[j].key}" x="${x}" y="${y}" width="${bw}" height="${h}"/>`;
      base = y - 2;
    });
    return `<g class="col" data-col="${i}">${marks}</g>`;
  }).join('');
  el.innerHTML = `<svg height="${H}" role="img" aria-label="${esc(series.map(s => s.name).join(' and '))} per bucket">
    ${axes(W, H, linScale(max, compact), pts, sec)}${cols}${hitLayer(W, H, n)}</svg>` + legend(series.map(s => [s.key, s.name, 'box']));
}

// lineChart: 2px lines with ringed points; a bucket without data breaks the line instead of inventing a value.
function lineChart(el, pts, sec, series, scale) {
  const W = plotWidth(el), H = CHART_H, n = pts.length;
  const ph = H - PAD.t - PAD.b, band = (W - PAD.l - PAD.r) / n;
  const x = i => PAD.l + band * (i + 0.5), y = v => PAD.t + ph - ph * scale.frac(v);
  const lines = series.map(s => {
    let d = '', dots = '', open = false;
    const vals = pts.map(s.val);
    // how many buckets in a row have data, so a short stretch gets markers and doesn't read as a stray dash
    const run = vals.map(() => 0);
    vals.forEach((v, i) => { if (v != null) run[i] = (i && vals[i - 1] != null ? run[i - 1] : 0) + 1; });
    for (let i = n - 2; i >= 0; i--) if (run[i] && run[i + 1]) run[i] = run[i + 1];
    vals.forEach((v, i) => {
      if (v == null) { open = false; return; }
      d += `${open ? 'L' : 'M'}${x(i).toFixed(1)},${y(v).toFixed(1)}`;
      open = true;
      // markers only where they don't bury the line: wide buckets, or a stretch of three points or fewer
      if (band >= 28 || run[i] <= 3) dots += `<circle class="dot m-${s.key}" cx="${x(i).toFixed(1)}" cy="${y(v).toFixed(1)}" r="${band >= 28 ? 4 : 3.5}"/>`;
    });
    return `<path class="line l-${s.key}" d="${d}"/>${dots}`;
  }).join('');
  el.innerHTML = `<svg height="${H}" role="img" aria-label="${esc(series.map(s => s.name).join(', '))} over time">
    ${axes(W, H, scale, pts, sec)}<line class="cross" data-cross x1="0" x2="0" y1="${PAD.t}" y2="${PAD.t + ph}" visibility="hidden"/>
    ${lines}${hitLayer(W, H, n)}</svg>` + (series.length > 1 ? legend(series.map(s => [s.key, s.name, 'line'])) : '');
}

// hbarChart: failed runs per step, the step's name above its bar (full width, so long reasons stay readable) and
// the value at the bar's tip; a bar is a link to those runs.
function hbarChart(el, rows) {
  const W = plotWidth(el), rowH = 36, valueW = 48;
  const H = rows.length * rowH, max = Math.max(...rows.map(r => r.count)), bw = W - valueW;
  const fit = Math.max(12, Math.floor(W / 6.6)); // characters that fit the row (~6.6px each at 12px)
  el.innerHTML = `<svg height="${H}" role="img" aria-label="Failed runs by step">${rows.map((r, i) => {
    const y = i * rowH, w = Math.max(4, (bw * r.count) / max), t = y + 18, b = y + 28;
    return `<g class="hbar" data-step="${esc(r.step)}" tabindex="0" role="link" aria-label="${esc(r.step)}: ${r.count} failed runs">
      <rect class="hit" x="0" y="${y}" width="${W}" height="${rowH}"/>
      <text class="label" x="0" y="${y + 13}">${esc(short(r.step, fit))}<title>${esc(r.step)}</title></text>
      <path class="m-runs" d="M0,${t}H${w - 4}Q${w},${t} ${w},${t + 4}V${b - 4}Q${w},${b} ${w - 4},${b}H0Z"/>
      <text class="value" x="${w + 6}" y="${b - 1}">${num(r.count)}</text></g>`;
  }).join('')}</svg>`;
}

function chartTable(head, rows) {
  if (!rows.length) return '<p class="chart-empty">Nothing in this window.</p>';
  return `<div class="table-wrap"><table class="table"><thead><tr>${head.map((h, i) => `<th${i ? ' class="num"' : ''}>${esc(h)}</th>`).join('')}</tr></thead>
    <tbody>${rows.map(r => `<tr>${r.map((c, i) => `<td${i ? ' class="num"' : ' class="t-time"'}>${esc(c)}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`;
}
const ofText = (a, b) => (b > 0 ? `${pct(a, b)} (${num(a)}/${num(b)})` : '–');

// The four overview charts: each says how to draw itself, what its table holds and what its tooltip lists.
const CHARTS = {
  calls: {
    series: [
      { key: 'sensor', name: 'Sensor', val: p => p.sensor },
      { key: 'sbsd', name: 'SBSD', val: p => p.sbsd },
    ],
    empty: d => d.series.every(p => !p.sensor && !p.sbsd),
    draw(el, d) { columnChart(el, d.series, d.bucketSec, this.series); },
    table: d => chartTable(['Time', 'Sensor', 'SBSD', 'Refused'],
      d.series.filter(p => p.sensor || p.sbsd).reverse().map(p => [bucketLabel(p.at, d.bucketSec, true), num(p.sensor), num(p.sbsd), num(p.refused)])),
    tip: (p, d) => ({ title: bucketLabel(p.at, d.bucketSec, true), rows: [
      { key: 'sensor', val: num(p.sensor), name: 'sensor calls' },
      { key: 'sbsd', val: num(p.sbsd), name: 'SBSD calls' },
      { val: num(p.refused), name: 'refused' },
    ] }),
  },
  rates: {
    series: [
      { key: 'sensor', name: 'Sensor sessions cleared', val: p => rate(p.sensorCleared, p.sensorDecided), n: p => [p.sensorCleared, p.sensorDecided] },
      { key: 'sbsd', name: 'SBSD challenges passed', val: p => rate(p.challengePassed, p.challengeDecided), n: p => [p.challengePassed, p.challengeDecided] },
      { key: 'runs', name: 'Runs passed', val: p => rate(p.runsPassed, p.runsDecided), n: p => [p.runsPassed, p.runsDecided] },
    ],
    empty: d => d.series.every(p => !p.sensorDecided && !p.challengeDecided && !p.runsDecided),
    draw(el, d) { lineChart(el, d.series, d.bucketSec, this.series, linScale(1, v => Math.round(v * 100) + '%')); },
    table(d) {
      return chartTable(['Time', 'Sensor sessions', 'Challenges', 'Runs'],
        d.series.filter(p => p.sensorDecided || p.challengeDecided || p.runsDecided).reverse()
          .map(p => [bucketLabel(p.at, d.bucketSec, true), ...this.series.map(s => ofText(...s.n(p)))]));
    },
    tip(p, d) {
      return { title: bucketLabel(p.at, d.bucketSec, true), rows: this.series.map(s => {
        const [a, b] = s.n(p);
        return { key: s.key, val: b ? pct(a, b) : '–', name: s.name, n: b ? `${num(a)} of ${num(b)}` : 'none' };
      }) };
    },
  },
  fails: {
    empty: d => !d.failSteps.length,
    draw(el, d) { hbarChart(el, d.failSteps); },
    table(d) {
      const total = d.failSteps.reduce((s, f) => s + f.count, 0);
      return chartTable(['Step', 'Failed runs', 'Share'], d.failSteps.map(f => [f.step, num(f.count), pct(f.count, total)]));
    },
  },
  latency: {
    series: [
      { key: 'p50', name: 'Median (p50)', val: p => (p.sensor || p.sbsd ? p.p50 : null) },
      { key: 'p95', name: 'Slowest 5% (p95)', val: p => (p.sensor || p.sbsd ? p.p95 : null) },
    ],
    empty: d => d.series.every(p => !p.sensor && !p.sbsd),
    draw(el, d) { // log scale: a 14 ms median and a 2.7 s p95 both need to be readable
      const vals = d.series.flatMap(p => this.series.map(s => s.val(p))).filter(v => v != null);
      lineChart(el, d.series, d.bucketSec, this.series, logScale(vals, v => (v >= 1000 ? v / 1000 + ' s' : Math.round(v) + ' ms')));
    },
    table: d => chartTable(['Time', 'p50', 'p95'],
      d.series.filter(p => p.sensor || p.sbsd).reverse().map(p => [bucketLabel(p.at, d.bucketSec, true), Math.round(p.p50) + ' ms', Math.round(p.p95) + ' ms'])),
    tip(p, d) {
      return { title: bucketLabel(p.at, d.bucketSec, true), rows: this.series.map(s => ({ key: s.key, val: s.val(p) == null ? '–' : Math.round(s.val(p)) + ' ms', name: s.name })) };
    },
  },
};

function renderChart(card) {
  const name = card.dataset.chart, c = CHARTS[name], d = state.ov, body = $('[data-body]', card);
  if (!d || !c) return;
  if (c.empty(d)) {
    body.innerHTML = `<p class="chart-empty">${name === 'fails' ? 'No failed runs in this window.' : 'Nothing in this window.'}</p>`;
    return;
  }
  if (chartModes[name] === 'table') { body.innerHTML = c.table(d); return; }
  c.draw(body, d);
  if (c.tip) tipFor[name] = i => c.tip.call(c, d.series[i], d);
}
function renderCharts() {
  $$('.viz').forEach(renderChart);
  const sub = $('.viz[data-chart="calls"] [data-sub]');
  if (sub && state.ov) sub.textContent = `Sensor and SBSD calls per ${{ 300: '5 minutes', 3600: 'hour', 21600: '6 hours', 86400: 'day' }[state.ov.bucketSec] || 'bucket'}`;
}

$$('.viz .seg button').forEach(b => b.addEventListener('click', () => {
  const card = b.closest('.viz');
  chartModes[card.dataset.chart] = b.dataset.mode;
  $$('.seg button', card).forEach(x => x.setAttribute('aria-pressed', String(x === b)));
  renderChart(card);
}));
let resizeTimer;
window.addEventListener('resize', () => {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => { if (state.tab === 'overview') renderCharts(); }, 150);
});

// the tooltip: built with textContent (values come from the server), placed beside the pointer or the focused mark
function showTip(name, i, cx, cy) {
  const t = tipFor[name] && tipFor[name](Number(i));
  if (!t) return;
  const tip = $('#vizTip');
  tip.replaceChildren();
  const title = document.createElement('div');
  title.className = 'tip-title';
  title.textContent = t.title;
  tip.append(title);
  t.rows.forEach(r => {
    const row = document.createElement('div');
    row.className = 'tip-row';
    const key = document.createElement('i');
    key.className = 'tip-key' + (r.key ? ' k-' + r.key : '');
    const val = document.createElement('span');
    val.className = 'tip-val';
    val.textContent = r.val;
    const nm = document.createElement('span');
    nm.className = 'tip-name';
    nm.textContent = r.name;
    row.append(key, val, nm);
    if (r.n) { const n = document.createElement('span'); n.className = 'tip-n'; n.textContent = r.n; row.append(n); }
    tip.append(row);
  });
  tip.hidden = false;
  const w = tip.offsetWidth, h = tip.offsetHeight;
  tip.style.left = Math.max(8, cx + 16 + w > innerWidth - 8 ? cx - w - 16 : cx + 16) + 'px';
  tip.style.top = Math.min(innerHeight - h - 8, Math.max(8, cy - h / 2)) + 'px';
}
function markHover(card, i) {
  const svg = $('svg', card);
  if (!svg) return;
  $$('.col.on', svg).forEach(g => g.classList.remove('on'));
  const cross = $('[data-cross]', svg), hit = i == null ? null : $(`.hit[data-i="${i}"]`, svg);
  if (cross) {
    if (hit) {
      const x = Number(hit.getAttribute('x')) + Number(hit.getAttribute('width')) / 2;
      cross.setAttribute('x1', x); cross.setAttribute('x2', x); cross.setAttribute('visibility', 'visible');
    } else cross.setAttribute('visibility', 'hidden');
  }
  if (i != null) $(`.col[data-col="${i}"]`, svg)?.classList.add('on');
}
function hideTip(card) {
  $('#vizTip').hidden = true;
  if (card) markHover(card, null);
}
$$('.viz [data-body]').forEach(body => {
  const card = body.closest('.viz'), name = card.dataset.chart;
  body.addEventListener('pointermove', e => {
    const hit = e.target.closest('.hit[data-i]');
    if (!hit) return hideTip(card);
    markHover(card, hit.dataset.i);
    showTip(name, hit.dataset.i, e.clientX, e.clientY);
  });
  body.addEventListener('pointerleave', () => hideTip(card));
  body.addEventListener('focusin', e => {
    const hit = e.target.closest('.hit[data-i]');
    if (!hit) return;
    const r = hit.getBoundingClientRect();
    markHover(card, hit.dataset.i);
    showTip(name, hit.dataset.i, r.left + r.width / 2, r.top + r.height / 2);
  });
  body.addEventListener('focusout', () => hideTip(card));
  // a failing step opens those runs
  const open = g => { location.hash = 'runs?' + qs({ q: g.dataset.step }); };
  body.addEventListener('click', e => { const g = e.target.closest('.hbar'); if (g) open(g); });
  body.addEventListener('keydown', e => { const g = e.target.closest('.hbar'); if (g && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); open(g); } });
});

// ---------- runs ----------

const RUN_STATUS = { running: ['info', 'Running'], passed: ['success', 'Passed'], failed: ['danger', 'Failed'], unknown: ['', 'Unknown'] };
function runBadge(s) {
  const [cls, label] = RUN_STATUS[s] || ['', s || '–'];
  return `<span class="badge ${cls}">${esc(label)}</span>`;
}
function took(r) {
  return r.finishedAt ? Math.round((new Date(r.finishedAt) - new Date(r.startedAt)) / 1000) + ' s' : '–';
}

$$('#runStatus button').forEach(b => b.addEventListener('click', () => {
  state.runStatus = b.dataset.status;
  $$('#runStatus button').forEach(x => x.setAttribute('aria-pressed', String(x === b)));
  loadRuns();
}));
let rTimer;
$('#runQuery').addEventListener('input', e => { clearTimeout(rTimer); rTimer = setTimeout(() => { state.runQuery = e.target.value.trim(); loadRuns(); }, 350); });
$('#runRows').addEventListener('click', e => { const tr = e.target.closest('tr[data-run]'); if (tr) openRun(tr.dataset.run); });

async function loadRuns() {
  let d;
  try { d = await api('runs?' + qs({ status: state.runStatus, q: state.runQuery })); }
  catch (err) { toast(err.message, 'error'); return; }
  if (state.tab !== 'runs') return;
  $('#runEmpty').hidden = d.runs.length > 0;
  $('#runRows').innerHTML = d.runs.map(r => `<tr class="clickable" data-run="${esc(r.id)}">
    <td class="t-time">${esc(stamp(r.startedAt))}</td>
    <td class="cell-main"><div class="key-name">${esc(r.account || '–')}</div><div class="key-sub">${esc(r.keyName || 'local')}</div></td>
    <td>${esc(r.mode)}</td><td>${runBadge(r.status)}</td>
    <td class="num t-time">${took(r)}</td>
    <td class="num">${num(r.attempts)}${r.errors ? ` <span class="badge danger">${num(r.errors)}</span>` : ''}</td>
    <td class="reason cell-full${r.status === 'failed' ? ' err' : ''}" title="${esc(r.error)}">${esc(r.error)}</td></tr>`).join('');
}

function timeline(events) {
  if (!events.length) return '<p class="small muted">No steps logged.</p>';
  return `<div class="timeline">${events.map(e => `<div class="tl-row ${esc(e.level)}">
    <span class="tl-time" title="${esc(e.at)}">${esc(clock(e.at))}</span><span class="tl-step" title="${esc(e.step)}">${esc(e.step)}</span>
    <span class="tl-msg">${esc(e.msg)}</span></div>`).join('')}</div>`;
}

async function openRun(id) {
  showDrawer('Run', id);
  let d;
  try { d = await api('runs/' + encodeURIComponent(id)); }
  catch (err) { return drawerError(err); }
  const r = d.run;
  $('#drawerTitle').textContent = r.account || 'Run';
  $('#drawerBody').innerHTML = kv([
    ['Result', runBadge(r.status)],
    ['Reason', r.error ? `<span class="danger-text">${esc(r.error)}</span>` : ''],
    ['Mode', esc(r.mode)],
    ['Started', esc(stamp(r.startedAt))],
    ['Took', took(r)],
    ['Key', esc(r.keyName || 'local, no key')],
    ['Run id', `<span class="mono small">${esc(r.id)}</span>`],
  ]) + `<h3 class="section-title">Steps</h3>` + timeline(d.events) +
    (d.attempts.length ? `<h3 class="section-title">Sensor and SBSD calls</h3>` + miniTable(d.attempts) : '');
}

// ---------- attempts ----------

const FILTER_KEYS = ['endpoint', 'outcome', 'q', 'key', 'session', 'run'];
const filters = () => Object.fromEntries(FILTER_KEYS.map(k => [k, state.params[k] || '']));
function setFilter(k, v) {
  const p = { ...filters(), [k]: v };
  location.hash = 'attempts' + (qs(p) ? '?' + qs(p) : '');
}
$('#fEndpoint').addEventListener('change', e => setFilter('endpoint', e.target.value));
$('#fOutcome').addEventListener('change', e => setFilter('outcome', e.target.value));
let qTimer;
$('#fQuery').addEventListener('input', e => { clearTimeout(qTimer); qTimer = setTimeout(() => setFilter('q', e.target.value.trim()), 350); });
$('#fChips').addEventListener('click', e => { const b = e.target.closest('[data-unset]'); if (b) setFilter(b.dataset.unset, ''); });

function matchesFilters(a) {
  const f = filters();
  if (f.endpoint === 'sensor' && !a.endpoint.startsWith('sensor')) return false;
  if (f.endpoint === 'sbsd' && a.endpoint !== 'sbsd') return false;
  if (f.outcome === 'good' && !['cleared', 'passed'].includes(a.outcome)) return false;
  if (f.outcome === 'bad' && !['not_cleared', 'failed', 'error'].includes(a.outcome)) return false;
  if (f.outcome && !['good', 'bad'].includes(f.outcome) && a.outcome !== f.outcome) return false;
  if (f.key && String(a.keyId) !== f.key) return false;
  if (f.session && a.sessionKey !== f.session) return false;
  if (f.run && a.runId !== f.run) return false;
  if (f.q) {
    const q = f.q.toLowerCase();
    if (![a.host, a.build, a.error, a.via, a.runId].some(v => String(v || '').toLowerCase().includes(q))) return false;
  }
  return true;
}

function attemptRow(a, fresh) {
  const detail = a.error || a.via;
  return `<tr class="clickable${fresh ? ' fresh' : ''}" data-attempt="${esc(a.id)}">
    <td class="t-time" title="${esc(a.at)}">${esc(stamp(a.at))}</td>
    <td class="cell-main t-call">${esc(a.endpoint)}${a.seq ? `<span class="seq">#${esc(a.seq)}</span>` : ''}<div class="key-sub">${esc(a.keyName || 'local')} · ${esc(a.id)}</div></td>
    <td>${esc(a.host)}</td>
    <td class="t-build cell-hide" title="${esc(a.build)}">${esc(short(a.build, 14)) || '–'}</td>
    <td>${resultCell(a)}</td>
    <td class="num t-time">${num(a.tookMs)} ms</td>
    <td class="t-detail cell-full${a.error ? ' err' : ''}" title="${esc(detail)}">${esc(detail)}</td></tr>`;
}

async function loadAttempts(quiet) {
  const f = filters();
  $('#fEndpoint').value = f.endpoint;
  $('#fOutcome').value = f.outcome;
  if (document.activeElement !== $('#fQuery')) $('#fQuery').value = f.q;
  const chips = ['key', 'session', 'run'].filter(k => f[k]);
  $('#fChips').hidden = !chips.length;
  $('#fChips').innerHTML = chips.map(k => `<span class="chip">${esc(k)}: ${esc(short(f[k], 18))}<button type="button" data-unset="${k}" aria-label="Remove filter ${k}">${icon('x')}</button></span>`).join('');
  let d;
  try { d = await api('attempts?' + qs(f)); }
  catch (err) { if (!quiet) toast(err.message, 'error'); return; }
  if (state.tab !== 'attempts') return;
  state.attempts = d.attempts;
  $('#attemptRows').innerHTML = d.attempts.map(a => attemptRow(a)).join('');
  $('#attemptEmpty').hidden = d.attempts.length > 0;
  $('#attemptMore').hidden = d.attempts.length < 100;
  if (!quiet && state.params.id) openAttempt(state.params.id); // deep link: #attempts?id=123
}

$('#attemptMoreBtn').addEventListener('click', async () => {
  const last = state.attempts[state.attempts.length - 1];
  if (!last) return;
  try {
    const d = await api('attempts?' + qs({ ...filters(), before: last.id }));
    state.attempts.push(...d.attempts);
    $('#attemptRows').insertAdjacentHTML('beforeend', d.attempts.map(a => attemptRow(a)).join(''));
    $('#attemptMore').hidden = d.attempts.length < 100;
  } catch (err) { toast(err.message, 'error'); }
});
$('#attemptRows').addEventListener('click', e => {
  const tr = e.target.closest('tr[data-attempt]');
  if (tr) openAttempt(tr.dataset.attempt);
});

// ---------- attempt drawer ----------

function kv(pairs) {
  return `<dl class="kv">${pairs.filter(([, v]) => v !== '' && v != null).map(([k, v]) => `<dt>${esc(k)}</dt><dd>${v}</dd>`).join('')}</dl>`;
}
function miniTable(list, current) {
  return `<div class="table-wrap"><table class="table"><thead><tr><th>Id</th><th>Time</th><th>Call</th><th>Result</th><th>_abck held</th></tr></thead><tbody>
    ${list.map(a => `<tr class="clickable${a.id === current ? ' current' : ''}" data-attempt="${esc(a.id)}"><td class="mono">${esc(a.id)}</td>
      <td class="t-time">${esc(clock(a.at))}</td><td class="t-call">${esc(a.endpoint)}${a.seq ? `<span class="seq">#${esc(a.seq)}</span>` : ''}</td>
      <td>${resultCell(a)}</td><td class="mono">${esc(a.abckIn || '–')}</td></tr>`).join('')}
  </tbody></table></div>`;
}

// showDrawer opens the side panel on a title and a loading line; the caller fills #drawerBody.
function showDrawer(title, run = '') {
  state.drawerRun = run;
  $('#drawerTitle').textContent = title;
  if ($('#drawer').hidden) {
    $('#drawerBody').innerHTML = '<div class="skeleton line"></div>';
    openLayer('#drawer');
  }
}
function drawerError(err) {
  $('#drawerBody').innerHTML = `<div class="alert danger">${icon('err')}<div>${esc(err.message)}</div></div>`;
}
// one listener for whatever the panel shows: a call row opens that call, a run button its run, a link closes it
$('#drawerBody').addEventListener('click', e => {
  const tr = e.target.closest('tr[data-attempt]');
  if (tr) return openAttempt(tr.dataset.attempt);
  const rb = e.target.closest('[data-run]');
  if (rb) return openRun(rb.dataset.run);
  if (e.target.closest('a[href^="#"]')) closeLayer('#drawer');
});

async function openAttempt(id) {
  showDrawer('Attempt ' + id);
  let d;
  try { d = await api('attempts/' + encodeURIComponent(id)); }
  catch (err) { return drawerError(err); }
  const a = d.attempt;
  let html = kv([
    ['Result', resultCell(a) + (a.outcomeSource ? ` <span class="small muted">from ${esc(a.outcomeSource)}${a.outcomeAt ? ', ' + esc(ago(a.outcomeAt)) : ''}</span>` : '')],
    ['Outcome detail', esc(a.outcomeDetail)],
    ['Time', esc(stamp(a.at))],
    ['Call', esc(a.endpoint) + (a.seq ? ` · post #${esc(a.seq)}` : '') + ` · ${num(a.tookMs)} ms`],
    ['Key', esc(a.keyName || 'local, no key')],
    ['Run', a.runId ? `<button class="btn btn-outline btn-xs" type="button" data-run="${esc(a.runId)}">${icon('play')}Open the run</button>` : ''],
    ['Page', a.pageUrl ? `<span class="mono small">${esc(a.pageUrl)}</span>` : ''],
    ['Build', a.build ? `<span class="mono small">${esc(a.build)}</span>` : ''],
    ['Made via', esc(a.via)],
    ['_abck held', a.abckIn ? `<span class="mono">${esc(a.abckIn)}</span>` : ''],
    ['Session', a.sessionKey ? `<a class="mono small" href="#attempts?${esc(qs({ session: a.sessionKey }))}">${esc(a.sessionKey)}</a>` : ''],
    ['Client IP', esc(a.clientIp)],
  ]);
  if (a.error) html += `<h3 class="section-title">Error</h3><pre class="pre">${esc(a.error)}</pre>`;
  // an SBSD build that would not learn: its folder, and the two commands that replay it locally
  const failedBuild = a.error && a.endpoint === 'sbsd' && ((a.error.match(/\bbuild ([0-9a-f]{12})\b/) || [])[1] || (/^[0-9a-f]{12}$/.test(a.build || '') ? a.build : ''));
  if (failedBuild) html += `<h3 class="section-title">Debug this build</h3>
    <p><a class="btn btn-outline btn-sm" href="/debug/sbsd/${esc(failedBuild)}.zip">${icon('download')}Download the build's folder</a></p>
    <pre class="pre">gofast sbsd pull ${esc(failedBuild)}\ngofast sbsd doctor ${esc(failedBuild)}</pre>`;
  if (a.failureRef) html += `<h3 class="section-title">Saved request</h3><div id="failureBox"><button class="btn btn-outline btn-sm" type="button" id="showFailure">Show the request</button> <span class="small muted mono">${esc(a.failureRef)}</span></div>`;
  if (d.session && d.session.length > 1) html += `<h3 class="section-title">This session's calls</h3>` + miniTable(d.session, a.id);
  $('#drawerBody').innerHTML = html;
  const btn = $('#showFailure');
  if (btn) btn.addEventListener('click', async () => {
    try {
      const f = await api('attempts/' + encodeURIComponent(id) + '/failure');
      $('#failureBox').innerHTML = `<pre class="pre">${esc(JSON.stringify(f, null, 2))}</pre>`;
    } catch (err) { toast(err.message, 'error'); }
  });
}

// ---------- keys ----------

async function loadKeys() {
  let d;
  try { d = await api('keys'); }
  catch (err) { toast(err.message, 'error'); return; }
  const active = d.keys.filter(k => !k.revokedAt).length;
  $('#countKeys').textContent = active;
  $('#keyEmpty').hidden = d.keys.length > 0;
  $('#keyRows').innerHTML = d.keys.map(k => `<tr class="${k.revokedAt ? 'revoked' : ''}">
    <td class="cell-main"><div class="key-name">${esc(k.name)}${k.revokedAt ? ' <span class="badge danger">revoked</span>' : ''}</div>
      <div class="key-sub">${esc(k.prefix)}…${k.note ? ' · ' + esc(k.note) : ''}</div></td>
    <td class="num">${k.ratePerMin ? num(k.ratePerMin) : '∞'}</td>
    <td class="t-time">${esc(ago(k.lastUsedAt))}</td>
    <td class="num"><a href="#attempts?${esc(qs({ key: k.id }))}">${num(k.requests24h)}</a></td>
    <td class="num">${num(k.errors24h)}</td>
    <td class="num">${pct(k.good24h, k.good24h + k.bad24h)}</td>
    <td><div class="actions">${k.revokedAt ? '' : `
      <button class="btn btn-ghost btn-xs" type="button" data-act="rate" data-id="${esc(k.id)}" data-rate="${esc(k.ratePerMin)}" data-name="${esc(k.name)}">Limit</button>
      <button class="btn btn-ghost-danger btn-xs" type="button" data-act="revoke" data-id="${esc(k.id)}" data-name="${esc(k.name)}">${icon('trash')}Revoke</button>`}</div></td></tr>`).join('');
}

$('#keyRows').addEventListener('click', async e => {
  const b = e.target.closest('button[data-act]');
  if (!b) return;
  const { id, name } = b.dataset;
  try {
    if (b.dataset.act === 'revoke') {
      const ok = await confirmAction({ title: `Revoke ${name}?`, desc: 'Calls with this key are refused from now on. This cannot be undone.', ok: 'Revoke key', danger: true });
      if (!ok) return;
      await api(`keys/${id}/revoke`, { method: 'POST' });
      toast(`Key ${name} revoked`);
    } else {
      const v = await confirmAction({ title: `Rate limit for ${name}`, desc: 'Calls per minute. 0 = unlimited.', ok: 'Save', input: b.dataset.rate });
      if (v === false) return;
      await api(`keys/${id}`, { method: 'PATCH', body: { ratePerMin: v } });
      toast('Limit saved');
    }
    loadKeys();
  } catch (err) { toast(err.message, 'error'); }
});

function openKeyDialog() {
  $('#keyForm').reset();
  $('#kRate').value = 600;
  $('#keyErr').hidden = true;
  $('#keyFields').hidden = false;
  $('#keyDone').hidden = true;
  $('#keyCancel').textContent = 'Cancel';
  $('#keySubmit').textContent = 'Create key';
  $('#keySubmit').hidden = false;
  openLayer('#keyDialog');
  $('#kName').focus();
}
$('#newKeyBtn').addEventListener('click', openKeyDialog);
document.addEventListener('click', e => { if (e.target.closest('[data-new-key]')) openKeyDialog(); });

$('#keyForm').addEventListener('submit', async e => {
  e.preventDefault();
  if ($('#keyFields').hidden) { copy($('#keySecretOut').textContent); return; }
  $('#keyErr').hidden = true;
  $('#keySubmit').disabled = true;
  try {
    const d = await api('keys', { method: 'POST', body: {
      name: $('#kName').value, secret: $('#kSecret').value.trim(), ratePerMin: Number($('#kRate').value), note: $('#kNote').value,
    } });
    $('#keySecretOut').textContent = d.secret;
    $('#keyFields').hidden = true;
    $('#keyDone').hidden = false;
    $('#keyCancel').textContent = 'Done';
    $('#keySubmit').innerHTML = icon('copy') + 'Copy key';
    loadKeys();
  } catch (err) {
    $('#keyErr').textContent = err.message;
    $('#keyErr').hidden = false;
  } finally {
    $('#keySubmit').disabled = false;
  }
});

// ---------- builds ----------

async function loadBuilds() {
  let d;
  try { d = await api('builds'); }
  catch (err) { $('#buildsMeta').textContent = err.message; return; }
  const st = d.stats || {};
  const failing = d.builds.filter(b => b.check === 'failed' || b.check === 'not learned').length;
  $('#buildsMeta').textContent = `${num(d.builds.length)} builds · the server learns a new build on its first call` +
    (failing ? ` · ${num(failing)} need attention` : '');
  // the check run after a static learn (Plan v6 N1); a refused build is listed with its reason
  const check = b => {
    const why = (b.problems || []).join('\n');
    if (b.check === 'ok') return '<span class="badge success">ok</span>';
    if (b.check === 'failed') return `<span class="badge danger" title="${esc(why)}">failed</span>`;
    if (b.check === 'not learned') return `<span class="badge danger" title="${esc(why)}">not learned</span>`;
    return '<span class="muted small">—</span>';
  };
  $('#sbsdBuildRows').innerHTML = d.builds.map(b => {
    const s = st[b.id] || {};
    const why = (b.problems || []).join('; ');
    return `<tr class="clickable" data-href="#attempts?${esc(qs({ endpoint: 'sbsd', q: b.id }))}">
      <td class="cell-main mono">${esc(b.id)}</td><td class="t-time">${esc(stamp(b.learnedAt))}</td>
      <td class="t-detail" title="${esc(b.from)}">${esc(b.from)}</td>
      <td>${check(b)}${why ? `<div class="small danger-text t-detail" title="${esc(why)}">${esc(why)}</div>` : ''}</td>
      <td>${b.check === 'not learned' ? '' : b.settled ? '<span class="badge success">settled</span>' : '<span class="badge warning">ambiguous</span>'}</td>
      <td class="small">${esc((b.pages || []).join(', '))}</td>
      <td class="num">${num(s.calls)}</td><td class="num">${num(s.good)}</td><td class="num">${num(s.bad)}</td>
      <td class="t-time">${esc(ago(s.last))}</td></tr>`;
  }).join('') || '<tr><td colspan="10" class="muted">No builds in the store.</td></tr>';
  linkRows($('#sbsdBuildRows'));
}

// ---------- logs ----------

$$('#logLevel button').forEach(b => b.addEventListener('click', () => {
  state.logLevel = b.dataset.level;
  $$('#logLevel button').forEach(x => x.setAttribute('aria-pressed', String(x === b)));
  loadLogs();
}));
let lTimer;
$('#logQuery').addEventListener('input', e => { clearTimeout(lTimer); lTimer = setTimeout(() => { state.logQuery = e.target.value.trim(); loadLogs(); }, 350); });

function matchesLog(l) {
  if (state.logLevel === 'warn' && l.level === 'info') return false;
  if (state.logLevel === 'error' && l.level !== 'error') return false;
  if (state.logQuery && !l.msg.toLowerCase().includes(state.logQuery.toLowerCase())) return false;
  return true;
}
function logRow(l) {
  return `<div class="log-row ${esc(l.level)}"><span class="log-time" title="${esc(l.at)}">${esc(clock(l.at))}</span><span class="log-msg">${esc(l.msg)}</span></div>`;
}

async function loadLogs() {
  let d;
  try { d = await api('logs?' + qs({ level: state.logLevel, q: state.logQuery })); }
  catch (err) { toast(err.message, 'error'); return; }
  state.logs = d.logs;
  $('#logRows').innerHTML = d.logs.map(logRow).join('') ||
    `<div class="empty"><span class="empty-icon">${icon('terminal')}</span><p class="empty-title">Nothing logged</p></div>`;
  $('#logMore').hidden = d.logs.length < 300;
}
$('#logMoreBtn').addEventListener('click', async () => {
  const last = state.logs[state.logs.length - 1];
  if (!last) return;
  try {
    const d = await api('logs?' + qs({ level: state.logLevel, q: state.logQuery, before: last.id }));
    state.logs.push(...d.logs);
    $('#logRows').insertAdjacentHTML('beforeend', d.logs.map(logRow).join(''));
    $('#logMore').hidden = d.logs.length < 300;
  } catch (err) { toast(err.message, 'error'); }
});

// ---------- system ----------

async function loadSystem() {
  let d;
  try { d = await api('status'); }
  catch (err) { toast(err.message, 'error'); return; }
  const yes = (b, good = 'found', bad = 'missing') => `<span class="badge ${b ? 'success' : 'danger'}">${b ? good : bad}</span>`;
  $('#systemBody').innerHTML = kv([
    ['Build', `<span class="mono small">${esc(d.build)}</span>`],
    ['Up', `${esc(dur(d.uptimeSec))} <span class="small muted">since ${esc(stamp(d.started))}</span>`],
    ['Database', yes(d.db, 'connected', 'unreachable')],
    ['node', yes(d.tools.node)],
    ['python', yes(d.tools.python) + ' <span class="small muted">learns new SBSD builds</span>'],
    ['Data folder', `<span class="mono small">${esc(d.dataDir)}</span>`],
    ['History kept', esc(d.historyDays) + ' days'],
    ['Recorder', `${num(d.queueWritten)} written · ${num(d.queueLen)} queued · ${d.queueDropped ? `<span class="badge danger">${num(d.queueDropped)} dropped</span>` : '0 dropped'}`],
    ['Local calls without a key', d.allowLocal ? '<span class="badge warning">allowed</span>' : 'refused'],
    ['Settings', `<span class="mono small">${esc(d.knobs)}</span>`],
  ]);
}

// ---------- start ----------

async function start() {
  let me;
  try { me = await fetch('/admin/api/me', { credentials: 'same-origin' }).then(r => r.json()); }
  catch { me = { admin: false }; }
  if (!me.admin) return showLogin();
  $('#login').hidden = true;
  $('#app').hidden = false;
  $('#hostName').textContent = location.host;
  startStream();
  route();
  api('keys').then(d => { $('#countKeys').textContent = d.keys.filter(k => !k.revokedAt).length; }).catch(() => {});
}

hydrateIcons();
start();
