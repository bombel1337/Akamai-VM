# PROJECT.md — what this repo is for, how it works, and the rules

Read this first in every new session. It is the map; the detail lives in the files it points to.
State as of **2026-11-16**. When the status below changes, update the "Where we are" section here.

## 1. The goal

Run **our own API** that produces the Akamai Bot Manager payloads the app (`zalando-solutions`) needs, with
**no browser and no external provider in production**:

- **`/sensor`** — the `sensor_data` POST bodies that turn the `_abck` cookie from `~-1~` (not cleared) to `~0~`
  (cleared) on accounts.zalando.com login.
- **`/sbsd`** — the SBSD bodies (the `bm_so`/`sbsd_o` challenge, including the www "hard challenge" behind a
  `?t=` script URL), in bypass.fast's request/response shape so the app switches with a URL change.

It started as a replacement for the paid bypass.fast provider. The user's rule since 2026-10-27: **no external API
in production** (no bypass.fast, no autolearn). Ground truth for experiments comes from our own runs
(`gofast flow`) and, when needed, a real Chrome on the user's machine (ghostwire).

The engine is hosted as its own service at **akm.kubap.pl** (keys, attempt/run history, logs, dashboard).

## 2. What is in the repo

| Where | What |
|---|---|
| repo root: [decompiler.js](decompiler.js), [helper/](helper/), [docs/PIPELINE.md](docs/PIPELINE.md) | The original project: a static decompiler for Akamai's stack VM (bytecode → readable pseudo-JS). See [CLAUDE.md](CLAUDE.md). Still useful for reading VM programs. |
| [myflow/babelflow/](myflow/babelflow/) | Earlier JS/Babel deobfuscation + cipher work. Its findings were ported to Go. |
| **[myflow/gofast/](myflow/gofast/)** | **The real work.** Go service + tooling: deobfuscation, static extraction, sensor generator, SBSD solver, `serve`, `flow`, the akm hosted layer. |
| repo root `*.har` | Captured sessions (ours, bypass, real Chrome) used as evidence. Not code. |

Inside `myflow/gofast/`:

| Path | Responsibility |
|---|---|
| `main.go` | CLI entry: `serve`, `flow`, `sbsd …`, `validate`, `vendor …`, `checkstatic`, `parse`, … |
| `serve*.go` | The HTTP API (`/sensor`, `/sensor-sandbox`, `/sbsd`, `/version`, debug routes) |
| `sensor/` | Sensor generator: cipher, grid, profiles, `grid_clone` (the default login sensor), static extraction of a delivery's constants |
| `pipeline/` | Static passes over the obfuscated script (string-table crack, din/dvc prediction) |
| `sbsd/`, `sbsd_*.go`, `sbsdstatic/` | SBSD build store, static learning of new builds, checksum recompute, build checks, doctor |
| `jsrun/` | node/python oracles run per request or per build (`sbsdrun.js`, `sbsdstatic.js`, `sbsdtemplate.py`, …) |
| `akm/`, `serve_akm.go`, `deploy-akm.ps1` | Hosted-service layer: Postgres `akm`, API keys, attempts/runs/logs, embedded frontend |
| `flow.go` | `gofast flow`: runs the app's full Zalando flow against our API and reports results (our measuring tool) |
| `valtable.go`, `valtable_runs.go` | `gofast valtable`: every decoded value ours sent next to bypass's — one flow vs one flow, or (`--runs`) a whole A/B run arm vs arm. How we find WHAT to fix |
| `harcompare.go`, `flowsave.go` | HAR decoding shared by valtable; `flow --save-sensors` layout + `gofast decodeposts` |
| `runs/` | Logs of measured rounds — the evidence behind every claim in PLAN.md |

## 3. How it works (one paragraph per path)

