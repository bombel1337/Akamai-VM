package sensor

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"gofast/akamai/config"
	"math/rand"
	"strconv"
	"time"
)

// Context is the opaque session-continuation state (mirrors the hyper-style `context`). The
// caller treats it as a blob: OMIT it on the FIRST /sensor call (the server mints one), then
// echo the returned context back on every subsequent call. This threads the evolving session
// state so the generated sensors form a coherent, PROGRESSING sequence that shares one stable
// session anchor — which is what drives _abck ~-1~ -> ~0~ (a single replayed sensor doesn't).
type Context struct {
	AnchorMs int64  `json:"a"`            // stable session-start epoch — set ONCE on the first POST, never changes
	Seq      int    `json:"s"`            // sensor sequence number: 0 on the first POST, +1 each subsequent POST
	Seed     int    `json:"k"`            // cipher seed (from bm_sz), carried for reference
	Section0 string `json:"x0,omitempty"` // session section0 token (per-delivery static; supplied once, reused)
	Profile  string `json:"p,omitempty"`  // device profile name — chosen once (random if unspecified), reused
	Devl     string `json:"d,omitempty"`  // login-flow per-delivery devl token (scriptUrl segment; supplied/derived once, reused)
	TSeed    int    `json:"t,omitempty"`  // login-flow per-delivery transpose seed (baked constant, extracted once, reused)
	// SD is the login-flow per-delivery ScriptData (din order + dvc permutation). Fetched once on the
	// first POST (RooLink /parse or cache) and echoed through the context so later POSTs of the session
	// reuse it without another lookup. See scriptdata.go.
	SD *ScriptData `json:"sd,omitempty"`
	// Brands / BrandsFull are the Sec-CH-UA and Sec-CH-UA-Full-Version-List values for this session,
	// resolved once on the first POST. They live here because the opening sensor's sww is reduced and
	// carries no brands, while the caller must still send those headers on that request — and must send
	// the SAME ones for the rest of the session.
	Brands     string `json:"b,omitempty"`
	BrandsFull string `json:"bf,omitempty"`
	// Activity carries the end of the opening idle phase and the last snapshot
	// age. Moving the activity origin after it has been emitted would rewrite history.
	Activity *LoginActivity `json:"activity,omitempty"`
}

// LoginActivity is the event clock for a synthesized login session. Reuse it
// across calls to GenerateLoginSensor, or let GenerateSession carry it in Context.
// Ages are milliseconds relative to AnchorMs, not epoch timestamps.
type LoginActivity struct {
	IdleUntilMs   int64 `json:"idleUntilMs"`
	LastElapsedMs int64 `json:"lastElapsedMs"`
	// CallerElapsedMs is the caller's OWN sendMs-anchorMs at the last snapshot, which is not the same as
	// LastElapsedMs once the claimed-age floor raises a fast caller's age above its wall clock (login.go).
	// The two must be kept apart: the floor would otherwise make the session's claimed age the bar the
	// caller's next request has to clear, and a client posting every 40ms — the pace this API exists to
	// serve — would be refused after its first floored post.
	CallerElapsedMs int64 `json:"callerElapsedMs,omitempty"`
	// Exp is the session's experiment arm (experiment.go), fixed on the first post.
	Exp string `json:"exp,omitempty"`
	// ClickMs is the session age of the click_end click, fixed by the first active post that shows it so
	// later posts carry the same row.
	ClickMs int64 `json:"clickMs,omitempty"`
	// Clone is 1 + the grid_pool index the session's grid_clone posts replay (0 = no clone post yet), and
	// Fallback counts the posts that asked for grid_clone but were built by the generator (gridclone.go). Both
	// are reported, not used: PLAN.md Plan v3 S0/S1 needs them per session.
	Clone    int `json:"clone,omitempty"`
	Fallback int `json:"fb,omitempty"`
	// CloneClock fixes the recording-to-caller time mapping once each snapshot
	// is published. Later posts must keep previously published event times.
	CloneClock []cloneClockPoint `json:"cloneClock,omitempty"`
}

func encodeContext(c Context) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeContext(s string) (Context, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Context{}, fmt.Errorf("context: bad base64: %w", err)
	}
	var c Context
	if err := json.Unmarshal(b, &c); err != nil {
		return Context{}, fmt.Errorf("context: bad json: %w", err)
	}
	return c, nil
}

