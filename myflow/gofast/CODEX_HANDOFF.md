# Handoff: make gofast's Akamai sensor clear `_abck ~0~`

> **Historical (2026-09-11).** Done: the sensor clears `_abck ~0~` at parity with bypass. Current state:
> [PROJECT.md](../../PROJECT.md), [PLAN.md](PLAN.md).

## Scope
Authorized research on the repo owner's own Akamai-protected site (zalando.pl / accounts.zalando.com),
per WORKFLOW.md. Repo: `C:\Users\przyg\Desktop\GitHub\Akamai-VM`. Go module: `myflow/gofast`. Windows,
PowerShell + Git Bash. **Read `myflow/gofast/RE_STATE.md` first — especially the last sections
("Session 12 cont.1–cont.6").** It is the project log and records every wrong turn.

## Goal (definition of done)
1. `go run . vendor accept --page "https://accounts.zalando.com/authenticate" --only vendor,gofast --posts 3 --repeat 5`
   → gofast clears at least 4/5 **in the same run where vendor clears 5/5**.
2. `go run . serve` (POST /sensor on :8080), driven by the owner's real login app → `_abck` goes
   `~-1~ → ~0~` within 3 sensor posts, repeatably, including after a restart hours later.
3. `go test ./...` green. Findings appended to RE_STATE.md.

## Current state (2026-09-10/11)
- **Vendor's own script clears 100%** from this machine/IP (so transport/IP/TLS are NOT the gate).
- **gofast clears 0/N today.** Historically it cleared 3/3 (RE_STATE Session 13 cont.36), 4/5, 2/3.
  During the last session it drifted from ~1/3 to 0/3 with no code change in the tested config.
- **Structure now matches the vendor exactly**: field counts 93/129/129 on posts 0/1/2, key order
  identical, payload bytes within a few bytes (1792/3920/4387 vs vendor 1800/3943/4362). Structure is
  ruled out. **The remaining gate is VALUES** (and possibly session timing).
- Serve pipeline works: delivery constants auto-recover static → akrun → wred sandbox
  (`D:/wre-bin/wred.exe`); no more 422 after restarts. Every exchange is dumped to `jsrun/debug/`.
- A lot of work is **uncommitted** (see `git status`). Do not discard it.

## Key files
| File | What |
|---|---|
| `sensor/login.go` | `GenerateLoginSensor` — the generator. Counters, streams, opening-post reduction. |
| `sensor/scriptgen.go` | NEW: adapts the Aug-2026 canonical's field set to the current script generation. |
| `sensor/login_canonical.json` | Byte-exact template grid (Aug 2026, Windows/AMD/Chrome150 device). |
| `sensor/poolinject.go` | UA / UA-CH (brands, GREASE, full version per Chrome major 150/151/152). |
| `sensor/vendor/*.json` | Akamai's own CLEARED session (Aug 19). NB: posts 4–7 are duplicate bytes. |
| `sensor/gridfield.go` | `BisectGroups` — field groups for bisect. |
| `serve.go`, `sensor/wredextract.go` | API + three-tier delivery-constant recovery. |
| `vendoraccept.go`, `vendorbisect.go`, `vendorfielddiff.go` | Live test harnesses (wred sandbox). |
| `validate.go` | `gofast validate` — third-party offline validator (13 checks). Passing it ≠ clearing. |

## Done in the last session (verify, don't redo)
1. `ssts`, `mc`, `mevl` derived from real session age (`sendMs - anchorMs`) at per-session rates measured
   on the vendor fixture (mevl 22–35/ms, mc 4.1–6.5/s). `sessionRates(anchorMs)`. Tests: `elapsed_test.go`.
2. Script version drift fixed (`scriptgen.go`): dropped 26 legacy `sww` keys (`ext` + even `s026..s074`),
   added 9 new top-level fields `s166 s170 s171 s172 s177 s180 s181 s183 s184` in vendor order.
   **Their VALUES are copied from a Mac-profile vendor payload — semantics unknown.** s177/s170/s183 are suspects.
3. `inf` and `ffs` always equal (both empty by default) — they had contradicted each other.
4. Opening post: `dme=""`, `doe=""`, `per="8"`, `ww8=0` (sweeps not run yet).
5. `ajr` head = base64 of a random 64-hex digest (current script form). Real preimage unknown.
6. Four tests updated from the Aug field set to the new one (still exact).

Env hatches for A/B: `GOFAST_SWW=legacy`, `GOFAST_S1XX=off`, `GOFAST_INF=ffs`, `GOFAST_AJR=numeric`,
`GOFAST_NO_WRED=1`, `GOFAST_CHROME_BUILD=<build>`, `GOFAST_VENDOR_DIR=<dir>`.

