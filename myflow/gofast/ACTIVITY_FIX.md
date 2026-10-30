# Login activity chronology fix — 2026-09-16

> **Historical.** A one-off fix record. Current state: [PROJECT.md](../../PROJECT.md), [PLAN.md](PLAN.md).

The failed sequence reported no movement at 4,010 ms, then introduced 100
mouse samples dated before that snapshot. The generator suppressed movement
for posts 0 and 1 while scheduling it from roughly 400 ms after session start.

## Change

`GenerateSession` now persists `LoginActivity` in the opaque context. The two
opening posts remain idle. Post1 establishes the end of that idle phase;
subsequent mouse and visibility event times use that fixed offset. Events are
emitted only when their scheduled time has arrived. Mouse counters, velocity
totals, `ajr`, and `dvc` are derived from the updated rows and values.

The direct `vendor accept` generator also carries this state. Code building
multi-post sequences directly through `GenerateLoginSensor` must pass the same
optional `*LoginActivity` on every call. Calls without it retain the previous
standalone fixture behavior. Experimental `GOFAST_POOL=1` replay is unchanged.

An older post0 context can establish timing at its next idle post. Older
contexts from post1 onward lack the required boundary and return an error
requesting a fresh session. A send time before the previous snapshot is rejected.

## Verification

- The new regression failed before the fix with exactly 100 backdated rows
  for the reported ages (25 / 4,010 / 8,550 ms); it passes with zero afterward.
- Immediate requests and delayed opening requests also pass, including event
  cutoff times, stable history, counters, `ajr` references/digests and `dvc`.
- Context compatibility and backwards-clock checks pass.
- Focused sensor regressions passed (24.216 s); HTTP handler clock, pacing and
  client-hint tests passed (3.697 s).
- Built `gofast-fixed.exe` with `go build -buildvcs=false -o gofast-fixed.exe .`.
  VCS stamping was disabled because Git rejected repository ownership under
  the build identity. No global Git configuration was changed.

## Run

Stop the old service, then run from this directory:

```powershell
.\gofast-fixed.exe serve --addr 127.0.0.1:18080
```

Start a fresh client session without an old `context`; carry each newly returned
context into the next request. No additional request properties are required.

This fixes the demonstrated chronology inconsistency. Live `_abck ~0~`
clearance has not been verified; this is not evidence of server acceptance.