**Sensor (`/sensor`).** The Akamai script for a delivery hides four constants (`ver`, `key`, `din`, `dvc`) plus an
`ajr` head format. gofast reads them **statically** from the script bytes (string-table crack, replaying the
integrity checks), falling back to one local node run of the script (~2–3 s, cached per version), and as a last
resort the wred sandbox (`/sensor-sandbox`, 25–75 s). The body itself is a recorded, cleared real session's grid
re-identified to the caller (`grid_clone,clone_mouse_shift`), encrypted with the v3 cipher (92-char substitution +
LCG keystream, seed from `bm_sz`). The caller must send `userAgent` — Akamai cross-checks the Chrome major against
Sec-CH-UA. Send `"trigger": "submit"` for the sensor posted right before a form submit.

**SBSD (`/sbsd`).** Each SBSD build has ~120 signals. A known build is served from its stored template with fresh
times and its **two checksum signals recomputed** for the caller's `sbsd_o` (node, `sbsd_cfi.go` +
`jsrun/sbsdrun.js`). An unknown build is **learned statically from its script** (~7 s): decode names with the
build's own decoders, map each signal to a donor template by expression, compute the 3 rotating VM tests from their
code, then apply the build's **value encoding** (char-shift encoders, answer codes of 2–4 chars, per-build list
separators). After learning, a background check verifies the build and shows ok/failed on the dashboard.

**Hosted service.** With `AKM_DB_URL` set, `serve` adds keys (`X-Akm-Key`/`x-api-key`), attempt ids, `/v1/report`,
outcome inference from the next `_abck`, a dashboard (Overview/Attempts/Runs/Keys/Builds/Logs/Health) and a canary
health panel. API contract: [myflow/gofast/SERVE_API.md](myflow/gofast/SERVE_API.md).

## 4. Where we are (update this)

State as of **2026-11-16**. (Earlier dated status lines in PLAN.md's 11-11/11-12 block say the lookup-403 cause is
"STILL OPEN" — the 11-12 wave was ONE blocked account, see below. A separate, current lookup-halt investigation is
tracked in [myflow/gofast/HALT_INVESTIGATION.md](myflow/gofast/HALT_INVESTIGATION.md).)

- **Four sensor shape fixes in `sensor/gridclone.go` (11-16, NOT yet live-tested).** Opening-post f3 0 → **2048**
  (Chrome, confirmed by 3 sources); `sww` keys 54 → 28 (the 25 legacy even keys s026–s074 stripped); `sww.ext`
  removed on the clone path (the Chrome HARs of 11-14/11-15 do not send it; caveat: bypass was measured sending
  `ext` on 10-30); `sww.s024` 0 → **300** (from `loginCanonRaw`). Build and targeted tests pass. A/B switch:
  `GOFAST_SWW=legacy` restores the as-recorded `sww`. Live A/B against legacy is required before any deploy.
- **Username-lookup still halts (403) after the clone-clock fix** (drift ≤ 66 ms, `_abck ~0~` by p3, lookup 403 in
  3/3 sessions) — tracked in `HALT_INVESTIGATION.md`. **Ruled out:** submit flag 16384 (a cleared real Chrome on
  macOS uses it too) and the s219–s235 fields (bypass lacks them as well and passes lookup).

- **Sensor + SBSD are at parity with bypass, end to end.** Latest measured A/B (11-13 `runs/liveM`, Chrome 157,
  `--www --alternate --alternate-sbsd`): ours `_abck` by p3 and www hard challenge **accepted**, equal to bypass.
  The 11-12 www-challenge regression is resolved (see next point).
