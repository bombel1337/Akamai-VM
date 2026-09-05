# Live test without wred — the browser is the transport

Answers one question: **does a sensor built from STATICALLY recovered constants clear `_abck ~-1~ → ~0~`?**

Never tested. `vendor accept --constants static` is the same test through wre's sandbox; this is the
version for a machine that has no wred. All the offline evidence (`gofast checkstatic`, 4/4 out-of-sample)
says the four constants are right — it says nothing about acceptance.

## Why the browser posts, and not `gofast post`

Akamai cross-checks the UA against the TLS fingerprint and the client hints. `gofast post` uses Go's
stdlib TLS, so it presents a Go JA3 under a Chrome UA — a mismatch that can sink the request no matter how
good the sensor is, and a rejection then tells you nothing about the payload. Posting with `fetch()` from
the page's own console uses **Chrome's** TLS, the session's cookie jar, and your real IP, which removes
that confound entirely. What remains under test is the sensor bytes.

## The one confound to control: `_abck` is monotonic

Once anything clears the cookie it reads `~0~` for the rest of the session, whatever you post next. If the
page's own akamai script runs, it clears the cookie by itself within seconds and the test proves nothing —
this is what invalidated two earlier rounds of results (RE_STATE cont.27/30).

So the vendor script must be **blocked** for this session.

## Procedure

**1. Start the generator**

```powershell
cd myflow\gofast
go run . serve --addr :8090
```

**2. Open the login page with the akamai script blocked**

DevTools → Network → reload once, find the long random-path JS request → right-click →
**Block request URL** → reload again.

Confirm the session is unsolved and the vendor never posted:

```js
document.cookie.match(/_abck=[^;]*/)[0].split('~')[1]   // must be "-1"
```

`-1` means nothing has cleared it yet. Anything else: the block did not take, start a fresh profile.

**3. Collect the inputs (console)**

```js
copy(JSON.stringify({
  scriptUrl: "<paste the blocked script URL>",
  pageUrl:   location.href,
  userAgent: navigator.userAgent,
  bmsz:      document.cookie.match(/bm_sz=([^;]*)/)[1],
  abck:      document.cookie.match(/_abck=([^;]*)/)[1],
}))
```

Paste that into `capture/live-input.json`. Then fetch the delivery body — the script is blocked from
*executing*, not from being fetched:

```js
fetch("<script url>").then(r => r.text()).then(t => { window.__s = t; console.log(t.length) })
copy(window.__s)   // paste into capture/live-script.js
```

**4. Build the sensor**

```powershell
$in = Get-Content capture\live-input.json | ConvertFrom-Json
$in | Add-Member script (Get-Content capture\live-script.js -Raw) -Force
$r = Invoke-RestMethod -Uri http://localhost:8090/sensor -Method Post -Body ($in | ConvertTo-Json -Depth 5) -ContentType application/json
$r.sensorData | Set-Clipboard
$r.sensorData.Substring(0,80)
```

The serve log must say **`scriptData via static`**. If it says `cache` or `ref-sensor`, the constants did
not come from the script and this is not the test you meant to run — clear `sensor/scriptdata_cache.json`
(or point `GOFAST_SCRIPTDATA_CACHE` at a temp file) and rebuild.

A 422 naming `[din dvc]` means this delivery does not resolve; capture a different one.

**5. POST it as the page (console)**

```js
await fetch("<script url>", {
  method: "POST",
  credentials: "include",
  headers: { "content-type": "text/plain;charset=UTF-8" },
  body: JSON.stringify({ sensor_data: "<paste the sensor>" }),
}).then(r => r.status)

document.cookie.match(/_abck=[^;]*/)[0].split('~')[1]   // "0" = CLEARED
```

The POST answers 201 regardless of content — the status means nothing. **`_abck` is the only verdict.**

## Reading the result

- `~0~` — a sensor built from statically recovered constants was accepted. That is the milestone.
- `~-1~` — not accepted. The constants are still known-good offline, so the fault is elsewhere:
  the synthesized behavioural dynamics (cont.29/30), the client-hint/UA agreement, or session pacing.

**One pass is a lead, not a result.** The accept harness measured roughly a 17% false-positive rate on
CLEAR verdicts (cont.76), so run three fresh sessions — new profile or cleared cookies each time, since a
cleared `_abck` stays cleared. Three for three is a result.

Pace the posts like a human filling a form (~2s apart); `serve` already does this for the login flow, and
firing several within a few hundred ms is itself a tell the server sees independently of the sensor
(cont. Session 9).
