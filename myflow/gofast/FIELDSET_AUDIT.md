# Field-set audit, 2026-09-14

> **Historical.** A one-off audit record. Current state: [PROJECT.md](../../PROJECT.md), [PLAN.md](PLAN.md).

The reported 5/17 versus 39/30 mismatch is a diagnostic bug. The Windows
reference, saved generated posts, and fresh generator output have identical
top-level keys: 39 on the opening post and 64 on subsequent posts. Removing the
13 suspected extras would remove fields that the cleared browser actually sent.

Both diagnostics called `strings.Trim(strings.TrimSpace(raw), "\"")` on raw
sensor strings. All four Windows payloads end in a ciphertext quote. Removing
it deletes a closing quote from a token that inverse transposition moves into
the middle of the grid (for example, `"ww8":3190` became `"ww8:3190`). The
permissive `splitTopFields` scanner then swallowed later fields as quoted or
nested text. The corrected diagnostics preserve raw ciphertext bytes (including
spaces and quotes), removing only an optional text-file line ending, and require
strict JSON parsing. Missing fixtures, bad seeds, and malformed grids now fail.
Mutable debug payloads use their own recorded context's seed, with section0,
cipher seed, and sequence checks, instead of a hardcoded historical seed.

## Evidence

| Source | Clearing evidence | Opening / full top-level fields |
| --- | --- | --- |
| `captures/win_cleared/` | README records Windows Chrome 153, `_abck ~0~` | 39 / 64 (p3 is also full) |
| Original `jsrun/debug/post*_sensor.txt`, audited before full-suite run | Failing generated run | 39 / 64; exact same keys as Windows reference |
| `sensor/login_canonical.json` | Same Windows reference identity | 64; exact same full-post keys |
| `captures/vendor_f3_dump.vendor-1.json` | `abckStatus: "0"`, companion log records clear | 39 / 64, seed 3285512 |
| `sensor/vendor/p4vjkbMUWA_zL6nGG_yCiB8ySMTDZbv5Wv9bKWC_Q8k_.json` | `cleared: true`, `abckStatus: "0"`; August Mac sandbox | 39 / 55, seed 6931396 |
| `captures/cap1.json` through `cap5.json`, and `cap7.json` | Stored cookie progression ends at `~0~` | 39 where opening captured / 52 full |

Historical sets differ, so a universal field set is not established. However,
every verified full grid above contains **all 13** suspected extras:
`dsi ffl hls if o9 oev pde per pus sde sww tev wsl`.
The Windows opening grid contains ten, omitting only `dsi`, `hls`, and `wsl`.
There is no evidence for a five-field idle schema in these Windows captures.

The older `cap*` comparison used cached seeds and required strict JSON plus
matching section0. `cap6.json` is excluded because its cached seed does not
decode all posts correctly. `human_win153_short.json` is excluded because no
verified seed or paired script was available for this audit.

Plain-text searches find neither `"sww"` nor even `sww` in the Windows or saved
failed delivery scripts. Obfuscated field names cannot establish omission by
grep. Existing static extraction proves `ver/key/din/dvc`, not the reachable
collector field set. The two original scripts also had different SHA256 hashes:

- Windows cleared: `5bc3c0a7595dadcecfbeecd67709c0b22b2001ab2dcc24bb9ee2f9fb8b7cc9fc`
- Saved failed: `f7078dd5fabe7d0b9f9c38f63c4a07d1b751d4ec0f191267bb8416db2fbf9deb`

The comparison proves matching observed sets; it does not prove collector
emission for every future delivery. No generator filter or delivery-field
extractor was introduced. The production generator, canonical, din/dvc
extraction, and validator checks are unchanged.

## URL evidence

The Windows p0 `pur` has a decoded `redirect_uri=https://...`; p1–p3 use
`redirect_uri=https%3A%2F%2F...`. All three saved `/sensor` input files already
contain the decoded form. `serve.go` copies `req.PageUrl`, `GenerateSession`
passes it through, and `GenerateLoginSensor` uses `strconv.Quote(pageURL)`.
The regression checks exact URL preservation for each captured post. The
caller must supply the current browser URL with its original query escaping;
reconstructing escapes inside the generator would be a guess.

## Verification

```powershell
Set-Location 'C:\Users\przyg\Desktop\GitHub\Akamai-VM\myflow\gofast'
go test ./sensor -run 'TestFieldCountAcrossPosts|TestOursVsClearedSameMachine|TestFieldSetCapturePreservesCiphertextQuote|TestLoginFieldSetMatchesWindowsCleared' -v -count=1
go test ./... -count=1 -timeout=30m
```

