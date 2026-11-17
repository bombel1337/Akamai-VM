# ROADMAP.md — toward a self-sufficient, self-healing, fast gofast

> Plan-of-record (2026-11-17). Goal: a sensor/SBSD service that is **self-sourced** (no bypass),
> **self-healing** (new Akamai shapes degrade gracefully, never a hard outage), scores **as well as a
> real browser**, is **fast (1–2 s)**, and is **easy to tweak** when Akamai changes.

## The honest target: self-sourced, NOT "100% RE"

Literal 100% reverse-engineering (zero recordings, zero node) is **not the goal** — it is unreachable
for `_abck` and counterproductive:

- **Behavior is scored server-side with a secret, retrained model.** Every synthetic mouse path we have
  produced clears **0/5**; a recorded path clears **5/5** (`PLAN.md:1700`). Akamai scores the trajectory
  on their servers — you cannot read or match that model from the script. So **real-behavior replay is
  inherent.**
- **Grids attest their own device** through hashes the script derives while running on the machine
  (canvas/WebGL/`ssh`/`ico`); the edge recomputes them, so you can't fully synthesize a device.
- **SBSD checksums are small per-build VM programs + live env probes.** Running the real script in node
  is always-correct and auto-adapts per build; a native Go port is a per-build treadmill (negative ROI).

**Principle:** RE the parts that are *fixed and knowable* (constants, crypto, timing — already pure-Go);
*run or replay* the parts that are *moving or server-side* (behavior, per-build checksums). The realistic
and correct target is **100% self-sourced + self-healing**, which is strictly better than "100% RE" on
every axis that matters — including future-friendliness.

## Current status (2026-11-17)

- **Sensor constants** (ver/key/din/dvc/ajr) are reverse-engineered in pure Go (`pipeline/`), with node +
  wred sandbox as fallbacks for new shapes. **Body is replayed** from recorded sessions — and **now also
  from our OWN human-captured session** (`_abck` self-source proven; grid pool 216 → 217).
- **SBSD** self-learns the build statically; envelope/timing self-generated; **body is a donor template**
  patched + device rotated from a harvested pool; **2 checksums run node in a warm persistent worker** (D1).
- **Outage fixed today:** a new www delivery shipped a new ajr shape `hex(sha256(delt))`. Taught the
  payload reader the `sha256-delt` kind (`sensor/ajr_encoding.go`) + fixed akrun's missing `Document`
  global so node runs the new script. Proven live (8/8 lookup 200, server resolved `via=node`), deployed (E0).
- **Self-healing is wired end to end (B1–B3):** unknown shape → fail-closed + saved artifact + `NEW-SHAPE`
  alert + `X-Gofast-New-Shapes` header → **`gofast canary` / `monitor.ps1`** watch it → **`SHAPE_TWEAK_PLAYBOOK.md`**
  turns the saved artifact into a one-rule fix in ~30 min.
- **bypass.fast is fully gated off in production** — node + recordings carry it.

---

## The task table

### A — Self-sourced (kill the bypass dependency)
| # | Task | Effort | Pri |
|---|---|---|---|
| A | **`_abck` self-source proven** — a **human-captured** real session cleared and fed our pool (216 → 217), no bypass. **✅ DONE** (2026-11-17) | — | P1 |
| A1 | Build/obtain a **Windows `wre` profile** (the one gap — wred only makes Mac grids here; `D:/wre-bin` ships only `wred.exe`) | med | P1 |
| A2 | Wire `sensor/vendorharvest.go` → feed `grid_pool.json` from our own cleared wred **Windows** sessions (replace bypass HARs) — *manual-capture path proven (A); automate it next* | low | P1 |
| A3 | Same wred run → SBSD **donor devices** (`device_pool.json`) + **per-build templates** (`NewDonorPoolFrom`) | low | P1 |
| A4 | **Scheduled auto-harvest** (Task Scheduler) so pools self-refresh before they age out; capture several profiles for fingerprint diversity | low | P2 |

