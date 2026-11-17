# `gofast serve` — /sensor, /sensor-sandbox and /sbsd

> This doc is the HTTP API only. For the CLI (compare ours-vs-bypass, harvest, SBSD/sensor tooling, flow) see
> **[TOOLS.md](TOOLS.md)** — e.g. `gofast valtable --runs` / `harcompare` / `sbsd diffref` are the "is ours right?" tools.

`/sensor` and `/sensor-sandbox` share one request and response shape. They differ only in how a script version's
constants (`ver`, `key`, `din`, `dvc` and the `ajr` head format) are resolved on the FIRST request of a session.
Both build the sensor with gofast's own generator, so both return the same Windows/AMD sensor. `/sbsd` (below) is
the SBSD solver, in bypass.fast's shape.

Start it with the launcher (clears stale `GOFAST_*` variables, rebuilds a stale exe, checks node/python):

```powershell
.\serve.ps1            # 127.0.0.1:18080; new SBSD builds are learned from the script itself, no bypass key
.\serve.ps1 -Bypass    # plus bypass.fast as a fallback for builds the script reader cannot read ($env:BYPASS_API_KEY)
.\serve.ps1 -Keep      # keep the GOFAST_* variables set in this window (experiments)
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
  carry section0 as a string at all; and **the transpose seed alone** when static found section0, din and dvc but
  no seed (10-27, delivery u1sJqjCE…);
- **the ajr head format** — read off the payloads the script itself builds, when the static reader does not
  know that version's spelling. Set `GOFAST_AKRUN=0` to forbid node; those versions then answer 422.

If it still cannot resolve a version it answers **422** naming what is missing:

```
cannot resolve delivery constants [din dvc] from the script alone; call /sensor-sandbox once for this
script version (it caches them for /sensor), or supply `scriptData` or `refSensor`
```

The unresolved script is saved to `jsrun/_unresolved_script.js`. `GOFAST_SAVE_SCRIPTS=<dir>` saves EVERY delivery
it is handed (named by hash) — use it to keep a version that served fine so it can be compared later.

### The sensor sent as a form is submitted: send `"trigger": "submit"`

Chrome flags the accounts sensor it sends as a form is submitted (right before the credentials POST or
username-lookup) with 16384 in the 4th prefix field: `3;0;1;16384;…`. Every other accounts post carries 0 (2048 on
the page's opening one). Ask for that post with `"trigger": "submit"` and the answer carries the flag; without it,
the field is what the session's generator chose. Unknown triggers are a 400.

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

### Controlled clone clock comparison (2026-11-12)

The first `/sensor` request can set `"experiment":"clone_mouse_shift,clone_realtime,grid_clone"`.
This opt-in arm retimes the recording onto `sendTimeMs - anchorMs`, preserves event timestamps already
published in previous snapshots, and updates the stream accumulators, dates, ajr and dvc together.
Quiet continuation posts advance to the real send time. The experiment and its time mapping persist
in `context`; start a new context for the control arm (`clone_mouse_shift,grid_clone`).

The default remains the recorded-clock arm until a controlled target acceptance test validates the change.
Send each body immediately after the API response; supplied `sendTimeMs` must describe the actual intended
send, and it must not move backwards. Unsupported recordings/ajr formats refuse instead of silently changing
to a synthesized device. This arm does not add the ten missing newer collector fields.

Source-level validation and the offline replay of the captured request spacing are in
`../../artifacts/verification/body-audit-1112/CLOCK_FIX.md` (local diagnostic artifact).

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
- **New builds (default since 10-19): learned from the script itself.** The first request of an unknown build
  learns it statically in ~7 s (node constants + `jsrun/sbsdstatic.js` + `jsrun/sbsdtemplate.py`): names decoded
  with the build's own decoders, each signal mapped to a donor template by expression, the 3 rotating VM tests
  computed from their code, then the build's value encoding (char-shift encoders, 2–4-char answer codes, per-build
  list separators; "static v2"–"v5", PLAN.md Plan v6). A build that cannot be read answers **422** naming why, and
  is listed under "failed builds" on the Builds tab. After a learn, a background check (`sbsd_check.go`) stores an
  ok/failed verdict with the build. Learned builds persist in `$GOFAST_SBSD_BUILDS` (default `sbsd_builds.json`).
  `GOFAST_SBSD_STATIC=0` turns this off (an unknown build is then a 409).
- **No external API in production (10-30).** serve calls no solver unless `GOFAST_DEBUG_EXTERNAL=1` is set for a
  debugging session (startup prints `external solver APIs: off (production)`); every provider call of serve goes
  through `forwardToBypass`, which refuses otherwise. Autolearn, level 6, variants and `GOFAST_SBSD_CFI_CHECK` all
  need it. Comparing against bypass is done from the CLI with 1-2 requests (`gofast sbsd reference <build>`,
  `gofast flow --sbsd bypass`), never by the server.
- **bypass.fast autolearn (debugging only):** with `GOFAST_DEBUG_EXTERNAL=1`, `GOFAST_SBSD_AUTOLEARN=1` and a key
  (the request's `x-api-key` header, else `$BYPASS_API_KEY`) a build static learning refuses is answered with
  bypass.fast's own body, unchanged (`"passthrough": true`), and learned from it.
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

Static extraction resolves the common shape, and one local node run fills section0, the transpose seed, a missing
key (when ver, din and dvc are known) or the ajr format. What is left goes to the sandbox. Survey of 12 captured
versions (10-26, PLAN.md Plan v6 N2): static read 1 fully, 2 partly (ver/key right, din/dvc not), 9 not at all —
"section0 not recovered", "no accumulator", "integrity checks not solvable". N2 (in progress) re-runs that survey
over `akm\data\captures\sandbox`, buckets the failures and fixes them by bucket; the sandbox stays the fallback
until it reads 12/12.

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
| `GOFAST_DEBUG_EXTERNAL=1` | debugging only, never in production: lets serve call bypass.fast at all (off = every provider call refused) |
| `GOFAST_SBSD_AUTOLEARN=1` | with `GOFAST_DEBUG_EXTERNAL=1`: learn unknown SBSD builds from one bypass.fast body (key: `x-api-key`, else `BYPASS_API_KEY`) |
| `GOFAST_SBSD_STATIC=0` | do NOT learn unknown SBSD builds from the script. Default since 10-19 (Plan v5 S5): an unknown build is taken from `sbsd_builds_static.json` if an A/B round learned it, else learned from the script alone (~7 s, node + python) into the main store; a build it cannot read answers 422, or goes to bypass when `GOFAST_SBSD_AUTOLEARN=1` is also set. No bypass key needed |
| `GOFAST_SBSD_STATIC_DIR`, `GOFAST_PYTHON` | static-learning donor reads (default `sbsdstatic`), the python with numpy/scipy (default `python`) |
| `GOFAST_SBSD_BUILDS` | the SBSD build store, default `sbsd_builds.json` |
| `GOFAST_SBSD_CFI=0` | do not recompute the SBSD checksums (control arm only) |
| `GOFAST_SBSD_CFI_CHECK=1` | per request: also fetch bypass's body and check our checksums against it |
| `GOFAST_SBSD_DELAY_MS` | SBSD response pacing `min-max`, default `500-900`; `0` disables |
| `GOFAST_JSRUN` | the jsrun directory (node oracles), default `jsrun` |
| `GOFAST_CHROME_LOOKUP=0` | do not learn unlisted Chrome majors. By default a major missing from `sensor.chromeUACH` is learned on first use: its brands come from chrome's own rule, and its build is the newest stable one in Google's release history (cached in `GOFAST_CHROME_BUILDS`, default `sensor/chrome_builds.json`). A major with no stable release yet still answers 400 |

`gofast serve --print-config` lists every knob with its value or default and meaning. The startup log names the
knobs that are set, plus any `GOFAST_*`/`AKM_*` variable that nothing reads.

## Hosted service (akm.kubap.pl)

When `AKM_DB_URL` is set, `serve` wraps the engine in the akm layer (package `akm/`, deploy with
`deploy-akm.ps1`). The request and answer shapes above do not change, apart from these additions:

- **Auth.** `/sensor`, `/sensor-sandbox` and `/sbsd` need a registered key, sent as `X-Akm-Key` or as
  `x-api-key` (what the app already sends: its `AKAMAI_API_KEY`). On the frontend's Keys tab, keys are
  generated, or an existing one is registered by pasting it into "Secret". A missing, unknown or revoked key gets 401, and going over the key's per-minute limit gets 429.
  `AKM_ALLOW_LOCAL=1` lets 127.0.0.1 call without a key when the call does not come through Caddy.
- **`attemptId`** is added to every JSON answer, and is also sent in the `X-Akm-Attempt` header.
  `X-Akm-Run: <run uid>` groups calls into a run. `X-Akm-Mode` and `X-Akm-App` label it.
- **`POST /v1/report`** `{"runId","attemptId","kind":"sensor"|"sbsd"|"challenge"|"run","passed":bool,"detail"}`
  records the app's verdict. A `run` report also fills in the run's calls that nobody reported on. Reports do
  not count against the rate limit.
- **Outcome without a report.** On a sensor session, the next post's `_abck` decides the post before it:
  `~0~` means cleared, `~-1~` means not cleared. Calls still pending after 2 h become `unknown`.
- **Refused calls** (non-200) keep their request without cookies under `AKM_DATA_DIR/failures/<id>.json`.
  The script is stored once per hash under `failures/scripts/`.
- **Research routes** (`/sbsd-experiment`, `/diff`, `/release`) are open only to the admin or to this machine.
- **Frontend** at `/` (sign in with `AKM_ADMIN_TOKEN`), with tabs for Overview, Attempts, Runs, Keys, Builds,
  Logs and Health. It updates live over server-sent events.
- **Builds tab check (Plan v6 N1).** Every statically learned SBSD build shows its background check (ok / failed,
  the problems on hover); builds static learning refused (`sbsdstatic/failed.json`) are listed first. A failed check
  also writes an ERROR line to the Logs tab.
- **Canary (Plan v6 N3).** `gofast flow --canary` (8 all-ours flows on 2 workers, `canary.ps1`, scheduled by the
  user) files runs with mode `canary` and per-step events (`sensor`, `lookup`, `challenge`). The Overview's
  "Health check" panel shows the last round's and the 24 h rate per step, red under 80 % (sensor/lookup) or 50 %
  (challenge), and "not run for over 2 h" when the canary stopped.

| Variable | Meaning |
|---|---|
| `AKM_DB_URL` | Postgres URL of the `akm` database; migrations run at start |
| `AKM_ADMIN_TOKEN` | frontend sign-in, at least 12 characters |
| `GOFAST_HOME` | the folder serve works in (jsrun/, stores, dumps, failures/). Default: `data\` beside the exe if it exists, else the exe's folder (the repo layout). A relative value is resolved from the `.env`'s folder. serve changes into it at start, so pm2's working folder does not matter |
| `AKM_DATA_DIR` | where `failures/` goes, default HOME |
| `AKM_HISTORY_DAYS` | retention of attempts, runs and logs, default 30 |
| `AKM_ALLOW_LOCAL=1` | loopback calls without a key |
| `AKM_ENV_FILE` | the KEY=VALUE file read at start. Default: `.env` beside the exe, else `.env` in the working folder. The real environment wins |
| `AKM_REMOTE` | the hosted server, e.g. `https://akm.kubap.pl`: `gofast flow` solves on it (with `AKM_KEY`) and files every flow as a run; `gofast sbsd pull` downloads from it (with `AKM_ADMIN_TOKEN`) |

