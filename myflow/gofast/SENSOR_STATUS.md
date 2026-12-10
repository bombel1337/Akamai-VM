# Sensor (`_abck`) status: what stands between us and a working API (2026-10-04)

> **12-10: GEN1205 is TWO independent per-delivery signals, auto-detected in the sandbox — no static env.** The
> generation varies per delivery (Akamai serves mixed rotations), and the obfuscated script hides the field set,
> so it cannot be read statically — serve classifies each login delivery ONCE from a wred-sandbox sensor and
> caches the verdict (`ScriptData.Gen1205Known` → `scriptdata_cache.json`); every later request on that version
> adapts with no sandbox call and no static flag. The two signals are read and APPLIED INDEPENDENTLY (this is the
> key correction — an earlier note required both together, which mis-classified a real delivery):
> - **doubled sww + `sww.ext`** — every even member `s026..s074` repeats its odd twin. This is the marker that
>   governs whether `_abck` CLEARS. Detected by sww `s026` alone (`gridIsGen1205`); drives `expandSwwPairs` +
>   `sww.ext`; resolved by `sensor.gen1205For(sd)` (`GOFAST_GEN1205=on|off` debug override only).
> - **top-level `s219..s240` block** — a SEPARATE feature some GEN1205 deliveries carry and some do NOT. Detected
>   by top-level `s219` (`gridHasScriptGenV2`); drives `addScriptGenV2Fields`; resolved by `scriptGenV2For(sd)`
>   (`GOFAST_SCRIPTGENV2` debug override). `sww.ext` is owned by `addCurrentGenFields` (the sww feature), NOT by
>   `stripScriptGenV2Fields` — decoupling them was the 12-10 fix.
>
> Wiring: `sensor/gen1205detect.go` (`DetectGen1205FromPayloads` returns both), `deliveryFromSandboxPayloads` sets
> both on every sandbox solve, `serve.go` classifies once per version (gated by `GOFAST_SENSOR_AUTOSANDBOX=1` + a
> wred binary; without the sandbox the verdict stays false and serve WARNS loudly on a login flow). **Live fix
> (commit 45f6193, deployed to akm):** a same-delivery A/B vs bypass on delivery `ECdASLc2` found ours `_abck`
> 0/3 vs bypass 3/3 — ours was serving odd-only sww on a GEN1205 delivery because the old AND-both predicate
> mis-classified it (it had the doubled sww but NO `s219`). After the split, a later live run (delivery
> `UT2Jr45w`, a non-GEN1205 one) had ours clear `_abck ~0~` 3/3 and lookup200 3/3 (bypass 1/3 — it over-sends the
> doubled sww there), confirming ours adapts per delivery. Only these two deliveries are live-proven; broader
> coverage accrues as deliveries rotate. See the `gen1205-per-delivery` memory. Companion SBSD notes: `SBSD_STATUS.md`.

