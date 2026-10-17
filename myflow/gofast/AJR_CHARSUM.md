# ajr `charsum` — the accounts delivery 8F4dzyG2 (2026-10-10)

## Problem

Accounts sensors on delivery `8F4dzyG24BDj0wldMLXVHjijFPLq/OCEK+++/SHZXbo=` were blocked: the ajr format could not
be resolved, and every attempt failed with `malformed ajr sample`.

The script's ajr is two numbers, e.g. `50865|37193`, with no `|idx|row` tail. `filterAjrCandidates`
(`sensor/ajr_encoding.go`) only understood the three-part `head|idx|row` shape. This is **not** the older
`1,V,2,V/2,K,V/K` numeric form mentioned in RE_STATE — it is a new, sixth kind.

## The format

```
var g = btoa(o.delt);                                    // delt = now - bmak.startTs (same value as mst.delt)
var u = btoa(navigator.userAgent.replace(/\\|"/g, ''));
var r = Math.floor(Math.random() * 100000 + 10000);      // R in [10000, 109999]
return [charSum(g) + r + charSum(u), r].join('|');      // charSum = sum of charCodeAt over the string
```

So `ajr = (charSum(btoa(delt)) + R + charSum(btoa(UA))) + "|" + R`.

### Verification

- All 6 real-browser posts in `captures/sandbox/sandbox_8F4dzyG24BDj0wldMLXVHjijFPLq_OCEK_SHZXbo_.json` match
  exactly against their own `mst.delt` and `din` UA (e.g. delt 26 → `50865|37193`).
- A local node run of the script (akrun) also reads back as `charsum`.

### Trap: the deobfuscated copy says `String`, the script says `btoa`

The deobfuscated source (`acc8F4.js`) shows both conversions as `Lb["String"](…)`. That is a mis-decode. Computing
with `String` leaves an unexplained residual of ~4,900, which is why guessing from samples failed earlier.

`btoa` was found by preloading a `charCodeAt` tap into akrun (`node -r tap.js jsrun/akrun.js <script>`). The tap
does not rewrite the script, so the self-hash-seeded string decoders stay intact. It showed the summed strings were
`"Mw=="` (= `btoa("3")`) and the base64 of the UA.

## Code changes

| File | Change |
|------|--------|
| `sensor/ajr_encoding.go` | New `Kind: "charsum"` (valid, described; `head()` panics since it has no row). `CharsumAjr(r, delt, ua)` builds the value. `AjrEncodingFromPayloads` checks every two-number sample against its own grid's `delt` and `ua` (`checkCharsumSample`); it refuses a single sample, a mix with row-based samples, or any pair that doesn't commit to its grid. `filterAjrCandidates` now says why a two-part sample can't be checked alone. |
| `sensor/login.go` | For a `charsum` delivery, ajr is `CharsumAjr(10000+rng.Intn(100000), delt, ua)` — the same `delt` written to the grid and the same `ua` the dvc hash uses. Other kinds still go through `synthAjr`. |
| `sensor/ajrcharsum_test.go` | New tests: the six browser samples; the payload reader (incl. a divisors hint not outvoting the payloads, a single sample refused, an off-by-one head refused); a generated 3-post login session whose ajr commits to its own grid and reads back as `charsum`. |
| `RE_STATE.md` | New section "2026-10-10 — accounts delivery 8F4dzyG2: a sixth ajr kind, `charsum`". |

## Test results

- All ajr tests pass, including the existing `TestPostedAjrCommitsToItsTail`, divisors and kinds tests.
- `TestCorpusNeverWrong`: **0 WRONG**, 42 of 52 deliveries fully resolved. 8F4 resolves ver/key/din/dvc; its ajr is
  refused statically (safe).
- Only 8F4 in the corpus uses this form.

## Still open

- **Static reader:** `pipeline/ajrformat.go` does not recognise this shape. `/sensor` gets it from the local node
  fallback (`ResolveAjrLocally`, ~2 s once per script version) and caches it. With `GOFAST_AKRUN=0` or no node, this
  class still returns 422.
- **Rebuild:** the binary must be rebuilt before the server picks this up.
- **Live clearance (2026-10-10 09:39, `gofast-charsum.exe`, `flow --flows 6 --alternate`):** both accounts deliveries
  seen (`xqXbNWku`, `Asc0yc7/`) were charsum, resolved via node and cached. Ours cleared `~0~` on p3 in 2 of 3
  sessions (S1 xqXb, S5 Asc0); S3 (Asc0, the same delivery as S5) never cleared. Bypass 3 of 3. All six reached
  username-lookup 200. The format is accepted; the remaining gap is the clear rate, and 3 sessions is too few to measure it.
- **Clear rate (2026-10-10 ~09:47, `--flows 20 --alternate`, all on `Asc0yc7/`):** ours 6/10 by p3, bypass 10/10;
  all 20 reached username-lookup 200 on the first try. Same script on both arms, so the gap is in our sensor, not the
  delivery (Fisher one-sided p ≈ 0.04).
- **Diff (apa.har ours 4/10 on 70bwJMIY, bypass.har 5/5 on Cte6NsM2):** ajr correct on all 30 of our posts; nothing
  separates our cleared from our failed sessions; against bypass, ours reuses one device and one set of perf timings
  every session and types without clicking. Details: RE_STATE "2026-10-10 cont."; next steps: PLAN.md "Plan v2".
- Nothing is committed.
