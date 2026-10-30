# gofast bridge — the working API (`_abck ~0~`)

> **Historical (2026-09-17).** No longer "the API to use today": the app calls `/sensor` + `/sbsd` on `gofast serve`
> (akm.kubap.pl), see [SERVE_API.md](SERVE_API.md). The bridge is kept as a research fallback (WORKFLOW.md "The
> sandbox bridge").

This is the API to use **today**. It clears Akamai's `_abck` end-to-end and lets your app run its
login flow through a cleared session. Verified live on 2026-09-11: `/warm` → `cleared:true, _abck ~0~`,
`/request` → HTTP 200 on the protected page.

## Why a bridge, not "give me a sensor"

A sensor is bound to the session that built it — its `bm_sz`, `section0`, cookie jar **and TLS
fingerprint**. You cannot build a sensor in one place and POST it from another client; the transport
won't match. So the whole login flow travels through one warmed session: the bridge warms it (Akamai's
own script runs in the wred sandbox and clears `_abck`), then relays your requests over that same jar
and transport.

The offline generator (`gofast serve`) is still being worked on and does not clear on its own yet — see
RE_STATE. Use the bridge for a working product.

## Run it

```
# needs wred: vendored at third_party/wred (install with third_party/wred/fetch.ps1), or GOFAST_WRED
gofast bridge --addr 127.0.0.1:8090
```

## Flow

1. **Warm** a session for the login page. Akamai clears during this call.

   ```
   POST /warm
   {"url": "https://accounts.zalando.com/authenticate?...full login url...",
    "typed": "the.user@example.com",   // optional, seeds the sandbox's typing
    "userAgent": "..."}                // optional; defaults to the sandbox browser
   ->
   {"session": "s1", "cleared": true, "abck": "...~0~...", "cookies": "<full cookie header>"}
   ```

   Check `cleared == true`. A warm takes a few seconds (it runs the sensor and posts it).

2. **Run your login requests through the session.** Send exactly what your app would send — the bridge
   adds the cleared cookies and posts over the matching transport.

   ```
   POST /request
   {"session": "s1",
    "url": "https://accounts.zalando.com/api/login",   // your real login endpoint
    "method": "POST",
    "json": { ...credentials... },      // or "form": {...}, or "body": "..."
    "headers": { ... }}                 // optional extra headers
   ->
   {"status": 200, "headers": {...}, "body": "...", "cookies": "..."}
   ```

   Keep calling `/request` on the same `session` for every step of the flow (CSRF fetch, submit,
   callback). The session stays cleared.

3. **Cookies / close** when you need them:

   ```
   POST /cookies {"session": "s1"} -> {"cookies": "<header>"}
   POST /close   {"session": "s1"} -> {"closed": true}
   GET  /healthz -> "ok"
   ```

## Notes

- **Delivery rotation is automatic.** Each `/warm` solves the current live script, so the constant
  rotations that used to cause 422s in the offline path do not apply here.
- **One session per login.** Warm, run the flow, close. Don't share a session across unrelated logins.
- **Cost.** A warm is a sandbox solve (~2-10s). Reuse the session for the whole flow; `/request` on a
  warm session is a single round trip.
- **A cleared warm is necessary but a site can still demand more** (a `sec_cpt` proof-of-work or a pixel
  challenge); wred answers those automatically where it can.

---

# gofast serve --source wred — the sensor API

Returns a **sensorData string your app posts itself**, but builds it with Akamai's own script in the
wred sandbox instead of synthesising the grid. Use this if you want a sensor rather than the relay above.

## Why it can return a sensor

A sensor is keyed to the session's `bm_sz` (its cipher seed comes from that cookie). Measured:

    session A, natural                          cipherSeed=3158595
    session B, A's bm_sz seeded BEFORE the load  cipherSeed=3158595   <- identical

Two measured facts make it work: a cookie seeded **before** the navigation survives it, and the script
reads `bm_sz` at **load time** (seeding after the load changes nothing). So we seed your cookies, load
the page, and every payload the script builds belongs to your session.

## Run it

```
cd C:\Users\przyg\Desktop\GitHub\Akamai-VM\myflow\gofast
.\gofast.exe serve --source wred --addr 127.0.0.1:8081
```

(needs wred; 8080 is Apache on this machine)

## Flow — same contract as before

```
POST /sensor
{"pageUrl": "<full login URL>", "bmsz": "<bm_sz value>", "abck": "<_abck value>",
 "userAgent": "<your client's UA>"}
->
{"sensorData": "<post this>", "context": "<echo back next call>",
 "endpoint": "<where the script says to post>", "cookies": "<jar>", "userAgent": "..."}
```

Send `context` back on posts 2 and 3 so they come from the same sandbox session; each call returns a
DISTINCT payload (the page clock is advanced, and the build retries with a bigger advance if the script
would have produced the same bytes).

When the flow is done:

```
POST /release {"context": "<id>"}
```

Optional — idle sessions are reaped after 10 minutes — but releasing frees a sandbox realm sooner.

## Cost

The FIRST call of a session runs a sandbox solve (tens of seconds); later calls are about a second. So
warm once per login and reuse the context. `GOFAST_WRED_FINGERPRINT` sets the sandbox transport if you
need it to match your client.
