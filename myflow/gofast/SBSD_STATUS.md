# SBSD status — handoff (2026-10-03)

> **12-10: static learning now SELF-HEALS a new VM opcode the reference build lacks.** A rotated-in build
> (`3ad1f1fa81a2`, accounts.zalando) 422'd every flow: `sbsdtemplate.py ... Gu285: opcode not in the reference
> table (14), and it reads the browser … so node cannot stand in`. The rotating-test emulator
> (`jsrun/sbsdrot.py` + `sbsdeval.py`) aligns each build's opcodes to a FIXED reference build; this build's
> opcode 14 is numeric `+`-and-push, which the reference has no simple form of, so it stayed unmapped and the
> test `document.location.origin.length + document.location.host.length` couldn't be read. **Fix**
> (`jsrun/sbsdtemplate.py` `resolve_unmapped`): node's own run of the build is ground truth (`Gu285="48"` =
> 28+20 for accounts), so for each unmapped opcode we search the reference ops the emulator can execute (binary
> OPS + `&&`/`||` + unary `!`/`typeof`) for the UNIQUE one that reproduces node's value across every test using
> it, map it, and compute the test PER HOST by the emulator (48 on accounts, 36 on www) — not a baked constant.
> Iterative (resolving one opcode can unblock a test that had it plus another); strictly additive (only moves
> tests OUT of `uncomputable`); SAFE by construction — a wrong arity misaligns the stack and fails to match, and
> anything not uniquely pinned (several ops fit, device/clock reads node can't match, ≥2 unknowns that never
> reduce) stays refused, because a wrong checksum is worse than a 422. **Live-validated** 12-10: after serve
> restart the build serves `sbsd ... 200` on every flow, `flow --flows 5` → lookup200 4/4; `failed.json`
> self-cleared. Serve already passes `--node` and retries failed builds, so this heals on the next request with
> no Go change. **Widened (2266e90):** the resolver could only pin to an operator the reference build itself
> uses; added synthetic candidate opcodes for the six binary operators the emulator's `BIN` implements but the
> reference lacks (`/`, `==`, `!=`, `|`, `^`, `&`, plus reversed-order division), so a build rotating in one of
> those is now pinnable too — strictly conservative (an extra candidate can only make a pin ambiguous→refused,
> never wrong). Offline-validated only; no build has rotated one in yet. CEILING: no in-serve SBSD *body*
> producer exists (wred's `akamai` client solves the sensor only), so an opcode that is a novel unary/ternary
> op, two new opcodes in one test, or reads device/clock data node can't match still refuses. See the
> `sbsd-opcode-selfheal` memory.

> **12-10: static learn is now sub-second (warm python worker).** Learning an unknown build on its first request
> reconstructs its template from the pool of *previously-learned* bodies (`donor_statics` globs real-body donors
> AND statically-learned builds) and caches it — the learn-on-run + learn-from-previous-bodies loop was already
> there; the only gap was speed. Shelling `python sbsdtemplate.py` per learn paid the numpy/scipy import (~1.2s
> cold) every time (~1.5–2.5s template step). New `pythonWorker` (sbsd_pyworker.go) + `jsrun/sbsdtemplateworker.py`
> keep one python process warm (mirrors the node oracle worker), paying that import once; `GOFAST_PYTHON_WORKER`
> default on, falls back to the per-request spawn on any failure (byte-identical, graceful). Offline-validated:
> three different builds back-to-back through one worker == their spawns, warm calls 0.8–0.9s vs spawn 1.5–2.5s.

> **Current (10-28): SBSD is fully ours; work follows [PLAN.md](PLAN.md) "Plan v6".** Since the 10-27 note below:
> static v3 (answer codes of 2–4 characters — d0e6 answers in 4, e.g. `2UIU`), static v4 (each build's own list
> separators, read right after `"CustomErrorAfterFunctionCall"`: `& ! ^`, `! # @`, `^ $ !` …) and static v5 (the
> audio rotating test: node's mock now has an AudioContext whose `decodeAudioData` rejects like Chrome → `"000"`).
> Live after v4 (runs\v4-1028.log, 30 all-ours flows): www hard challenge **5/5**, accounts `_abck` 30/30 by p3,
> lookups 26/30. New builds check themselves after learning (N1, Builds tab); the canary tracks pass rates (N3).
> Open: N4 — 7 test codes node's mock still answers unlike Chrome. The notes below are the record.

