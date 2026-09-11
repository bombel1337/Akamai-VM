# gofast bridge — the working API (`_abck ~0~`)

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
# needs wred (GOFAST_WRED, default D:/wre-bin/wred.exe)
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