The new regressions require byte-exact capture round trips, demonstrate that
quote trimming corrupts those captures, and compare freshly generated keys
with every raw Windows reference post. Expected keys and URL values come from
the captures, not a copied allowlist. The full suite passed with exit code 0:
main 13.393s, pipeline 1046.542s, sensor 250.725s. Its output is in
`fieldset-full-suite.log`, and the result is recorded in `RE_STATE.md`.

## Test artifact overwrite and recovery

The first full-suite attempt exposed an existing side effect in
`TestServeSensorColdStart`: it isolated caches but wrote its exchange into
`jsrun/debug`. It overwrote `post0_input.json`, `post0_sensor.txt`,
`post0_context.txt`, and `script.js`. The run was stopped. The test now redirects
debug and runtime artifacts to its temporary directory and requires static
extraction, preventing browser/runtime fallback.

The original post-0 context was recovered exactly from `post1_input.json`'s
`context` property and saved as `fieldset-recovery/original-post0_context.txt`.
The original post-1/post-2 input, context, and payload files remain intact and
were copied into `fieldset-recovery/`. No original copy of the overwritten
post-0 input/payload or failed delivery script was found. They have not been
reconstructed or replaced with a fabricated reference. The current debug post-0
belongs to the test delivery; its diagnostic label includes its own key. The
Windows cleared reference is intact. The original run's 39/64 counts and script
hash above were established before the overwrite, including an independent
Python decoder check.

## Follow-up: full-version client hints, 2026-09-15

A further audit found that both the API header reader and the opening-post
context cache treated `s048` as the full-version list. In the older cleared
fixture, `s048` duplicates the major-version list `s047`; the current Windows
capture omits `s048`. Both fixtures carry full versions in `s065`.

The new capture-driven header regression failed before the fix, showing an
empty Windows full-version header and an older-vendor header containing only
major versions. `sensor/headers.go` and `sensor/session.go` now read `s065`.
The sensor grid and its 39/64 field sets remain unchanged. The Windows response
now carries the captured full-version list:

```text
"Google Chrome";v="153.0.8010.36", "Not_A Brand";v="8.0.0.0", "Chromium";v="153.0.8010.36"
```

A recorder-based HTTP test also checks exact URL preservation and both client
hints across opening and continuation requests, using the raw Windows capture
as its identity oracle. Focused regressions pass, and the full
`go test ./... -timeout=30m` suite passed with exit code 0: main cached,
pipeline 898.415s, sensor 235.011s. The result is recorded in `RE_STATE.md`,
`client-hints-full-suite.log`, and `client-hints-full-suite-result.json`.

This API defect is proven. Its effect on live clearance remains unverified.

## Human-run service commands and contract

No server was started for this audit. To rebuild and start it yourself:

```powershell
Set-Location 'C:\Users\przyg\Desktop\GitHub\Akamai-VM\myflow\gofast'
go build -o gofast.exe .
if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
.\gofast.exe serve --addr 127.0.0.1:18080
```

In a separate PowerShell terminal, after filling the placeholders with values
from one current Windows Chrome session:

```powershell
$sensorRequest = @{
    abck = '<current _abck cookie>'
    bmsz = '<current bm_sz cookie>'
    pageUrl = '<exact current browser URL, including percent escapes>'
    scriptUrl = '<script URL fetched in this session>'
    script = [IO.File]::ReadAllText('<absolute path to that fetched script>')
    userAgent = '<actual Windows Chrome user agent>'
    acceptLanguage = '<actual Accept-Language header>'
    anchorMs = [long]'<epoch milliseconds of the initial page request>'
}
$sensorResponse = Invoke-RestMethod -Method Post `
    -Uri 'http://127.0.0.1:18080/sensor' -ContentType 'application/json' `
    -Body ($sensorRequest | ConvertTo-Json -Depth 10 -Compress)
```

HTTP 200 returns JSON containing `sensorData`, `context`, `userAgent`, and login
client hints `secChUa` / `secChUaFullVersionList`. Your existing client submits
`{"sensor_data": "<sensorData>"}` to the delivery URL with the session's cookies
and matching browser headers. For the next `/sensor` call, replace `script`
with the previous `context`, update `abck` and `bmsz` from the session, and keep
supplying the current `pageUrl`, `scriptUrl`, UA, and language. Context does not
store the page URL or UA. Optional `sendTimeMs` specifies the intended post time;
`scriptData` or `refSensor` can supply verified constants for the same delivery.
Unresolved delivery constants return HTTP 422.

Live clearance remains unproven. A fresh failing run needs a paired real-browser
cleared capture from that exact served delivery, with raw payloads, script,
exact per-post page URLs, and cookie transitions, to isolate remaining value
or session differences. This field-set audit does not explain `_abck ~-1~`.