> **10-27: all ours, no bypass: www hard challenge 6/6, lookups 27/30 (runs\v2-1027b.log).** New SBSD builds encode
> their values (character-shift encoders, per-build answer codes, `&$%` separators); static templates now speak that
> encoding ("static v2"). The full record — every new build format met on 10-26/27, the debug tools (`sbsd pull /
> doctor / regress`), and the next steps N1–N4 — is in [PLAN.md](PLAN.md) "Plan v6".

> *(10-18, done since 10-19)* Plan v5: new builds without bypass, by static script reading. Our SBSD bodies are
> accepted (10-17 note below); the one provider call left then was autolearn's body per new build.

**10-19 note — a new build's template can be read from its script (PLAN.md Plan v5 S1/S3, RE_STATE 10-19).**
- `jsrun/sbsdstatic.js` decodes the script's strings with its own decoders and lists every signal's name and write
  site. On all 21 stored scripts it finds 120/120 names: 114 written by plain JS, 6 by VM programs.
- `jsrun/sbsdcrossval.py` maps 117/120 signals onto stored templates. Over 182 build pairs, 97.3% of mapped signals
  have the same real-value class.
- The remaining 3 per build are rotating VM tests (plugins / productSub / location / btoa / … variants). They are the
  next step (S2a: opcode alignment against stored builds). Until S4 ships, autolearn still uses bypass.fast.

**10-17 note — solved for known builds (RE_STATE 10-17 entries, PLAN.md Plan v4 progress).** `/sbsd` now recomputes
both checksum signals per request: node runs the build's own script with the session's `bm_so`, `Date.now` pinned to
the body's epoch and our body as template (`sbsd_cfi.go`, `jsrun/sbsdrun.js`; exact on two Chrome builds). Ambiguous
transpose seeds are settled from node's own POSTs. Live: www challenge accepted 4/4 vs 0/5 without the fix; all-ours
20/20 lookups and 16/16 SBSD; 2 × 100 flows on 10 workers 192/196 lookups and 60/60 SBSD. So `sbsd_o` DOES enter the
body (through the two checksums), correcting the 10-14 "only gates its own POST" reading below. Still needed from
bypass.fast: one body per NEW build and page, for the template.

**10-16 note — the binding is found (ghostwire, real Chrome; RE_STATE "2026-10-16 — the SBSD checksum").** Two
signals per body are checksums computed by small VM programs inside the script: chain 1 mixes hex slices of the
`bm_so` cookie, digits of the epoch signal (`Date.now()` at start) and browser tests; chain 2 does the same, starting
from a hash of all signal values (`h = ((h<<5)-h) % 1234567 + c` over sorted keys, chars 32..126). This explains
every refused case below: other session (bm_so), moved times (epoch digits + hash), any changed signal (hash), while
perf/tid are outside `signals`. Bodies can be edited if both values are recomputed. (Done 10-17, note above.)

**10-10 note.** All 2026-10-10 `gofast flow` runs used bypass.fast for SBSD (`--sbsd` default). www `/nike/` served the
SBSD hard challenge on every flow and bypass solved it (`bm_sc=2~1~<t>`); accounts SBSD posts 2x per session; 41/41
username-lookups returned 200 on the first try, with ours and with bypass sensors, `~-1~` included. So with provider
SBSD the lookup gate was never the problem today. `reg204` reads 0 only because `gofast flow` stops at username-lookup.

**10-10 late: B1 PASSED — our level-1 SBSD equals bypass's.** *(Overturned by the 10-13 note below.)* `gofast flow --sensor bypass --alternate-sbsd`, two
rounds with the order flipped, server with `GOFAST_SBSD_AUTOLEARN=1`: username-lookup 200 first try 10/10 with our
bodies vs 10/10 with bypass's (www challenge + accounts). The only provider call left on the SBSD side is autolearn's
one body per NEW build. **10-11:** node (`jsrun/sbsdrun.js`) learns a build's transposeSeed/ver exactly, but its
first-post template is not a real browser's (85/120 signals differ) — see PLAN.md "10-11, code" for the B2 plan.

Short entry point for a new chat. The full experiment log is `RE_STATE.md` from
"## 2026-09-29/30 — the second akamai layer (SBSD)" (line ~11736) to the end. Read that before running anything new.

