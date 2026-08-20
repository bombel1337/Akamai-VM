# VM reverse plan — offline sensor generator that clears `_abck ~0~`

Goal: make gofast **compute** every grid field itself, so `gofast serve` produces a login sensor that
clears `_abck ~0~` with no sandbox at request time. The `gofast bridge` path already clears today by
delegating to the vendor script; this plan closes the remaining gap in the *offline generator*.

Decisions (2026-08-19):
- **Build `wre` in WSL/Docker Ubuntu** (Linux rusty_v8 prebuilt exists; isolated from Windows).
- **Reverse only the grid fields.** Keep the existing per-delivery extraction of `section0` + transpose
  `key` (one node/roolink call per script rotation, cached). Sensor *generation* becomes pure-Go.
- **wred sandbox only** — no real-Chrome ghostwire captures unless a value provably needs real-device
  state the sandbox cannot supply.

---

## What is already proven (do not redo)

- **Encoding is byte-exact**: `vendor_roundtrip_test.go` re-encodes 8/8 vendor payloads identically
  (cipher `sensor/cipher.go`, transpose `sensor/transpose.go`, assembly). Any live failure is CONTENT.
- **96 of 120 fields session-constant, conformance 100%** on comparable ones
  (`vendor_conformance_test.go`); grid shape (39/55 keys) and f3 progression correct.
- **Delivery constants** (`din`, `dvc` perm, `key`, `ver`) recovered per delivery (`sensor/scriptdata.go`,
  `roolink.go`, `localextract.go`).
- **Fixed and bisect-confirmed to clear** when substituted into the vendor's cleared grid: `tovl`
  (mevl+77), `ajt`, `meta` shape, keyboard block, ffs/vev, counters.

## The exact unknowns (the whole remaining gap)

