# Codex task — make the offline sensor emit the correct per-delivery FIELD SET

> **Historical (2026-09-14).** A one-off task, closed by FIELDSET_AUDIT.md. Current state:
> [PROJECT.md](../../PROJECT.md), [PLAN.md](PLAN.md).

## Repo & where to work
- Repo: `Akamai-VM`, branch `sensor-values`. Work in `myflow/gofast`.
- Windows host, PowerShell + Git-Bash both available. Go module `gofast`.
- **Never start a server.** If you need a running API, print the exact command for the human to run and stop. (Project rule: the human runs all servers.)
- **Prove every value.** Do not hardcode or guess a field value/set to make a test pass. Every change must be justified by a real cleared capture or by the delivery's own script. If you cannot prove it, say so and stop rather than guessing. (Project rule.)
- Client target is **Windows Chrome**; keep that fixed.
- Commit message trailer: `Co-Authored-By: Claude Opus 4.8 <noreply@anthropic.com>`.

## Background (already done — do NOT redo)
The `din`/`dvc` permutation extraction was fixed and committed (`7fed417`): an Aq-table key was mis-read one byte off; a corroborated-alignment fallback (`pipeline/aqalign.go`) now recovers the true `din`/`dvc`, verified against posted-payload ground truth (8 true din + 8 true dvc, 0 wrong). That work is complete. This task is a **different** problem.

## The problem
The offline generator produces a decryptable, internally-consistent sensor (offline validator scores 13/13, or 12/13 where only the cumulative-`mev` `mouseCount` differs), but a live 3-post run against `accounts.zalando.com` still leaves `_abck` at `~-1~` (never `~0~`).

The strongest concrete discrepancy: **our grid emits a much larger top-level FIELD SET than a real cleared session from the same machine and site.**

Ground truth — a real Windows Chrome 153 session that CLEARED (`_abck ~0~`), committed at `captures/win_cleared/` (four payloads, `transposeSeed=5577796`, plus its `script.js`):

- **Idle post** (p0, p3): exactly **5** fields — `ajr din fpc fpt ver`
- **Active post** (p1, p2): exactly **17** fields — `ajr ajt din dme doe eem ffs fpc fpt inf kev mev mst pev pur ver vev`

Our last live posts (saved at `jsrun/debug/post{0,1,2}_sensor.txt`, `transposeSeed=1851401`) emit:

- post0: **39** fields
- post1/post2: **30** fields

Our active post contains **all 17** real fields **plus 13 extras that appear in NONE of the 4 real cleared posts**:

    dsi ffl hls if o9 oev pde per pus sde sww tev wsl

Extra collector outputs that a real Chrome running this delivery would not emit are a structural bot tell — this repo already records UA/field self-contradiction as silently fatal (`RE_STATE.md`, search "silently").

### Likely root cause (verify, don't assume)
The generator builds every grid from `sensor/login_canonical.json` (see `sensor/login.go` around line 52 and `GenerateLoginSensor`). That canonical carries a broad field set (~160 keys incl. nested), and the generator reproduces its field set for every delivery. But the FIELD SET is **per-delivery** (Akamai varies which collectors a delivery runs), just as `din`/`dvc` are per-delivery. So a canonical captured from one delivery emits the wrong field set for another.

## Reproduce the evidence
Two diagnostic tests already exist and pass; read their output first:

    go test ./sensor -run TestFieldCountAcrossPosts -v -count=1
    go test ./sensor -run TestOursVsClearedSameMachine -v -count=1

`sensor/fieldcount_test.go` prints the field set of each real cleared post and each of our posts. `sensor/machinediff_test.go` diffs our grid against the real cleared grid field-by-field. `captures/win_cleared/README.txt` documents the reference.

## What to determine (proof-first) before changing anything
1. **Is the field set delivery-specific or is our canonical simply bloated?** Compare the field set our canonical yields against `captures/win_cleared` AND against any other real cleared captures in `captures/` and `sensor/vendor/`. If real cleared sessions across *different* deliveries all send the same tight set (idle 5 / active 17) and never the 13 extras, the extras are wrong unconditionally. If the set genuinely varies per delivery, the generator must derive it per delivery (from the served delivery's script or reference), not from a fixed canonical.
2. **For each of the 13 extra fields, is it legitimate for the served delivery?** Field names in the script are obfuscated (a plain-text grep for `"sww"` finds nothing — confirm this before relying on any text search). Determine emission the right way: which fields the delivery's own script actually collects, and/or which fields every real cleared capture omits.
3. Decide the rule that is *provable*, e.g. "emit only the fields present in a real cleared payload for this delivery/flow," and where it must live (generator output filter vs. a corrected/derived canonical).

## The fix
Implement whichever the evidence supports:
- If the extras are wrong unconditionally: stop emitting them — prefer correcting/rebasing the canonical or filtering the generator's output to the proven field set, keeping idle-vs-active distinction (idle post carries only `ajr din fpc fpt ver`).
- If the set is per-delivery: make the generator emit the field set derived from the served delivery (mirror how `din`/`dvc` are now computed per delivery), with a safe refusal when it can't be determined — never ship a guessed set.

Keep `pur` in mind as a smaller related discrepancy: the real browser sends the page URL **percent-encoded** (`redirect_uri=https%3A%2F%2F…`); ours decodes it (`https://…`). Fix only if you can prove the encoded form is what a real client sends (the committed capture shows it is).

## Constraints on the change
- Do not weaken or bypass the `din`/`dvc` work or the offline validator checks.
- Do not break existing `sensor` / `pipeline` tests. Run `go test ./...` (it is currently green; the suite is ~15 min).
- Add a regression test that asserts our active-post field set is a **subset** of (ideally equal to) a real cleared active post's, and our idle-post set equals the real idle set — driven off `captures/win_cleared`.
- If a step is blocked (e.g. the set is per-delivery and no captured reference exists for the served delivery), finish everything that isn't blocked, then state exactly what's missing and what capture would unblock it. Do not fabricate a reference.

## How to verify you're done
1. `go test ./...` green, including your new field-set regression test.
2. `TestFieldCountAcrossPosts` shows our idle post = 5 fields (`ajr din fpc fpt ver`) and our active post = the proven set with none of the 13 extras.
3. Print the exact PowerShell commands for the human to rebuild and run (`go build -o gofast.exe .`; `.\gofast.exe serve --addr 127.0.0.1:18080`; the `POST /sensor` contract), since only a live run flipping `_abck` `~-1~ → ~0~` is the real pass/fail — but do not run the server yourself.

## Key files
- `sensor/login.go` — `GenerateLoginSensor`, grid assembly, field emission.
- `sensor/login_canonical.json` — the base grid whose field set is reproduced.
- `sensor/gridfield.go` — `GetGridField` / `SetGridField` / field scanning.
- `captures/win_cleared/` — the real cleared reference (ground truth for the field set).
- `jsrun/debug/post{0,1,2}_sensor.txt`, `jsrun/debug/script.js` — the last live (non-clearing) run.
- `sensor/fieldcount_test.go`, `sensor/machinediff_test.go` — the diagnostics.
- `RE_STATE.md` — running research log; append your findings as a new dated entry.