**10-13 note.** With our sensor fixed (default grid_clone), SBSD is the remaining provider dependency.
`--alternate-sbsd --sbsd ours` (20 flows, fresh IPs): bypass SBSD 10/10 lookups; our level-1 SBSD 5 × 200,
1 × 403, 2 × dropped connection out of 8 that got that far (the dropped connection, `unexpected EOF`, later hit
a bypass-SBSD flow too — runs\pin-1 — so it is not an SBSD-ours symptom). Every one of our www challenge POSTs came back
`bm_sc=3~1~<t>` with a short `bm_s` (0 or 988-1000), every bypass one `2~1~<t>` / 1120-1136 — our bodies are
refused at the challenge, consistent with the sbsd_o binding below. Current API recipe: our sensor + bypass SBSD.
The 2 sbsd-ours flows that died before accounts were PacketStream 502s, not SBSD. With the all-ours run of 10-12
(lookups 7/9): **level 1 = lookups 12/17 vs bypass 10/10.** The marker now matters: it split the arms 100%, so use
it as the fast per-session readout, and the lookup as the grade (this narrows the 10-03 correction below, which was
drawn from runs whose sensors mostly did not clear).
Untested route to the binding: every oracle run was node without real network; the browser sends `bm_so` on any
request the script makes, so a response keyed by it could feed the signals without the script reading cookies.

**10-14/15 note (measured; details in PLAN.md track B/C and RE_STATE "2026-10-14 — B3a").**
- B3a (real Chrome, ghostwire): the SBSD script's only request to the origin is its own POST; it starts a SharedWorker
  (extension probe + worker-side navigator/GPU) that sends nothing to the origin. It **does** read `document.cookie`
  (`bm_so`/`sbsd_o`, `bm_lso`), but only to write `bm_lso = <bm_so>~<ms>` before its first POST and to skip/dedupe
  its own POST; the bm_so value is not in the plaintext. The 10-03 "never reads document.cookie" row is corrected.
- `bm_lso` on our SBSD POST does not matter: our level-1 lookups 5/5 with it (sbsd-lso-2), 4/4 without (sbsd-nolso-1).
- Level-1 SBSD with bypass sensors and with our own sensors passed username-lookup end to end: three rounds of
  `--sensor ours --sbsd ours` vs all-bypass (e2e-2/3/4) = ours 27/28 lookups, bypass 29/30. Round e2e-4 went through
  the production route `POST /sbsd` (SERVE_API.md). This updates the 10-13 "12/17" figure.
- Still true: on the www **hard challenge** (`?t=`) our bodies get `bm_sc=3~1~` every time (21/21 seen), bypass's
  `2~1~`; in the measured runs the session still reached lookup 200 (7 of 8 in e2e-4). Its effect past the lookup
  (registration) is not measured. New builds are still learned from one bypass.fast body (autolearn).

## What SBSD is here
- The second Akamai layer on zalando.pl / accounts.zalando.com, separate from `_abck` sensors. Without accepted SBSD posts,
  `username-lookup` returns `403 {"edge_error":"halt","wait":60}` even when `_abck` is `~0~`.
- The challenge page (`/nike/`, `/myaccount/`) is a ~2.7 KB stub HTML that loads the SBSD script as `<path>?v=<uuid>&t=<n>`.
  After an accepted SBSD POST the same URL returns the real page (~1.7 MB).
- Body: `{"body": SubstitutionCipher(Transpose(JSON, ",", transposeSeed), sum(charcodes(v)))}`; this is decoded and encoded
  exactly by `sbsd/cipher.go`. `transposeSeed` and `ver` are per build, learned from one provider body (`gofast sbsd learn`).

