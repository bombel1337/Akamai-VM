# Plan: crack the per-delivery opcode map and recover `din`

> **Historical (2026-08-24).** Done: `din` and `dvc` are computed statically by replaying the delivery's integrity
> checks (`pipeline.PredictDin`/`PredictDvc`, RE_STATE cont.122-133). Open cases are tracked as Plan v6 N2 in
> [PLAN.md](PLAN.md).

Goal: read the `din` ordering out of the ZY VM program statically, so cold-start `/sensor` needs no cache,
no reference sensor, and no Node. `ver` and `key` are already static (cont.66); `din` and `dvc` are not.

Status this plan starts from (cont.66/67): ZY is 954 bytes of VM bytecode holding five 23-element
permutations; the delivery's real din is none of them and no product of them up to length 10; opcode
numbering is per-delivery; `helper/opcodes.js` is an incomplete dump from a missing `vm_bundle.json`; and
the program does not decode linearly from 0 to its end.

## The one thing that could make all of this unnecessary

`vendor accept --mangle din` — identity din vs true din, same delivery, one live run. cont.66 raised the
suspicion that din order is not load-bearing at all: every entry is a self-describing `{"tsd":0}`, akamai's
own code emits identity order under Node, the order "varies per capture", and the script carries **five**
unrelated orderings while using none of them verbatim. If identity clears `~0~`, Phases 1-3 below are dead
work. **Run this first.** It needs a fresh page URL and hits Akamai live, so it is the user's call.

## Phase 0 — cheap recon, hours, may collapse the whole problem

Three tests that are individually short and each of which could change everything downstream.

**0a. Actually read the VM interpreter.** — ★ DONE (cont.68): this SOLVED the renumbering. `canonical = (raw - base) mod 256`, `base = (xor_of_bytes + HR) % 256` = 145 for the oracle. Phases 1-2 below are now much cheaper: semantics are readable in the handler table, so no CSP, no Rosetta alignment, no stack-effect inference is needed. Original note follows. `S3 = (function jRSZdHcHUf(){…})` at `oracle.final5.js:1426` was
located but its body was never read: brace-matching broke on a `}` inside a string literal and the attempt
was abandoned in favour of searching the whole file. Extract it properly via the go-fast AST (find the
`FunctionLiteral` named `jRSZdHcHUf`, print its body) and read the dispatch directly. The searches that came
back empty covered `switch` statements and arrays of functions; they did NOT cover an if-else chain, a
computed method call like `this[op]()`, or a lookup keyed through one of the string tables. The interpreter
exists and it must dispatch somehow.

**0b. Hunt the renumbering table.** Renumbering is per-delivery, so something in the delivery must express
it — most likely a 256-element permutation, or a permuted ordering of handler definitions. `ExtractPermutations`
already exists and takes `n`; run it with n=256 (and 128, 64) over: the raw script bytes, every cracked string
table, the decoded numeric table, and the three ~600-element small-int arrays at offsets 18219 / 21251 /
197593. A hit hands over the map outright and skips Phases 1 and 2 entirely.

**0c. Is `dvc` even a separate problem?** Apply cont.66's method to the dvc letter permutation: check whether
it appears as a literal anywhere, and whether it is built by the same ZY-style VM path. Cheap, and it decides
whether Phase 3 delivers one constant or both.

## Phase 1 — a reachability decoder (the actual fix)

The linear model is refuted: no width assignment walks 0 → `len(code)` cleanly. Op 97 carries a function
**entry offset**, so bodies are placed by address, not laid out contiguously.

Replace `DisassembleUnknown`'s straight-line walk with a worklist over reachable code:

1. Seed the worklist with the program entry.
2. Decode forward from each seed until a terminator.
3. On a branch (5-byte: 1 flag + 4-byte target), a goto (4-byte target) and a function literal (6-byte:
   flag, argc, 4-byte entry), push the target as a new seed.
4. Stop a trace at the eof opcode.

The payoff is not just correctness — it is a far stronger constraint set. **Every jump target must land on a
decoded instruction boundary.** That is a dense system of cross-references over the same 954 bytes, and it is
what should collapse the width search that currently explodes. Solve widths as a CSP with propagation
(assign, propagate boundary constraints, backtrack) rather than DFS-to-the-end.

Keep what already works unchanged: `DetectStringOps` (pins `0x8f`/`0xa4`) and `ExtractPermutations`.

**Gate:** the decode covers every byte of both fixtures with no overlap, every jump target hits a boundary,
and all strings come out intact (`window`, `navigator`, `indexOf`, `length`, `isArray`).

## Phase 2 — attach semantics

Widths alone do not say what an opcode *does*. Assign meaning by structural signature, cheapest first:

- Already known: the two string opcodes; the eof opcode (ends every trace); goto and the two conditional
  branches (4-byte targets); call (3-byte); function literal (6-byte with an entry).
- **Use the Rosetta pair.** `git show HEAD:script/bytecode.txt` and the working-tree copy are the SAME program
  in two numberings (matching `00 00 01 9b` length, matching `"-1"`, `0x4f`↔`0x53`, `0x12`↔`0xe1`). Decode
  both with Phase 1 and align instruction-by-instruction: identical positions must be the same instruction,
  which yields a direct bijection across every opcode either program uses.
- Fill the arithmetic/stack remainder by stack-effect inference: each opcode has a fixed net stack delta, and
  the deltas must make every trace balance. That pins binary operators as a class; distinguishing `+` from
  `-` needs the din output itself, which Phase 3 supplies.
- Treat `helper/opcodes.js` as a *hint set*, never as ground truth — it is a partial dump and its width counts
  are already known to be wrong as limits.

## Phase 3 — read `din` out of ZY

Symbolically execute ZY over its real inputs: the 23-element base array (confirmed to be `dinBaseOrder`) and
the five permutation tables. Recover the rule that selects or composes them.

**Gate:** the rule must reproduce the oracle exactly —
`din = [10 14 21 5 7 11 1 17 9 3 20 13 18 12 2 22 19 6 16 4 0 15 8]` for `sensor/debug.json`
(script sha256 `855a960b…`, key 4807943). Then confirm on a second delivery before trusting it; one
`(script → truth)` pair is thin against re-randomising obfuscation.

Then wire into `sensor/staticextract.go` beside `ver`/`key`, set `Confidence.Din`, and the existing 422 in
`serve.go` stops firing for din on cold start.

## Honest risk

Phase 1 is well-founded and I expect it to work. Phase 2 is where this could stall: stack-effect inference
distinguishes *classes* of opcode, not individual ones, and the Rosetta pair only covers opcodes those two
programs actually use. If Phase 2 leaves the ZY-relevant opcodes ambiguous, the fallback is narrower and
uglier — hand-decode the ~50 instructions around the five permutation tables rather than lift the whole VM.
That is enough for din and nothing else.

**Decision point:** call it after Phase 0. If 0b finds the renumbering table, this is a day. If Phase 0 comes
back empty, Phases 1-3 are multi-day work whose value depends entirely on the `--mangle din` answer — which
is why that run should happen first.
