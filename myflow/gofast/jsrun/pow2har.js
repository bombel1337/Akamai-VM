// pow2har.js — read a capture straight from a running PowHTTP (its REST API, default 127.0.0.1:7777) and write it as a HAR,
// so the HAR tooling (`gofast sbsd check`, `gofast harcompare`, ...) works on live traffic without exporting a file by hand.
//
//   node jsrun/pow2har.js                          # session with the most recent traffic -> pow_latest.har
//   node jsrun/pow2har.js --list                   # sessions with entry counts and time spans
//   node jsrun/pow2har.js --session <id> --out x.har [--port 7777] [--since <iso | HH:MM>]
//
// PowHTTP API used: GET /sessions, GET /sessions/<id>/entries (bodies come back base64'd; header lists are [name, value] pairs).
// Read-only: it never sends anything to the capture.
const fs = require('fs');
const http = require('http');

const argv = process.argv.slice(2);
const opt = (n, d) => { const i = argv.indexOf('--' + n); return i >= 0 ? argv[i + 1] : d; };
const port = +opt('port', 7777);
const getJSON = (path) => new Promise((resolve, reject) => {
  http.get({ host: '127.0.0.1', port, path, timeout: 30000 }, (res) => {
    if (res.statusCode !== 200) { reject(new Error(path + ' -> ' + res.statusCode)); res.resume(); return; }
    const chunks = [];
    res.on('data', (c) => chunks.push(c));
    res.on('end', () => { try { resolve(JSON.parse(Buffer.concat(chunks).toString('utf8'))); } catch (e) { reject(e); } });
  }).on('error', reject).on('timeout', function () { this.destroy(new Error('timeout')); });
});

const pairs = (h) => (h || []).map(([name, value]) => ({ name, value }));
function toEntry(e) {
  const t = e.timings || {};
  const time = ['connect', 'ssl', 'send', 'wait', 'receive'].reduce((a, k) => a + (Number.isFinite(t[k]) ? t[k] : 0), 0);
  const reqBody = e.request.body || '';
  const respBody = e.response.body || '';
  return {
    startedDateTime: new Date(t.startedAt || 0).toISOString(),
    time,
    request: {
      method: e.request.method, url: e.url, httpVersion: e.httpVersion || '',
      headers: pairs(e.request.headers),
      postData: reqBody ? { text: reqBody } : {}, // base64 without a marker, like PowHTTP's own HAR export; harBody() unwraps it
    },
    response: {
      status: e.response.statusCode || 0, headers: pairs(e.response.headers),
      content: { text: respBody, encoding: respBody ? 'base64' : undefined },
    },
  };
}

(async () => {
  const sessions = await getJSON('/sessions');
  if (argv.includes('--list')) {
    for (const s of sessions) {
      let span = '';
      if (s.entryIds.length) {
        try {
          const es = await getJSON('/sessions/' + s.id + '/entries');
          const ts = es.map((e) => e.timings.startedAt).filter(Boolean).sort();
          span = new Date(ts[0]).toISOString() + ' .. ' + new Date(ts[ts.length - 1]).toISOString();
        } catch (e) { span = String(e.message); }
      }
      console.log(s.id, JSON.stringify(s.name), String(s.entryIds.length).padStart(5), span);
    }
    return;
  }
  let id = opt('session');
  let entries;
  if (id) {
    entries = await getJSON('/sessions/' + id + '/entries');
  } else {
    // The newest session by its latest entry. PowHTTP's list order is not chronological (a reused
    // "Session 1" can sit first while holding the most recent traffic).
    let latest = -Infinity;
    for (const s of sessions.filter((s) => s.entryIds.length)) {
      const es = await getJSON('/sessions/' + s.id + '/entries');
      const last = Math.max(...es.map((e) => e.timings.startedAt || 0));
      if (last > latest) { latest = last; id = s.id; entries = es; }
    }
    if (!id) throw new Error('no session with entries');
  }
  const since = opt('since');
  if (since) {
    // A bare HH:MM[:SS] means today, local time; anything else goes to Date.parse. An unparseable value used
    // to compare against NaN and silently drop every entry.
    const hm = /^(\d{1,2}):(\d{2})(?::(\d{2}))?$/.exec(since);
    const cut = hm ? new Date().setHours(+hm[1], +hm[2], +(hm[3] || 0), 0) : Date.parse(since);
    if (!Number.isFinite(cut)) throw new Error('--since: cannot parse ' + JSON.stringify(since) + ' (use HH:MM or an ISO time)');
    entries = entries.filter((e) => e.timings.startedAt >= cut);
  }
  entries.sort((a, b) => a.timings.startedAt - b.timings.startedAt);
  const out = opt('out', 'pow_latest.har');
  const har = { log: { version: '1.2', creator: { name: 'pow2har', version: '1' }, entries: entries.map(toEntry) } };
  fs.writeFileSync(out, JSON.stringify(har));
  console.log('session', id, '->', out, entries.length, 'entries',
    entries.length ? new Date(entries[0].timings.startedAt).toISOString() + ' .. ' + new Date(entries[entries.length - 1].timings.startedAt).toISOString() : '');
})().catch((e) => { console.error('pow2har:', e.message); process.exit(1); });
