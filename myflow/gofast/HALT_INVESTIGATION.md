# HALT_INVESTIGATION.md

> **Goal**: find why `username-lookup` returns `403 {"edge_error":"halt"}` even after
> `_abck` clears (`~0~`) and the clone-clock drift was fixed.

## Status: OPEN, fixes applied, live A/B not run yet (2026-11-16)

Clock fix confirmed working (drift ≤ 66 ms, Chrome = 19 ms). `_abck ~0~` by POST 3.
Lookup still 403 in 3/3 sessions post-deploy. Timing alone is not the root cause.

On 2026-11-16 four sensor-shape fixes were made in `sensor/gridclone.go` (opening-post
f3, plus three `sww` fixes). **None has been tested live yet.** The arm that cleared
10/10 on 10-12 replayed f3 and `sww` exactly as recorded, so these changes must be
A/B'd against `GOFAST_SWW=legacy` before they are deployed.

A code-verification pass the same day found that Fix A had **no A/B toggle**, that the
same diff carries an **undocumented `clone_realtime` change** (review it before committing),
and that **no test covers the new defaults**. Fix A is now behind the `clone_f3_open`
experiment toggle (default off; covered by `TestCloneF3Open`), so the default arm replays
the recorded f3 again and the 2048 opening-post value is A/B-able with no redeploy. Fix B2's
`ext` concern is resolved.

---

## Fixes applied 2026-11-16 (pending live A/B)

All four are new in `sensor/gridclone.go`. Before this change none of them was in the code.

