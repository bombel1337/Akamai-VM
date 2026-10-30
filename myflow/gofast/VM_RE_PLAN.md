# Finish the offline `/sensor` API — reverse `dvc` + `ajr`

> **Historical (2026-08-20).** Done: `dvc` is static and the `ajr` head format is read statically (or off one node
> run). Script versions still unread are tracked as Plan v6 N2 in [PLAN.md](PLAN.md).

**Goal:** `POST /sensor` (gofast serve) returns a `sensor_data` string that, when the caller posts it,
clears `_abck ~0~`. Pure offline — NO sandbox/wred at request time. gofast computes every field.

**This is the ONLY remaining work.** Everything else is done and proven:
- cipher, transpose, prefix assembly — byte-exact (`vendor_roundtrip_test.go`: 8/8 vendor payloads
  re-encoded identically).
- 96/120 fields session-constant and correct; grid shape (39/55 keys); f3 + meta (bisect: both clear);
  tovl, ajt, keyboard, mouse, streams, devmotion, perf, tid/sts/hal/ran — all bisect-exonerated.
- Per-delivery `section0` + transpose `key` + `din`/`dvc`-perm already extracted (kept as-is, per scope).

**The entire gap = 2 fields**, both computed by the VM from decoder-hidden functions:

| field | what it is | why ours is wrong |
|---|---|---|
| **`dvc`** prefix | 20-char token from the script's string decoder (charset `12379BQYacdfghijklmprsvwy`); per-post, deterministic ⇒ a hash of device/session state | we emit random chars in that charset; the real value is a specific hash we can't compute |
| **`ajr`** V/N/tail | ajax-request timings: `1,V,2,V/2,K,V/K\|N\|N,1,col3,col4,col5`. **Proven reproducible** (a real ajr from another post clears). col3≈ssts (done). | V/N/col4 have an internal consistency our range-based synthesis misses |

---

## The one blocker: the string decoder

`wre deobf` structurally cleans the script but the field names AND the `dvc`/`ajr` format constants
(`|`, `+`, `/2`, `"ajr"`) are produced by the script's string decoder at RUNTIME, not literals. Static
reading can't surface the producers. **Everything below hinges on resolving the decoder once.**

### Step 1 — resolve the decoder (pick the cheapest that works)

- **1a (preferred, sandbox-only): dump the decoder's string table via `wred eval`.** The decoder is a
  function `dD(i)`→string over a fixed table. In the live realm, call it across its index range and dump
  every output, then map indices back into `login_script.clean.js`. Reuse the working `wred eval` +
  `prelude` hook path (`scratchpad/hookprobe*.js`). One run yields the whole table.
- **1b (fallback): `wre capture`** records a browser run → a call table → `wre deobf` with the recording
  resolves the strings. Needs a real Chrome (currently excluded) — only if 1a stalls.
- DoD: a `login_script.resolved.js` (or an index→string map applied to the clean script) where `dvc`,
  `ajr`, `get_telemetry`, and the format constants are readable.

### Step 2 — locate + read the two producers

In the resolved script, find the functions that build `dvc` and `ajr`:
- `dvc`: search the resolved names for the device-verification field; read how the 20-char prefix is
  produced — which bytes are hashed/encoded and with what primitive (`wre locate --role hash`, or grep
  the resolved source; the `dD()[KI()]` decoder + a hash over the device block is the hypothesis).
- `ajr`: read the accumulator that produces V and the tail; confirm what col4/col5 measure and the
  V↔N↔col3 relationship.
- DoD: pseudocode for both, precise enough to port.

### Step 3 — port to Go, gate each

Port into `sensor/login.go`:
- `dvc` prefix: implement the hash/encoding. **Reuse `sensor/signals.go`** — it already has this script's
  djb2 + MurmurHash3 primitives. The decoder alphabet is known (`sensor/cipher.go` shares the family).
- `ajr`: replace the range-based V/N/tail with the derived formula.
- **Gate:**
  - `dvc`: `gofast vendor bisect --fields dvc` must flip BREAKS → CLEARS (dvc is not ssts-coupled, so the
    bisect is valid for it).
  - `ajr`: the bisect false-breaks ssts-coupled fields, so gate `ajr` via the FULL sensor once `dvc` is
    done — `gofast vendor accept --only gofast` reaching `~0~` confirms both together.
- Add offline conformance assertions so neither regresses.

### Step 4 — offline `/sensor` clears

`serve.go`'s `/sensor` path already generates via `GenerateLoginSensor`. With `dvc`+`ajr` ported, remove
any bridge dependency: `POST /sensor` → the caller posts the returned body → `_abck ~0~`.
- DoD: `gofast vendor accept --only gofast` clears; then a live 3-post loop through `gofast serve`
  clears, with the caller sending the returned `userAgent`/`secChUa` headers.

---

## Tooling (all in place)

- **`wre`** built (Docker `rust:1.97`; `scratchpad/wre/target/release/wre`, run via `scratchpad/wre.sh`).
  `deobf`, `vm lift`, `mount`, `locate`, `sweep` all work. `targets/akamai.toml` drafted.
- **`wred`** (`D:/wre-bin/wred.exe`) — live realm for `eval`/`prelude` string-table dump (Step 1a).
- **gofast RE harness** — `vendor bisect` (per-field gate, incl. `--vendor-shift` cross-post and prefix
  fields), `vendor accept` (3-arm live), `vendor_roundtrip`/`conformance` tests. `sensor/gridfield.go`
  does surgical substitution.
- **gofast decompiler** (root) — an alternate lifter if the wre path fights.

## Verification

```sh
cd myflow/gofast
go test ./...                                # conformance + roundtrip, offline
gofast vendor bisect --fields dvc            # dvc gate: BREAKS -> CLEARS
gofast vendor accept --only gofast --page <login url>   # full sensor -> _abck ~0~
gofast serve                                 # then POST /sensor, caller posts the body
```

## Honest risks

- **`dvc` may be a hash over real device readings** the offline env can't reproduce bit-for-bit (canvas,
  audio, WebGL). If so, dvc needs those exact device values baked in (from one capture per device) — not
  computed — which is still offline at request time, just device-pinned. This is the main unknown.
- **`ajr`'s remaining consistency** (V/N/col4) may tie to real request timings; the cross-post proof says
  a valid ajr is acceptable, so a correct FORMULA suffices even if we can't recreate the exact session
  values — but the formula must be read from the producer, not guessed.
- **Script rotation** permutes identifiers/opcodes per delivery; `opcodes_from_dump.js` and
  `wre locate --lock`/`drift` track producers across rebuilds. The decoder-dump (Step 1a) is re-run per
  rotation.
- If a field proves truly server-seeded (no client derivation), offline generation of it is impossible
  and the `gofast bridge` remains the fallback for that field only.