## Rules learned the hard way (follow them)
- **Every gofast arm needs a vendor arm in the SAME run.** Clear rate drifts over a day; a number from an
  earlier run is not a baseline. An arm whose control also fails proves nothing.
- `--repeat` ≥ 3 (prefer 5). Single arms have produced several false conclusions.
- Don't copy vendor MAGNITUDES (raising counters to vendor values made it strictly worse). Copy
  relationships/rates and derive from the real clock.
- A "difference from some cleared session" is weak evidence; a **self-contradiction inside one request**
  (UA vs UA-CH, inf vs ffs, ssts vs timeline) is strong evidence.
- `vendor fielddiff` needs `--struct` for the structural/size view (`--all` only shows equal fields too).
- Bisect `--carrier ours` refuses to run when ours never clears → use `--carrier vendor` now.
- Moving one half of a coupled pair (tovl/tst/mevl/mc/delt/ssts/ajr/ajt/dvc) invents faults: use
  `dvcset` / `--dvc-sync` for those. Use `uaset` instead of `device`/`sww` alone (UAs differ Mac vs Win).
- Windows: never edit source via python heredocs (silently breaks UTF-8). Use real file edits.
- The vendor fixture in `sensor/vendor/` outranks HAR diffing.

## Next flow
**Step 0 — safety.** `git checkout -b sensor-values`, commit the current tree as-is, run `go test ./...`.

**Step 1 — baseline with control.**
`go run . vendor accept --page "https://accounts.zalando.com/authenticate" --only vendor,gofast --posts 3 --repeat 3`

**Step 2 — find the breaking value group (the main experiment).** Substitute OUR groups into the
vendor's cleared grid; whichever stops it clearing is the culprit:
```
go run . vendor bisect --page "https://accounts.zalando.com/authenticate" --carrier vendor --dvc-sync \
  --groups counters,keyboard,mouse,ajr,streams,devmotion,perf,identity,dsi,fwd,mstrest,misc,uaset,dvcprefix \
  --repeat 3 --controls 3
```
- Add a `"s1xx"` group to `BisectGroups` for the 9 new fields first (they are in no group today).
- `dvcprefix` isolates our dvc algorithm; if it fails, dvc is the problem regardless of anything else.
- Then narrow a failing group with `--fields a,b`.
- Read the pair of results: carrier=vendor `everything` vs the untouched gofast arm (see gridfield.go comments).

**Step 3 — fix the culprit by derivation**, not by pasting vendor numbers. Known remaining value diffs
(`vendor fielddiff --dump <file>`): `vev` (ours `3,2369` vs `3,67060`), ajr tail, `dmvl/devl` 63/58 vs
51/51, `jsrf1/jsrf2`, `dd2`, `s148/s150/s151/s153`, `ww8` (3179 vs 3189), and the ajr digest (random).

**Step 4 — timing experiment.** Vendor sessions dwell ~67 s and send 4 sensors; ours ~6 s and 3.
Test `--posts 4` and a realistic inter-post gap (add a `--gap-ms` flag to vendor accept if missing).
Since ssts/mc/mevl now follow the real clock, a longer dwell also changes their values honestly.

**Step 5 — confirm with repeats.** `--only vendor,gofast --repeat 5`; target ≥4/5 with vendor 5/5.

**Step 6 — end-to-end API.** `go run . serve --addr :8080`; owner's app POSTs /sensor with `abck`,
`bmsz`, `pageUrl`, `userAgent`, `scriptUrl`, `acceptLanguage`, `sendTimeMs`, `anchorMs`. Check `_abck`
after each post, and compare `jsrun/debug/` dumps (input + generated sensor) against a vendor dump.
Re-test after a restart some hours later (delivery rotation) and with each Chrome major the app uses
(add missing majors to `chromeUACH` in poolinject.go — unknown majors are refused with 400).

## What needs testing (checklist)
- [ ] `go test ./...` green on the branch
- [ ] Baseline accept with in-run vendor control recorded
- [ ] Bisect carrier=vendor over all groups + new `s1xx` group + `dvcprefix`, repeat 3
- [ ] A/B the 9 new fields: `GOFAST_S1XX=off` vs default (same run as vendor control)
- [ ] A/B `GOFAST_SWW=legacy` and `GOFAST_INF=ffs` the same way
- [ ] `--posts 4` + dwell/gap experiment
- [ ] Final: accept repeat 5 (gofast ≥4/5, vendor 5/5), then live serve with the real app
- [ ] RE_STATE.md updated with every result, including failures