## How to read a verdict in a HAR (no decoding needed)
- `?t=` POST (www pages with `t`): response `bm_sc=2~1~<t>` with Max-Age>0 means **accepted**; the next page load gives `4~1~<t>`.
  `bm_sc=3~...` means **refused**. When the cookie is `3~~null~` with Max-Age=0, the edge has deleted `bm_sc`, so the next
  `/nike/` GET carries no `bm_sc` and gets a new challenge.
  (awda.har shows `3~1~<t>` with Max-Age=10 on the `?t=` POST while the next `/nike/` still loaded the full page, so
  "3 = refused" is reliable only together with the next page's size. Check both.)
- Any SBSD POST: the `bm_s` value set in the response is 8 chars longer after an accepted body (www 1128 / accounts 1132)
  than after a refused one (1120 / 1124). Absolute lengths drift; compare within one HAR.
- Only the FIRST SBSD POST of a session (one script `v`) is judged; later posts inherit its verdict.
- `gofast sbsd check --har x.har` prints, per POST, whether the body came from the provider or from `/sbsd-experiment`, and the verdict.

## Proven facts (from RE_STATE, with the HAR that proves each)
| Fact | HAR |
|---|---|
| Provider (bypass.fast) bodies posted unmodified are accepted | flow, dee, daa, dd, nicehugew (all SBSD bodies there are bypass.fast's, despite the retracted 16:43/16:48 notes) |
| Every body gofast generates itself gets the "refused" marker on its first POST (level 1, 4, template variants), yet awda passed lookup + registration ×3 with them | pa, aap, aad, apa, d2, d2a, awda |
| Our PC clock was +27.8 s fast; fixed via NTP (`sbsdNow`), but fixing it did not make bodies pass | aad, apa |
| Changing perf or the tid tail of a live body: accepted. Changing any signal or the times (+2 s): refused | 22a, a3, first-post lab (level 11) |
| A live body answered 3 s late: accepted (staleness irrelevant) | ada2 (X3) |
| A live body made for ANOTHER session: refused | ada2 (X1) |
| The binding input is `sbsd_o` (= the `bm_so` cookie handed to the provider) | ap2 (X6 refused; X7 accepted on accounts) |
| ~~The SBSD script never reads or writes `document.cookie` (oracle)~~ **Wrong (10-14):** in real Chrome it reads `bm_so`/`sbsd_o` and `bm_lso` and writes `bm_lso`, only to gate its own POST | captures/sbsd/b3a_20261014_* |
| **How the binding works (10-16):** two signals are checksums over `bm_so` hex slices, epoch digits and a hash of all signals; recomputing them is required after any edit | captures/sbsd/cfi_20261016_* |
| A POST carrying only `Cookie: bm_so` starts a NEW edge session and spoils the real one, even for a live body | aa2a (REG), pap (REG control) |

**RE_STATE's conclusion (10-03 17:20):** keep the provider for SBSD (one live body per POST, made with this session's `sbsd_o`), because
offline generation is blocked by an out-of-band binding to `bm_so` that nothing in the plaintext shows.
**Challenged by the verification below:** the binding holds for the edge's SBSD marker, but awda.har shows generated bodies were
enough for the protected calls to pass. Treat "SBSD needs the provider" as UNPROVEN.

## HAR inventory (repo root, 2026-09-24 .. 10-03)
| HAR | What it is |
|---|---|
| done, done2 (09-24) | no SBSD → lookup 403 (gofast / hyper) |
| here (09-29) | real Chrome 154, ground truth |
| check (09-29) | bypass.fast SBSD → lookup 200 |
| flow, nicehugew, dee, daa, dd (10-01 15:47–16:50) | all bypass.fast; good flows (nicehugew: 72 flows, 35/35 registrations) |
| pa, aap, aad, apa, a2, d2, d2a, 22a, a3 (10-01 17:11–18:21) | `/sbsd-experiment` ladder / A-B levels; generated bodies refused |
| awda, ada2, ap2 (10-02 08:15–08:40) | level 1 / binding lab (12) / inputs lab (13) |
| aa2a, pap (10-03 16:58–17:01) | REG experiment + control: both refused, test dropped |

Builds rotate within hours and the script is polymorphic. On 10-03 the path scheme changed to `/W5oojOPFh/uK/H4HWFyA/...`
(build 4b30aa82f704). The two loads in pap had different script function names (`yQDStsXlFA` and `HNcUPcjmAM`).

## VERIFIED 2026-10-03 against the HAR bytes, including a correction to RE_STATE

Method: `gofast-fast.exe sbsd check --har` (this binary is newer than every *.go file) plus a Python timeline. The script is in
the session scratchpad, so rebuild it if needed. It joins the split HTTP/2 `cookie` headers with `; `; joining them with `''` collapses names.
For each HAR it prints: SBSD POSTs (cookies sent, `bm_sc` + Max-Age, `bm_s` length), challenge-page size, sensor `_abck`, and
the protected calls with the `_abck` actually sent.

Confirmed as written in RE_STATE:
- dd: 14/14 bodies are bypass.fast's; `?t=` gives `bm_sc=2` both times. awda: 16/16 bodies ours, all marked refused. ap2: V0 accepted,
  X6 refused on both pages, X7 refused on www `?t=` and accepted on accounts.
- aa2a/pap REG: send 1 really carries ONLY `Cookie: bm_so` and gets a fresh session (`bm_s` of 732 chars, `bm_sc=3~~null~`, Max-Age=0).
  Send 2 carries the full jar (12 cookies) and gets `3~~null~`, Max-Age=0. The next `/nike/` stays the 2.7 KB stub. pap's body is the
  live bypass.fast body (V0).

**Correction: the SBSD "refused" marker does NOT predict whether the protected calls pass.**
| Session | SBSD verdict (marker) | `_abck` sent to username-lookup | username-lookup |
|---|---|---|---|
| awda S1 (ours, level 1) | refused | ~0~ | **200**, credentials 200, registrations 204 |
| awda S2 (ours) | refused | ~-1~ | **200**, credentials 200, registrations 204 |
| awda S3 (ours) | refused | ~-1~ | **200**, credentials 200, registrations 204 |
| ada2 S2 (X1, refused) | refused | ~0~ | 200, registrations 204 |
| ada2 S1, S3 (V0) | accepted | ~0~ | 200 |
| ap2 S1 (V0 live bypass body) | **accepted** | ~-1~ | **403 halt ×3** |
| ap2 S2 (X6) | refused | ~-1~ → ~0~ | 403, then 200 after `_abck ~0~` |
| ap2 S3 (X7) | www refused / accounts accepted | ~-1~ | 403 ×2 |
| ap2 S4 (V0) | accepted | ~-1~ | 200 |
- So awda, which RE_STATE records as "16/16 STILL refused", is actually 3 complete registrations made with **gofast-generated SBSD
  bodies**. ap2 S1, with live provider bodies that the edge accepted, got halted.
- A `bm_sc=3~1~<t>` with Max-Age=10 on the `?t=` POST does NOT block the page: the next `/nike/` returned the full ~1.7 MB page every
  time (awda, ada2, ap2). Only `3~~null~` with Max-Age=0 (the REG bm_so-only send) left the page as the stub.
- Without any SBSD POST, lookup was 403 (done/done2.har). So SBSD POSTs are needed, but their content verdict did not decide the outcome here.
- `_abck ~0~` was sent with 200 every time it appeared in these runs. Every 403 had `_abck ~-1~`, but ~-1~ also passed 4 times. The emails were not the
  deciding factor either: ap2 got 403 ×5 and then 200 on the same `NataliaKubiak4439384@pisz.to`.
- Update 10-04 (SENSOR_STATUS.md): across all HARs the halt tracks `_abck` (most 403s came from sessions whose sensors never reached
  `~0~`), so the sensor layer is the main driver.
- Open: what drives `edge_error: halt` on username-lookup. Candidates are `_abck` state and session velocity or history. The next
  experiment is level 1 (generated SBSD) with provider sensors (to get `_abck ~0~`), repeated, recording lookup status. If it passes, SBSD no longer needs the provider.

## 2026-11-11 — build `332c8ffa5b9a` template mis-map found & fixed (codex), but it is NOT the lookup fix

A separate agent (codex) analysed the SBSD captures offline and found a **real defect**: gofast's *static* template
for SBSD build `332c8ffa5b9a` mis-mapped ~50 of 129 signals — values under the wrong keys (`Ie122` held the ver
string, `Ie920` = "google chrome", `Ie743`/`Ie781` swapped) and wrong list separators (`&`/`$` where Chrome uses
`%`/`@`). `gofast sbsd check` confirmed it by bm_s length: Chrome's accounts posts = 1132 (accepted), ours = 1124
on all 6 (rejected). This is the known "www hard-challenge refused 21/21" gap (above), now with a named cause.

Fix applied (pushed live to akm.kubap.pl):
- `gofast sbsd learn --har` could not read `browserflow.har` directly (the capture strips `?v=` from the script
  URLs, so bodies won't decrypt). Workaround: a small HAR of Chrome's two **first** posts (www row 11, accounts
  row 27), each page's `v` taken from its HTML.
- Learned into a scratch store first (matched Chrome on all 129 signals), then pushed to akm `/sbsd` as `learn`
  (same request `gofast sbsd reference <build> --push` makes). A Go-style UA avoided a Cloudflare 1010. After the
  push a normal akm body decodes to **21** differing signals, all legitimately dynamic (timestamps/dates, the
  per-session checksums, the server's rotating device profile). Wrong-key/wrong-separator errors gone.
- Client (zalando-solutions) changes alongside it: keep `<`/`>`/`&` unescaped (`akamaiBody`); submit sensor asks
  gofast for `"trigger":"submit"` (flag 16384); first accounts sensor flag 2048 in field 4; login-page post order
  sensor×2, SBSD, sensor×2, SBSD, submit, lookup; homepage warmup; SBSD page URL stripped to origin+path
  (`sbsdPageURL`). **NOTE: zalando-solutions is normally off-limits to edit — these were made by codex at the
  user's direction. Unconfirmed against Zalando (no live run).**

**My assessment — the template fix is good hygiene but should NOT be expected to lift the lookup 403:**
- Codex judged success by bm_s length (1132), which **this very doc's pitfall warns against** ("Don't judge SBSD
  success by bm_sc/bm_s alone. Judge it by username-lookup.").
- The correction table above already shows **accepted live bypass SBSD still halted** (ap2 S1: accepted → 403 ×3)
  and **refused gofast SBSD still completed** (awda 3/3). SBSD content verdict does not decide the lookup.
- **Live A/B 2026-11-11 16:38/16:44 (own IP, no proxy) reproduced exactly that**: `--alternate-sbsd` → bypass SBSD
  `www-sbsd=accepted`, `_abck` cleared p3, **lookup 403 ×3**; `--alternate` (swap the sensor) → **bypass's own
  sensor also cleared `_abck` and still 403 ×3**. So neither our SBSD nor our sensor is the gate right now; the
  lookup refuses a cleared session regardless of who built it. **ROOT CAUSE later found (NOT velocity): a UA↔TLS
  version mismatch — the app sends Chrome 157 UA but a Chrome_152 tls-client handshake, which Akamai cross-checks at
  username-lookup. Fix = align the app's tls-client to Chrome_157 (see PLAN.md "2026-11-11").** The A/B couldn't see
  it: both arms shared the one Chrome_152 client; only sensor/SBSD varied, never the transport.
- **Confirm the only way that counts**: one live task + HAR, `gofast sbsd check --har` (first accounts post should
  now read bm_s ≈1132), THEN whether username-lookup returns 200. Expect the bm_s to rise and the lookup to likely
  still 403 until the wave lifts or the account pool is rotated.

### SBSD tool modes (as used here)
- `gofast sbsd learn --har <file>` — learn a build's template from real first posts in a HAR (needs `?v=` intact).
- `gofast sbsd check --har <file>` — per-POST bm_s length readout (accepted ≈1128/1132 vs rejected ≈1120/1124).
- `gofast sbsd inspect --har <file>` — decode/compare a captured body against the learned template.
- `gofast sbsd reference <build> [--push]` — solve via bypass.fast (paid) and optionally push to akm as `learn`.
- sensor `"trigger":"submit"` — gofast builds the pre-lookup submit sensor (flag 16384) Chrome sends.

## Pitfalls already hit (don't repeat)
- Don't judge SBSD success by `bm_sc`/`bm_s` alone. Judge it by username-lookup / registrations (see the correction above);
  the marker is a fast readout alongside it (10-13).
- Don't test SBSD with a sensor that fails: with `_abck ~-1~` the lookup mixes both layers. Use the default sensor in both arms.
- Save the run log (`| Tee-Object runs\<name>.log`, or `--log` once built): the `?` rows and the per-POST `bm_sc` are only there.
- Don't conclude from a flow until `sbsd check` shows WHO made the posted bodies (16:43/16:48 retraction).
- Don't read a verdict off a non-first POST.
- Don't treat repeated identical `?t=` POSTs in aa2a/pap as an app bug: that was the REG two-send design.
- `nicehugew.har` is 605 MB, which is over the V8 string limit. Parse it with Python `json`, not Node `JSON.parse`.
