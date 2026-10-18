# `gofast serve` — /sensor, /sensor-sandbox and /sbsd

`/sensor` and `/sensor-sandbox` share one request and response shape. They differ only in how a script version's
constants (`ver`, `key`, `din`, `dvc` and the `ajr` head format) are resolved on the FIRST request of a session.
Both build the sensor with gofast's own generator, so both return the same Windows/AMD sensor. `/sbsd` (below) is
the SBSD solver, in bypass.fast's shape.

```powershell
$env:GOFAST_SBSD_AUTOLEARN = "1"; $env:BYPASS_API_KEY = "<bypass.fast key, only for learning new SBSD builds>"
.\gofast.exe serve --addr 127.0.0.1:18080
```

Port 8080 is held by another program on the dev PC; clients (`gofast flow --gofast`, the app's `GOFAST_URL`) default
to or must name `http://127.0.0.1:18080`. node must be on PATH (`/sbsd` runs `jsrun/sbsdrun.js` per body).

`GET /version` returns the build (commit, `dirty`, exe sha256 and mtime, `stale` when a `*.go` beside the exe is newer
than the exe); `/healthz` carries the same one-liner in `X-Gofast-Build`, and the startup line prints it. Record it next
to the HAR of every measured run. Each sensor served logs one line:
`POST seq=N abck=<state the caller held> section0=… via=<how the constants resolved> age=<send-anchor>ms anchor=caller|none|context took=…ms`.

## POST /sensor — no browser, fast or 422

Resolves constants from, in order: the request (`scriptData` / `ajrEncoding`), the on-disk cache,
`refSensor`, then static extraction of the script bytes (`sensor.ExtractStatic`). Static extraction executes
nothing. Two values it cannot always read are completed by **one local node run** of the delivery's own script
(no browser, ~2-3 s, once per script version, then cached):

- **section0** (and the transpose seed, cross-checked against the script's own shuffle) — some deliveries do not
  carry section0 as a string at all;
- **the ajr head format** — read off the payloads the script itself builds, when the static reader does not
  know that version's spelling. Set `GOFAST_AKRUN=0` to forbid node; those versions then answer 422.

If it still cannot resolve a version it answers **422** naming what is missing:

```
cannot resolve delivery constants [din dvc] from the script alone; call /sensor-sandbox once for this
script version (it caches them for /sensor), or supply `scriptData` or `refSensor`
```

The unresolved script is saved to `jsrun/_unresolved_script.js`. `GOFAST_SAVE_SCRIPTS=<dir>` saves EVERY delivery
it is handed (named by hash) — use it to keep a version that served fine so it can be compared later.

### Timing: send `anchorMs`

The sensor states how old the session is (`ssts`), and akamai knows when it served the script. So the two must
agree the way a browser's do:

- `anchorMs` — ms-epoch of your **script GET**. Send it on the first call. Without it the age starts when
  /sensor is called (gofast logs a note), so a client that fetches the script, does other work, then calls
  /sensor claims a session tens of ms old that akamai receives seconds after serving it.
  **Not on accounts:** for the login flow the server re-anchors the session at its first send (5-35 ms before
  it, the vendor's post0 shape) and ignores `anchorMs` unless serve runs with `GOFAST_ANCHOR=caller`
  (sensor/session.go; pinned by sensor/anchor_login_test.go). It only reaches the www sensors.
- `sendTimeMs` — ms-epoch you will POST at; omitted means "now".
- POST each sensor to akamai **right after** /sensor answers. A real Chrome posts its first sensor 0.3 s after
  the script fetch; hyper 1.4 s. A 2026-09-29 run that took 8.55 s did not clear `_abck`.

## POST /sensor-sandbox — same, plus the wred sandbox

Runs the same chain, then has Akamai's own script solve the page in the wred sandbox and reads whatever
is still missing off the payloads it built. It does **not** post them, so it costs no `_abck`. Expect
**~25 s** on a cold script version.

The result is cached against the script and its `section0`, so the **next `/sensor` call for that script
version is fast**. Normal use: call `/sensor`, and on a 422 call `/sensor-sandbox` once, then continue on
`/sensor`. Later posts in a session carry `context` and never touch the sandbox.

The sandbox runs **the caller's `script` bytes**, not a fresh fetch: send `scriptUrl` with it. wred has no
script override, so it loads the page as `http://` through a local proxy that answers `scriptUrl`'s path with
your bytes and fetches everything else from the origin over https with a Chrome TLS fingerprint
(`sensor/wredpin.go`; wred's TLS trusts only its built-in roots, so an https man-in-the-middle is not possible).
The log line says `caller's script` when it held. Without the pin, akamai served the sandbox a different version
per fetch — 3 solves of 3 missed on 2026-10-13.

If the pin is missed (no `scriptUrl`, or the page fetched the script another way) the solve is of whatever akamai
serves; a different `section0` is then cached for that version and retried (`GOFAST_SANDBOX_TRIES`). A pinned solve
whose `section0` differs from the static reading is refused at once — it ran your script, so the static reading
is wrong.

Every solve is also saved to `captures/sandbox/<section0>.json` (script, constants, payloads), which the
static-extraction regression test picks up automatically.

## POST /sbsd — production SBSD, in bypass.fast's shape

A drop-in for bypass.fast's SBSD mode: same request, same response, so the app switches with a URL change.

```json
{"mode": "sbsd", "url": "<page url>", "ua": "...", "script": "<base64 of the SBSD script as served>",
 "script_url": ".../<id>?v=<uuid>[&t=<n>]", "sbsd_o": "<bm_so or sbsd_o cookie>", "accept_language": "..."}
```

Answer: `{"body": "...", "script_id": "<build>", "session": "", "success": true, "cost": 0}` plus gofast's own
`postUrl` (POST `{"body": <body>}` there), `level` (`fresh`) and `passthrough`. Errors are `success: false` with an
`error` and a status: 400 bad input, 409 build not learned, 422 cannot build, 502 bypass.fast failed during autolearn.
Gzip request bodies (`Content-Encoding: gzip`) are accepted, as the app sends them to bypass.fast. Send no `level`:
the default is the production body. Use it for the www hard challenge (`?t=` script URL) too.

- **The body:** the build's template with fresh times and tid, and its **two checksum signals recomputed for
  `sbsd_o`** (`sbsd_cfi.go`). They are VM checksums over the bm_so cookie, the epoch signal and a hash of all other
  signals (RE_STATE 2026-10-16), so `sbsd_o` must be the session's real `bm_so` (or `sbsd_o` on a challenge). node
  runs the build's own script with that cookie and `Date.now` pinned to the body's epoch (~0.5 s). Any doubt —
  NaN, a key not found, an environment test that failed in node (`Cd` not "") — is a **422 `checksums: …`**, never a
  body with stale checksums. Live 10-17: www challenge accepted 60/60, lookups 192/196 over 200 flows.
  `"cfi": false` in the request (or `GOFAST_SBSD_CFI=0`) sends the uncorrected body — the A/B control only.
- **New builds:** run serve with `GOFAST_SBSD_AUTOLEARN=1` and a key (the request's `x-api-key` header, else
  `$BYPASS_API_KEY`). The first request of an unknown build is answered with bypass.fast's own body, unchanged
  (`"passthrough": true`), and the build is learned from it; later requests of that build make no provider call.
  Learned builds persist in `$GOFAST_SBSD_BUILDS` (default `sbsd_builds.json`). Without autolearn an unknown build
  is a 409. (Plan v5 replaces this provider call with static script reading.)
- **Ambiguous seeds:** when several transpose seeds decode the learning body, the build is settled before any body is
  built: node's own POST and the plaintext it encrypted pick the true seed, and the stored templates are re-decoded
  (log: `SETTLED by node`).
- **Self-check:** every provider body taken in (autolearn, a new page's template) is checked — blank its checksums,
  recompute in node, compare (log: `sbsd cfi self-check … OK | MISMATCH`). `GOFAST_SBSD_CFI_CHECK=1` does the same for
  every request (one extra provider call each). Inputs are saved to `<debug dir>/sbsd_cfi/<build>_<host>.*`.
- Responses are paced 500-900 ms from arrival like a script that collects signals first (`GOFAST_SBSD_DELAY_MS`).
- `level` (0..6) is accepted for experiments; the lab levels stay on /sbsd-experiment. 5 = `device` (level 1 with a
  fresh device per call drawn from the store's templates, `sbsd/device.go`); 6 = `live_retimed` (bypass's live body for
  this page load through level 1's time placement — one provider call per body, research only). The checksum fix
  applies to levels 1 and 5.

## POST /sbsd-experiment — research only: one rung of the SBSD strictness ladder

Not the production SBSD endpoint (that comes after the ladder says what must be reproduced). Request:

```json
{"script": "<base64 of the SBSD script as served>", "script_url": ".../<id>?v=<uuid>[&t=<n>]",
 "level": 1, "learn": [{"script_url": "...", "body": "<a real body of this build>"}]}
```

`level`: 0 replay, 1 fresh (default), 2 fewer signals, 3 scrambled values, 4 renamed. Response:
`{body, postUrl, level, levelName, build, transposeSeed, ver}` — POST `{"body": <body>}` to `postUrl` (the script path,
plus `?t=<n>` only when the script URL carried one). `409` = the build is not learned: pass one real body of it in
`learn` (from a browser or a solver). `422` = the bodies do not identify the build (mixed builds, ambiguous, or no
first post). Learned builds persist in `$GOFAST_SBSD_BUILDS` (default `sbsd_builds.json`). CLI equivalents:
`gofast sbsd learn|inspect|ladder` (RE_STATE 2026-10-01).

**Autolearn** (`GOFAST_SBSD_AUTOLEARN=1`): for an unknown build the server forwards the request to bypass.fast
(`$GOFAST_BYPASS_URL`, default `https://api.bypass.fast/v1/solve/akamai`) with the caller's own `x-api-key` header (or
`$BYPASS_API_KEY`), without the `level`/`learn` fields, learns the build from the real body that comes back, and serves
the requested rung from then on. A response with `"passthrough": true` is bypass's own body, returned unchanged because
that one body did not identify the build yet. When one body leaves the transpose seed ambiguous (lookalike seeds that
decode it too, `altSeeds` in the store) rungs with the same piece count are still served; level 2 (fewer signals) changes
the count, so the server fetches up to four more bodies to settle the seed first.

## Which versions still need the sandbox

Static extraction resolves the common shape. It still refuses, and therefore needs one sandbox call:

- `ver`/`key` when the string-table crack comes out partial;
- `din`/`dvc` on the 9- and 10-check script shapes (the Aq key table mis-parses — see RE_STATE
  2026-09-17).

## Environment

| Variable | Meaning |
|---|---|
| `GOFAST_WRED` | wred binary; default is the vendored `third_party/wred/wred.exe` |
| `GOFAST_NO_WRED=1` | disable the sandbox (then `/sensor-sandbox` behaves like `/sensor`) |
| `GOFAST_HARVEST_DIR` | where sandbox fixtures are written; `off` disables |
| `GOFAST_SANDBOX_PIN=0` | do not pin the caller's script; the sandbox fetches its own (the old behaviour) |
| `GOFAST_SANDBOX_TRIES` | when the pin is missed: solves one request may spend looking for its own script version, default 3 (~25 s each); an off-version solve is cached for that version |
| `GOFAST_PACE_MS` | login-flow response pacing, default 1600 (0 disables) |
| `GOFAST_SCRIPTDATA_CACHE`, `GOFAST_SEED_CACHE`, `GOFAST_DEBUG_DIR` | cache and dump locations |
| `GOFAST_SBSD_AUTOLEARN=1` | learn unknown SBSD builds from one bypass.fast body (key: `x-api-key`, else `BYPASS_API_KEY`) |
| `GOFAST_SBSD_BUILDS` | the SBSD build store, default `sbsd_builds.json` |
| `GOFAST_SBSD_CFI=0` | do not recompute the SBSD checksums (control arm only) |
| `GOFAST_SBSD_CFI_CHECK=1` | per request: also fetch bypass's body and check our checksums against it |
| `GOFAST_SBSD_DELAY_MS` | SBSD response pacing `min-max`, default `500-900`; `0` disables |
| `GOFAST_JSRUN` | the jsrun directory (node oracles), default `jsrun` |