- **The 11-12 SBSD regression is fixed.** Akamai shipped a new SBSD build family (encodes values as 2-char codes,
  joins lists INLINE with per-signal separators `^$!#%`, no global separator constants). Fix: static v8/v9 in
  `jsrun/sbsdtemplate.py` + harvesting the family's real bypass bodies as donors (`gofast sbsd learn --har <run
  dir>`) and serving the real template with per-session device rotation. Live 11-12 23:15: www challenge 9/9, equal
  to bypass. Diagnose any future drift with `gofast sbsd diffref`.
- **The 11-12 app lookup-403 wave was one blocked account** (`igawieczorek…`): 0/6 in `gofast flow` with that email
  vs 10/10 random. Test an account with `flow --email` before blaming the generator.
- **Identity moved to Chrome 157** (`sensor.ChromeMajor`, `chromeUACH["157"]`): 11-12 A-B-B-A measured UA 157 over
  the fork's Chrome_157 TLS at 14/20 lookups vs 156 at 1/20. The app uses the same fork Chrome_157 handshake.
- **A new sensor delivery that static+wred cannot read is unblocked by harvest** (`gofast parse --harvest <run
  dir>`, 11-13): it pools the bypass arms' posts and caches `din/dvc/key/ver` per delivery (by section0), so
  `/sensor` serves it with no wred. ajr still falls to serve's one-time node read.
- **Matcher v9 (11-13):** the static-learning signal matcher (`jsrun/sbsdcrossval.py`) un-crosses two signals of one
  Promise.all group that share all features (Hd302/Hd412, 7814's sN231/sN775) via a group-consistency + index
  tie-break. Fallback-only; same-family class-agreement 94.29%→94.35%.
- **`GOFAST_SBSD_ROTATE` stays off** (opt-in `=1`) until it GENERATES per-session values instead of copying bypass's.
- **Open, non-blocking:** the harvest treadmill — keep running `sbsd learn --har` / `parse --harvest` after flows so
  brand-new builds and deliveries are already learned before customers hit them.
- **Plan v6 steps:** N1 done, N3 done, N2 largely covered by harvest (static+harvest resolves current deliveries), N4
  partly (setCv leak hidden 10-30).
- **Not yet deployed:** the 11-13 build (Chrome 157 + static v9 + harvested 7814) is packed
  (`dist-akm\akm-d48934a-dirty.zip`, passed `sbsd regress`) but not yet on akm.kubap.pl; the hosted build is still
  67083aa (11-01). The 11-16 shape fixes sit on top of that build in the working tree, are NOT in the packed zip,
  and must not be packed until their live A/B is in.

The authoritative, dated status is the top of [myflow/gofast/PLAN.md](myflow/gofast/PLAN.md) (Plan v6 + "Plan v6
progress"). If it disagrees with this section, PLAN.md wins — then fix this section.

## 5. Reading order for a new session

1. This file.
2. [myflow/gofast/PLAN.md](myflow/gofast/PLAN.md) — status lines at the top, then the current plan (v6) and its
   progress. Older plans below are history.
3. [myflow/gofast/SERVE_API.md](myflow/gofast/SERVE_API.md) — API, env vars, hosted service, build debugging.
   - [myflow/gofast/HALT_INVESTIGATION.md](myflow/gofast/HALT_INVESTIGATION.md) — the open username-lookup 403
     (`edge_error: halt`) investigation: fixes applied, what is ruled out, the pending A/B.
4. Only when needed: [myflow/gofast/RE_STATE.md](myflow/gofast/RE_STATE.md) (12k-line research log — search it,
   never read it whole; its last entries are from 10-19, everything since 10-26 is only in PLAN.md "Plan v6"),
   `SBSD_STATUS.md`, `SENSOR_STATUS.md` (each opens with a "Current" summary, then history).
5. History only: `WORKFLOW.md` (the original phase map), and the Aug–Sep one-off docs `CODEX_HANDOFF.md`,
   `CODEX_FIELDSET_FIX.md`, `ACTIVITY_FIX.md`, `FIELDSET_AUDIT.md`, `DIN_PLAN.md`, `VM_RE_PLAN.md`, `BRIDGE_API.md` —
   each marked "Historical" at the top.

## 6. Rules — keep the work safe and the results honest

**Never break the running service or the user's setup**
- **Never start servers or long-running processes** (`gofast serve`, `bridge`, canary schedules). Print the exact
  command with its working directory; the user runs it.
- **Never run live flows yourself either** (`gofast flow`, A/B rounds, `--canary` — they hit Zalando and paid
  bypass.fast). Hand the user the exact commands with `--log runs\<name>.log`; then read the log. (User rule 11-12.)
- **Never commit, push or deploy unless asked.** Deploys go through `deploy-akm.ps1`; the whole zip (exe **and**
  `data\jsrun\`) is extracted on the server. Run `go run . sbsd regress --home akm\data` before every deploy.
- **Secrets stay out of git:** `.env`, `akm/.env`, API keys, `AKM_ADMIN_TOKEN`, `proxies.txt` are gitignored. Never
  print them into docs, logs or commits.
- **No external APIs in production paths** (bypass.fast, autolearn are opt-in research fallbacks only).
- Keep behaviour byte-equal unless the change is the point: `golden_test.go` guards it, `config_test` enforces that
  every knob goes through `akamai/config`.

**Editing on this Windows box**
- Edit files with the Write/Edit tools. **Do not edit source through python heredocs** — python defaults to cp1252
  here and silently corrupts UTF-8 (Go then refuses to build). `python3` does not exist; use `python`.
- In Git Bash, node's `/tmp` and curl's `/tmp` are different folders — use full `C:/…` paths.

**Measuring (how not to fool ourselves)**
- Before blaming the generator for a failed run, **check the exe is fresh**: compare its mtime with the `*.go` files
  and `/version` (`stale`, `jsrunStale`). Rebuild: `go build -buildvcs=false -o <name>.exe .` in `myflow/gofast`.
- A single `_abck` reading means nothing. Live verdicts need `--repeat 3`, interleaved control arms, and a re-run
  with the arm order flipped.
- Grade SBSD by **username-lookup / registrations / www challenge accepted**, never by the `bm_sc`/`bm_s` marker.
- Before concluding anything about sensor field shapes from HAR diffs, check `myflow/gofast/sensor/vendor/` —
  Akamai's own cleared session outranks two HARs that agree.
- `gofast validate` (akamai-v3.fxnatic.dev oracle) finds generator bugs; it is not acceptance (a cleared post scores
  11/13), and it cannot parse non-ASCII (use `--ascii-fold`).
- Diff **structure** (field sets, sizes) before bisecting values.
- A DIFF against one provider flow is not "wrong" (another device, another session). Trust a value-table lead only
  when it holds arm vs arm over many flows (`valtable --runs`) or the vendor fixture agrees with theirs. Don't fake
  counters to close a gap — find the event ours does not send.
- Check the hosted akm's `/version` before measuring against it: it can lag the local code by a day.
- Every result goes into PLAN.md "progress" with the run log under `runs/` that proves it.

## 7. Everyday commands (run from `myflow/gofast`; the user runs the server ones)

```powershell
go build -buildvcs=false -o gofast.exe .   # build
go test ./...                              # tests (akm integration test needs AKM_TEST_DB_URL)
.\serve.ps1                                # USER RUNS: API on 127.0.0.1:18080 (8080 is taken on this PC)
go run . flow --help                       # measured rounds against our API
# A/B for value parity: 10 ours + 10 bypass flows (bypass flows are paid calls; local serve = today's code)
.\gofast.exe flow --flows 20 --parallel 4 --www --sensor ours --sbsd ours --alternate --alternate-sbsd --submit-sensor on --proxy-list proxies.txt --gofast http://127.0.0.1:18080 --save-sensors runs\<name> --log runs\<name>.log
.\gofast.exe valtable --runs runs\<name> --out runs\<name>-table      # -> values.md (leads), values.csv (all)
.\gofast.exe valtable --ours jsrun\debug --theirs their.har --out runs\vt-last   # one flow vs one HAR
go run . sbsd doctor <build> --home akm\data   # why a new SBSD build fails to learn
go run . sbsd regress --home akm\data          # what a jsrun change altered, before deploy
```
