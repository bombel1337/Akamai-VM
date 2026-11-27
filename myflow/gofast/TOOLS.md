# gofast CLI — command reference

`gofast <subcommand> [flags]`. This is the map of what the binary can do. The HTTP API (`serve`) has its own
doc in [SERVE_API.md](SERVE_API.md); the running log of what we changed and why is in [PLAN.md](PLAN.md).

---

## Compare ours vs a reference  ← the "is ours right?" tools

**`gofast valtable`** — field-by-field, ours vs the provider (bypass), over a whole A/B flow. This is the
"check now" tool: it tells you every value ours sends that bypass never does.
```
gofast valtable --runs <flow --save-sensors dir> --out <dir>      # arm vs arm over one A/B run (ours vs bypass)
gofast valtable --ours <our.har | serve debug dir> --theirs <their.har | dir> --out <dir>   # one flow vs one flow
```
`--out/values.md` is the leads only (split / ours-low|high / only-ours|theirs / ours-fixed …); `values.csv` is every
row. Covers BOTH the sensor grid and the SBSD body. ~7 s per flow. It needs an A/B run where **both** arms produced
bodies — if the ours arm 422'd on the sensor (see the harvest tools below) there is nothing to compare.

**`gofast harcompare --har <a.har> [--vs <b.har>] [--out <dir>]`** — decode and diff the sensors/SBSD bodies in one
HAR, or two HARs against each other (e.g. real Chrome vs our app). Prints headers + per-field diffs; `--out` optional.

**`gofast sbsd diffref --har <flow.har> [--all]`** — SBSD only: decodes the reference (accepted/bypass) body in the
HAR and diffs it against OUR learned template signal by signal, labelling each diff `encoding` / `swap` /
`placeholder` / `device`. Offline, no node. The grader for the SBSD static learner. `--all` also shows device-class
diffs (normally hidden as expected-to-differ).

**`gofast vendor fielddiff --dump <accept-dump.json> [--groups ajr,perf] [--all] [--struct]`** — ours vs the stored
vendor fixture (Akamai's own CLEARED session, `sensor/vendor/`). The dump comes from `gofast vendor accept` (which
POSTS live). Offline conformance of the generator also lives in `go test ./sensor/ -run TestVendor…` (no posting).

---

## Harvest & cache  ← keep the server resolving as deliveries rotate

**`gofast parse --harvest <flow --save-sensors dir>`** — SENSOR: recover `din/dvc/key/ver` (and the ajr head when
settleable) from the real bypass sensors in a run, pooled per delivery, and cache them (by section0). Lets `/sensor`
serve a delivery the static extractor + wred could not resolve, with no network. Run it on the server against
`data\sensor\scriptdata_cache.json` (`set GOFAST_SCRIPTDATA_CACHE=…`). Also: `parse --import <capture.json>` seeds
the cache from a capture that already has script+scriptData; bare `parse <script>` reads/caches one delivery.

**`gofast sbsd learn --har <flow.har | run dir> [--store <path>]`** — SBSD: learn the real-body builds in a HAR (or
every `*bypass*` arm under a run dir) into the store as donors. A harvested build is then served from its real
template + rotation.

**`gofast sbsd import --from <store> [--builds id,id] [--static-from <dir>] [--store <target>]`** — merge real-body
donors from one store into another, ADDITIVELY (keeps what the target learned). Also copies each donor's static read
(`sbsdstatic/learned/<id>`) so the server's `pick_donor` can use it when it auto-learns a NEW same-family build.
This is how harvested donors reach a server whose `data/` the deploy does not overwrite after the first install.

**`gofast sbsd bodies --out <dir> <a.har>…`** — decode every real SBSD first post in the HARs to one JSON line each
(for device-profile analysis). `gofast sbsd inspect --har <f>` / `check --har <f>` report what a flow's SBSD bodies
are and which signals vary / who produced them / the edge verdict (`bm_sc`).

---

## Serve (the API)

**`gofast serve`** — the HTTP service: `POST /sensor`, `/sensor-sandbox`, `/sbsd`, `/sbsd-experiment`, `/diff`,
`GET /healthz`, `/version`. Production makes no external call. Full contract: [SERVE_API.md](SERVE_API.md).
Deploy to akm with `deploy-akm.ps1` (pm2 flow printed by the script).

---

## SBSD build tooling (static learning)

- `gofast sbsd ladder --script <file> --url <script url> [--level 0..4|all]` — print the body of each strictness rung.
- `gofast sbsd doctor <build>` — replay a learned build's static learn with per-stage timing + first failure.
- `gofast sbsd regress [--home <dir>]` — re-learn every stored build with the current jsrun and report what changed
  (the deploy gate; expect only the documented 05ae/d7b9 legacy diffs).
- `gofast sbsd pull <build>` — fetch a stored build's reads.

---

## Sensor / delivery tooling

- `gofast parse <script> [--refresh] [--compare <capture>] [--local]` — recover a delivery's ScriptData
  (din/dvc/key/ver); `--local` is static-first (no network), falling back to akrun (~1–2 min).
- `gofast checkstatic <capture.json>` | `--script <f> --sensor <payload>` — score the static din/dvc/key/ver against
  a delivery's real constants.
- `gofast generate` · `selftest` · `analyze <f>` · `diff <f…>` · `capture-analyze <f>` · `regen <f>` · `timemap <f>` ·
  `shift <f>` · `harvest <f>` — the offline sensor pipeline (decode, classify, re-encode, timing model, coherent
  replay). See the header of `main.go` for one-liners.
- `gofast validate --har <f> [--script <f>]` — score a sensor's internal consistency against the fxnatic oracle.
- `gofast decodeposts <dir>` — decode a `--save-sensors` run into the per-session behaviour table.
- `gofast devicepool …` / `gridpool …` — build/enlarge the real-device and grid-clone pools from cleared sessions.
- `gofast prime …` — reproduce one akm attempt's inputs for debugging.
- `gofast poolbuild` · `post` · `harclear` · `bridge` · `vendor <harvest|list|show|eval|accept|bisect|fielddiff>`.

---

## Flow (A/B driver — the user runs it, not the agent)

**`gofast flow [flags]`** — follows the login flow and stops at username-lookup, one arm ours / one bypass.
`--otp` with `--emails <file>` drives each flow PAST username-lookup: for a real account (lookup answers "login")
it requests the e-mail one-time code (`POST /api/sso/authentications/passcode`) and the totals add an `otp sent`
column (200/201 = Akamai sent the code, 403 = edge halt — the gate the app fails). One account per flow, round robin.

Key flags: `--flows N --parallel N --www --chrome <major> --sensor ours|bypass|hyper --sbsd ours|bypass|hyper --alternate
--alternate-sbsd --submit-sensor on --otp --emails <file> --proxy-list <f> --gofast <url> --akm-key <k> --save-sensors <dir> --log <f>
--email <addr>`. `--save-sensors` is what `valtable --runs`, `sbsd learn/import`, and `parse --harvest` consume.
