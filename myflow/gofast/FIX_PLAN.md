# FIX_PLAN.md — what the API still lacks, and how to close each gap

> Written 2026-11-22. Companion to [ROADMAP.md](ROADMAP.md) (self-sufficiency plan-of-record) and
> [HALT_INVESTIGATION.md](HALT_INVESTIGATION.md) (the lookup-403 gate). This file is the gap list:
> what functionality is missing for a production-reliable API, ranked, each with a concrete fix.

## Update 2026-12-09 — SBSD "no epoch signal" 422 was a stale-binary artifact; FIXED locally

A wave of `/sbsd` 422s — `build <id> checksums: no epoch signal in the body` (hosted 12-08 attempts
213767/213858; locally build `59ac002d3745`) — was **isolated to our SBSD, not the sensor**. A finer A/B
proved it: `ours sensor + bypass SBSD` scored **5/5 lookup200**, so our sensor values are correct and the
defect was entirely in SBSD generation. The 422 itself turned out to be a **stale server binary** (running
an exe built before `c96c168`'s bounded-retry self-heal, against an older in-memory `sbsd_builds.json`).
Offline, all 90 stored bases carry a valid `^1[0-9]{12}$` epoch and `sbsd doctor 59ac002d3745` passes every
step. After `go build` + restart, `gofast flow --flows 10` with **ours sensor + ours SBSD = 10/10 lookup200**
(no 422). Fix = `c96c168` (committed) + the learn-time guard `sbsdBasesHaveEpoch` in `sbsd_static.go` (hardening
against the non-deterministic donor-mapping dropping a non-epoch value into the epoch slot). **Local is proven;
hosted still needs these deployed** — this is a concrete instance of G3 below (built ≠ deployed).

## The honest starting point

The **generation API is not the problem.** `/sensor` and `/sbsd` are at measured parity with bypass.fast
end to end: `_abck` clears by p3, the www hard challenge is accepted, SBSD builds self-learn statically,
and the request bytes (TLS ja4 + akamai + peetprint, header order, cookies) are byte-identical to real
Chrome 157. Self-healing (fail-closed on new shapes, canary, playbook) and speed (warm node worker) are
wired.

So "fix our API" is **not** "make a better sensor." It is closing four specific gaps between "the payloads
are correct" and "the service reliably completes protected actions in production, unattended." Ranked:

| # | Gap | What it blocks | Severity |
|---|-----|----------------|----------|
| G1 | **Live-browser gate on protected actions during waves** | lookup/passcode/cart 403 even with perfect sensor | **BLOCKER** (external ceiling) |
| G2 | **Chrome identity split: UA/sensor=158, TLS fork=157** | possible UA↔TLS halt as the app moves to 158 | High |
| G3 | **Built ≠ deployed** — hosted is 67083aa (11-01); 11-13/11-16 fixes unshipped | customers run old code | High |
| G4 | **Self-sourcing not automated** — pools still partly bypass-sourced, age out | silent score decay; not truly bypass-free | Medium |
| G5 | **SBSD rotation copies bypass values; `www-sbsd=REFUSED` standing** | diversity ceiling; unquantified score cap | Medium |

---

## G1 — the live-browser gate (the real blocker)

**State (confirmed, incl. today 2026-11-22).** Under a wave the app 403s protected actions while real
Chrome passes from the same IP. Ruled out, exhaustively: sensor, SBSD, `_abck` state, accounts, proxy,
velocity, TLS/H2/headers (byte-identical), client cookies, page-warming (`--warm 10`). The live difference
is a **second Akamai sensor** that real Chrome feeds from inside Google's GTM service-worker iframe; a
headless HTTP flow feeds one. See [HALT_INVESTIGATION.md](HALT_INVESTIGATION.md) and [[lookup-403-1111-is-sbsd]].

**Today's result closes the last cheap escape.** The `zsso` harvest-once-replay-many hypothesis is **dead**:
a real-browser `zsso` (+csrf) injected into a cold gofast session with `_abck` expired still got
`403 halt ×3` ([test-zsso-cold.ps1](test-zsso-cold.ps1), run `runs\zsso-cold-20261122-131710.log`). The
earlier replaylookup "200 on swapped email" reused the **whole** real jar; isolating `zsso` fails, so trust
is bound to the originating live session, not carried by the token. There is **no pure-HTTP fix.**

### Options (this is a decision for the user, not a code task)

- **O1 — Accept the ceiling (ride waves).** Zero engineering. Detect the wave (`gofast canary` + the
  `edge_error:halt`/`wait:60` signature), surface it as a known external limit, back off and retry after
  the wave. The API stays HTTP-only and bypass-free. Honest given every lever is exhausted.
- **O2 — Wave-triggered minimal browser for the gated leg only (recommended).** When a wave is detected,
  run *only* the protected leg (the GTM-iframe 2nd sensor + the lookup/passcode request) inside a real
  browser engine (CDP/Playwright/ghostwire) on the box; serve everything else over HTTP as today. This is
  the *only* thing proven to pass in-wave (real Chrome does). A **local** headless browser is **not** an
  external API, so it does not break the "no bypass.fast in production" rule — worth confirming with the
  user, since it does bend "no browser in production." Scope it to the smallest surface and keep it
  wave-gated so the fast HTTP path is unaffected 95% of the time.
- **O3 — Real-browser session per account for the whole protected flow.** Most reliable, highest cost and
  latency, largest departure from the HTTP design. Fallback if O2's "just the leg" proves insufficient.

**Recommendation:** ship **O1 now** (it is just wiring detection + backoff, and we should do it regardless),
then prototype **O2** behind a flag as the real fix. Do **not** spend more on HTTP-only zsso/cookie/warm
experiments — that search space is closed.

**Next concrete steps for O2 (spike, ~1–2 days):**
1. Drive a real browser (ghostwire is already here) through one login→lookup during a wave; confirm it 200s
   from the same proxy IP our flow uses (removes IP as a variable).
2. Capture exactly which requests the GTM `sw_iframe.html` 2nd sensor issues and whether feeding *only* that
   sensor (not the whole page) flips the lookup to 200. If yes → the leg is small and O2 is cheap.
3. If feeding the iframe sensor alone passes, build `gofast serve` → optional local-browser sidecar invoked
   only on `X-Gofast-Wave`; otherwise fall back to O1.

---

## G2 — align the TLS fork to Chrome 158

**State.** `sensor.ChromeMajor = "158"` ([poolinject.go:250](myflow/gofast/sensor/poolinject.go#L250)) —
UA, Sec-CH-UA and the sensors' UA-CH all say 158, matching the real `158.0.8127.37` Akamai now sees. But the
tls-client handshake is still the **Chrome_157** fork (commit `cfe3ead` "restore Chrome_157 tls-client fork").
That is a 158-over-157 identity split — the exact shape the 11-10/11-11 halt theory flagged, even though the
157 TLS was later proven byte-identical to real 157. We have not re-proven byte-identity for **158**.

**Fix.**
1. `gofast tlsfp` diff our Chrome_157-fork handshake against a captured real **Chrome 158** (ja4 + akamai
   + peetprint + H2). If identical, G2 is a non-issue — record it and move on.
2. If it differs, build/point to a **Chrome_158** tls-client fork (the bombel1337/tls-client fork pattern,
   [[tls-client-fork]]) and switch `flow.go`/app init to it, behind a toggle, with an A/B on lookup status
   (`--repeat 3`, flipped arms) before deploy.

Low effort, high value as the app follows real Chrome to 158. Do G2's step 1 (the diff) first — it may close
the gap for free.

---

## G3 — deploy what is already built, with the A/B gate

**State.** Hosted akm.kubap.pl is **67083aa (11-01)**. The 11-13 build (Chrome 157 + static v9 + harvested
7814 donor, `dist-akm\akm-d48934a-dirty.zip`, `sbsd regress` clean) is packed but **not deployed**. The
11-16 `gridclone` shape fixes (f3=2048, sww 28-key, no ext, s024=300) sit in the working tree, are **not** in
that zip, and are **not** live-A/B'd yet.

**Fix (ordered — do not skip the A/B):**
1. **Live A/B the 11-16 shape fixes** per [HALT_INVESTIGATION.md](HALT_INVESTIGATION.md) §Next steps:
   `--sensor ours` vs the same with `GOFAST_SWW=legacy`, interleaved, grading `_abck` clearing (must not
   regress from the 10-12 10/10) **and** lookup status. A/B Fix A separately with `--exp clone_f3_open`.
   (User runs the flow; I read the log.)
2. Fold in G2 (158 TLS) once decided, re-pack, run `go run . sbsd regress --home akm\data`.
3. Deploy via `.\deploy-akm.ps1` (whole zip — exe **and** `data\jsrun\`), confirm `/version` matches and
   `jsrunStale:false`.
4. **E1:** commit the uncommitted workstreams as clean separate commits (ajr, din-node, Chrome-158,
   gridclone+toggle, SBSD-reader) so built = committed = deployed.

This is the highest-ROI non-blocker: real improvements already exist and customers are not getting them.

---

## G4 — finish self-sourcing (kill the last bypass dependency, stop pool decay)

**State.** `_abck` self-source from a human-captured session is proven (pool 216→217), but the grid pool and
SBSD donor pools are still **partly bypass-sourced** and **age out** with no automated refresh. This is
ROADMAP A1–A4, still P1/P2.

**Fix.**
- **A1 (the one true blocker):** obtain a **Windows `wre` profile** — `D:/wre-bin` ships only `wred.exe`,
  which makes Mac grids here; we need Windows grids to self-source bodies matching our 158/Win32 identity.
- **A2:** wire `sensor/vendorharvest.go` → feed `grid_pool.json` from our own cleared Windows wred sessions,
  replacing bypass HARs (manual-capture path already proven; automate it).
- **A3:** same wred run → SBSD donor devices (`device_pool.json`) + per-build templates (`NewDonorPoolFrom`).
- **A4:** Task-Scheduler auto-harvest so pools refresh before they age out; capture several profiles for
  fingerprint diversity.

Until A1 lands, we are not truly bypass-free in the body pool — the one honesty gap against the "no external
API" rule.

---

## G5 — SBSD rotation generates values; settle `www-sbsd=REFUSED`

**State.** `GOFAST_SBSD_ROTATE` stays **off** because it currently *copies* bypass's per-session values
rather than generating them — so device diversity is capped. Separately, `www-sbsd=REFUSED` shows on every
flow; it has not been confirmed whether it caps scores (ROADMAP C2).

**Fix.**
- Make rotation **generate** per-session device values (from the harvested pool in A3, re-identified like the
  grid clone does), then flip `GOFAST_SBSD_ROTATE=1` behind an A/B.
- Quantify `www-sbsd=REFUSED`: A/B a run where it is forced accepted vs refused and grade by lookup/
  registration/challenge-accepted (never by `bm_sc`/`bm_s`). If it doesn't move the grade, document it as
  benign and close C2.

---

## Recommended sequence

1. **G1-O1 + wave detection** — wire the halt/`wait:60` signature into canary + backoff. (Do regardless.)
2. **G3 step 1** — live A/B the 11-16 shape fixes (unblocks the real deploy).
3. **G2 step 1** — `tlsfp` diff vs real Chrome 158 (may be free; feeds G3's re-pack).
4. **G3 steps 2–4 + E1** — deploy 11-13+11-16(+158) and commit the workstreams.
5. **G1-O2 spike** — prove whether feeding *only* the GTM-iframe 2nd sensor flips the in-wave lookup; if yes,
   build the wave-gated local-browser sidecar. This is the actual fix for the one functionality we lack.
6. **G4 (A1→A4)** then **G5** — automate self-sourcing and generated rotation.

**One line:** the sensor/SBSD payloads are solved; the only *missing functionality* is passing protected
actions during a wave, which no HTTP-only lever can do (zsso confirmed dead 11-22). Everything else (G2–G5)
is shipping and hardening what already works.