## When a new SBSD build fails to learn

The attempt's drawer on the frontend shows a "Debug this build" block for a refused `/sbsd` call. It has the
build's folder as a zip (`GET /debug/sbsd/<build>.zip`, admin only) and the commands to replay it. In the repo:

```
go run . sbsd pull d7b95d202760 --home akm\data      # the server's folder -> akm\data\sbsdstatic\learned\<build>\
go run . sbsd doctor d7b95d202760 --home akm\data    # every learn step with timings, the first failure + a hint
go run . sbsd regress --home akm\data                # after a fix: which other builds now read differently
```

`doctor` and `regress` run the repo's `jsrun\` (the copy being edited), not the one in `--home`. `doctor` works in
`<build>\doctor\`, so the server's own reads stay as they were. It runs the constants (node), the static read
(with how many strings did not decode, and the name arrays it dropped: the sign of a decoder trap), the template,
and the checksum oracle on that template. A build learned before 10-27 has no `meta.json`, so pass
`--url <script url>` for it. `regress` should show only the builds the fix was meant for. Then deploy.

## When a build learns but its bodies are refused (www hard challenge bm_sc=3)

Every check passing does not mean the template is right: on 10-29 the 126-signal builds learned fine and the www
challenge refused all of them (0/12). Get two real bodies of the build and serve them:

```
go run . sbsd reference <build> [<build>...] --push --home akm\data   # bypass.fast, current Chrome; --push -> the hosted store
```

It writes `<build>\reference.json` (the real template) and `reference.har` (`gofast sbsd bodies --out <dir>
reference.har` decodes it), and `--push` hands the bodies to the server's `/sbsd` as `learn`: the store then serves
the real template (`from: serve: learn on request`) and keeps it as a donor for the next builds' static learning.
Diff `<build>\doctor\template.json` against `reference.json` to see what the static path got wrong.

## A new Chrome release

bypass.fast (and Akamai) want a current Chrome: with 154 on 10-29, bypass answered new SBSD builds with
`sbsd_missing_signals`; with 156 it answered. One release is set in one place:

1. `sensor/poolinject.go`: add the major to `chromeUACH` (full build + brand list — read off one real body:
   `jsrun/sbsddevices.py` prints `data.uad.uaFullVersion` / `brands`; the brand order follows chrome's rule, see
   the comment there) and set `ChromeMajor`.
2. `gofast flow` takes its UA and `Sec-CH-UA` from it (`sensor.ChromeUA`, `sensor.SecChUaFor`); the sensors' UA-CH
   follow the request's UA. The app's `utils.UserAgent` / `utils.SecChUa` must move with it.
3. `go test ./sensor -run 'UACH|SecChUa|Brands|Chrome'`.
