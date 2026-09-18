# `gofast serve` — /sensor and /sensor-sandbox

Two routes, same request and response shape. They differ only in how a script version's constants
(`ver`, `key`, `din`, `dvc` and the `ajr` head format) are resolved on the FIRST request of a session.
Both build the sensor with gofast's own generator, so both return the same Windows/AMD sensor.

```powershell
.\gofast-fast.exe serve --addr 127.0.0.1:18080
```

## POST /sensor — pure Go, fast or 422

Resolves constants from, in order: the request (`scriptData` / `ajrEncoding`), the on-disk cache,
`refSensor`, then static extraction of the script bytes (`sensor.ExtractStatic`). Nothing is executed:
no Node, no browser. Typically **~2 s** on a script version it can read.

If it cannot read one, it answers **422 in about two seconds** naming what is missing and pointing here:

```
cannot resolve delivery constants [din dvc] from the script alone; call /sensor-sandbox once for this
script version (it caches them for /sensor), or supply `scriptData` or `refSensor`
```

The unresolved script is saved to `jsrun/_unresolved_script.js` so the extractor can be improved on it.

## POST /sensor-sandbox — same, plus the wred sandbox

Runs the same chain, then has Akamai's own script solve the page in the wred sandbox and reads whatever
is still missing off the payloads it built. It does **not** post them, so it costs no `_abck`. Expect
**~25 s** on a cold script version.

The result is cached against the script and its `section0`, so the **next `/sensor` call for that script
version is fast**. Normal use: call `/sensor`, and on a 422 call `/sensor-sandbox` once, then continue on
`/sensor`. Later posts in a session carry `context` and never touch the sandbox.

A solve whose `section0` differs from the caller's is refused: Akamai rotated the script between the two
fetches, and another version's constants produce a sensor it cannot parse.

Every solve is also saved to `captures/sandbox/<section0>.json` (script, constants, payloads), which the
static-extraction regression test picks up automatically.

## Which versions still need the sandbox

Static extraction resolves the common shape. It still refuses, and therefore needs one sandbox call:

- `ver`/`key` when the string-table crack comes out partial;
- `din`/`dvc` on the 9- and 10-check script shapes (the Aq key table mis-parses — see RE_STATE
  2026-09-17).

## Environment

| Variable | Meaning |
|---|---|
| `GOFAST_WRED` | wred binary; default is the vendored `third_party/wred/wred.exe` |
| `GOFAST_NO_WRED=1` | disable the sandbox (then `/sensor-sandbox` behaves like `/sensor`) |
| `GOFAST_HARVEST_DIR` | where sandbox fixtures are written; `off` disables |
| `GOFAST_PACE_MS` | login-flow response pacing, default 1600 (0 disables) |
| `GOFAST_SCRIPTDATA_CACHE`, `GOFAST_SEED_CACHE`, `GOFAST_DEBUG_DIR` | cache and dump locations |
