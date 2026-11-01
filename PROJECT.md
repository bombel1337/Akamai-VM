# PROJECT.md — what this repo is for, how it works, and the rules

Read this first in every new session. It is the map; the detail lives in the files it points to.
State as of **2026-10-31**. When the status below changes, update the "Where we are" section here.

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

- **Sensor:** at parity with bypass on pass rate. Accounts `_abck` cleared 29/30 by p3 (10-30 night).
- **SBSD:** fully ours. Static learning is the default (builder v7); www hard challenge **7/7** (10-30, after the
  winter-time fix and the Chrome-156 bodies).
- **Lookups:** 28/30 first try; the 2 left are a 403 `halt` on all 3 attempts (not UA-CH, cause open).
- **Current work (10-31): value parity.** Pass rates hide what still differs, so we list every value our bodies send
  that bypass's never do: `gofast flow --alternate --alternate-sbsd --save-sensors <dir>` (10 ours + 10 bypass flows),
  then `gofast valtable --runs <dir> --out <table>` and go through `values.md` lead by lead. First 10 vs 10 (runs\vt-ab1031,
  pass rates tie) left five leads: SBSD net signal rtt 0 vs -1; one frozen SBSD device on every session; Chrome patch
  pinned at .48; sensor p0 `mst.delt` 38–56 ms vs 1–5; no key events on the login submit sensor. The first three
  are fixed in code (11:12: a real bypass device + Chrome patch on every SBSD body, `sbsd/donor.go`; the sensor's
  patch per session). **The first live run with them regressed (ours 4/10 cleared vs 10/10, runs\vt-ab1031c)**;
  attributing it with `GOFAST_SBSD_ROTATE=0` is the next step, and ROTATE=0 is the safe setting until then.
  Resolved 10-31: the regression was the grid pool's first-post TIMING, not the sensor body. Half the 216-pool
  recordings (the older fpc-4533 captures) sent their first sensor post 37–61 ms after the anchor; bypass sends it in
  0–5 ms, and on a cold A/B every ours flow that drew a slow one was refused while the fast ones cleared. Fix:
  `clonePick` draws only `goodClones` (first post ≤10 ms). Cold A/B at n=50 (vt-ab1031k): ours `_abck` by p3 **50/50,
  lookups 43/50 — at/above bypass (46/50, 41/50)**. The ~85% lookup ceiling hits both arms (environmental, not an
  ours gap). Regression fully resolved; ours ≈ bypass end to end. Fix committed ad8a4bf and DEPLOYED to
  akm.kubap.pl (build 67083aa); verified live at 50-each (ours `_abck` 47/47, lookups 40/47 vs bypass 42/50, 37/50).
  `GOFAST_SBSD_ROTATE` stays off. See PLAN.md "10-31". Details and the exact commands: PLAN.md "10-31" → "Run vt-ab1031 done"
  and "Fixes for leads 1–3".
- **Plan v6 steps:** N1 done, N3 done, N2 in progress (static `/sensor` for every captured script version), N4 partly
  (setCv leak hidden 10-30; the remaining node-mock answers are the SBSD leads above).

The authoritative, dated status is the top of [myflow/gofast/PLAN.md](myflow/gofast/PLAN.md) (Plan v6 + "Plan v6
progress"). If it disagrees with this section, PLAN.md wins — then fix this section.

## 5. Reading order for a new session

1. This file.
2. [myflow/gofast/PLAN.md](myflow/gofast/PLAN.md) — status lines at the top, then the current plan (v6) and its
   progress. Older plans below are history.
3. [myflow/gofast/SERVE_API.md](myflow/gofast/SERVE_API.md) — API, env vars, hosted service, build debugging.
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
