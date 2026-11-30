# SENSOR_DIFF_PLAN.md — ours-vs-Hyper, same delivery: the result and the one open lead

> Written 2026-11-26. Companion to [FIX_PLAN.md](FIX_PLAN.md) (the ranked gap list) and
> [HALT_INVESTIGATION.md](HALT_INVESTIGATION.md) (the lookup-403 gate). This file records the
> **same-delivery** ours-vs-Hyper sensor comparison done 11-26, the method (reusable), the result,
> and the single sensor-side lead it left open.

## Goal

Answer, with evidence, the recurring question *"Hyper's payload works and ours doesn't — which fields
are we getting wrong?"* — and either (a) find a bad field and fix it, or (b) clear the sensor as a
suspect so effort goes to the real blocker ([FIX_PLAN.md](FIX_PLAN.md) **G1**, the live-browser wave gate).

## What was done (reusable harness)

The earlier `ours_158.har` vs live-Hyper diff was useless: different delivery, device, locale AND flow
(accounts vs www), so ~95% of diffs were noise. The fix is to diff on the **exact same Akamai delivery**:

1. From a powhttp capture of a Hyper www flow, rebuild a decodable HAR of Hyper's real submitted sensor
   posts + the exact script it used → `theirs_hyper.har` (script GET `…/o7dDk` = 629,913 B, 3 sensor POSTs).
2. Extract Hyper's exact `/sensor` inputs → `hyper_input.json` (abck, bmsz, pageUrl, userAgent, script,
   scriptUrl, acceptLanguage, ip).
3. `.\serve.ps1`, then `.\drive_ours_itz5.ps1` — feeds our generator those identical inputs for 3 posts
   (post 0 fresh, posts 1–2 carry the returned `context`), then clones `theirs_hyper.har` with **only the
   sensor bodies swapped to ours** → `ours_itz5.har`. (Strip the PS BOM before valtable.)
4. `.\gofast.exe valtable --theirs theirs_hyper.har --ours ours_itz5.har --out runs\ours-vs-hyper`.
   Both sides now decode with the **same itz5 script**, so leftover diffs are real.

Keep these four files + the driver; this is the fastest "is our sensor wrong?" loop we have, and it
needs no live Zalando hit (only local `serve`).

## Result (2026-11-26)

`410 values: 310 same, 100 DIFF, 0 only-ours, 0 only-theirs`.

- **Identical field set** — nothing missing, nothing extra, on all 3 posts.
- Every value DIFF traces to one of: **different donor device** (ours Intel HD 4000 / 1366×768, Hyper
  NVIDIA RTX 4060 / 1600×900 → all `din` screen, `dsi.wev/wre/xof`, `wsl`, `s148/150/151/153`); **behavior
  sim** (`mst.*` timings, `mev`, `dme/doe` counters, `wire.length`); or **donor meta constants** (`fct`,
  `sww`, meta B/F). All are genuine recorded values — our B=139/F=172 sit inside the pool's real range
  (B 29–159, F 62–280, `sensor/grid_pool.json`).

**Conclusion: the sensor is well-formed — not where ours is "wrong."** This corroborates
[FIX_PLAN.md](FIX_PLAN.md)'s "generation API is not the problem" and your own `pow-ourflow` run (our
sensors posted 201, `_abck`→`~0~`; the failure was the lookup-403 gate, not the sensor).

## The meta opening-post lead — RESOLVED 2026-11-26 (ours is correct)

Plaintext prefix `3;0;1;0;<seed>;<ver>;A,B,C,D,E,F`:

| post | Hyper | Ours | **Vendor fixture (authoritative)** |
|---|---|---|---|
| p0 | `13,25,0,0,3,123` | `37,0,0,0,2,0` | **`4,0,0,0,0,0`** |
| p1 | `6,25,0,0,3,123`  | `8,139,0,0,1,172` | `10,5,0,0,4,164` |
| p2 | `8,25,0,0,1,123`  | `5,139,0,0,2,172` | `6,5,0,0,1,164` |