// GenerateSession produces the NEXT sensor in a session and the context to pass back.
//
//   - First call: pass ctxIn == "". It mints a session — anchor = in.AnchorMs (or now), seq = 0,
//     seed from bm_sz — and generates sensor #0.
//   - Subsequent calls: pass the context returned by the previous call. It keeps the SAME anchor
//     (the validated stable-anchor requirement — RE_STATE cont.16/17), increments seq, and
//     re-derives the seed from the current bm_sz (so each body differs as the cookie rotates).
//
// The returned ctxOut MUST be sent back on the following call. Loop until _abck shows ~0~.
func GenerateSession(in SensorInput, ctxIn string) (sensorData, ctxOut string, err error) {
	var c Context
	if ctxIn == "" {
		anchor := in.AnchorMs
		if anchor == 0 {
			anchor = time.Now().UnixMilli()
		}
		seed, serr := bmszSeed(in.Bmsz)
		if serr != nil {
			return "", "", serr
		}
		// LOGIN FLOW: the grid's clock starts when the SCRIPT starts, which is just before its first sensor.
		// The vendor's post0 is 27 ms into its session on every capture — whatever happened before the
		// script ran (page GET, and for us a cold delivery recovery of ~20 s) is not part of that age.
		//
		// Anchoring at the page GET / request receipt instead made an API post0 claim 21.7 s, and because
		// the mouse trajectory is placed by session age, post2 then revealed all 100 capped rows at once
		// (1.9 KB of mev against the vendor's 21 rows / 378 B). With the origin here, the API's own ~2 s
		// pacing gives post1 ≈ 2 s and post2 ≈ 4 s — the vendor's shape (27 ms, 3.2 s, first movement ~3 s).
		//
		// GOFAST_ANCHOR=caller restores the caller's anchor, for harness runs that align sts to a vendor arm.
		if IsLoginFlow(in.PageUrl, in.ScriptUrl) && config.Get("GOFAST_ANCHOR") != "caller" {
			first := in.SendTimeMs
			if first == 0 {
				first = nowMsFn()
			}
			onLoad := int64(seed % 31)
			if onLoad < 0 {
				onLoad = -onLoad
			}
			anchor = first - (5 + onLoad) // 5-35 ms, stable per bm_sz
		}
		// device profile: use the caller's if given, else pick a RANDOM one — fixed for the whole session.
		prof := in.Profile
		if prof == "" {
			prof = pickProfile()
		}
		// devl (login-flow, per-delivery): caller's if given, else GOFAST_DEVL, else derive from scriptUrl.
		devl := in.Devl
		if devl == "" {
			devl = config.Get("GOFAST_DEVL")
		}
		if devl == "" {
			devl = deriveDevl(in.ScriptUrl)
		}
		c = Context{AnchorMs: anchor, Seq: 0, Seed: seed, Section0: in.Section0, Profile: prof, Devl: devl, TSeed: in.TransposeSeed}
		if in.ScriptData.Valid() == nil { // per-delivery din/dvc: carried so later POSTs reuse it
			sd := in.ScriptData
			c.SD = &sd
		}
	} else {
		c, err = decodeContext(ctxIn)
		if err != nil {
			return "", "", err
		}
		c.Seq++
		if in.Bmsz != "" { // bm_sz is normally stable per session; re-derive if a fresh one is sent
			if s, e := bmszSeed(in.Bmsz); e == nil {
				c.Seed = s
			}
		}
		if in.Section0 != "" { // allow refreshing section0 mid-session (normally stable)
			c.Section0 = in.Section0
		}
		if in.Profile != "" { // allow overriding the device profile mid-session (normally fixed)
			c.Profile = in.Profile
		}
		if in.Devl != "" { // allow overriding the login devl mid-session (normally fixed)
			c.Devl = in.Devl
		}
		if in.TransposeSeed != 0 { // allow refreshing the transpose seed mid-session (normally fixed)
			c.TSeed = in.TransposeSeed
		}
		if in.ScriptData.Valid() == nil { // allow refreshing scriptData mid-session (normally fixed)
			sd := in.ScriptData
			c.SD = &sd
		}
	}

	// section0 (per-session static token, cont.23) and the device profile are carried in Context so every
	// POST in the session emits the SAME values chosen on the first POST.
	in.Section0 = c.Section0
	in.Profile = c.Profile
	if c.SD != nil { // per-delivery din/dvc chosen on the first POST
		in.ScriptData = *c.SD
	}

	// LOGIN FLOW (accounts.zalando.com): distinct 74-object grid with per-POST timing/signals (RE_STATE
	// cont.24). Route to the login generator; send-time drives the baked elapsed timers.
	if IsLoginFlow(in.PageUrl, in.ScriptUrl) {
		sendMs := in.SendTimeMs
		if sendMs == 0 {
			sendMs = nowMsFn()
		}
		if sendMs < c.AnchorMs {
			sendMs = c.AnchorMs
		}
		if c.Activity == nil {
			// An old opening context is still idle, so its next idle snapshot can
			// establish the origin. After that, the missing boundary cannot be
			// recovered without changing an already reported event history.
			if c.Seq >= 2 {
				return "", "", fmt.Errorf("context lacks login activity timing; start a new session without context")
			}
			c.Activity = &LoginActivity{}
		}
		if ctxIn == "" {
			c.Activity.Exp = sessionExperiment(in.Experiment)
		}
		if elapsed := sendMs - c.AnchorMs; elapsed < c.Activity.CallerElapsedMs {
			return "", "", fmt.Errorf("sendTimeMs precedes the previous login snapshot")
		}
		rng := rand.New(rand.NewSource(c.AnchorMs + int64(c.Seq)*7919)) // per-POST variation, session-reproducible
		// transpose seed = the per-delivery baked constant (RE_STATE Session 7), extracted once via ExtractSeed
		// and carried in Context. Fall back to the cipher seed if unset; GOFAST_TSEED force-overrides (for tests).
		// ScriptData.Key is the same constant straight from /parse, so it wins over a guessed cipher-seed fallback.
		tseed := c.Seed
		if in.ScriptData.Key > 0 {
			tseed = in.ScriptData.Key
		}
		if c.TSeed != 0 {
			tseed = c.TSeed
		}
		if v := config.Get("GOFAST_TSEED"); v != "" {
			if n, e := strconv.Atoi(v); e == nil {
				tseed = n
			}
		}
		// REGISTRATION keyboard field-sensor mode: replay a real decoded donor into THIS session instead of
		// synthesizing a mouse sensor (regfield.go). The registration flow is a different script gen whose
		// integrity accumulators we don't synthesize, so a real donor carries them correct. Selected by the
		// field's DOM name; f3 and `if` come from the donor (FieldIf overrides the `if`).
		if in.FieldSensor != "" {
			donor, ok := RegFieldDonorByName(in.FieldSensor)
			if !ok {
				return "", "", fmt.Errorf("unknown FieldSensor %q; have %v", in.FieldSensor, RegFieldNames())
			}
			fsd, ferr := GenerateRegFieldSensor(donor, in.Section0, c.Seed, tseed, c.AnchorMs, in.FieldIf)
			if ferr != nil {
				return "", "", ferr
			}
			return fsd, encodeContext(c), nil
		}
		sd := GenerateLoginSensor(c.Seed, tseed, in.ScriptData, in.Section0, in.PageUrl, in.ScriptUrl, in.UserAgent, in.AcceptLanguage, sendMs, c.AnchorMs, c.Seq, rng, c.Activity)
		// clone_realtime_strict (controlled A/B only) refuses to serve a generator sensor when retiming missed,
		// so its measurement bucket stays pure. Plain clone_realtime keeps the fallback GenerateLoginSensor already
		// produced above, so a served login is never hard-failed by a recording that could not be retimed.
		if expOn([]*LoginActivity{c.Activity}, "clone_realtime_strict") && c.Activity.Fallback != 0 {
			return "", "", fmt.Errorf("clone_realtime_strict cannot retime this recording or ajr format; start a fresh control session")
		}
		// The opening sensor carries a REDUCED sww (`{"s024":-1}`, matching the vendor), so it has no
		// userAgentData brands for SecChUaHeaders to read — yet the caller must send Sec-CH-UA on that very
		// first request, and it must not change later in the session. Generate the seq-1 sensor once, purely
		// to read the brands off it, and carry them in the context. Deriving them from the UA instead would
		// invent a grease brand that disagrees with the one posts 1+ actually carry.
		if c.Seq == 0 && c.Brands == "" {
			probe := GenerateLoginSensor(c.Seed, tseed, in.ScriptData, in.Section0, in.PageUrl, in.ScriptUrl,
				in.UserAgent, in.AcceptLanguage, sendMs, c.AnchorMs, 1, rand.New(rand.NewSource(c.AnchorMs+7919)))
			if canon, ok := decodeWithSeed(probe, tseed); ok {
				c.Brands = brandsHeader(canon, "s047")
				c.BrandsFull = brandsHeader(canon, "s065")
			}
		}
		return sd, encodeContext(c), nil
	}

	// Generate against the STABLE anchor carried in the context.
	sd, err := Generate(in, c.AnchorMs)
	if err != nil {
		return "", "", err
	}

	// Per-POST consistency (RE_STATE cont.10/11): recompute the `signals` field so its hash agrees
	// with THIS POST's session-elapsed (bnq) and POST index (h46). Generate leaves the captured
	// template's stale signals in place; emitting that unchanged on every POST desyncs the hash from
	// the session immediately. sendMs is wall-clock now (bnq = now - anchor); clamp to the anchor so
	// POST #0 has bnq ~ 0. The server recomputes the hash from the grid's bnq/do6/kc/ssts + UA + its
	// own post counter, so this is what makes the emitted hash match.
	ua := in.UserAgent
	if ua == "" {
		ua = tmpl.OrigInputs.UserAgent
	}
	sendMs := nowMsFn()
	if sendMs < c.AnchorMs {
		sendMs = c.AnchorMs
	}
	bnq := sendMs - c.AnchorMs
	if sd2, ok := applySessionSignals(sd, bnq, int64(c.Seq), ua, c.AnchorMs); ok {
		sd = sd2
	}
	return sd, encodeContext(c), nil
}

// nowMsFn returns the current ms-epoch; overridable in tests for deterministic bnq.
var nowMsFn = func() int64 { return time.Now().UnixMilli() }