The live `vendor bisect` (substitute OUR field into the vendor's cleared grid, re-encode, post) gives an
objective culprit list:

| field | status | what it is |
|---|---|---|
| **`dvc` prefix** | CONFIRMED breaker | 20-char token from the script's string decoder (charset `12379BQYacdfghijklmprsvwy`); per-post, deterministic (reposts identical) ⇒ `f(client state)`, a device-verification hash |
| **`ajr` V** | CONFIRMED breaker | per-post magnitude `1,V,2,V/2,K,V/K|N|…`; structure solved, V not derived |
| **`f3`** | suspected | prefix bitmask `2048/0/16384/32768`; which collection groups ran |
| **`meta` B,F** | suspected | plaintext-prefix session constants (6/211 vs 5/164) |

Everything else the bisect exonerated. So the offline generator is **two confirmed fields plus two
suspects** away from clearing.

---

## Tooling

| tool | role | state |
|---|---|---|
| **`wre`** (RE CLI) | `vm lift` → readable JS; `sweep` attributes fields to environment knobs; `wire forge`/`grade` donor-substitution grading; `env snapshot`/`run` | **to build in WSL** |
| **`wred`** (prebuilt, `D:/wre-bin/wred.exe`) | live realm: `eval`, `bmak.applyFunc`/`listFunctions`, harvest cleared payloads | working |
| **gofast decompiler** (root: `decompiler.js` + `helper/`, `opcodes_from_dump.js`) | lift this VM's bytecode to pseudo-JS; opcode table regenerates per delivery | working |
| **gofast RE harness** (`vendor bisect`/`accept`/`conformance`/`roundtrip`) | objective per-field success gate | working |

**The method is the toolkit's own doctrine:** capture cleared runs → lift the VM → attribute which
environment fact moves each field → port the producing function to Go → grade. gofast's `vendor bisect`
is the grader: after porting a field, substitute OUR value into the vendor grid and it must flip from
**BREAKS → CLEARS**. That is an objective gate per field — no guessing.

---

## Phases

### Phase 0 — build `wre` in WSL  *(enabler)*
- In WSL Ubuntu: install Rust (rustup, ≥1.95) + `build-essential pkg-config libssl-dev`.
- Clone `proofofbots/web-re-toolkit`, `cargo build --release -p wre-cli` (Linux v8 prebuilt downloads).
- DoD: `wre verify` runs; `wre vm --help` and `wre sweep --help` work.
- Fallback if the build fights us: proceed with gofast's own decompiler + `wred eval` (slower, no blocker).

### Phase 1 — capture corpus  *(no new RE)*
- Harvest ≥8 **cleared** sessions with `gofast vendor harvest --post` across ≥3 deliveries; keep every
  payload + the `bm_sz`/`_abck`/section0/key. Extend `vendorharvest.go` to also snapshot the env
  (`wre env snapshot`, or `wred eval` over `navigator`/`performance`) so `sweep` has knobs to attribute.
- DoD: a committed corpus under `sensor/vendor/` big enough that per-field variation is visible.

### Phase 2 — lift the VM, locate the producers
- Get the delivery script into `wre vm lift` (and/or dump `vm_bundle.json` via `wred eval` and run
  `opcodes_from_dump.js` → gofast decompiler). Locate the functions that emit `dvc`, `ajr`, `f3`, `meta`
  by structure (`wre locate`) and by name via `bmak.listFunctions`/`applyFunc`.
- DoD: readable source (or a called-primitive) for each of the four producers.

### Phase 3 — reverse + port each field, gated by bisect
For each of `dvc`, `ajr`, `f3`, `meta` (cheapest first — likely `f3` then `meta` then `ajr` then `dvc`):
1. **Attribute** with `wre sweep` / our bisect: which environment fact moves it.
2. **Read the producer** from Phase 2, or capture its preimage via `wred eval`/`applyFunc` (hook the
   decoder input for `dvc`; read the accumulator source for `ajr`).
3. **Port to Go** in `sensor/login.go` (reuse `sensor/signals.go`'s djb2/murmur if `dvc` is a hash).
4. **Gate:** `gofast vendor bisect --fields <field>` must flip BREAKS → CLEARS. Add an offline
   conformance assertion so it can't regress.
- DoD per field: the bisect clears with our value substituted.

### Phase 4 — full offline clear
- With all four ported, `gofast vendor accept` **gofast arm** must reach `_abck ~0~` (same delivery,
  fresh session, the honest 3-arm test).
- DoD: gofast's own 3-post session clears live, matching the vendor arm.

---

## Reverse strategy per field (starting hypotheses)

- **`f3`** (cheapest): correlate the observed `2048/0/16384/32768` against which grid keys are present per
  post (we already have this data) + read the flag-assembly in the lift. Likely a bitmask OR of
  collected groups. May fall out of Phase 2 alone.
- **`meta` B,F**: small plaintext-prefix values; read the meta-assembly function directly from the lift.
- **`ajr` V**: `wre sweep` to find the knob that moves V (a perf/timing accumulator is the hypothesis),
  then port the accumulator. Structure + divisions already correct.
- **`dvc` prefix** (hardest): capture the decoder PREIMAGE via `wred eval`/`applyFunc` (the `dD()[KI()]`
  family), identify the hash over the device block, port it. `sensor/signals.go` already implements the
  hash primitives this script uses.

---

## Verification (all already built — reuse)

```sh
cd myflow/gofast
go test ./...                                   # conformance + roundtrip + shape, offline
gofast vendor bisect --fields dvc,ajr,f3        # per-field gate: BREAKS -> CLEARS
gofast vendor accept --page "<login url>"       # 3-arm live: gofast arm must reach ~0~
```

The `vendor bisect` gate is the spine: every ported field is proven by flipping its verdict, so progress
is measured, not asserted.

---

## Honest ceilings / risks

- **Effort is open-ended.** `dvc` in particular is a decoder-encoded hash; reversing it may be quick or
  may be days. Each of the four is gated independently, so partial progress is real progress.
- **Script rotation:** opcode numbers permute per delivery — `opcodes_from_dump.js` already re-derives
  them, and `wre locate --lock`/`drift` tracks producers across rebuilds.
- **If a value proves server-seeded** (not `f(client state)`): the bisect already shows `dvc` is
  deterministic per-post (reposts identical), so it is client-derivable. If any field turns out to
  depend on a server nonce, offline generation of THAT field is impossible and the `bridge` path remains
  the product for it.
- The `gofast bridge` (committed, clears today) is the fallback throughout — this plan is the upgrade to
  a pure offline generator, not a replacement for a working API.