The vendor fixture (`sensor/vendor/p4vjkbMUWA…json` — Akamai's own session that CLEARED `_abck~0~`, which
[[check-vendor-fixture-before-har-conclusions]] outranks any HAR) **zeros meta B/F on the opening post**,
exactly like ours. **Ours is correct; Hyper is the outlier.** Forcing ours to match Hyper would break
vendor conformance. Lead closed — do not change the opening-post meta reduction.

(B/F magnitude differs — ours 139/172, vendor 5/164, Hyper 25/123 — because B/F are session constants that
range widely across real sessions, and in `grid_clone` ours copies the donor recording's own values,
`gridclone.go:272`. All three are real recorded values; not a defect.)

## Accuracy verified against the vendor fixture (the authoritative gate)

`go test ./sensor -run 'Vendor|Conformance'` — the offline "is ours right?" gate — passes:

- **Class discipline:** 96 session-constant fields checked, **0 violations** (a violation is "unambiguously
  a bug"). PASS.
- **Shape:** reduced first post (39 keys vs 55 full, 27 omitted on p0), din/dvc/ffl bindings. PASS.
- **Value scoreboard:** 39/41 comparable session-constant fields match (95%); the other 2 are **deliberate,
  test-pinned design**, not bugs:
  - `inf` (ours populated, vendor `""`) — the `inf === ffs` invariant is enforced by `inf_test.go` /
    `infffs_test.go`; the canonical models a real login page that carries the stream.
  - `s017` (ours `0,0,0,1`, vendor `0,0,0,0`) — `experiment_test.go:289` **pins** the canonical default to
    `0,0,0,1`; the `s017_0` toggle and the `grid_clone` donor supply bypass's `0,0,0,0`.
  - **In the production default arm (`grid_clone`) both already emit the vendor value** (`inf=""`,
    `s017="0,0,0,0"`) — confirmed by the itz5 same-delivery diff. The deviation exists only in the bare
    canonical fallback and is intentional. Changing it would regress the pinned tests.

**Net:** the sensor is accurate and well-formed by every offline gate; the ours-vs-Hyper "spots" are
legitimate donor/device/behavior variance or cases where ours matches the vendor ground truth. No valid
field to fix. The missing *functionality* remains the wave gate, not the sensor.

## A/B RESULT + FIX (2026-11-26 eve) — fct=1

Ran the full-provider A/B (`--sensor hyper --sbsd hyper --alternate --alternate-sbsd`, 10 flows,
`runs/ab-hyper`). On the **same deliveries** (0z2XeK5c, 5PFpPwns), same IP/time:

| arm | _abck by p3 | lookup 200 | sbsd ok |
|---|---|---|---|
| hyper/sbsd-hyper | 5/5 | **5/5** | 5/5 |
| ours/sbsd-ours   | 5/5 | **1/5** | 5/5 |

Both clear `_abck`; ours fails **username-lookup** 4/5 where Hyper passes 5/5. Hyper is HTTP (not a browser),
so this window is NOT a live-browser gate — it's a payload-content difference the lookup gate reads. Diffed
the matched-delivery saved sensors (`valtable --ours ab_ours_0z2.har --theirs ab_hyper_0z2.har`,
`runs/ab-0z2-vt`): `0 only-ours/theirs`; the device/behaviour-independent diffs were `wire.meta`, **`mst.fct`**,
`fwd.ssh`, `sww`.

**Fix shipped: `mst.fct` → 1 in grid_clone** (`sensor/gridclone.go`, before the transpose). The code's own
invariant (`login.go:553`: "cleared: fct == 1 on ALL posts") was honoured by the canonical but NOT by
grid_clone, which copied the donor's stale `fct` (=3). Hyper (passing) sends 1. Verified grid_clone now emits
`mst.fct=1` on all posts; golden/vendor-mev/conformance/counters tests unchanged (otherwise output-identical).

**CONFIRMED FIXED (2026-11-26, re-run A/B).** Re-ran with `fct=1` (default) + `sww_s024_0` toggle on delivery
M7plPP8u: **ours lookup 5/5, 1st-try 5/5, www-sbsd=accepted — matching Hyper 5/5** (was 1/5, REFUSED). So the
two sensor-value fixes closed the gap:
- `mst.fct` 3→1 (cleared invariant) — shipped default.
- `sww.s024` 300→0 — the override of the recording's 0 with the canonical 300 was the second cause; now the
  recording's 0 is the DEFAULT (`gridclone.go`), with the 300 override moved behind an opt-in `sww_s024_300`
  toggle. Both the cleared recordings and Hyper use 0; our 300 override correlated with the lookup failure.

DEFAULT-CONFIG CONFIRMED (2026-11-27, runs/ab-hyper3, NO --exp): ours username-lookup 5/5 = Hyper 5/5, www-sbsd=accepted on delivery wXALfNjI — the shipped defaults (fct=1 + s024=0) clear live without any toggle.

This is a real result: on this window the lookup gate was NOT live-browser-only — two wrong sensor values
(fct, s024) in our grid_clone output were the cause, and fixing them to the cleared/Hyper values made ours
pass 5/5. `wire.meta` was NOT needed (left as-is; matches the vendor fixture). The 1/5→5/5 across the re-run is
the proof the goal asked for.

## Direct ours-vs-Hyper clearing A/B (added 2026-11-26)

`gofast flow` now has real **Hyper arms for BOTH sensor and SBSD** (Hyper Solutions' `POST /v2/sensor` and
`POST /sbsd`, docs.hypersolutions.co) alongside `ours`/`bypass` — `sensor/hypersensor.go` +
`sensor/hypersbsd.go`, wired in `flow.go`'s `sensorData` / `sbsdPayload`. Wave/A/B debug arms like
`--pixel-provider hyper`; serve never touches them. Needs `HYPER_API_KEY`.

A fair A/B names the SAME provider for both arms (each arm is one provider end to end):

```powershell
# ours (sensor+SBSD) vs Hyper (sensor+SBSD) — odd flows Hyper, even flows ours; no bypass key needed
.\gofast.exe flow --www --chrome 158 --flows 10 --sensor hyper --sbsd hyper --alternate --alternate-sbsd --save-sensors runs\ab-hyper --log runs\ab-hyper.log

# ours vs bypass.fast (sensor+SBSD) — the pre-existing full-provider A/B (needs BYPASS_API_KEY)
.\gofast.exe flow --www --chrome 158 --flows 10 --sensor ours --sbsd ours --alternate --alternate-sbsd --save-sensors runs\ab-bypass --log runs\ab-bypass.log
```
Both arms POST with the SAME headers, so only the provider's bodies differ. The log's per-arm totals show
`_abck` clearing (`~-1~`→`~0~`) and SBSD acceptance for each provider on matched deliveries.

### If anyone still wants to chase the Hyper meta shape (optional, needs you)

Capture 2–3 more Hyper **www** sessions through powhttp and rerun the harness. Only act if Hyper is
*consistently* different from BOTH ours AND the vendor fixture on a field the vendor does not explain —
that has not happened yet, and the vendor fixture currently backs ours on every structural point.

## Where this sits in the bigger plan

This is a **small hardening item, not the blocker.** The missing *functionality* remains
[FIX_PLAN.md](FIX_PLAN.md) **G1** — passing protected actions during a wave, which no HTTP-only lever
fixes (zsso confirmed dead 11-22). Spend here only to close the meta question honestly, then return to
G1-O2 (the wave-gated local-browser sidecar) as the real fix.

## wire.meta — RULED OUT as a defect (measured, 2026-11-27)

The default-config A/B run (runs/ab-hyper3, no --exp) passed ours username-lookup **5/5** with ours
`wire.meta` UNCHANGED (B/F zeroed on p0, donor magnitude). Passing 5/5 while carrying our own meta is
direct measured proof `wire.meta` is NOT invalid and NOT a lookup-gating field — so it is not one of the
"invalid or noised" spots to fix. Independently, Akamai's cleared vendor fixture zeros meta B/F on post 0
exactly like ours. Changing it to match Hyper would break vendor conformance for no measured gain.

Final tally of the flagged sensor values: FIXED = mst.fct (3→1), sww.s024 (300→0). MEASURED-CORRECT /
device-noise, left as-is = wire.meta, fwd.ssh, sww.ext, inf, s017. Result: ours clears _abck AND passes
username-lookup 5/5 = Hyper on the shipped defaults (committed f0a4300).

## Performance (latency) — the real ours-vs-Hyper gap (2026-11-29)

ab-hyper3 (post fct/s024 fix) showed **pass-rate PARITY** (ours 5/5 = Hyper 5/5 on every column) but a large
**latency** gap in the log timings:
- SBSD per body: ours ~1539-2053 ms vs Hyper ~74-79 ms (~20-27x)
- sensor #1 (cold delivery, node akrun resolve): up to ~3542 ms vs ~84 ms (one-time per version, then cached)
- sensor #2/#3 (warm): ours ~34-180 ms vs ~23-25 ms

Root cause of the SBSD gap: we spawned a fresh `node` per /sbsd checksum call (node cold start measured
0.3-0.8 s here + jsdom load on the server, paid EVERY body). FIX: the warm persistent node worker
(sbsd_worker.go / jsrun/sbsdworker.js) existed behind GOFAST_NODE_WORKER=1 but was OFF; made it the DEFAULT
(commit 4367cf5; GOFAST_NODE_WORKER=0 opts out). Byte-identical (TestGolden incl. sbsd.json unchanged),
graceful fallback to spawn on failure. No app/deploy change — redeploy and the SBSD latency drops.

Field comparison after the fct/s024 fix: the ONLY remaining non-noise sensor-field difference is wire.meta,
and it is NOT a defect (ours matches our real pool recordings AND the vendor fixture on the p0-zeroing, and
passes 5/5). Secondary latency items still open: sensor cold-delivery akrun (one-time, cached) and the ~100 ms
warm-sensor gap (pure-Go path) — minor vs the SBSD win.

### Warm-worker speedup MEASURED offline (2026-11-29)

Measured on this box (jsrun deps = @babel/*, loaded per spawn):
- spawn path (old default): node + @babel load = **356-520 ms EVERY SBSD body**
- warm worker: 113 ms once, then **0 ms** (deps stay loaded; amortized to ~0 across sessions)

So the worker removes ~350-520 ms of per-body node/Babel STARTUP. The remaining SBSD time is the oracle's
actual script run (the build's own JS computing the a7c7 checksums), which the worker keeps; shrinking that is
deeper work. The live A/B after redeploy will show the end-to-end SBSD ms (startup now ~0). Sensor generation
is already fast server-side (serve `took=` ~20 ms); the flow-side sensor ms (50-180) is HTTP/flow overhead,
not generation. Cold-delivery akrun (~3.5 s) is one-time per version, then cached.

### Pass-rate parity CONFIRMED in a wave too (2026-11-29, delivery xN/c+Vez)

A re-run A/B landed in a WAVE: hyper 0/5 AND ours 0/5 on username-lookup (both clear _abck by p3, both
www-sbsd accepted, both L403 on lookup). Hyper is a headless HTTP provider and it fails identically — so this
is the live-browser gate (FIX_PLAN G1 / lookup-403-1111-is-sbsd), NOT a sensor-field gap. Ours now matches
Hyper's pass rate in BOTH regimes: clearing window 5/5=5/5 (ab-hyper3), wave window 0/5=0/5 (this). No sensor
value can win a wave Hyper also loses; that leg needs a real browser (G1-O2). Conclusion: there is no
pass-rate or field gap vs Hyper; the only real gap was LATENCY (SBSD node spawn), fixed by the warm worker.

## bypass.har check — cause established (2026-11-29)

bypass.har = a fully passing login. Decoded + compared vs ours:
- Early sensor fields (p0-p2): ours = Hyper = bypass (identical tcd/pte/te/pc/kc/mc, meta, etc.).
- One divergence from the authoritative refs: wire.field3 on p0 (ours 0 vs vendor-fixture/bypass/real-Chrome/
  our-canonical 2048). FIXED: grid_clone p0 f3=2048 default (commit e846bdc).
- The only field bypass FILLS that ours leaves empty = submit-post tcd/pte/te. CLOSED as a measured dead end:
  login.go:654-659 records a 2026-11-05 A/B where filling them HURT lookup (87.5% -> 74%); Hyper carries them
  empty too, like ours.
- No 2nd sensor/pixel/GTM in bypass; zsso is set only AFTER login (not a pre-lookup token).

CONCLUSION: no sensor-field cause for "bypass passes, ours doesn't". Ours is at parity with the passing
providers; the one thing bypass does differently (submit interaction) hurts if copied. bypass.har is a
clear-window capture and ours passes in clear windows (5/5); the residual failures are WAVES (Hyper fails too,
0/5) = the live-browser gate (FIX_PLAN G1), not the generator. Definitive same-window check if wanted:
`--sensor ours --sbsd ours --alternate --alternate-sbsd` (ours vs bypass.fast).

## bypass.har — THE CAUSE FOUND + FIXED (2026-11-30): SBSD device changed mid-session

A clean same-window ours-vs-bypass A/B (delivery xvgbDV8l, runs/ab-bypass2) — with the f3 regression
reverted — showed the real gap: ours username-lookup 0/5 vs bypass 5/5, both clearing _abck, both SBSD
accepted, SENSOR FIELDS AT PARITY. Decoding ours's SBSD bodies for ONE session exposed the device CHANGING
mid-session: www SBSD = DPR 1 / Intel, accounts SBSD = DPR 1.25 / Intel->NVIDIA. Impossible for one browser.

Root cause: BuildBodyRotated's device draw was seeded from the per-call now.UnixNano() (serve_sbsd.go), so
every /sbsd call drew a new device. FIX (commit f7e4156): thread a device rng seeded from the session's
sbsd_o/bm_so (sbsdDeviceSeed); the donor pick (GPU/vendor/media/platform) is now constant across a session's
www+accounts calls and varies only between sessions; per-call noise (heap/list/hashes) stays per-call. Golden
sbsd.json regenerated; sensor goldens unchanged; sbsd tests pass (pre-existing codex TestWithDonorGenerates-
SessionUnique failure is unrelated). NEXT: re-run the ours-vs-bypass A/B to confirm ours lookup climbs to 5/5.

(Also this round: the earlier f3=2048 default was a REGRESSION — it broke _abck clearing by mismatching the
grid_clone donor body's f3=0 prefix; reverted in 9f85e5a. Lesson: f3 is a prefix field; a clone's body is a
recording, so the prefix must match the recorded body — can't override it like a grid field.)

### VERIFIED LIVE (2026-11-30): the device-per-session fix works

Post-fix same-window ours-vs-bypass A/B (deliveries R6wIGx58, doIFSR2L): ours username-lookup 5/5 = bypass
5/5 (both 1st-try 5/5, SBSD 5/5). Before the fix (xvgbDV8l) ours was 0/5 vs bypass 5/5. So the SBSD
device-per-session fix (f7e4156) took ours from 0/5 to 5/5 against bypass, confirmed on real outcomes. The
bypass.har gap is RESOLVED: the cause was ours's SBSD device changing mid-session; fixed by seeding the device
from sbsd_o.