> **11-16 (SUPERSEDED by the 12-10 note above — sww is PER-DELIVERY: doubled+ext on a GEN1205 delivery, odd-only
> and no ext otherwise; do not treat "28 keys, no ext" as the fixed shape). four shape fixes in
> `sensor/gridclone.go`, not yet measured live (no A/B).** Build and targeted tests pass.
> (1) Opening-post `f3` flag 0 → **2048** (Chrome's value, confirmed by 3 sources). (2) `sww` 54 → **28 keys**: the 25
> legacy even keys are stripped; `clone_sww_odd` is now the default, `GOFAST_SWW=legacy` restores the old set for A/B.
> (3) `sww.ext` is no longer sent on the clone path (Chrome does not send it). Concern: bypass was measured sending
> `ext` again on 10-30. (4) `sww.s024` 0 → **300** (Chrome's value, set from `loginCanonRaw`). Next: a live A/B of
> the new default against `GOFAST_SWW=legacy`.

> **Current (10-28): the sensor is at parity with bypass and runs with no provider; work follows [PLAN.md](PLAN.md)
> "Plan v6".** All-ours rounds: accounts `_abck` cleared by p3 **30/30** (runs\v2-1027b.log, runs\v4-1028.log), 20/20
> vs bypass 18/20 in the 10-27 A/B (runs\ab-1027c.log). The default login sensor is `grid_clone,clone_mouse_shift`.
> One extra sensor with `"trigger": "submit"` (prefix flag 16384) right before username-lookup lifts lookups to
> **37/40 (92 %)** from 30/40 (runs\submit-1028*.log). Open: N2 — script versions static extraction cannot read
> still go to node or the wred sandbox (SERVE_API.md "Which versions still need the sandbox"). The rest of this file
> is the record up to 10-13.

> *(10-13)* Plan v3, track S: the default clears like bypass; what was left was making it independent of bypass (the
> grid pool is harvested from bypass posts) and measuring how long a recorded session can be replayed.

Companion to `SBSD_STATUS.md`. Full history: `RE_STATE.md` (sensor work runs up to "2026-09-18 — TYPING WAS A REAL GAP";
the API contract is in `SERVE_API.md`).

## The goal
A local API (`gofast serve`) the app calls **instead of bypass.fast**, with which a full Zalando flow passes:
www `/nike/` → accounts `/authenticate` → `username-lookup` 200 → `credentials-check` 200 → `registrations` 204 →
`passcode/complete` 204 → add-to-cart. Two layers have to be solved per flow:

| Layer | Produces | Our endpoint | Provider equivalent |
|---|---|---|---|
| `_abck` sensors | 3+ `sensor_data` POSTs per page, `_abck` must reach `~0~` on accounts | `POST /sensor` (pure Go), `POST /sensor-sandbox` (cold script versions) | bypass.fast `mode:"sensor"` |
| SBSD | 2-3 `{"body":…}` POSTs per page | `POST /sbsd` (production since 10-17; `/sbsd-experiment` is research only) | bypass.fast `mode:"sbsd"` |

"Done" means: N consecutive fresh flows with **no provider call at all** that reach `registrations 204` at about bypass.fast's rate.

## Where we are (measured from the HARs, 2026-10-04)
Per accounts session, `_abck` after each sensor POST. "p3" means cleared by the third post, which is how every bypass.fast session clears.

| Sensors from | Sessions | Cleared by p3 | Cleared at all | HARs |
|---|---|---|---|---|
| bypass.fast | 47 | **46** | 47 | flow, dee, daa, dd, pa, nicehugew |
| ours, 10-01 (`localhost:8080/sensor`) | 8 | **0** | 0 | done, check, aap, apa, a2, d2a, 22a×2 |
| ours, 10-02 | 10 | **4** | 7 (3 cleared at p4) | awda×3, ada2×3, ap2×4 |
| ours, 09-18 (RE_STATE) | 7 | 5 | 5 | typing fix run, interleaved with hyper 7/7 |
| ours, 10-10 (`gofast flow`, charsum fix) | 23 | **12** | 12 | 2/3 + 6/10 (alternating) + 4/10 (apa.har) |
| bypass.fast, 10-10 | 18 | **18** | 18 | 3/3 + 10/10 (alternating) + 5/5 (bypass.har) |

**10-10 update.** The accounts deliveries now use a sixth ajr kind (`charsum`, AJR_CHARSUM.md); before the fix every
`/sensor` on them was a 422. With it, ours clears ~50% by p3 against bypass 100% on the same deliveries, and every
username-lookup passed (23/23 ours, including `~-1~`). Decoded diff (RE_STATE 2026-10-10 cont.): nothing separates our
cleared sessions from our failed ones; against bypass, ours reuses one device + one set of perf timings on every
session and types without ever clicking, while bypass rotates the device per session, never types and always clicks
once. Plan: PLAN.md "Plan v2".

- 10-01 aap/aad ran with the PC clock **+27.8 s fast**, which is fixed now. apa, a2, d2a and 22a ran after the fix and still got 0/5.
  So the 0/8 is not only the clock.
- www-page sensors stay `~-1~` in **every** run, bypass.fast included. Only the accounts page has to clear.
- **`_abck` mostly decides `username-lookup`:** in every session with `~0~` before the lookup, the lookup returned 200, except pa (after
  registrations had already been denied) and nicehugew S72 (the end of a 20-minute run). Most 403 halts came from sessions that never
  reached `~0~`. A few `~-1~` lookups still passed: check, awda S3/S5, ap2 S5. This supersedes the "open" note in SBSD_STATUS.md:
  the halt is mostly the sensor layer.
- Unknown: which binary served `localhost:8080` in each run. Always compare exe vs `*.go` mtimes (memory: check-binary-is-fresh).
  `gofast-fast.exe` was built 10-02 08:36, so the 10-01 runs used something older.

**10-12 update — parity reached.** The default login sensor is now `grid_clone,clone_mouse_shift`: a recorded
provider session that cleared, re-identified to our session (ver, URLs, din/dvc order, UA, locale, tid, clock
fields, charsum ajr, dvc hash), with its mouse path moved per session. Measured against bypass on the same
deliveries from fresh Polish residential IPs: **ours 10/10 by post 3, lookups 10/10; bypass 10/10, lookups 9/10**.
How it was found (PLAN.md, 10-11/10-12): bisecting a clone that cleared 10/10 — our meta, field set, machine and
constants were harmless; our generated mouse rows dropped it to 0/5. The old generator stays as `none`.

**10-13 — what "parity" still lacks for a product.** Confirmed again with our sensor in both SBSD arms (18/18 by p3,
runs\sbsd-ours-1). But every pool session is a recorded bypass post, so (1) growing the pool needs bypass runs, and
(2) nobody has measured how many times one recording can be replayed. "What we lack" below is the 10-04 view; the
current list is PLAN.md Plan v3 S1-S3 (replay durability, a non-bypass recording source, coverage when the clone
falls back to the generator).

## API contract today vs bypass.fast
```
ours   POST /sensor  {abck, bmsz, version:"3", pageUrl, userAgent, script, scriptUrl, acceptLanguage, ip, context}
                  -> {context, sensorData, userAgent}            (later posts send the returned context back)
bypass POST /v1/solve/akamai {mode:"sensor", url, ua, abck, bm_sz, script, script_url, accept_language,
                              config:{mouse,keyboard}}
                  -> {sensor_data, script_id, session, language, ua, success, cost}
bypass POST /v1/solve/akamai {mode:"sbsd", url, ua, script, script_url, sbsd_o, accept_language} -> {body, success, cost}
```
Ours is stateful through `context`; bypass.fast is stateless per call. Ours needs `anchorMs` (the script GET time) on the first call,
see SERVE_API.md. The app already speaks both shapes.

## What we lack (in priority order)
1. **Sensor clear rate.** It regressed from 71% (09-18) to 0-40% (10-01/02), while bypass.fast is at 98%. This is the main blocker, and
   it also drives most lookup 403s. Not yet known: whether it is new deliveries, a stale binary on :8080, or the
   flow's timing (the time between the script GET and the first POST; SERVE_API says a POST 8.5 s late did not clear).
   Known unproven differences vs hyper (RE_STATE 09-18): `ffs`/`inf` (we send a baked frame list; hyper and the script send empty),
   `sww` (`ext:"53|0,0,0"`, `s024:0`), `mst.fct` (ours 1, hyper 146). *(11-16: the clone path no longer sends
   `sww.ext`, sends `s024:300`, and has 28 `sww` keys instead of 54; see the note at the top.)*
2. **Cold script versions.** `/sensor` answers 422 on some deliveries (`ver`/`key` partial string-table crack; some 9-/10-check
   `din`/`dvc` classes) and needs one `/sensor-sandbox` call (~25 s, wred) per script version. Builds rotate within hours,
   so production needs the 422 → sandbox → retry path in the client, or a warm-up when a new version is seen.
3. **SBSD without the provider.** Not proven necessary or unnecessary. awda passed 3/3 registrations with generated SBSD bodies,
   but the sensors there cleared in only 1-2 of 3 sessions. See SBSD_STATUS.md. There is no production SBSD endpoint
   yet, only `/sbsd-experiment` with autolearn, and autolearn itself calls bypass.fast for every new build.
4. **A production SBSD route** shaped like bypass.fast's `mode:"sbsd"`: it must learn new builds without a provider body.
   Today learning needs one real body per build (`gofast sbsd learn`).

## What is needed next (concrete runs; the user runs the server, never start it from a chat)
1. **Pin the binary**, then run 10 fresh flows with ours for sensors and bypass.fast for SBSD. The only thing measured is the sensor
   clear rate on accounts (p3 and p4). Record the delivery (`ver`) per session. Compare it with an interleaved bypass.fast-sensor arm on the
   same deliveries, as on 09-18. This tells whether the regression is the generator or the deliveries.
2. If ours < bypass on the same delivery, diff ours against bypass's posts on that delivery
   (`gofast harcompare --har x.har`) and test the three known differences one at a time, with guard rails (memory:
   akamai-sensor-re): `--repeat 3`, interleaved arms, order flipped.
3. Once the sensor clears ≥ 80%: run 10 flows with **ours for both layers** (level-1 SBSD), graded by `username-lookup` and
   `registrations`, not by `bm_sc`. If they pass, the provider is out of the loop for warm script versions.
4. Then the production work: an SBSD endpoint with the bypass.fast shape, the 422/sandbox warm-up path, and a per-session
   retry, because failures are per session and not sticky (RE_STATE 09-17).

## How to measure (scripts used for this file)
The per-session table comes from a Python pass over the HARs (sessions split at `GET /authorize`; provider = `localhost:8080/sensor`
vs bypass.fast `mode:"sensor"`; `_abck` read from the set-cookie on each accounts `sensor_data` POST). Sessions with no sensor
POST are the post-login SSO hop; ignore them. The HARs are large (`nicehugew.har` is 605 MB), so use Python `json`, not Node.

Since 2026-10-04 this is `gofast harclear <file.har> ...` (streams the HAR, same session rules, plus gap / anchorMs / SBSD
origin columns and per-delivery totals). It reproduces the table above (bypass 48/47/48 — one more nicehugew session than
the Python pass). `gofast flow` runs the app's flow itself and prints the same totals.
