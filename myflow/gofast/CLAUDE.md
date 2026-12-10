# CLAUDE.md — gofast

Our own Akamai Bot Manager v3 `/sensor` + `/sbsd` API generator (Go + a node/python
sub-pipeline). It produces the sensor payloads and SBSD bodies a real browser would,
so a caller app can clear `_abck` and pass protected Zalando actions (login, register,
username-lookup, OTP). **Read this before touching anything.**

---

## Hard rules (these override your instincts — do not relearn them the hard way)

1. **The defect is ALWAYS our generated sensor/SBSD VALUES.** The caller's flow,
   request layer, cookies, TLS, and header order are correct and proven. Never edit
   `flow.go`, the cookie jar, or the request layer to "fix" a failure. Same flow passes
   on Hyper's bodies and fails on ours → the values are wrong, nothing else.
2. **Never run servers or flows.** Print the `serve` / `gofast flow` command; the USER
   runs it and pastes logs. I read the logs.
3. **No external API in production.** `serve` must never call `bypass.fast`. One or two
   CLI calls to it are fine only while debugging, never in the serve path.
4. **A 403/401/429 is NEVER an account flag.** Cause is the flow or bad sensor/SBSD
   values. Never suggest fresh accounts, account reputation, or session age.
5. **It is not a proxy/IP issue.** Ruled out permanently. Never propose it as a cause
   or a test. (Exception: documented per-IP *velocity* rate-limiting on username-lookup
   — a 1-in-3 periodic pattern — which is throughput, not a value defect.)
6. **Status 200/201/202 does NOT mean the values are valid.** Akamai accepts bad
   sensors. Validity = `_abck` clears (ends `~0~...`) AND the protected action passes.
7. **Never edit source via Windows python heredocs** — it silently mangles UTF-8. Use
   the Edit/Write tools.
8. **Commit only when explicitly asked.** Never commit `akm/.env` (secrets) or scratch
   `zz_*_test.go` files. Commits end with the attribution line the session specifies.
9. **Never edit `zalando-solutions/` or `zalando/akamai.go`** — that is the caller app,
   off-limits. If it diverges from a passing `gofast flow`, hand the user a prompt for
   that repo's own session; don't edit it here.

---

## Current status (keep this short; details in the dated memory files)

- Default sensor arm = `grid_clone` (replays a donor recording + patches identity).
- **Sensor adapts PER-DELIVERY (12-10).** The GEN1205 generation is two independent,
  sandbox-detected signals — the doubled sww + `sww.ext` (clears `_abck`) and the
  top-level `s219..s240` block — cached per version (`ScriptData.Gen1205` /
  `ScriptGenV2`). No static env. Needs `GOFAST_SENSOR_AUTOSANDBOX=1` + the wred binary
  on the host, or a fresh GEN1205 delivery is served the wrong (odd-only) sww and
  `_abck` won't clear. Live-proven on deliveries `ECdASLc2` (fixed the 0/3 regression)
  and `UT2Jr45w` (ours 3/3, bypass 1/3). See `SENSOR_STATUS.md` + the
  `gen1205-per-delivery` memory. Validity = `_abck` ends `~0~` AND lookup passes — NOT
  HTTP 200.
- SBSD: static reading of new builds, template-mapped from a real donor; learned on the
  first request and cached, with a warm python worker (sub-1s template step) and a
  self-heal for a new VM opcode the reference build lacks (`resolve_unmapped`). Ceiling:
  a novel opcode that can't be pinned from node still refuses (no in-serve SBSD body
  producer — wred solves the sensor only). See `SBSD_STATUS.md`.
- Known ceiling: under a Zalando "wave", protected actions can be **live-browser-only**
  — real Chrome feeds a 2nd Akamai sensor inside a GTM service-worker iframe; a headless
  caller feeds one. That is not fixable in our values. See `HALT_INVESTIGATION.md`.
- Debug method of record when a delivery stops clearing: same-delivery A/B vs bypass
  (`flow --alternate --save-sensors <dir>` → `decodeposts <dir>`), diff the grids.

---

## Architecture

```
caller app ──HTTP──> gofast serve ──> /sensor  (static+node | context | grid_clone)
                                   └─> /sbsd    (static reading of the build)
```

| Area | Path | Does |
|------|------|------|
| API endpoints | `serve.go`, `serve_sbsd.go` | `/sensor`, `/sbsd`; applies `withTrigger` f3 flags |
| Sensor gen | `sensor/` | `generate.go`, `gridclone.go`, `scriptgen.go`, `mouse.go`, AJR encoders |
| SBSD gen | `sbsd_static.go`, `sbsd_cfi.go`, `sbsd_builds.json` | static read of the build + checksums |
| Our flow runner | `flow.go` | end-to-end test harness (shop → sso → scripts → consents → sensor loop → lookup) |
| Hosted service | `akm/` | akm.kubap.pl: db, admin API, attempt recording, deploy |
| node/python | `jsrun/` | checksum + seed resolution the static path hands off to |

**f3 (4th prefix field):** `serve`'s `withTrigger` sets it — `submit`=16384,
`field-open`=32768. The caller must NOT patch f3 itself; `grid_clone` donors carry
their own f3 and clear with f3=0 on the opener.

---

## How we debug (the method that actually works)

1. **Same-delivery A/B.** Generate ours and Hyper's sensor for the SAME delivery, diff
   field by field. This is how the two bad grid_clone values (`mst.fct 3→1`,
   `sww.s024 300→0`) were found and fixed (1/5 → 5/5). `flow` has `--sensor`/`--sbsd`
   hyper arms for this.
2. **Vendor fixture first.** `sensor/vendor/` is Akamai's own cleared session and
   outranks any HAR diffing. Check it before drawing conclusions from a HAR.
3. **realbrows.har** is the real-browser ground truth for correct values.
4. **Check the binary is fresh** — compare the exe mtime against the `*.go` mtimes;
   source is sometimes edited after the last build.
5. For a failed hosted attempt: admin token in `akm/.env` →
   `/admin/api/attempts/{id}/failure`, re-fetch scriptUrl, reproduce with `gofast prime`.

---

## Run it (print these; the user runs them)

```sh
go build -o gofast.exe .          # always rebuild before a flow
gofast serve                      # local API on :18080
gofast flow --n 10                # 10 plain flows against the local API
gofast flow --n 10 --otp --emails # lookup + OTP arm
gofast validate                   # offline oracle (needs matching script source)
```

Use `AKM_REMOTE=https://akm.kubap.pl` (or `--gofast <url>`) to point a flow at hosted.

---

## Reference docs (read on demand, not up front)

`PLAN.md` (SBSD plan v5) · `ROADMAP.md` (self-sourced + self-healing goal, NOT 100% RE) ·
`HALT_INVESTIGATION.md` (the live-browser-only ceiling) · `SBSD_STATUS.md` ·
`SENSOR_STATUS.md` · `SERVE_API.md` · `RE_STATE.md` (offline sensor RE resume point).