| Fix | Before | After | Where / how |
|-----|--------|-------|-------------|
| **A**: opening-post f3 | 0 (pool's `field3` replayed) | 2048 only under `clone_f3_open` | `genGridClone`: f3 is set to 2048 when `postIdx == 0` **and** `clone_f3_open` is on. Default off — the default arm (`clone_mouse_shift,grid_clone`) replays the recorded value (the 10/10 body), so the opening-post 2048 is now A/B-able via `--exp clone_f3_open` with no redeploy. `clone_meta_ours` still forces f3 = 2048 on post 0 as part of swapping in our whole meta. Covered by `TestCloneF3Open`. |
| **B1**: even `sww` keys | 25 legacy even keys (s026–s074) replayed | stripped | `adaptSwwOnly` now always runs on every full clone post (`postIdx > 0`). The `clone_sww_odd` toggle is kept but now does nothing extra. |
| **B2**: `sww.ext` | sent | **removed on the clone path** | `ext` is deleted from the clone's `sww` after `addCurrentGenFields`. The generator path in `login.go` still gets `ext`. Only skipping the call was not enough, because 101 of 216 pool recordings carry `ext` themselves. |
| **B3**: `sww.s024` | 0 | **300** | Full posts set s024 from `loginCanonRaw` (300). The opening post keeps `{"s024": -1}`. A new `sww_s024_0` toggle puts back the recording's 0. |

**A/B switch**: `GOFAST_SWW=legacy` brings back the old as-recorded `sww` (B1, B2 and B3
together) so the change can be compared live. Fix A has its own switch: it is **off by
default** now, so both arms replay the recorded f3 unless `clone_f3_open` is named in the
arm (`--exp clone_f3_open`), which turns the opening-post 2048 back on.

### Undocumented `clone_realtime` change in the same diff (review before committing)

The Fable agent also changed the clone timing path. This was not one of the four requested fixes:

- `genGridClone` takes a new `sendMs` parameter; the caller at `login.go:213` was updated.
- A `retimeCloneGrid` block (`gridclone.go` lines 202–208) falls back to our own generator when retiming fails.
- `cloneShiftMouse` gained a `preserveTime` parameter.
- `clone_age_late` is skipped when `clone_realtime` is on.
- Covered by `cloneclock_test.go`.

Review with `git diff HEAD -- sensor/gridclone.go sensor/login.go` before committing, and
decide whether it ships with the A/B or separately.

**Build and tests**: `go build ./...` passes. The targeted tests (`TestSww|TestExperiment|TestGrid`)
pass. The full `go test ./...` still fails in the sbsd tests and with the ExtractStatic timeout,
but those failures were there before and are unrelated.

---

## Findings (verified 2026-11-16 by code audit)

### 1. 10 missing top-level fields: LOW priority, still open

Chrome's full body has **76** top-level keys and ours has **66**. Missing:

```
s219  s222  s223  s225  s227
s231  s232  s233  s234  s235
```

None of the 88 eligible pool recordings has them. They were never captured, not left
out on purpose. The only real-data source for their values is
`third_party/akamai-rs/reverseakamai/crates/codec/src/v3_default.json`.

**Confidence this causes the 403: LOW.**
- Bypass.fast's own recordings also lack all 10, yet bypass clears and passes lookup.
- The grid_clone clone path reached 10/10 parity built from exactly those recordings.
- The 403 doesn't reproduce in `gofast flow` (8-9/10), which sends the same 66-field body as the failing app.

### 2. Opening-post flag: 0 → 2048, APPLIED (Fix A)

| POST | Chrome | Ours (before) | Ours (now) |
|------|--------|---------------|------------|
| Opening (post 0) | **2048** | 0 | **2048** |
| Submit | 16384 | 16384 | 16384 (unchanged, via `withTrigger` in `serve.go`) |

The pool was harvested from bypass-provider sessions, which send 0 on the first post.
Three independent references agree that real Chrome sends 2048: the Mac vendor fixture,
the Windows harvest, and vendor-script runs (RE_STATE.md:10636-10653).

**Submit flag: not a bug.** A cleared real-Chrome MAC capture also used 16384. The
references disagree (the Windows harvest shows 32768). The 10-28 A/B found the flag value
had no measurable effect on clearing. Do not change it without tracing the script.

### 3. `sww` shape: APPLIED (Fixes B1, B2, B3)

> **Correction**: the counts in this file's first version were wrong.
> Chrome sends **28** `sww` keys; **54** was our count.

| HAR | Source | sww keys | Even keys | ext | s024 |
|-----|--------|----------|-----------|-----|------|
| chrome.har (11-15) | real Chrome 157 | 28 | 0 | no | 300 |
| myflow.har (11-14) | ours (grid_clone, before fix) | 54 | 25 | yes | 0 |
| expected after fix | ours (grid_clone) | 28 | 0 | no | 300 |

The "after fix" row is what the code should now produce. No HAR has confirmed it yet.

**Root cause (now addressed)**: `grid_clone` replayed bypass recordings unchanged, and those
carry 25 legacy even keys (s026–s074). `addCurrentGenFields` added `sww.ext`, and many
recordings carry `ext` as well.

**Not shown to block _abck**: the 10-12 test ran `clone_sww_odd` 5/5 vs 3/3 baseline, and
_abck still cleared. That test only measured _abck, not the lookup halt.

**Open concerns**:
- ~~**`sww.ext` (B2) may be wrong.**~~ **RESOLVED 2026-11-16**: the `scriptgen.go` comment
  ("ext came back on 2026-10-30") referred to bypass.fast measurements, not Chrome. The
  Chrome 11-14 and 11-15 HARs do not send `ext`, so B2 correctly strips it.
- **`sww.s024` meaning is unknown.** 300 matches Chrome and `loginCanonRaw`, but what
  produces the value has not been traced.

**Not a code bug**: timezone name. Chrome = "czas środkowoeuropejski standardowy" (Polish
locale), ours = "Central European Standard Time". This is a device-locale mismatch.

---

## Already ruled out

| Theory | Evidence | Ruled out |
|--------|----------|-----------|
| Clone-clock drift | Post-deploy HAR: drift 47–66 ms vs Chrome 19 ms | 11-12 deploy |
| SBSD refused | Refused bodies completed registrations 3/3 | SBSD_STATUS.md |
| Account flag / reputation | 11-12 wave was one blocked account | PLAN.md 11-13 |
| Proxy / IP | User ruled out permanently | memory |
| UA↔TLS mismatch | fork Chrome_157 broke `_abck` clearing, reverted | PLAN.md 11-12 |
| Submit session age | Hold removed (commit d48934a) | serve.go |
| Submit flag 16384 vs 32768 | Cleared Chrome MAC capture also used 16384; 10-28 A/B showed no effect | flags agent 11-16 |
| s219–s235 as root cause | Bypass recordings also lack all 10, yet bypass passes lookup | fields agent 11-16 |

Fixes A and B1–B3 are **not** in this table. They are applied but not yet proven to help or hurt.

---

## Measurement protocol

1. Run `gofast flow --save-sensors` with `--sensor ours --sbsd ours`.
2. After each session check: did _abck reach `~0~` before lookup? What was lookup's HTTP status?
3. Pull the HAR, run `go run . harcompare --har <file>` against a Chrome reference
   from the same delivery period.
4. Use `sbsd diffref --har` to confirm SBSD acceptance separately.
5. Grade by lookup HTTP status, not by `bm_sc` / `bm_s`.

Do **not** test with the bypass arm alone. Always run interleaved or flipped arms
(`--repeat 3`) so bypass parity is confirmed in the same run.

---

## Next steps (ordered, updated 2026-11-16)

1. **Live A/B of the 11-16 fixes**: `--sensor ours` (new default) vs the same with
   `GOFAST_SWW=legacy`, interleaved per the protocol above. Check both `_abck` clearing
   (it must not regress from the 10-12 10/10) and lookup status. In the saved sensors,
   confirm the new `sww` has 28 keys, no even keys, no `ext`, s024 = 300 on full posts and
   -1 on the opening post. Fix A (f3 = 2048 on post 0) is now **off by default**; A/B it
   on its own with `--exp clone_f3_open` added to the default arm.
   - If `_abck` clearing regresses, isolate the cause with the toggles: `sww_s024_0`
     (B3), `clone_sww_odd` / legacy (B1, B2), `clone_f3_open` (A).
2. **Close the test gap before committing.** `TestCloneF3Open` now pins Fix A both ways
   (default replays the recorded f3, `clone_f3_open` forces 2048). Still uncovered: `sww.ext`
   absent, `sww.s024` = 300 on posts 1+, and the `GOFAST_SWW=legacy` path. Also review the
   `clone_realtime` change (see above).
3. **Deploy only after step 1 passes.** The packed Chrome 157 build
   (`dist-akm\akm-d48934a-dirty.zip`) needs `sbsd regress --home akm\data` to pass first.
4. ~~**Settle `sww.ext`**~~: RESOLVED, Chrome 11-14/11-15 sends no `ext`; B2 stays.
5. **Trace `sww.s024`**: find what produces 300 so the value is not just a copied constant.
6. **s219–s235**: low priority. Add behind an env toggle with the reverseakamai constants and
   run an A/B on lookup status before investing in tracing the real producers.
7. Only if none of the above resolves the halt: trace the flag-assignment opcodes via
   ghostwire to understand the 32768 vs 16384 split.
