# SHAPE_TWEAK_PLAYBOOK.md — the 30-minute Akamai shape fix

> ROADMAP B3. When Akamai ships a new sensor shape, gofast **fails that request closed** (422) and
> **saves the exact body** instead of serving a wrong sensor. This is a graceful degradation, not an
> outage — the monitor catches it and this playbook turns the saved artifact into a one-rule fix in
> ~30 minutes. Worked example throughout: **today's `sha256-delt` fix (2026-11-17, www, `BIk21lWD…`)**.

The server already does the hard part (B1): on an unnameable shape it raises `X-Gofast-New-Shapes`,
prints a `NEW-SHAPE` stderr line, and writes the body to disk. Your job is steps 2–6 below.

---

## 1. Detect

Any of these three is the same event:

- **Canary / monitor** — `monitor.ps1` logs `WARN … X-Gofast-New-Shapes=N`, or run it by hand:
  ```powershell
  go run . canary --url https://akm.kubap.pl
  # WARN … healthy BUT X-Gofast-New-Shapes=1 — Akamai shipped a shape we cannot read yet.
  ```
- **Server stderr** — one greppable line per refusal (`serve.go alertNewShape`):
  ```
  gofast serve: NEW-SHAPE unresolved ajr section0=BIk21lWD… saved=…/unsettled_BIk21lWD….json count=1 detail="…"
  ```
- **422s** — callers get `422 ajr format unknown for this script version (section0=…)`. A spike of
  422 with a fresh `section0` is a new shape, **not** a bug in a caller.

Note the `kind` (`ajr` or `constants`) and the `section0` from the alert line.

## 2. Locate the saved artifact

The alert's `saved=` path is the repro. Two kinds of artifact, by where the refusal happened:

| Artifact | Written by | What it is |
|---|---|---|
| `jsrun/_unresolved_ajr_script.js` | `serve.go` (ajr path) | the raw Akamai script whose ajr format no path could name |
| `jsrun/_unresolved_script.js` | `serve.go` (constants path) | the raw script whose constants no path could read |
| `captures/sandbox/unsettled_<section0>.json` | `serve_sandbox.go harvestUnsettled` | **the gold copy**: script + constants + real sandbox payloads (the ajr values Akamai's own script posted). This is what you pin a test against. |

`go run . canary` prints these paths and lists the `unsettled_*.json` captures present on the host.
On the VPS they are under the server's `GOFAST_HOME` (e.g. `akm\data\captures\sandbox`); pull one down
or copy it into `sensor/captures/sandbox/` to work on it locally.

> Worked example: `captures/sandbox/unsettled_BIk21lWDrLYn_jWIli0QnFgx6bFkk8hOJyGKAYlxebA_.json` — four
> posts, each `ajr` a bare 64-char lowercase-hex token. The old reader split on `"|"`, got one part, and
> returned `malformed ajr sample`, 422-ing every session on that version.

## 3. Identify the new encoding

Open the capture and read the `ajr` value out of a couple of posts beside their `delt`
(`now - bmak.startTs`). You are looking for the function from `delt` (and sometimes the grid) to the
posted `ajr`. Fast ways in:

- Eyeball the shape: `"MA==|R"` = btoa two-part head; `"1,26,2,13"` = comma divisor list;
  `64 lowercase hex chars` = a raw SHA-256 digest; etc.
- If the script computes it, let node tell you: run the real script in the sandbox and read the payloads
  (`go run . prime --page <url>` warms a session and harvests an `unsettled_`/`sandbox_` capture), then
  compare the posted `ajr` to candidate functions of `delt`.

> Worked example: `hex(sha256(str(delt)))` — `delt 25 → b7a5…3569`, `3244 → 3157…8b2d`. No mev row,
> no btoa, no `R`. Confirmed 4/4 against the capture's own posts.
>
> There was also a **node-side blocker**: the new script reads the `Document` DOM constructor as a value,
> and akrun's mock didn't define it, so `(0,eval)` threw `ReferenceError: Document is not defined`
> *before* bmak initialised and node produced 0 payloads. Fix was one line in `jsrun/akrun.js`:
> ```js
> global.HTMLElement = function HTMLElement() {}; global.Document = function Document() {}; global.HTMLDocument = function HTMLDocument() {};
> ```
> If your capture's payloads are empty or node errors, fix the mock first (grep akrun.js for the missing
> global named in the ReferenceError) — the encoding can't be read until node runs the script.

## 4. Add the one rule + the one pinned test

Two edits, both small. Follow the `sha256-delt` diff as a template.

**(a) The encoder** — `sensor/ajr_encoding.go`. Add the pure function and register the kind in the three
switches the grep below shows:

```sh
grep -n sha256-delt sensor/ajr_encoding.go
```
- the function itself (`Sha256DeltAjr` — the delt→ajr math);
- `RowlessAjr`'s `switch` (line ~460) so the generator can *produce* it;
- `AjrEncodingFromPayloads` (line ~367) so the reader can *name* it from real posts — the rule that
  recognises the shape (`isHex64`), **checks it against the grid's own `delt`** so a look-alike can't be
  mis-named, and **requires ≥2 agreeing samples** before it will trust the kind;
- `Rowless()` (line ~438) and the kind list at line ~134 if the kind is rowless.

**(b) The pinned test** — `sensor/ajr<kind>_test.go`, pinned against the real capture. Copy
`sensor/ajrsha256delt_test.go`. It must assert two things:

1. the encoder reproduces Akamai's **own** posted values (hard-coded `delt → want` pairs from the capture);
2. `AjrEncodingFromPayloads` names the kind from the capture's payloads, **and refuses a single sample**
   (`c.Payloads[:1]` must error) so one fluke post can never mint a rule.

```go
const sha256DeltCapture = "../captures/sandbox/unsettled_BIk21lWDrLYn_jWIli0QnFgx6bFkk8hOJyGKAYlxebA_.json"
// {25,"b7a5…3569"}, {3244,"3157…8b2d"}, …  <- Akamai's own posts, not our guesses
```

Keep the capture file in `sensor/captures/sandbox/` so the test runs in CI. If the capture can't be
committed, the test `t.Skip`s when the file is absent (see the example) — the hard-coded value assertion
still guards the math.

## 5. Verify (offline, no flow)

```sh
go build ./...
go test ./sensor/ -run <YourKind>        # e.g. TestSha256Delt
go test -run 'TestGolden|TestServeHome' . # the server still serves
```
All green = the server will now **name** the shape statically and serve it on the fast path instead of
422-ing. Confirm the canary would clear: the next real request of that `section0` resolves
`via=static`/`via=node` instead of raising `NEW-SHAPE`.

## 6. Rebuild + deploy

```powershell
.\deploy-akm.ps1            # builds, ships to the VPS, restarts serve
go run . canary --url https://akm.kubap.pl   # expect: OK … new-shapes=0 (after the restart clears the counter)
```
`X-Gofast-New-Shapes` is a **process** counter, so a restart resets it to 0; the real confirmation is
that new requests of that version stop 422-ing. Commit the rule + test + capture as one focused commit
(`sensor: name the <kind> ajr shape (section0 …)`), and add the kind to the catalogue comment at the top
of `ajr_encoding.go` (the `// sha256-delt no row, raw hex …` line) so the next shape has a reference.

---

### Why this is safe

The server **never serves a guessed sensor**. An unnameable shape fails that one request closed and is
saved; every other version keeps flowing. So the worst case of a new Akamai shape is "callers of the new
version get 422 until a rule ships" — minutes of degraded coverage on one version, never a wrong sensor
and never a full outage. This playbook is the loop that closes that window.