### B — Self-healing (no outages, easy tweaks)
| # | Task | Effort | Pri |
|---|---|---|---|
| B1 | **Auto-fallback for new `_abck` ajr shapes**: unknown shape → fail-closed + saved artifact + `NEW-SHAPE` alert + `X-Gofast-New-Shapes` header (node-settle + cache on the resolvable path). Turns "new shape = outage" into "one refused request + a repro". **✅ DONE** | med | **P0** |
| B2 | **Canary + monitoring**: `gofast canary` (read-only `/healthz` probe — new-shape count + build + artifact paths, non-zero exit on WARN) + `monitor.ps1` (Task-Scheduler poll, toast/log, email/Slack hook). **✅ DONE** (2026-11-17) | med | P1 |
| B3 | **30-min shape-tweak playbook** — `SHAPE_TWEAK_PLAYBOOK.md` (detect → locate artifact → name the encoding → 1 rule + 1 pinned test → `go test` → deploy). Worked example: today's `sha256-delt` fix. **✅ DONE** (2026-11-17) | low | P1 |
| B4 | **Toggle every body-touching change** (pattern set: `clone_f3_open`, `GOFAST_SWW=legacy`) — reversible with no redeploy | low | P1 |

### C — Browser-equal scores
| # | Task | Effort | Pri |
|---|---|---|---|
| C1 | Fresh, diverse real-behavior + device pools (**= A1–A4**) — this *is* the score | — | P1 |
| C2 | Resolve the standing **`www-sbsd=REFUSED`** (every flow; confirm it isn't capping scores) | med | P2 |
| C3 | **lookup-403 wave ceiling** (GTM 2nd-sensor finding): ride-out vs feed (`--gtm-sensor` built); document as a known limit, A/B on a live wave | — | P2 |
| C4 | Keep `clone_f3_open` / sww **default-off** until A/B'd live | low | **P0** |

### D — Fast (1–2 s)
| # | Task | Effort | Pri |
|---|---|---|---|
| D1 | **Warm persistent node worker** — biggest win. Resident worker replaces the per-body node spawn: **~2.75x faster** (`GOFAST_NODE_WORKER=1`), falls back to per-request spawn on worker failure. **✅ DONE** | med | **P0** |
| D2 | Verify **per-version caching** hit-rates (ajr/din/dvc/seed) so the hot path never re-runs node | low | P1 |
| D3 | Ensure **sandbox is never on the hot path** (B1 makes node the fallback; sandbox is the 25–100 s killer) | low | **P0** |
| D4 | **p50/p95 latency metrics** + a budget; profile what remains | low | P2 |

### E — Ship hygiene
| # | Task | Effort | Pri |
|---|---|---|---|
| E0 | **Deploy the ajr outage fix** (`.\deploy-akm.ps1` → VPS). **✅ DONE** — deployed + verified live (8/8 lookup 200, `via=node`) | low | **P0** |
| E1 | Commit the uncommitted workstreams as clean separate commits (ajr, din-node, Chrome-157, gridclone+toggle, SBSD-reader) | low | P1 |

**Latency note:** `/sensor` cached → <500 ms is reachable. D1 (warm node worker, ✅ ~2.75x) lands the full
flow near **1–2 s**; verify the per-version cache hit-rates (D2) keep node off the hot path. The one thing
that can't be made "no problems" is a hard Akamai **wave** (C3) — external state, not a bug; B2 now makes
you ride it knowingly.

**Done (2026-11-17):** E0 (deployed, 8/8), B1 (fail-closed + alert + header), B2 (canary + monitor),
B3 (playbook), D1 (warm node), A (`_abck` self-source proven, pool 216→217).

**P0 remaining:** D3 (keep sandbox off the hot path — B1 already makes node the fallback; confirm),
C4 (body-tweaks default-off until A/B'd live).
**P1 remaining:** A1/A2 (**Windows** wred profile → auto-harvest our own grid pool), A3 (SBSD donors),
B4 (toggle body changes), D2 (cache hit-rates), E1 (clean up the uncommitted workstreams).
**P2:** A4 (scheduled auto-harvest), C2 (`www-sbsd=REFUSED`), C3 (GTM 2nd-sensor wave), D4 (p50/p95 budget).
