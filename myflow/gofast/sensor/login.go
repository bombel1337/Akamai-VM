package sensor

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gofast/akamai/config"
	"math"
	"math/rand"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// login.go generates the accounts.zalando.com LOGIN-flow sensor. Unlike the product-page path
// (template.json), the login sensor is a distinct 74-object grid (RE_STATE cont.24; decoded from
// hyper.json). 52 objects are static device fingerprint (taken verbatim from a real working sensor);
// 22 are dynamic per POST — almost all timing/perf + the signals hash + counters.
//
// HONEST SCOPE: the perf fields (mst/ssts/nal/jsrf1/sde/…) are runtime-measured in a browser and have no
// closed-form formula; hyper synthesizes plausible values. We do the same, preserving the observed internal
// relationships (ssts≈s046, mst≈nal, ajr≈pur≈kc≈mte share one value) and recomputing the signals hash over
// our emitted nKS/timing so it is self-consistent (the integrity gate). Exact acceptance is tuned via the
// live loop. section0 comes from the extractor; seed from bm_sz.

//go:embed login_template.json
var loginTemplateJSON []byte

type loginTemplate struct {
	ObjectCount    int      `json:"objectCount"`
	DynamicIndices []int    `json:"dynamicIndices"`
	Objects        []string `json:"objects"`
}

var loginTmpl = func() loginTemplate {
	var t loginTemplate
	if err := json.Unmarshal(loginTemplateJSON, &t); err != nil {
		panic("sensor: bad login_template.json: " + err.Error())
	}
	return t
}()

// IsLoginFlow reports whether the request's sensor is built from the real grid (this file, grid_clone): the
// accounts.zalando.com login pages, the www.zalando.* shop pages, AND the www.zalando-lounge.* pages.
//
// The shop serves the same script as accounts (same ver, key, din/dvc) and its sensors carry the same grid
// (bypass.fast's www and accounts posts: 94/131 fields alike). Until 2026-10-30 only accounts came here; a www
// page fell through to session.go's Generate, the 2026-06 replay of one old captured grid, transposed under
// its own key with a fixed meta `6,24,0,0,2,70` and a summer date, so not one www sensor we sent could be
// parsed (harcompare on the app's HAR: "grid does not parse with key"), and the app's username lookup after a
// www challenge was refused where bypass.fast's identical flow passed.
//
// zalando-lounge added 2026-11-03: a www.zalando-lounge.pl/event cart flow was stuck at _abck -1 through 8
// posts for the same reason — it fell through to the replay path. Its delivery resolves through the SAME static
// reader as accounts (section0 j1/klaXo8…, "made via cache"), so it runs the same bot-manager shape; routing it
// here builds the real cloned grid. The "zalando-lounge." match comes before "://www.zalando." so the dash host
// is not mistaken for the shop.
func IsLoginFlow(pageURL, scriptURL string) bool {
	for _, u := range []string{pageURL, scriptURL} {
		if strings.Contains(u, "accounts.zalando.com") ||
			strings.Contains(u, "zalando-lounge.") ||
			strings.Contains(u, "://www.zalando.") {
			return true
		}
	}
	return false
}

// login_canonical.json is the REAL pre-transpose grid, captured byte-exact from the live akamai script via
// ghostwire (RE_STATE Session6 cont.7). It is a clean JSON object; the sensor is built as:
//
//	canonical JSON  ->  split(":")  ->  Fisher–Yates transpose(cipher-LCG, seed)  ->  join(":")  ->  encryptSub(cipherSeed)
//
// Device block (sww s024–s074) is a real AMD RX 6700 XT / Chrome 150 / Windows machine. We substitute the
// per-session identity (section0=`ver`, pageURL=`pur`, scriptUrl-segment=`ffl`, UA) and refresh a couple of
// per-POST fields, then transpose+cipher. The transpose SEED is not yet cracked (a custom VM hash of
// num1/section0) — it is passed in so the live loop can test whether akamai requires the exact value.
//
//go:embed login_canonical.json
var loginCanonRaw string

// exact template values to substitute (from the captured grid).
const (
	tmplVer    = "LDzCkGWYQogxIYlSWfCf+QTxJtbWkAsWXXzaY7BMr4U="
	tmplFfl    = "J1b3fVYXcYDiXcJiOf"
	tmplTid    = "6d25665c-ec47-467d-954d-9aa507de93b5"
	tmplUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
	tmplUATail = "5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
	tmplSts    = "1783032914166"
	tmplDate   = "Fri Jul 03 2026 00:55:15 GMT+0200 (czas środkowoeuropejski letni)" // sww.s025 + s026 (Date.toString)
	tmplHal    = "891516457083"                                                      // din.hal == sts/2 (send-epoch/2)
)

// akamaiDate renders ms as `new Date(ms).toString()` for Europe/Warsaw in Polish — the format akamai's
// sww.s025/s026 carry. Summer or standard time by the date (cetzone.go, no tzdata dependency).
func akamaiDate(ms int64) string {
	s, _ := DateLike(tmplDate, time.UnixMilli(ms))
	return s
}

// akamaiDateLike re-renders `ms` in the ZONE the canonical's own Date string carries, keeping its offset
// and its zone name and replacing only the date and time.
//
// Date.toString() reports the device's timezone, and the grid states that timezone again in sww.s029.
// Writing a Poland-formatted date into a canonical captured in Europe/Tallinn would make one request
// claim two timezones — the same class of self-contradiction as the UA/UA-CH mismatch. Deriving the zone
// from the template means a re-baseline onto any machine stays coherent with no tzdata dependency.
//
// A Europe/Warsaw template follows the clock change (its summer +0200 becomes +0100 with the standard-time name
// in winter); any other zone keeps its fixed offset and name.
//
// Falls back to akamaiDate when the template is not a Date.toString() we recognise.
func akamaiDateLike(template string, ms int64) string {
	if s, ok := DateLike(template, time.UnixMilli(ms)); ok {
		return s
	}
	return akamaiDate(ms)
}

// dateZoneRe matches the trailing " GMT+0200 (zone name)" of a Date.toString().
var dateZoneRe = regexp.MustCompile(`GMT([+-])(\d{2})(\d{2})(.*)$`)

// replaceBetween replaces the text between the first `pre` and the following `suf`.
func replaceBetween(s, pre, suf, val string) string {
	i := strings.Index(s, pre)
	if i < 0 {
		return s
	}
	start := i + len(pre)
	j := strings.Index(s[start:], suf)
	if j < 0 {
		return s
	}
	return s[:start] + val + s[start+j:]
}

// loginPrefix renders the wire prefix `3;0;1;<f3>;<cipherSeed>;`.
//
// f3 is 2048 on the FIRST post of a login session and 0 on every later one. Measured from the cleared
// RooLink session (sensor/debug.json): post0 "3;0;1;2048;4471110;", posts 1-2 "3;0;1;0;4471110;".
// gofast previously hardcoded 0 for every post. The flag most likely marks the session's initial
// full-collection sensor; only the 0/2048 split is observed, the semantics are not confirmed.
func loginPrefix(cipherSeed, postIdx int) string {
	f3 := 0
	if postIdx == 0 {
		f3 = 2048
	}
	return "3;0;1;" + strconv.Itoa(f3) + ";" + strconv.Itoa(cipherSeed) + ";"
}

// loginMeta renders the meta CSV `A,B,0,D,E,F`.
//
// meta rides in the PLAINTEXT prefix, so the server reads it without decrypting anything — getting its
// shape wrong is visible for free. Two vendor sessions, decoded from payloads their own script built:
//
//	session 1:  5,0,0,0,0,0 | 69,6,0,0,52,211 | 9,6,0,0,2,211 | 8,6,0,1,1,211 | 16,6,0,1,5,211
//	session 2:  4,0,0,0,0,0 | 10,5,0,0,4,164  | 6,5,0,0,1,164 | 5,5,0,1,0,164 | 6,5,0,0,1,164
//
// So: B and F are SESSION CONSTANTS and are 0 on the reduced first post; C is always 0; A, D and E vary
// per post, D only ever 0 or 1. gofast previously emitted "1,15,0,0,1,13" with B counting down and F
// counting up — a model taken from RooLink's output that matches neither vendor session.
//
// HONEST SCOPE: the STRUCTURE above is derived from two sessions and is solid. What B and F actually
// COUNT is not: they were 6/211 and 5/164 across sessions whose grids were structurally identical (both
// 231 colon-tokens, 55 keys), so they are not measuring the grid. They are emitted from the session
// constants in the observed range, which is honest guesswork — flagged rather than dressed up.
func loginMeta(postIdx, b, f int) string {
	if postIdx == 0 {
		// the reduced first post carries zeros in every field but the first
		return fmt.Sprintf("%d,0,0,0,0,0", 4+postIdx)
	}
	a := 6 + postIdx*2
	d := 0
	if postIdx >= 3 {
		d = 1
	}
	e := 1 + postIdx
	return fmt.Sprintf("%d,%d,0,%d,%d,%d", a, b, d, e, f)
}

// GenerateLoginSensor builds one accounts.zalando.com login sensor from the real colon-JSON canonical.
//   - cipherSeed: bm_sz first numeric token (the encryptSub key). transposeSeed: the FY-LCG shuffle seed.
//   - sd: the delivery's ScriptData (din order + dvc permutation). Zero value = skip the per-delivery
//     rewrite and emit the canonical's baked ordering — which is another delivery's, so pass a real one.
//   - section0/pageURL/scriptURL/ua: per-session identity. sendMs/anchorMs: timing. postIdx: POST index.
//   - acceptLanguage: the request's Accept-Language, so the grid's locale (navigator.language/languages) agrees.
//
// For a sequence of snapshots, pass the same LoginActivity on every call.
// Omitting it retains the standalone historical-fixture behavior; GenerateSession
// always supplies it and persists it in the continuation context.
// loginFullPostFmz is fwd.fmz on every FULL post (the opening post is ""). The genuine Chrome-158 session and
// Hyper's passing same-delivery sensor both send "2"; our canonical and the grid_clone pool recordings carry a
// stale "1" (an older Chrome/script). Correcting it was the single systematic ours-vs-Hyper body-value diff
// isolated 2026-12-06 — see the SetGridField call sites in GenerateLoginSensor and gridclone.go.
const loginFullPostFmz = `"2"`

func GenerateLoginSensor(cipherSeed, transposeSeed int, sd ScriptData, section0, pageURL, scriptURL, ua, acceptLanguage string, sendMs, anchorMs int64, postIdx int, rng *rand.Rand, activity ...*LoginActivity) string {
	// DEFAULT = fresh SYNTHESIS calibrated to hyper's WORKING sensors. A same-session A/B (sensor/hyper.json vs
	// our.json, RE_STATE) proved hyper GENERATES fresh, self-consistent, per-post-evolving sensors — its mouse is
	// synthesized, not real — while replaying a captured session's stale aggregates (frozen dme/doe/fct, mc≠mev, wrong
	// meta) fails. Pool replay is still available behind GOFAST_POOL=1 for experiments.
	if config.Get("GOFAST_POOL") == "1" {
		if prog, okp := pickProgression(anchorMs); okp && len(prog.Posts) > 0 {
			pi := postIdx
			if pi >= len(prog.Posts) {
				pi = len(prog.Posts) - 1
			}
			return genFromBundle(prog.Posts[pi], cipherSeed, transposeSeed, section0, pageURL, scriptURL, ua, sendMs, rng)
		}
	}

	// grid_clone (gridclone.go): a cleared provider session's grids with our identity substituted.
	if expOn(activity, "grid_clone") {
		if s, ok := genGridClone(cipherSeed, transposeSeed, sd, section0, pageURL, scriptURL, ua, acceptLanguage, sendMs, anchorMs, postIdx, rng, activity...); ok {
			return s
		}
		activity[0].Fallback++ // expOn: activity[0] is set
	}

	// SESSION-SCOPED RNG. Seeded from the session anchor alone, so it yields the SAME sequence on every
	// post of a session while still differing between sessions.
	//
	// This is the fix for a whole class of defect. The vendor script holds 96 of its 120 fields
	// byte-identical for a whole session and varies only 24 (measured from a session that CLEARED —
	// sensor/vendor/, RE_STATE Session 13). gofast drew many of the 96 from the PER-POST rng, so values
	// that must be session constants — tid, the s148/s150/s151/s153 perf block, the wsl heap figures,
	// the device clock strings, dmvl/devl — changed on every post. A constant that moves is exactly the
	// replay signature the rest of this function works to avoid.
	//
	// Rule from here on: `sessRng` for anything session-constant, `rng` only for the 24 per-post fields.
	// sensor/vendor_conformance_test.go enforces it against the fixture.
	sessRng := rand.New(rand.NewSource(anchorMs))
	sc := drawSessionConstants(sessRng)

	g := strings.TrimSpace(loginCanonRaw)

	// headless-capture artifact: the grid was captured from a headless Chrome; normalize to real Chrome.
	g = strings.ReplaceAll(g, "HeadlessChrome", "Chrome")

	// PER-DELIVERY rewrite (scriptdata.go): the `din` device block's ORDER and the `dvc` permutation token
	// are baked per script delivery, not per session. The canonical carries the ones from the delivery it
	// was captured on, so without this every sensor ships another delivery's ordering.
	if sd.Valid() == nil {
		if applied, err := ApplyScriptData(g, sd); err == nil {
			g = applied
		} else {
			fmt.Fprintf(os.Stderr, "sensor: WARNING: ApplyScriptData failed, emitting the canonical's baked din/dvc: %v\n", err)
		}
	}

	// per-session identity.
	//
	// Addressed BY KEY, not by the canonical's baked value. Value-anchored replaces silently do nothing
	// the moment the canonical is re-captured — every field below would keep the reference machine's
	// value and the sensor would look like a replay of someone else's session. Keys survive a
	// re-baseline; values do not. (Every key set here is unique in the canonical.)
	if section0 != "" {
		g = SetGridField(g, "ver", strconv.Quote(section0))
	}
	if pageURL != "" {
		g = SetGridField(g, "pur", strconv.Quote(pageURL))
	}
	if seg := fflToken(scriptURL); seg != "" {
		g = SetGridField(g, "ffl", strconv.Quote(seg))
	}
	g = normalizeUAVersion(g, ua)           // full browser-version normalization (UA + tail + userAgentData brand versions)
	g = applyLoginLocale(g, acceptLanguage) // locale: nal/s031/s032 + languages (s033/s034) match Accept-Language
	// device_pool (devicepool.go): the session's machine — screen, GPU, memory, timings — from one real capture.
	// Applied here, before anything below reads the device (mouse viewport, dme/doe, perf, wsl).
	if expOn(activity, "device_pool") {
		g, _ = applyPoolDevice(g, anchorMs)
	} else {
		for _, name := range []string{"pool_screen", "pool_gpu", "pool_hw", "pool_perf"} {
			if expOn(activity, name) {
				g, _ = applyPoolDevice(g, anchorMs, devicePoolGroups[name]...)
			}
		}
	}

	// SESSION-CONSTANT identity/clock block. Every value here is fixed for the whole session in the
	// vendor's output, so it is derived once from sessRng / anchorMs and never from the per-post rng.
	// tid: ONE uuid for the whole session. The vendor script repeats the same uuid on every post; the
	// "fresh per post" reading came from RooLink's output, not the script's.
	g = SetGridField(g, "tid", strconv.Quote(sc.Tid))
	// sts is the SESSION epoch, EXACTLY constant: the vendor script emits the identical value on all 8
	// posts of the fixture. (An earlier reading allowed ±250ms of jitter because RooLink's posts varied
	// by 441ms — that was RooLink's synthesis, not the script.) din.hal == sts/2 exactly, so it follows.
	// The device-clock Date strings (sww.s025/s026) are inside `sww`, which the vendor also holds
	// constant for the session, so they render from the anchor rather than each post's send time.
	stsMs := anchorMs
	g = SetGridField(g, "sts", strconv.FormatInt(stsMs, 10))
	g = SetGridField(g, "hal", halfEpoch(stsMs))
	// hz1 / dd2 / ww8 are CLOCK counters, not device values, and the canonical froze them at its capture date.
	// Measured 2026-10-11: a real Chrome (10-10 06:20Z) 440821/19166/3194, bypass (10-10 08:03Z) 440823, node
	// running the script now (10-11 16:41Z) 440852/19167/3194 — every source at the same moment agrees, whatever the
	// machine — while we sent 440233/19140/3190 on every session, i.e. a session 26 days old, identical each time.
	// The three bound hz1 = floor(now / 2016²) (4064256 ms); dd2 = floor(hz1/23) and ww8 = floor(dd2/6) hold on
	// every pair seen (ours 440233 -> 19140 -> 3190 included). ww8 stays 0 on the opening post (set below).
	hz1 := stsMs / 4064256
	g = SetGridField(g, "hz1", strconv.FormatInt(hz1, 10))
	g = SetGridField(g, "dd2", strconv.FormatInt(hz1/23, 10))
	g = SetGridField(g, "ww8", strconv.FormatInt(hz1/23/6, 10))
	// ucs is the script's c8b(userAgent): the sum of the UA's char codes below 128 (the 8F4 browser's 8752 is
	// exactly its Mac UA's sum). The canonical carried its own UA's sum, one off from a Chrome 154 UA's (8106 vs
	// 8107 from bypass and from node), so it contradicted the very UA beside it.
	if ua != "" {
		g = SetGridField(g, "ucs", strconv.Quote(strconv.Itoa(uaCharSum(ua))))
	}
	// The device-clock Date strings live in sww (s025, and s026 on canonicals old enough to carry the
	// even keys). Set both by key; a canonical without s026 simply has nothing to set. fpt's timezone offset
	// follows the same zone.
	g = refreshZone(g, anchorMs)

	// ---- BEHAVIORAL BLOCK — fresh per POST, calibrated to hyper's WORKING same-session sensors (sensor/hyper.json).
	// Every field evolves per POST and stays internally CONSISTENT (the checks hyper passes): mc==#mev, tovl≈mevl,
	// tst≈0.78·tovl, dmvl==dme dur, devl==doe dur, delt≈ssts≈last-mev-t, meta E≈#mev/3, ajr has 3 fields, vev 3
	// entries, tid empty, kc=0. Magnitudes match hyper's ranges (mevl≈#mev·7000). ----
	// mev is CAPPED at 100 samples in real sensors (measured: hyper's 3 CLEARED posts all had exactly n=100 mev
	// entries), while `mc` (the TOTAL mouse-event count) is HIGHER — 110/162/… So mc != #mev-sample; the old code
	// tied mc to the sample count, which is structurally wrong. Generate ~100 mev samples, then a larger mc, and
	// DERIVE the movement accumulators from mc (they sum over all mc events, not the 100-sample geometry).
	// mev = a REAL-HUMAN trajectory from the cursory port (login.go was Bézier, which had a synthetic velocity
	// signature akamai's ML can flag; cursory replays recorded human motion → natural velocity burstiness +
	// rAF-regular timing). mc (total mouse events) is HIGHER than the mev sample count (measured hyper mc 110-162
	// vs ~59-100 sample). Accumulators derive from mc.
	// ---- MODELLED ON THE CLEARED SESSION (sensor/debug.json), same scriptUrl and flow as production.
	// The previous calibration (hyper.json) made EVERY post look fully interacted: ~140 mouse events and
	// ssts ~7s even on post 0. The sensor that actually cleared ramps instead:
	//
	//	post0: mc=0    mev=(empty) ssts=6    delt=5    mevl=32     tovl=309    tst=309    dmvl=147 devl=162
	//	post1: mc=100  mev=100     ssts=1725 delt=1725 mevl=230561 tovl=231584 tst=97642  dmvl=504 devl=551
	//	post2: mc=138  mev=103     ssts=2694 delt=2694 mevl=244014 tovl=245297 tst=112070 dmvl=656 devl=659
	//
	// i.e. post 0 is an IMMEDIATE page-load sensor with no interaction at all, and the session is only
	// ~2.7s long. Claiming 142 mouse events before the page has settled is the strongest bot tell we were
	// emitting. Constants below are read from that session; a longer session extrapolates linearly.
	var (
		mev  string
		ssts int
		rows []mouseRow // the mouse rows this post reveals — see mouse.go
	)
	// SESSION CLOCK. Keep these SMALL and matched to how fast the caller actually posts.
	//
	// A live bisect named `counters` as one of two groups whose values break the clear, and the vendor's
	// own cleared posts carry ssts 27 / 3205 / 67744 / 68052 / 77711 against our 7 / 1364 / 2810 / 4006.
	// Raising ours into that band made things strictly WORSE: an accept run that cleared on post 2 before
	// the change failed on all six posts after it (Session 12).
	//
	// The reason is that the vendor's 67744 is not a magic constant, it is REAL ELAPSED TIME — wred's
	// sandbox genuinely sat on the page for 68 seconds while it drove behaviour. ssts is the session's
	// age, and the server knows that age independently from the cookies it issued. Claiming 68 s in a
	// session that is four seconds old is a contradiction; the small values are RIGHT for a caller that
	// posts immediately. The fix for this group is therefore not a bigger number, it is deriving ssts from
	// the caller's real session age — which needs the page-GET time (SensorInput.AnchorMs), not a model.
	// DERIVED, not modelled. `sendMs - anchorMs` is how old the session actually is at the moment this
	// post goes out, and session.go already computes and passes both ("send-time drives the baked elapsed
	// timers") — the synthesis path simply never used sendMs, so ssts was invented from postIdx instead.
	//
	// That is why a live run showed three posts landing at 18:01:03 / :06 / :09 — a genuine 0 / 3s / 6s —
	// while the grid claimed 6 / 1307 / 2616. The modelled ramp disagreed with the observable timeline AND
	// with `sts` (the session-start epoch baked from the same anchor a few lines above), so the sensor
	// carried two mutually inconsistent statements about its own age.
	//
	// Deriving it is right for ANY caller pace: a client that posts immediately gets small values, one
	// that dwells gets large ones, and both match what the server watched happen. A modelled constant can
	// only ever be right for one pace, which is the trap that made copying the vendor's 67744 backfire.
	elapsed := int(sendMs - anchorMs)
	if elapsed < 0 {
		elapsed = 0
	}
	ssts = elapsed
	if postIdx == 0 && ssts < 5 {
		// post 0 fires on load; the vendor's is 27ms, never 0. A caller whose first sensor request
		// IS the session start would otherwise claim a zero-age session.
		ssts = 5 + rng.Intn(24)
	}
	// A CLAIMED-AGE FLOOR, so a fast caller still describes a session someone could have had.
	//
	// The grid's behaviour is placed on the session clock: typing starts ~0.6-1.3s in and the mouse
	// stream later still. A client that fires its three posts 300ms apart would therefore report a login
	// form submitted with no keystrokes and no movement — the very contradiction that measured 2 of 8
	// against hyper's 8 of 8. Waiting for real time to pass is one answer (GOFAST_PACE_MS), and it costs
	// the caller ~8s per session.
	//
	// hyper does not wait: its posts land 0.2-0.4s apart while the grid claims ssts 11 / 1871 / 7270 —
	// and it cleared 8 of 8 and 7 of 7 here. That matches what cont.35 established offline, that session
	// age is a value the edge TRUSTS rather than cross-checks against the arrival times it can see.
	//
	// So when the caller outpaces the model, claim the modelled age instead of the wall clock. A caller
	// that genuinely dwells keeps its real, larger age: this is a floor, never a cap. GOFAST_AGE_FLOOR=0
	// turns it off and restores a strictly wall-clock age.
	if postIdx > 0 && config.Get("GOFAST_AGE_FLOOR") != "0" {
		gap := minPostGapMs(postIdx, rng)
		if expOn(activity, "short_age") {
			gap = shortPostGapMs(postIdx, gap)
		}
		floor := prevClaimedAgeMs(activity) + gap
		if ssts < floor {
			ssts = floor
		}
	}
	// Keep the two opening snapshots idle, then place activity after the LAST
	// idle snapshot. Previously the post-number gate hid events scheduled from
	// ~400ms: post1 could claim mc=0 at 4010ms and post2 reveal those older events.
	// The offset is fixed after post1; later sends only reveal more of that stream.
	var timeline *LoginActivity
	activityOffset := 0
	// The previous post's snapshot, which bounds this post's KEYBOARD window (keyboard.go): each post
	// carries only the keystrokes since the last one. Without a timeline the caller has no session state,
	// so the window opens at 0 and a fixture post reports everything typed so far.
	prevSnapshotMs := 0
	if len(activity) > 0 && activity[0] != nil {
		timeline = activity[0]
		prevSnapshotMs = int(timeline.LastElapsedMs)
		if postIdx < 2 {
			timeline.IdleUntilMs = int64(ssts)
		}
		timeline.LastElapsedMs = int64(ssts)
		timeline.CallerElapsedMs = int64(elapsed)
		activityOffset = int(timeline.IdleUntilMs)
	}
	moveEvents := 0
	clicked := false
	if postIdx >= 2 && (expOn(activity, "mouse_pool") || expOn(activity, "mouse_pool_c")) && MousePoolSize() > 0 {
		// mouse_pool (mousepool.go): a recorded path from a cleared session, starting after the idle opening.
		start := activityOffset + 150 + int(anchorMs%350)
		all, _ := poolMouseRows(anchorMs, gridInt(g, "wiw"), gridInt(g, "wih"), start)
		if expOn(activity, "mouse_pool_c") {
			all, _ = poolMouseRowsCentered(anchorMs, gridInt(g, "wiw"), gridInt(g, "wih"), start)
		}
		rows = mouseRowsUpTo(all, ssts)
		moveEvents = len(rows)
		for _, r := range rows {
			if r.typ == 3 {
				clicked = true
			}
		}
		mev = formatMev(rows)
	} else if postIdx >= 2 {
		var eventTimes []int
		rows, eventTimes = sessionMouseStreamOpt(anchorMs, gridInt(g, "wiw"), gridInt(g, "wih"), expOn(activity, "mouse60"))
		for i := range rows {
			rows[i].t += activityOffset
		}
		rows = mouseRowsUpTo(rows, ssts)
		moveEvents = mouseEventsUpTo(eventTimes, ssts-activityOffset)
		if expOn(activity, "click_end") && timeline != nil {
			rows, moveEvents, clicked = addClickRow(rows, eventTimes, activityOffset, moveEvents, ssts, anchorMs, timeline)
		}
		mev = formatMev(rows)
	}

	// mc is the TOTAL movement-event count; `mev` carries only the SAMPLED rows. They are equal while
	// movement is sparse and diverge as a session ages — measured on the human session that cleared
	// (captures/human_win153_short.json):
	//
	//	ssts  596  21 rows   mc 21   1.00x      ssts 2711  107 rows  mc 317  2.96x
	//	ssts 1129  92 rows   mc 92   1.00x      ssts 4303  119 rows  mc 413  3.47x
	//	ssts 1280 101 rows   mc 116  1.15x      ssts 7509  122 rows  mc 442  3.62x
	//
	// `mc = len(rows)` was read off wred sandbox captures (21/21, 24/24), where the input driver moves
	// the pointer briefly so the two coincide. It also sits exactly on the boundary of the invariant
	// mcinvariant_test guards (mc >= sample count), and elapsed_test asserted the equality outright —
	// both fitted to the same sandbox sessions.
	//
	// 2026-09-16: the divergence is the collector's 100-move cap, not sampling (mouse.go maxMouseRows).
	// mc counts every move event that has happened, recorded or not.
	mc := len(rows)
	if moveEvents > mc {
		mc = moveEvents
	}

	// movement accumulators. These are CUMULATIVE SESSION totals, not per-post quantities: the cleared
	// session goes 32 -> 230561 -> 244014, i.e. post 1 establishes the bulk and post 2 adds only ~13k
	// even though mc grew 100 -> 138. Recomputing them from the current post's mc (as gofast did) made
	// them jump 245k -> 337k, which reads as the session restarting rather than continuing.
	// Movement accumulators, recalibrated to the VENDOR session that cleared:
	//
	//	mevl 32 -> 74202 -> 86102 -> 458086      tovl 109 -> 74279 -> 86179 -> 1030625
	//	tst  109 -> 66313 -> 80490 -> 1122501
	//
	// They RAMP across the session and steepen once the form is submitted, rather than sitting flat near
	// 250k as gofast was emitting. tovl tracks mevl closely early then pulls away; tst is the same order
	// as tovl (0.9-1.1x), not the 0.42 ratio that came from RooLink.
	// mevl is the mouse-velocity accumulator. tovl is NOT derived from it here: it is a function of every
	// velocity component and is computed once they are all known — see the derivation before it is written.
	//
	// mevl is NOT a magnitude to model. It is exactly 32 + Σ(idx+type+t+x+y) over the rows (mouse.go) —
	// exact on every comparable vendor post, fixture and live. The magnitudes that once looked like a
	// movement rate were just ~20 row timestamps added up. Opens at 32 with no rows, like the idle posts.
	mevl, tstPct := mevlOf(rows), 100
	if postIdx >= 2 {
		// tst runs 0.9-1.1x tovl. Drawn HERE so the rng stream keeps its order even though tst itself is
		// computed further down.
		tstPct = 90 + rng.Intn(25)
		if expOn(activity, "tst_ratio") {
			tstPct = 60 + (tstPct-90)*19/24 // same draw, mapped onto 60-79 (bypass 0.60-0.78)
		}
	}

	// dme/doe are DeviceMotion/DeviceOrientation collection durations, and they are SESSION-CONSTANT:
	// the vendor emits 0 on the first post then one fixed value (55/54) on every post after. Neither the
	// "~200 constant" nor the later sqrt ramp was right — both came from RooLink, whose 147/504/656 does
	// grow. Small, session-scoped, and zero on the idle first post.
	// Draw UNCONDITIONALLY so the sessRng stream stays in lockstep across posts, then decide whether to
	// use the values. Consuming sessRng only when postIdx > 0 desynchronises the stream and every later
	// session-constant draw (s148/s150/s151/s153, wsl) lands on a different value for post 0 — which is
	// exactly the class violation this rng exists to prevent.
	// Prefer the canonical's OWN dme/doe durations over the drawn pair.
	//
	// Same defect as the ffs rewrite: the canonical is a session that CLEARED, and it carries
	// dme "0,270,…" / doe "0,271,…" — but drawSessionConstants draws dmvl from 45..74 and overwrote them.
	// That band was fitted to one capture and cannot produce 270/271 at all, which is what the machine and
	// browser the caller claims actually sent. Across cleared references the pair runs 48/49, 51/51, 54/55
	// and 270/271, so NO narrow band is right and re-fitting to the newest capture would just repeat the
	// mistake in the other direction. The canonical's value is genuine by construction, so use it and keep
	// the draw only as a fallback for a canonical that lacks the fields.
	//
	// sc.Dmvl/sc.Devl are still drawn UNCONDITIONALLY in drawSessionConstants; this only chooses which
	// value to use. Removing those draws would shift the sessRng stream and silently change
	// s148/s150/s151/s153 and wsl — the class violation the comment above guards against.
	//
	// Read here, before the dme/doe writes further down, for the same reason ffsLayoutWidth is.
	canonEventDur := func(name string) (int, bool) {
		v, ok := fieldValue(g, name)
		if !ok || v == "" {
			return 0, false
		}
		f := strings.Split(strings.SplitN(v, ";", 2)[0], ",")
		if len(f) < 2 {
			return 0, false
		}
		n := atoiOr(f[1], 0)
		return n, n > 0
	}
	dmvl, devl := 0, 0
	if postIdx > 0 {
		dmvl, devl = sc.Dmvl, sc.Devl
		if n, ok := canonEventDur("dme"); ok {
			dmvl = n
		}
		if n, ok := canonEventDur("doe"); ok {
			devl = n
		}
		if expOn(activity, "perf_draw") {
			dmvl, devl = perfDrawEventDurs(anchorMs)
		}
	}

	delt := ssts // cleared: delt == ssts exactly on the interaction posts
	if postIdx == 0 {
		delt = ssts - 1
	}
	fct := 1 // cleared: fct == 1 on ALL posts (gofast emitted 61-116)

	if mev != "" {
		g = SetGridField(g, "mev", strconv.Quote(mev))
	}
	// ffs / vev / inf, from the vendor's own output:
	//   ffs — PRESENT and per-post from post 1 (~178 chars). Not empty.
	//   vev — PRESENT from post 1, a single short entry ("3,2187;"). Not 3 entries.
	//   inf — EMPTY on every post, and NOT equal to ffs.
	// Forcing all three empty came from RooLink; tying inf to ffs came from an older reading.
	// ffs is the form-field layout stream, and it is SESSION-CONSTANT: the vendor emits the identical
	// 9-entry string on every post. Better still, its values match our canonical's baked ffs exactly
	// (864/2153/883…) because both were captured from the same login page — the only difference is the
	// second CSV field, which the vendor sets to -1 where the canonical has 2. So keep the real captured
	// stream and correct that field, rather than synthesising one (synthFfs invented plausible-looking
	// coordinates that belong to no page).
	// CORRECTED against a live clearing session (`vendor accept --dump` + `vendor fielddiff`, cont.32).
	// Both claims above were wrong: the vendor sends ffs on the OPENING post too, and `inf` carries the
	// byte-identical string on every post — we were blanking both. It cost 178 bytes per post against a
	// reference whose whole first sensor is 2715 bytes, and no grid bisect could ever see it: substituting
	// values into a carrier cannot reveal a field we always emit empty.
	//
	// `inf` REVERTED to empty (2026-09-09). A full structural diff of a session that did NOT clear against
	// the stored cleared fixture — decoded with the delivery's real transpose seed, not a bruted one —
	// found the two grids identical in every field except this one: 0 fields present on one side only, 0
	// empty on one side only, except `inf`, populated by us and empty in the fixture on all 8 of its posts.
	// hyper's cleared session leaves it empty too.
	//
	// THE EVIDENCE CONFLICTS and this is deliberately an experiment, not a settled fact: cont.32 above
	// recorded a live clearing session with inf == ffs. Two stored cleared references say empty, our
	// failing sensor says populated, and it is the only structural difference left — so empty is the
	// default. GOFAST_INF=ffs restores the other behaviour without a rebuild, so the two can be A/B'd on
	// one delivery instead of argued about.
	// SETTLED, 2026-09-10. The conflict above was over the VALUE; the invariant was never in dispute and
	// we were breaking it. A live `vendor accept --dump` decoded on both sides shows the vendor with
	// inf === ffs on every post of a session that CLEARED, and us with inf empty while ffs carried 180
	// characters — on every post. Two fields the script writes from one source, disagreeing.
	//
	// That is the same class of defect as the UA-CH mismatch: not "a difference from some cleared
	// session", which has produced several wrong conclusions here, but a self-contradiction inside a
	// single request that no real browser can produce. Whatever the right value is, these two are it
	// TWICE — so they are now assigned together and cannot drift apart again.
	//
	// The VALUE is page-dependent, which is why the references disagreed. ffs is the page's form-field
	// layout stream, so it exists when the page renders the login form:
	//
	//	bare /authenticate (2026-09-10 dump)      vendor inf = ffs = ""
	//	full login URL     (2026-09-11 API run)   vendor inf = ffs = 0,-1,0,1,864,864,0;1,-1,0,0,2153,883,0;…
	//
	// The second is byte-identical to our canonical's baked stream with field 2 set to -1 — the canonical
	// was captured on this very form. The app posts from the full login URL, so POPULATED is the default;
	// an "empty" default (S12 cont.6) was right only for the bare page and was a regression for the real
	// one. GOFAST_INF=empty selects the bare-page reading. Both modes keep inf === ffs.
	//
	// Layout width is read BEFORE the edit: ffsLayoutWidth derives the keyboard block's page width from
	// ffs field 4, and reading it afterwards would silently fall back to a hardcoded default.
	layoutW := ffsLayoutWidth(g)
	// RETRACTED, 2026-09-12: do not force field 2 to any constant — emit the canonical's own value.
	//
	// The -1 rewrite was not wrong about its own capture. Field 2 simply is NOT a constant, and both
	// values occur in sessions that CLEARED:
	//
	//	sensor/vendor/ (Mac, Chrome 151, 2026-08-19, cleared)   ffs field 2 = -1   (inf empty)
	//	ghostwire Windows capture (Chrome 153, 2026-09-12, _abck ~0~)  ffs field 2 = 2
	//
	// Same page, same nine entries, same coordinates (864 / 2153,883 / …) — only that column differs. So
	// forcing either value is a coin flip, and forcing -1 against the current canonical lost: the canonical
	// IS the Windows session that cleared, and we were overwriting its genuine 2 with a literal from a
	// different machine's capture. Diffing our posted grids against that session, ffs and inf were two of
	// only four fields that differed at all.
	//
	// ffs is session-constant (byte-identical across that session's posts), so the canonical's copy is
	// already the right answer for whatever machine the canonical was captured on. Leaving it alone also
	// keeps inf === ffs without assigning them, since both are baked equal. GOFAST_INF=empty still blanks
	// the pair for the bare-page reading.
	if config.Get("GOFAST_INF") == "empty" || expOn(activity, "ffs_empty") {
		g = replaceBetween(g, `"ffs":"`, `"`, "")
		g = replaceBetween(g, `"inf":"`, `"`, "")
	}
	// Visibility uses the same activity origin. Do not announce it before its
	// scheduled time or backdate it into a snapshot that reported no such event.
	vevMs := activityOffset + sc.VevMs
	if postIdx >= 2 && (timeline == nil || vevMs <= ssts) {
		g = replaceBetween(g, `"vev":"`, `"`, fmt.Sprintf("3,%d;", vevMs))
	} else {
		g = replaceBetween(g, `"vev":"`, `"`, "")
	}

	// TYPING. The visitor types into the form from post 1 on, and each post reports only what was typed since the
	// last one (keyboard.go). te/pte/if/tcd stay empty: that is what hyper carries alongside its
	// keystrokes on the session that cleared 8 of 8, and the one capture that fills them is its SUBMIT
	// post, which this three-post flow does not reach.
	kc, kevl, te := 0, 1, 0
	var typed []keyRow
	if postIdx >= 1 && !expOn(activity, "no_type") {
		allKeys := sessionKeyRows(anchorMs, sc.KeyStartMs, sc.KeyChars)
		typed = keyRowsBetween(allKeys, prevSnapshotMs, ssts)
		if len(typed) > 0 {
			g = replaceBetween(g, `"kev":"`, `"`, formatKev(typed, layoutW))
			kc, kevl = len(typed), kevlOf(typed, layoutW)
		}
		// TYPE COUNTERS (experiment, A/B-NEGATIVE — kept off). te/pte/tcd/if stay empty by default; that is what
		// hyper carried alongside its keystrokes on the 2026-09-18 session that cleared 8/8. On the current
		// delivery bypass FILLS them (te = sum of tcd counts; runs\ab-2026-11-05 flow04/30/46/48/68_bypass), so
		// this toggle filled them to match. A 2026-11-05 ours-vs-ours A/B (runs\ab-type) settled it: filling them
		// HURTS the protected lookup — default 42/48 (87.5%) vs +type_counters 37/50 (74%), both deliveries. Do
		// not default it; left here as a documented dead end.
		if expOn(activity, "type_counters") {
			hash, name := typeField(anchorMs)
			var tcd, iff string
			te, tcd, iff = typeCounters(allKeys, ssts, hash, name, layoutW)
			g = SetGridField(g, "tcd", tcd)
			g = SetGridField(g, "if", strconv.Quote(iff))
		}
	}
	// age_at_event (experiment.go): the post goes out right after the last thing the visitor did, as the
	// script sends on activity. Bypass's active posts claim an age 3-280 ms after their last mouse/key event;
	// ours claimed seconds after it. Pull the claimed age back to the last event + 3-60 ms (never forward, so a
	// caller's real age is never overstated).
	if postIdx >= 1 && expOn(activity, "age_at_event") {
		last := 0
		for _, r := range rows {
			last = max(last, r.t)
		}
		for _, k := range typed {
			last = max(last, k.t)
		}
		// Not when the mouse hit the collector's 100-row cap: moves past it have no row, so the last ROW is not
		// the last event and mc already counts later ones.
		if last > prevSnapshotMs && moveEvents <= len(rows) {
			if a := last + 3 + int(anchorMs%7)*9; a < ssts {
				ssts, delt = a, a
				if timeline != nil {
					timeline.LastElapsedMs = int64(a)
				}
				if vevMs > ssts {
					g = replaceBetween(g, `"vev":"`, `"`, "") // a visibility event after the post has not happened
				}
			}
		}
	}
	g = SetGridField(g, "kc", strconv.Itoa(kc))
	g = SetGridField(g, "kevl", strconv.Itoa(kevl))
	g = SetGridField(g, "te", strconv.Itoa(te))
	g = SetGridField(g, "pte", strconv.Itoa(te))
	g = SetGridField(g, "dme", strconv.Quote(fmt.Sprintf("0,%d,-1,-1,-1,-1,-1,-1,-1,-1,-1;", dmvl)))
	g = SetGridField(g, "doe", strconv.Quote(fmt.Sprintf("0,%d,-1,-1,-1;", devl)))
	var ajrVal string // dvc hashes this exact ajr string below
	if v, ok := RowlessAjr(sd.Ajr, rng, delt, ua, gridInt64(g, "sts")); ok {
		ajrVal = v // no row: commits to the delt written below (and, for sha256-btoa-delt-sts, the grid's sts)
	} else {
		ajrVal = synthAjr(rng, postIdx, rows, sd.Ajr)
	}
	g = SetGridField(g, "ajr", strconv.Quote(ajrVal))
	// ajt = "<a>,<postIdx>". Vendor's cleared session: 0,0 | 10,1 | 11,2 | 1,3 | 1,4. Second field is the
	// post index; the first is 0 on the idle first post, ~10-11 on the next two, then 1. The old
	// "rng(15),postIdx" scattered the first field over a range the vendor never uses.
	ajtA := 1
	switch postIdx {
	case 0:
		ajtA = 0
	case 1, 2:
		ajtA = 10 + rng.Intn(2)
		if postIdx == 2 && expOn(activity, "ajt_p2_1") {
			ajtA = 1 // bypass: "10,1" then "1,2" on every session (runs ip-1/ip-2)
		}
	}
	g = SetGridField(g, "ajt", strconv.Quote(fmt.Sprintf("%d,%d", ajtA, postIdx)))
	g = SetGridField(g, "mc", strconv.Itoa(mc))
	// ran = a fresh Math.random() each POST (hyper regenerates it: 0.388…/0.515…/0.919…). The template froze it,
	// which is a replay tell (identical random across a session). Emit a new 12-digit 0.xxx per post.
	g = SetGridField(g, "ran", strconv.Quote("0."+strconv.Itoa(100000000000+rng.Intn(899999999999))))
	// tovl is the TOTAL velocity, and it is not a free field: the server recomputes it from the very
	// components this same grid posts.
	//
	//	tovl == (kevl-kevl0) + (mevl-mevl0) + (tevl-tevl0) + devl + dmvl + pevl
	//
	// where kevl0/mevl0/tevl0 are the session's OPENING values — 1/32/32, i.e. what post 0 carries — so
	// each accumulator contributes only what it gained during the session. Verified on all 8 posts of the
	// cleared vendor fixture (sensor/vendor/), submit post included, and confirmed independently by the
	// akamai-v3.fxnatic.dev validator's "sum of component velocities must match tovl" check.
	//
	// gofast previously emitted `mevl + tovlOverMevl`, a constant 77 fitted to that fixture. It matched
	// there only by coincidence: devl+dmvl-mevl0 == 109-32 == 77 in that session. It is wrong as soon as
	// devl/dmvl differ — our own sessions run 66/65 and need 99, which is exactly the 22 the validator
	// reported us short — and it collapses on the submit post, where kevl jumps and the true gap goes to
	// 572539 rather than staying at 77.
	tovl := (kevl - 1) + (mevl - 32) + devl + dmvl // tevl and pevl hold their opening 32 / 0, contributing 0
	tst := tovl * tstPct / 100
	for _, f := range []struct {
		key string
		val int
	}{
		{"mevl", mevl}, {"tovl", tovl}, {"tst", tst}, {"dmvl", dmvl},
		{"devl", devl}, {"ssts", ssts}, {"delt", delt}, {"fct", fct},
	} {
		g = SetGridField(g, f.key, strconv.Itoa(f.val))
	}
	// dd2 / ww8: leave the canonical's captured values alone. They ARE session constants in the vendor's
	// output (dd2=19118 on every post, ww8=3186 after the first) — the canonical's 19074/3179 are the
	// same quantities from our own device. Forcing them to 0 was fitting RooLink, which zeroes them.
	// pc (pointer/click count): cleared session had 0, 0, 3 — no clicks until the submit post.
	// pc is the pointer/click count, and it stays 0 longer than we assumed: the genuine session carries
	// 0, 0, 0, 1, 3, 0 — still zero on post 2, with the first click only on post 3. We were emitting 2-4
	// from post 2, i.e. claiming clicks before the visitor had made any.
	pc := 0
	if postIdx >= 3 {
		pc = 1 + rng.Intn(3)
	}
	if clicked && pc < 1 {
		pc = 1 // click_end: the click row in mev is a pointer click
	}
	g = SetGridField(g, "pc", strconv.Itoa(pc))
	// jsrf1/jsrf2 ranges narrowed to the cleared session's (jsrf1 56498-100119, jsrf2 52-96). The old
	// bands (10k-99k, 15-98) reached well below anything observed and produced values like 13967/27.
	// jsrf2 is DERIVED from jsrf1 and sts, not drawn (jsrf.go). Two independent draws left a relation
	// the edge can recompute permanently broken; verified 6/6 against a genuine session.
	jsrf1, jsrf2 := jsrfPair(rng, stsMs)
	g = SetGridField(g, "jsrf1", strconv.Itoa(jsrf1))
	g = SetGridField(g, "jsrf2", strconv.Itoa(jsrf2))
	// per-session perf counters — FROZEN in the template but hyper varies them every post (ranges from hyper.json:
	// s148/s150/s151/s153 are PER-SESSION perf figures, not per-post: the vendor emits one value for each
	// on every post of the session. Drawn from sessRng so they vary between sessions and never within one.
	for _, f := range []struct {
		key string
		val int
	}{{"s148", sc.S148}, {"s150", sc.S150}, {"s151", sc.S151}, {"s153", sc.S153}} {
		// Prefer the canonical's own figure, for the same reason as dme/doe and ffs: the canonical is a
		// session that CLEARED, and it carries s148 4223, s150 891, s151 2261, s153 541. Drawing over them
		// replaces measured values from a clearing session with modelled ones.
		//
		// perf was FIXES-3/3 in the admissible sweep (all six vendorbase controls ~0,0,0~), so the vendor's
		// values rescue the clear where ours do not. An earlier note here reasoned that our draws "sit in a
		// plausible range" and so the difference was per-session noise — that was an assumption, and the
		// sweep contradicted it.
		//
		// The draws stay in drawSessionConstants: removing them would shift the sessRng stream and silently
		// change wsl and the rest. This only chooses which value to use.
		// perf_draw (experiment.go) is the other arm: the per-session draw, so sessions stop sharing one
		// machine's timings (RE_STATE 2026-10-10 cont.: identical on all ten sessions of apa.har).
		if v, ok := fieldValue(g, f.key); ok && v != "" && !expOn(activity, "perf_draw") {
			continue
		}
		g = SetGridField(g, f.key, strconv.Quote(strconv.Itoa(f.val)))
	}
	// s127: the vendor emits "10.00" on every post — the canonical's value was right all along. The
	// 3.49/3.34/3.95 that prompted randomising it is RooLink's, not the script's.
	// wsl: heap figures, session-constant.
	// wsl = "<heapLimit>,<used>,<total>,<rest…>". Rewrite fields 2 and 3 in place and keep the canonical's
	// own limit and tail, instead of anchoring on the captured heap numbers.
	if cur, ok := GetGridField(g, "wsl"); ok {
		if f := strings.Split(strings.Trim(cur, `"`), ","); len(f) > 3 {
			f[1], f[2] = strconv.Itoa(sc.WslUsed), strconv.Itoa(sc.WslTotal)
			g = SetGridField(g, "wsl", strconv.Quote(strings.Join(f, ",")))
		}
	}
	// dvc = "<prefix>,<n>,<perm>". The perm is per-delivery and ApplyScriptData has already rewritten it,
	// so match on the FIELD rather than the canonical's baked literal — the old literal match silently
	// stopped firing once the perm was substituted, freezing the prefix (caught by the conformance test).
	// Prefix and counter are per-post in the vendor's output.
	// dvc prefix is now the REAL VM integrity hash over this post's own fields (tovl/delt/ajr/ajt/sts/ua),
	// byte-exact with the login VM's _Xv (dvc_test.go: 6/6 vs live). L6 = ajt[1] = postIdx (gofast's own
	// ajt second field). The server recomputes dvc from the posted fields, so self-consistency clears it.
	if v, ok := dvcPermFromCanonical(g); ok {
		dvcPrefix, dvcN := synthDvcPrefix(tovl, postIdx, delt, ajrVal, stsMs, ua)
		g = replaceBetween(g, `"dvc":"`, `"`, dvcPrefix+","+strconv.Itoa(dvcN)+","+v)
	}

	// s017_0 / s171_0 (experiment.go): bypass's values on every session of the same delivery.
	if expOn(activity, "s017_0") {
		g = SetGridField(g, "s017", `"0,0,0,0"`)
	}
	if expOn(activity, "s171_0") {
		g = SetGridField(g, "s171", `"c:0"`)
	}

	// transpose (FY-LCG over ":" tokens) then cipher. f3=0 every post (hyper clears with two f3=0 posts, no 32768).
	// meta = hyper's shape "0,B,0,0,1,E" with E == floor(#mev/3) (hyper: 101->34, 54->18) and small B.
	// The session's opening sensor carries a REDUCED grid — the device/perf block has not been collected
	// yet. Applied last so every substitution above still matches against the full canonical.
	if postIdx == 0 {
		// sww is REDUCED, not omitted: the vendor's opening sensor carries `{"s024":-1}` — the -1 says the
		// userAgentData / timezone / WebGL sweep has not run yet. We were shipping the full 2174-byte block,
		// which is essentially the entire gap between our 4580-byte opening post and the vendor's 2715-byte
		// one. firstPostOmits was written for exactly this class of error and missed the largest block in
		// the grid, because it lists keys to DROP and sww is present on both sides.
		g = SetGridField(g, "sww", `{"s024":-1}`)
		g = omitTopLevelKeys(g, firstPostOmits)
		// The same "not collected yet" rule, for the four fields a live dump still showed us over-filling
		// on the opening post (vendor value on the left, ours on the right):
		//
		//	dme  ""   vs  "0,0,-1,-1,-1,-1,-1,-1,-1,-1,-1;"     doe  ""  vs  "0,0,-1,-1,-1;"
		//	per  "8"  vs  "99999944949322244999"                ww8  0   vs  3179
		//
		// All four agree with the vendor on the FULL posts and differ only here, so this is the opening
		// post reporting sweeps that have not run rather than a device difference. `per` keeps a single
		// digit rather than emptying: the vendor's opening value is "8", not "".
		g = replaceBetween(g, `"dme":"`, `"`, "")
		g = replaceBetween(g, `"doe":"`, `"`, "")
		g = replaceBetween(g, `"per":"`, `"`, "8")
		// fwd.fmz is empty on the opening post too — the genuine session carries "" there and
		// loginFullPostFmz on every post after.
		g = SetGridField(g, "fmz", `""`)
		g = SetGridField(g, "ww8", "0")
		// fwd.ssh is "0" on the opening post and the hash from post 1 on: the real browser (win_cleared p0)
		// and bypass (every session of roundA2.har and bypass.har) both send it that way. We sent the hash
		// from post 0 (PLAN.md Round A2, RE_STATE 2026-10-10 cont.).
		if _, ok := GetGridField(g, "ssh"); ok {
			g = SetGridField(g, "ssh", `"0"`)
		}
	} else {
		// Bring the field SET up to the script generation currently being served — see scriptgen.go. Only
		// the full posts: a live dump has the opening post at 93 fields on BOTH sides with no key missing
		// on either, so the reduced grid is already correct and must not grow.
		g = adaptToCurrentScriptGen(g)
		// sww.s024 defaults to 0 (the cleared recordings + Hyper; a 2026-11-26 same-delivery A/B had our old
		// 300 failing username-lookup 4/5 while 0 passed 5/5). The canonical's baked 300 is opt-in via
		// sww_s024_300. (sww_s024_0 kept as a no-op name for back-compat; 0 is now the default.)
		if !expOn(activity, "sww_s024_300") {
			g = SetGridField(g, "s024", "0")
		}
		// fwd.fmz: the canonical carries a STALE "1" on full posts, but real Chrome 158 (and Hyper's passing
		// same-delivery sensor) send "2" — the single systematic ours-vs-Hyper body-value diff isolated
		// 2026-12-06. The opening post is "" (set above); the full posts take the current value. Same fix is
		// applied on the grid_clone path (gridclone.go).
		g = SetGridField(g, "fmz", loginFullPostFmz)
	}

	gen1205 := gen1205For(sd) // PER-DELIVERY, detected in the sandbox and cached on ScriptData; env is debug-only
	g = addCurrentGenFields(g, gen1205) // sww.ext only when the doubled-sww generation is on
	// The top-level s219..s240 block is a SEPARATE per-delivery feature from the doubled sww (2026-12-10 split):
	// gate it on scriptGenV2For, not gen1205, so a delivery with doubled sww but no s219 (ECdASLc2) ships none.
	if scriptGenV2For(sd) {
		g = addScriptGenV2Fields(g, true)
	} else {
		g = stripScriptGenV2Fields(g)
	}
	transposed := transpose(g, ":", transposeSeed)
	return loginPrefix(cipherSeed, postIdx) + encodeV3(section0, loginMeta(postIdx, sc.MetaB, sc.MetaF), cipherSeed, transposed)
}

// applyLoginLocale rewrites the login grid's locale fields — navigator.language (nal/s031/s032) and
// navigator.languages (s033/s034) — to match the caller's Accept-Language header. The canonical was captured
// on a pl-PL browser; if the app actually sends Accept-Language: en-US, the baked pl-PL contradicts the request
// header (akamai cross-checks the two) — hyper's cleared sensor uses en-US throughout for exactly this session.
// No-op when acceptLanguage is empty or already resolves to the canonical pl-PL. The pageURL's `ui_locales=pl-PL`
// is untouched (it isn't one of these field patterns).
func applyLoginLocale(g, acceptLanguage string) string {
	if acceptLanguage == "" {
		return g
	}
	primary := primaryLocale(acceptLanguage)
	if primary == "" {
		return g
	}
	// BY KEY, and with no assumption about what the canonical was captured in. This used to match the
	// literal "pl-PL" and bail out when the caller asked for it — which meant a canonical captured on any
	// other locale (the current one is en-US) kept ITS locale while the request advertised another, the
	// exact header/grid contradiction this function exists to prevent.
	arr := loginLangArray(acceptLanguage, primary)
	for _, k := range []string{"nal", "s031", "s032"} {
		if _, ok := GetGridField(g, k); ok {
			g = SetGridField(g, k, strconv.Quote(primary))
		}
	}
	for _, k := range []string{"s033", "s034"} {
		if _, ok := GetGridField(g, k); ok {
			g = SetGridField(g, k, arr)
		}
	}
	return g
}

// loginLangArray builds the navigator.languages JSON array literal from an Accept-Language header:
// "en-US,en;q=0.9" -> `["en-US","en"]`. Falls back to the primary locale alone if nothing parses.
func loginLangArray(acceptLanguage, primary string) string {
	var langs []string
	seen := map[string]bool{}
	for _, part := range strings.Split(acceptLanguage, ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if tag == "" || tag == "*" || seen[tag] {
			continue
		}
		seen[tag] = true
		langs = append(langs, tag)
	}
	if len(langs) == 0 {
		langs = []string{primary}
	}
	q := make([]string, len(langs))
	for i, l := range langs {
		q[i] = `"` + l + `"`
	}
	return "[" + strings.Join(q, ",") + "]"
}

// fflToken returns the akamai `ffl` token = the LONGEST path segment of scriptURL (captured ffl
// "J1b3fVYXcYDiXcJiOf" is the longest segment of the delivery's scriptUrl). Empty scriptURL => "".
// ffl is the akamai script path's 4TH-FROM-LAST segment.
//
// CORRECTED 2026-08-19 from a cleared session on a known scriptUrl. The old rule ("longest segment")
// happened to be right for the canonical's URL but is wrong in general:
//
//	.../3aO7kdNYQHqUk/J1b3fVYXcYDiXcJiOf/VT0bAQ/Hz0NAkk/gXlIB   -> J1b3fVYXcYDiXcJiOf   (longest AND 4th-from-last)
//	.../irsQOE-1JtgZiuHy9acrJIEBjNU/XiYhr0LEJ3Ea4VOQ/IBRT/aHV/bIiA9YR4B
//	                                                            -> XiYhr0LEJ3Ea4VOQ     (4th-from-last; NOT longest)
//
// The cleared sensor for that second URL carries XiYhr0LEJ3Ea4VOQ while gofast emitted the 27-char
// first segment — a per-session identity field that was simply wrong on every post.
// Falls back to the longest valid segment when the path is too short to index.
func fflToken(scriptURL string) string {
	u := scriptURL
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	segs := []string{}
	for _, s := range strings.Split(u, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if n := len(segs); n >= 4 {
		if cand := segs[n-4]; segOK.MatchString(cand) {
			return cand
		}
	}
	best := ""
	for _, s := range segs {
		if len(s) > len(best) && segOK.MatchString(s) {
			best = s
		}
	}
	return best
}

// synthMev synthesizes a plausible per-POST mouse-move trajectory for the `mev` field. Format (from hyper's
// working sensors): ";"-joined entries "<i>,1,<t>,<x>,<y>" — index, type=1(move), ms-timestamp, x, y — a smooth
// human-like drift. No colons (so it stays one transpose token). Returns the trajectory, the entry count (feeds
// mst.mc), and the last timestamp (feeds the mst movement accumulators) so the aggregate block stays consistent.
func synthMev(rng *rand.Rand) (mev string, count, lastT int) {
	var b strings.Builder
	x, y := 300+rng.Intn(1000), 150+rng.Intn(600)
	t := 3800 + rng.Intn(2200)
	n := 60 + rng.Intn(110) // hyper's working mc is 59..169 mouse-move events; a real login moves the mouse a lot
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(';')
		}
		fmt.Fprintf(&b, "%d,1,%d,%d,%d", i, t, x, y)
		lastT = t
		t += 12 + rng.Intn(10) // ~12-22ms between moves (browser mousemove cadence)
		x += rng.Intn(11) - 5  // fine-grained drift, mostly ±1-5px
		y += rng.Intn(11) - 5
		if rng.Intn(12) == 0 { // occasional larger reposition
			x += rng.Intn(60) - 30
			y += rng.Intn(60) - 30
		}
		// keep coordinates on-screen (must fit within the canonical's screen dims, else mouse is "off screen")
		if x < 0 {
			x = 0
		} else if x > 1900 {
			x = 1900
		}
		if y < 0 {
			y = 0
		} else if y > 1050 {
			y = 1050
		}
	}
	b.WriteByte(';')
	return b.String(), n, lastT
}

// synthMevCal generates M mouse-move events forming a HUMAN-LIKE cursor path: a sequence of eased quadratic-Bezier
// gestures between on-screen targets (smooth, directed motion with acceleration), NOT a random walk. A random walk
// reverses direction ~50% of steps (pure noise) and akamai's behavioral scoring rejects it; a real/hyper cursor
// turns sharply only ~1% of steps and takes bigger strides mid-gesture. Calibrated to hyper's CLEARED sensor
// (measured: avgStep ~26px, maxStep ~79, ~1% sharp turns, ~17ms cadence) — the prior tuning undershot (avgStep 20,
// maxStep 43, 3% sharp turns), which akamai scored as bot. Two calibration levers vs the old version:
//   - targets are chosen FORWARD of the current heading (small turn, no backtracking) -> gesture boundaries rarely
//     exceed 90°, so sharp-turn % drops to hyper's ~1% (random targets reversed ~half the boundaries).
//   - per-step speed is higher and ~1 in 4 gestures is a fast "flick" -> restores hyper's big-stride long tail
//     (maxStep ~79) and larger avgStep, instead of the timid ±small drift.
//
// Timestamps END at endT with a realistic ~13-21ms cadence. Coordinates stay within the canonical 1920x945 window.
// Returns the trajectory + the last timestamp.
// edgeProximity returns 0 when (x,y) is comfortably inside the 1920x945 window, rising toward 1 as the point
// nears any edge (within the outer ~300px x / ~180px y margin). Used to steer the cursor back toward center.
func edgeProximity(x, y float64) float64 {
	e := 0.0
	if x < 300 {
		e = (300 - x) / 300
	} else if x > 1620 {
		e = (x - 1620) / 300
	}
	if y < 180 {
		if v := (180 - y) / 180; v > e {
			e = v
		}
	} else if y > 765 {
		if v := (y - 765) / 180; v > e {
			e = v
		}
	}
	return e
}

// angLerp interpolates from angle a toward b by fraction t along the SHORTEST arc (handles wraparound).
func angLerp(a, b, t float64) float64 {
	d := math.Mod(b-a+3*math.Pi, 2*math.Pi) - math.Pi
	return a + d*t
}

func synthMevCal(rng *rand.Rand, M, endT int) (mev string, lastT int) {
	type pt struct{ x, y float64 }
	cur := pt{float64(300 + rng.Intn(1300)), float64(150 + rng.Intn(650))}
	pts := make([]pt, 0, M+1)
	pts = append(pts, cur)
	heading := rng.Float64() * 2 * math.Pi
	for len(pts) < M {
		// forward-biased target: turn the heading by at most ~±45°, then reach along it. Real cursors move toward
		// things, they don't teleport to random corners — small turns keep gesture-boundary angles under 90°.
		heading += (rng.Float64() - 0.5) * (math.Pi * 0.5)
		// steer GENTLY toward screen center when near an edge, so a long reach never overshoots the window and
		// forces a direction-reversing bounce (the old edge reflection flipped heading ~180° = a false sharp turn).
		if edge := edgeProximity(cur.x, cur.y); edge > 0 {
			toCenter := math.Atan2(480-cur.y, 960-cur.x)
			heading = angLerp(heading, toCenter, math.Min(edge, 1)*0.6)
		}
		// BURSTY DIRECTIONAL motion (behavioral-dynamics RE, cont.9): akamai's ML scores velocity DISTRIBUTION, not
		// just avg step. Measured hyper (CLEARED): velocity avg 0.80 px/ms with std 1.13 (std>mean = bursty: mostly
		// slow drifts + occasional fast flicks) and 0% direction reversals. Prior uniform gestures gave std<mean (too
		// robotic). Use a TRIMODAL gesture mix so velocity is bursty while staying directional (no reversals):
		reach := 150.0 + rng.Float64()*220.0
		speed := 7 + rng.Intn(5) // NORMAL move: 7-11 px/step
		extra := 1 + rng.Intn(2)
		flick := false
		switch {
		case rng.Intn(2) == 0:
			// ~1/2 SLOW DRIFT: short, very-low-velocity directional creep — the "mostly slow" bulk that makes the
			// velocity right-skewed (std>mean). Kept directional (no jitter) so sharp-turn % stays ~0 like hyper.
			reach = 30.0 + rng.Float64()*90.0
			speed = 3 + rng.Intn(3) // 3-5 px/step -> ~0.2 px/ms
			extra = 1
		case rng.Intn(4) == 0:
			// ~1/8 FAST FLICK: quick reposition -> the high-velocity tail (hyper max vel ~4 px/ms). Near-LINEAR (see
			// flick branch below) so the fast samples stay fast instead of being eased down to mid-velocity.
			reach = 320.0 + rng.Float64()*320.0
			speed = 46 + rng.Intn(28)
			extra = 0
			flick = true
		}
		// clamp the TARGET into the window (no reflection) then re-derive heading from the actual travel direction,
		// so the path only ever bends by the small turn above — no phantom reversal at the edges.
		tgt := pt{
			math.Max(60, math.Min(1860, cur.x+math.Cos(heading)*reach)),
			math.Max(60, math.Min(900, cur.y+math.Sin(heading)*reach)),
		}
		heading = math.Atan2(tgt.y-cur.y, tgt.x-cur.x)
		dist := math.Hypot(tgt.x-cur.x, tgt.y-cur.y)
		steps := int(dist)/speed + extra
		// control point = midpoint + perpendicular offset -> gentle curvature (real cursors arc, not straight lines)
		mx, my := (cur.x+tgt.x)/2, (cur.y+tgt.y)/2
		if dist > 0 {
			nx, ny := -(tgt.y-cur.y)/dist, (tgt.x-cur.x)/dist
			off := (rng.Float64()*0.12 - 0.06) * dist
			mx, my = mx+nx*off, my+ny*off
		}
		ctrl := pt{mx, my}
		for s := 1; s <= steps && len(pts) < M; s++ {
			u := float64(s) / float64(steps)
			// smoothstep ease-in-out, but blended with 22% linear so the velocity never decays to ~0 at the
			// gesture ends. Pure smoothstep has zero endpoint velocity -> sub-pixel steps that round to jittery
			// back-and-forth (false sharp turns); the linear floor keeps every step a clean forward move.
			// flicks use near-LINEAR interpolation (velocity stays high across the burst); other gestures ease.
			e := 0.22*u + 0.78*(u*u*(3-2*u))
			if flick {
				e = 0.75*u + 0.25*(u*u*(3-2*u))
			}
			om := 1 - e
			np := pt{om*om*cur.x + 2*om*e*ctrl.x + e*e*tgt.x, om*om*cur.y + 2*om*e*ctrl.y + e*e*tgt.y}
			// minimum spacing 1.5px: keep slow-drift samples (they supply the low-velocity bulk) but drop truly
			// sub-pixel jitter that would round to random direction flips.
			if len(pts) > 0 {
				last := pts[len(pts)-1]
				if math.Hypot(np.x-last.x, np.y-last.y) < 1.5 && s < steps {
					continue
				}
			}
			pts = append(pts, np)
		}
		cur = tgt
	}
	// dt = rAF-REGULAR sampling: real browsers sample the cursor on requestAnimationFrame (~60fps), so dt is TIGHT
	// (measured hyper 16-20ms, std 1.0). The old 13-21ms (std 2.6) was too jittery — a synthetic tell. Emit 16-18ms.
	dt := make([]int, len(pts))
	span := 0
	for i := range dt {
		dt[i] = 16 + rng.Intn(3) // 16-18ms, std ~0.8 (rAF cadence)
		span += dt[i]
	}
	t := endT - span
	if t < 200 {
		t = 200
	}
	var b strings.Builder
	for i, p := range pts {
		if i > 0 {
			b.WriteByte(';')
		}
		x, y := int(p.x+0.5), int(p.y+0.5)
		if x < 0 {
			x = 0
		} else if x > 1900 {
			x = 1900
		}
		if y < 0 {
			y = 0
		} else if y > 940 {
			y = 940
		}
		fmt.Fprintf(&b, "%d,1,%d,%d,%d", i, t, x, y)
		lastT = t
		t += dt[i]
	}
	b.WriteByte(';')
	return b.String(), lastT
}

// ajrHead renders part 1 of `ajr`: a COMMITMENT to part 3, not an opaque per-post value.
//
// Recovered from the delivery itself, then verified. The producer is one function (`KAD`, offset 183865
// of the captured delivery) over a helper (`AtD`, offset 178089) that is in clear text:
//
//	var AtD = function(LHD){                       // LHD is the mev string, `row;row;...;`
//	  var dcD = -1, VED = [];
//	  if (!!LHD && typeof LHD === 'string' && LHD.length > 0) {
//	    var StD = LHD.split(';');
//	    if (StD.length > 1 && StD[StD.length-1] === '') StD.pop();   // drop the trailing delimiter
//	    dcD = Math.floor(Math.random() * StD.length);                // a UNIFORM row index
//	    var gAD = StD[dcD].split(',');
//	    for (var k in gAD) if (!isNaN(gAD[k]) && !isNaN(parseInt(gAD[k],10))) VED.push(gAD[k]);
//	  } else {                                                       // no rows yet -> synthetic
//	    VED = [String(ZT(1,5)), '1', String(ZT(20,70)), String(ZT(100,300)), String(ZT(100,300))];
//	  }
//	  return [dcD, VED];
//	};
//	function KAD(gGD){
//	  var jHD = AtD(gGD[<mev>]), Z5D = jHD[1], l5D = 0;
//	  for (i...) { var b = parseInt(Z5D[i], 10); if (b) l5D = l5D + b; }     // SUM, skipping falsy
//	  return [ btoa(hex(sha256(l5D))), jHD[0], Z5D ].join('|');              // "digest|N|a,b,c,d,e"
//	}
//
// with `ZT(lo,hi) = Math.round(Math.random()*(hi-lo)+lo)`, i.e. inclusive.
//
// So the digest hashes the DECIMAL SUM of the tail's own numbers — a short string like "1108", which is
// why it matched no field, no grid view and no concatenation: nothing in the payload looks like its
// preimage. Recovered by wrapping the delivery's sha256 (located by its K table, not by its rotating
// name) and matching a grid's own ajr against the inputs captured in the SAME run: sha256("1108") was
// the emitted digest, and 64+1+52+585+406 == 1108.
//
// Verified twice over, and this is the part that matters:
//   - on akrun runs, head == base64(hex(sha256(sum(tail)))) on every run;
//   - on 15 distinct GENUINE captures (login_canonical, canon_post0..5, res_good0..2, session_full),
//     including the session that CLEARED: 15/15, no failures.
//
// This replaces a random 32-byte digest. The old note here reasoned that because the value changes on
// every call with no new ajax, the server "has nothing to recompute it from" — but the variation is just
// the uniform row pick, and the server recomputes the digest from parts 2 and 3, which we send it.
//
// GOFAST_AJR=numeric restores the legacy pair form for a delivery still using it.
func ajrHead(rng *rand.Rand, postIdx int, tail []int, encoding ...*AjrEncoding) string {
	if len(encoding) > 0 && encoding[0] != nil {
		return encoding[0].head(tail)
	}
	if config.Get("GOFAST_AJR") == "numeric" {
		// K is the ajax-request count of the login flow, and it is CONSTANT at 3 on deliveries using this
		// form. V sits in a bounded band — idle ~4-8M, active ~2.5-11B — and does not compound.
		k := int64(3)
		var v int64
		if postIdx <= 1 {
			v = int64(4_000_000 + rng.Intn(4_000_000))
		} else {
			v = int64(2_500_000_000 + rng.Intn(8_500_000_000))
		}
		v -= v % (2 * k) // keep V/2 and V/K exact, as they are in every observed post
		return fmt.Sprintf("1,%d,2,%d,%d,%d", v, v/2, k, v/k)
	}
	sum := 0
	for _, v := range tail {
		if v != 0 { // `if (bJD)` — a zero column contributes nothing, exactly as in the script
			sum += v
		}
	}
	h := sha256.Sum256([]byte(strconv.Itoa(sum)))
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(h[:])))
}

// ztRange is the script's own `ZT(lo,hi) = Math.round(Math.random()*(hi-lo)+lo)`, inclusive of both ends.
func ztRange(rng *rand.Rand, lo, hi int) int { return lo + rng.Intn(hi-lo+1) }

// synthAjr renders the `ajr` field in the real three-part shape `<pairs>|<n>|<tail>`.
//
// gofast previously emitted three bare numbers ("67497|65111|309"), which is not the field's structure
// at all. Decoded from the cleared session (sensor/debug.json):
//
//	post0  "1,3972500,2,1986250,4,993125|-1|4,1,35,227,125"
//	post1  "1,7265511384,2,3632755692,3,2421837128|57|57,1,1076,971,122"
//	post2  "1,485471603368752,2,242735801684376,3,161823867789584|82|82,4,1603,858,361,2981"
//
// Part 1 is index/value pairs over ONE magnitude V: `1,V,2,V/2,K,V/K` — exact integer division in all
// three samples (3972500/2=1986250, /4=993125; and likewise for the other two posts). K is 4 on post 0
// and 3 afterwards. Part 2 is -1 on post 0 then a small count N, which part 3 then repeats as its first
// element. V grows superlinearly across the session, closely tracking V_next ≈ V^1.5 (3.97e6 -> 7.27e9
// -> 4.85e14; the predicted values are 7.9e9 and 6.2e14).
//
// HONEST SCOPE: the SHAPE and the internal V/2, V/K and N-repeat relations are read directly off three
// samples and are solid; what V actually measures is unknown, so its magnitude is modelled, not derived.
func synthAjr(rng *rand.Rand, postIdx int, rows []mouseRow, encoding ...*AjrEncoding) string {
	// Decomposed from the vendor session that CLEARED:
	//
	//	post V              K  N    tail
	//	0    9036288        3  -1   4,1,37,212,288
	//	1    1927584        3  -1   2,1,23,144,291
	//	2    1518894650     5  14   14,1,3241,325,103
	//	3    2701479816     3  21   21,1,3369,344,111
	//	4    29038155776    4  49   49,1,12581,512,92
	//
	// Relations, all of which gofast previously got wrong:
	//   - V/2 and V/K are EXACT integer divisions (this part we had right).
	//   - N is -1 on BOTH idle posts, not just the first. We emitted -1 only on post 0.
	//   - tail[0] == N whenever N >= 0. We emitted an unrelated number there.
	//   - N tracks mc from just below it (14/21, 21/24, 49/54). We drew 50-90 at random.
	//   - V is NOT monotonic: post 0's V exceeds post 1's, and real growth starts at post 2.
	//   - K varies (3,3,5,3,4) and V must stay exactly divisible by it.
	//
	// HONEST SCOPE: those relations come from one cleared session. The magnitudes of V and of the tail's
	// last three columns are modelled to sit in the observed ranges, not derived — what they measure is
	// still unknown.
	// Build the TAIL first: the head is a commitment to it (see ajrHead), so it cannot be drawn
	// independently. Emitting a random digest beside a real tail is exactly the inconsistency the edge
	// checks for — the one thing cont.26 proved it verifies.

	// Idle whenever there is no mouse row to point at — both opening posts, and an active post that
	// arrives before the session's first movement (a caller posting within ~1.5 s of page load). This is
	// the script's own `else` branch, reproduced with its literal ZT bounds rather than modelled: N is
	// -1 and the row is [ZT(1,5), 1, ZT(20,70), ZT(100,300), ZT(100,300)].
	//
	// Every genuine idle capture lands inside those bounds — 4,1,39,276,219 (login_canonical),
	// 3,1,50,132,224 (canon_post0), 1,1,28,131,147 and 1,1,23,233,300 (res_good0/1), 2,1,43,236,152 and
	// 3,1,46,279,277 (session_full): 6 of 6. The previous ranges here were narrower than the script's on
	// three of the four columns, so they could not produce some of the rows the vendor really sends.
	if len(rows) == 0 {
		tail := []int{
			ztRange(rng, 1, 5), 1, ztRange(rng, 20, 70),
			ztRange(rng, 100, 300), ztRange(rng, 100, 300),
		}
		return ajrHead(rng, postIdx, tail, encoding...) + fmt.Sprintf("|-1|%d,%d,%d,%d,%d",
			tail[0], tail[1], tail[2], tail[3], tail[4])
	}
	// active: `N|<row N of this request's mev>`, verbatim.
	//
	// The tail is not a set of magnitudes. On every comparable vendor post it is byte-identical to the
	// mev row whose index it names — fixture 14,1,3241,325,103 and 21,1,3369,344,111; live 15,…/20,…
	// (S12 cont.9). The "col3 tracks ssts / col4 ~325-515" readings that used to drive this were simply
	// a mouse row's t, x and y. Drawing them independently produced a tail pointing at an index whose
	// row said something else.
	//
	// WHICH row is no longer modelled: `AtD` picks `Math.floor(Math.random() * rows.length)`, uniform
	// over every row in the mev string. The old "one of the last few" heuristic was fitted to two
	// samples that happened to land late, and it cannot produce the low indices the vendor also sends
	// (N=1 of canon_post2, N=0 of canon_post5). `formatMev` writes a trailing ';' and the script pops
	// that empty final element, so the index space is exactly the rows we emit.
	// The middle field is the row's POSITION in mev; it equals r.idx for move rows below the cap, and the
	// two differ only once a click row (click_end) sits past the move cap.
	pos := rng.Intn(len(rows))
	r := rows[pos]
	tail := []int{r.idx, r.typeCode(), r.t, r.x, r.y}
	return ajrHead(rng, postIdx, tail, encoding...) + fmt.Sprintf("|%d|%s", pos, r.String())
}

// dvcAlphabet is the VM's device-token alphabet (decompiled from the login VM's _Xv function).
const dvcAlphabet = "a3cd9efghiYjklm7opqrs1uvwQxyBz2"

// dvcDjb2 is the login VM's djb2-xor hash: h=5381; h=(h*33)^c; returned as uint32 (JS h>>>0).
func dvcDjb2(s string) uint32 {
	var h uint32 = 5381
	for i := 0; i < len(s); i++ {
		h = (h * 33) ^ uint32(s[i])
	}
	return h
}

// synthDvcPrefix reproduces the `dvc` prefix, byte-exact with the login VM's `_Xv` (verified 6/6 against
// live captures; see myflow/gofast/jsrun/dvcverify.js and RE_STATE cont.22). It is an INTEGRITY HASH over
// this post's own fields, so as long as gofast posts these same values the server recomputes and matches:
//
//	ZE = tovl, fb = delt, w5 = ajr, L6 = ajt[1] (=postIdx here), startTs = mst.sts, plus the userAgent.
//
// The Math.random and Proxy-counter in the VM are anti-analysis decoys that cancel; the loops are linear.
// Returns (prefix, n) where n is the 2nd dvc token — n is a caller-internal per-post count NOT derivable
// from posted data (so the server cannot recompute it), emitted here as a stable value in the observed 3-6.
func synthDvcPrefix(tovl, postIdx, delt int, ajr string, stsMs int64, ua string) (string, int) {
	cw := strings.NewReplacer("\\", "", "\"", "").Replace(ua) // _fR: strip backslash and quote
	if len(cw) > 32 {
		cw = cw[len(cw)-32:]
	}
	ZE, L6, fb, w5 := tovl, postIdx, delt, ajr
	UK := strconv.Itoa(ZE) + strconv.FormatInt(stsMs, 10) + cw + strconv.Itoa(L6)
	Gv := dvcDjb2(UK)
	Wv := strconv.FormatUint(uint64(Gv), 2)
	var pI []byte
	for F2 := 0; F2 < len(dvcAlphabet); F2++ {
		if Wv[F2%len(Wv)] == '1' {
			pI = append(pI, dvcAlphabet[F2])
		} else if F2%3 == 0 {
			pI = append(pI, dvcAlphabet[F2])
		}
	}
	np := len(pI)
	var sb strings.Builder
	// JS part: pI indexed by digits of L6 + (startTs+fb)
	D6 := strconv.Itoa(L6) + strconv.FormatInt(stsMs+int64(fb), 10)
	for i := 0; i < len(D6); i++ {
		sb.WriteByte(pI[int(D6[i]-'0')%np])
	}
	// cj part: 6 chars via arithmetic over bits of (Gv + djb2(fb+ajr+L6)), no truncation
	fE := strconv.Itoa(fb) + w5 + strconv.Itoa(L6)
	G2 := uint64(Gv) + uint64(dvcDjb2(fE))
	CY := strconv.FormatUint(G2, 2)
	for len(CY) < 6 {
		CY += "0"
	}
	for kK := 0; kK < 6; kK++ {
		OD := int(CY[kK] - '0')
		DY := int(pI[kK%np])
		S5 := (DY << 5) | (DY >> uint(OD))
		T6 := (DY << uint(3*OD)) - DY
		Tb := (7 * OD) ^ (DY + 2)
		kR := (S5*T6 - Tb) % np
		if kR < 0 {
			kR = -kR
		}
		sb.WriteByte(pI[kR])
	}
	return sb.String(), 3 + int(Gv&3)
}

// sessionConstants holds every value that must be identical on every post of a session.
//
// They are ALL drawn up front, in one place, unconditionally. That is the point of the type: drawing a
// session constant inside an `if postIdx …` branch consumes the session RNG on some posts and not
// others, which shifts every later draw and silently makes the remaining constants differ between
// posts. That bug appeared three separate times while this file was being brought in line with the
// vendor fixture (dmvl/devl, then the tcd field hash, then vev), each time surfacing as an unrelated
// field — s148/s150/s151/s153 and wsl — mysteriously varying. One up-front draw makes it impossible.
type sessionConstants struct {
	Tid       string
	Dmvl      int
	Devl      int
	S148      int
	S150      int
	S151      int
	S153      int
	WslUsed   int
	WslTotal  int
	FieldHash string
	VevMs     int
	// KeyStartMs is when the visitor starts filling the form, and KeyChars how much they type across the
	// session (an address plus a password). Both are session-scoped so every post windows ONE timeline.
	KeyStartMs int
	KeyChars   int
	// MetaB / MetaF are the two session-constant meta fields (observed 6/211 and 5/164).
	MetaB int
	MetaF int
}

func drawSessionConstants(sessRng *rand.Rand) sessionConstants {
	dmvl := 45 + sessRng.Intn(30)
	wslTotal := 12000000 + sessRng.Intn(23000000)
	return sessionConstants{
		Tid: newTID(sessRng),
		// dmvl and devl are the DeviceMotion / DeviceOrientation collection durations, and they are
		// drawn TOGETHER because the script collects both over the same window: the genuine session
		// carries 49 and 48 on every post, and the August fixture 51/51 — always within a point or two.
		// Drawing them independently produced pairs like 45 and 63, which claims the two listeners ran
		// for visibly different times on a device that fires them from the same sensor.
		Dmvl: dmvl,
		Devl: dmvl + sessRng.Intn(3) - 1,
		S148: 3000 + sessRng.Intn(2000),
		S150: 300 + sessRng.Intn(5700),
		S151: 400 + sessRng.Intn(5600),
		S153: 500 + sessRng.Intn(499),
		// Heap figures, recalibrated to what real sessions carry. Observed pairs (used, total):
		// 22373896/13162918 on a genuine wred session and 43425484/33545940 on the Windows capture —
		// so total runs ~13-34M and used sits ABOVE it by roughly 9-10M in both. The old bands (used
		// 40-140M, total 30-75M) could not produce either sample, and drew the two independently so the
		// gap between them was arbitrary.
		WslUsed:   wslTotal + 8000000 + sessRng.Intn(4000000),
		WslTotal:  wslTotal,
		FieldHash: sessionFieldHash(sessRng),
		VevMs:     1800 + sessRng.Intn(900),
		// Typing begins once the page is usable — the references' first keystroke lands 0.6-1.3 s in —
		// and an address plus a password is roughly 20-32 characters.
		KeyStartMs: 600 + sessRng.Intn(700),
		KeyChars:   20 + sessRng.Intn(13),
		MetaB:      4 + sessRng.Intn(4),
		MetaF:      150 + sessRng.Intn(90),
	}
}

// ffsLayoutWidth reads the page-layout width the grid already uses (field 4 of the first ffs entry —
// 864 on this login page). Taking it from the grid keeps kev/if consistent with ffs instead of
// hardcoding a number that would drift if the canonical is ever recaptured.
func ffsLayoutWidth(g string) int {
	v, ok := fieldValue(g, "ffs")
	if !ok || v == "" {
		return 864
	}
	f := strings.Split(strings.SplitN(v, ";", 2)[0], ",")
	if len(f) > 4 {
		if n := atoiOr(f[4], 0); n > 0 {
			return n
		}
	}
	return 864
}

// sessionFieldHash returns the 8-hex field identifier tcd keys are built from. It is session-scoped:
// the vendor repeats one hash ("e5d08cbc") across a session's tcd entries.
func sessionFieldHash(sessRng *rand.Rand) string {
	const hex = "0123456789abcdef"
	b := make([]byte, 8)
	for i := range b {
		b[i] = hex[sessRng.Intn(16)]
	}
	return string(b)
}

// fieldValue reads a top-level string field's current value out of the grid text.
func fieldValue(g, name string) (string, bool) {
	key := `"` + name + `":"`
	i := strings.Index(g, key)
	if i < 0 {
		return "", false
	}
	start := i + len(key)
	end := strings.IndexByte(g[start:], '"')
	if end < 0 {
		return "", false
	}
	return g[start : start+end], true
}

// firstPostOmits are the top-level keys the vendor's FIRST post does not carry.
//
// The session's opening sensor (the f3=2048 one) is a reduced 39-key grid, not the full 55: the whole
// device/perf block is absent because none of it has been collected yet. Measured from the vendor
// fixture (sensor/vendor/), where post 0 has 39 keys and every later post has exactly the 55 our
// canonical carries. gofast emitted all 55 on every post, so its opening sensor claimed measurements
// the script could not yet have taken.
var firstPostOmits = []string{
	"dsi", "wsl", "hls", "s017", "s148", "s151", "s153",
	"s003", "s002", "s150", "s157", "s158", "s127", "s162", "s163", "s173",
	// The fields the current script added (scriptgen.go). The canonical now carries them, and the
	// vendor's reduced opening post does NOT: its post0 is 39 keys, ours was 48 until these were listed.
	"s166", "s170", "s171", "s172", "s177", "s180", "s181", "s183", "s184",
}

// omitTopLevelKeys removes the named top-level keys from a canonical grid, preserving the exact bytes
// of everything it keeps (the grid is a byte-exact capture and the transpose runs over its text).
func omitTopLevelKeys(canon string, keys []string) string {
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	for name := range drop {
		marker := `"` + name + `":`
		i := strings.Index(canon, marker)
		if i < 0 {
			continue
		}
		// walk the value, quote- and escape-aware, tracking brace/bracket depth
		j := i + len(marker)
		depth := 0
		inStr, esc := false, false
		for ; j < len(canon); j++ {
			c := canon[j]
			if inStr {
				switch {
				case esc:
					esc = false
				case c == '\\':
					esc = true
				case c == '"':
					inStr = false
				}
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				if depth == 0 {
					goto done // closing brace of the enclosing object
				}
				depth--
			case ',':
				if depth == 0 {
					goto done
				}
			}
		}
	done:
		// drop the trailing comma if there is one, else the leading one (last entry in the object)
		start, end := i, j
		if end < len(canon) && canon[end] == ',' {
			end++
		} else if start > 0 && canon[start-1] == ',' {
			start--
		}
		canon = canon[:start] + canon[end:]
	}
	return canon
}

// truncateMev caps a mev stream at n entries, preserving each entry verbatim (the trailing ';' shape
// included). Real sensors cap the sampled mouse stream at ~100 entries — the cleared session carried
// 100 and 103 — while synthMevCursory's length varies with the trajectory it picks and can exceed that.
// Returns the truncated stream and its new entry count.
func truncateMev(mev string, n int) (string, int) {
	if n <= 0 {
		return "", 0
	}
	parts := strings.Split(strings.TrimSuffix(mev, ";"), ";")
	kept := make([]string, 0, n)
	for _, p := range parts {
		if len(strings.Split(p, ",")) != 5 {
			continue
		}
		kept = append(kept, p)
		if len(kept) == n {
			break
		}
	}
	if len(kept) == 0 {
		return "", 0
	}
	return strings.Join(kept, ";") + ";", len(kept)
}

// truncateMevAt drops every mev entry whose timestamp is later than tMax, returning the trimmed stream
// and its new entry count.
//
// It exists because ssts is the session's REAL elapsed time and cannot be stretched to accommodate a
// synthetic mouse stream that overshoots it — a stream ending after the session did is impossible, and
// the events are ours to choose while the clock is not. Entry shape is `idx,type,t,x,y` (5 fields);
// anything else is passed through untouched rather than silently dropped.
func truncateMevAt(mev string, tMax int) (string, int) {
	parts := strings.Split(strings.TrimSuffix(mev, ";"), ";")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		f := strings.Split(p, ",")
		if len(f) != 5 {
			continue
		}
		if atoiOr(f[2], 0) > tMax {
			break // timestamps ascend, so the first overshoot ends the usable prefix
		}
		kept = append(kept, p)
	}
	if len(kept) == 0 {
		return "", 0
	}
	return strings.Join(kept, ";") + ";", len(kept)
}

// lastMevT returns the timestamp field of the final entry in a mev stream (0 when empty).
func lastMevT(mev string) int {
	parts := strings.Split(strings.TrimSuffix(mev, ";"), ";")
	for i := len(parts) - 1; i >= 0; i-- {
		if f := strings.Split(parts[i], ","); len(f) == 5 {
			return atoiOr(f[2], 0)
		}
	}
	return 0
}

// synthFfs synthesizes the form-field interaction stream `ffs` (which equals `inf` — confirmed identical in a live
// capture). Format (live RE cont.6): ";"-joined 7-tuples `idx,2,0,flag,E,F,0` where idx = form-field index (0/1),
// type is 2, and E,F are per-interaction values in ~500-2200 (frequently equal, in which case flag=1; otherwise
// E>F with flag 0). The login_canonical baked a single real capture's ffs verbatim (identical across every post =
// replay tell); this varies it per session while preserving the observed shape/distribution. akamai accepts a range
// of ffs (hyper clears with a different distribution), so format-correct + per-session-varying is the goal.
func synthFfs(rng *rand.Rand) string {
	n := 5 + rng.Intn(5) // 5-9 entries (live had 9, hyper 5)
	var b strings.Builder
	for i := 0; i < n; i++ {
		idx := 0 // full audit: hyper uses idx=0 for ALL ffs entries; VM is mostly 0 with occasional 1
		if rng.Intn(3) == 0 {
			idx = 1
		}
		e := 500 + rng.Intn(1700) // 500-2199
		f, flag := e, 1
		if rng.Intn(2) == 0 { // ~half the entries: E>F, flag 0
			f = 300 + rng.Intn(e-299)
			flag = 0
		}
		fmt.Fprintf(&b, "%d,2,0,%d,%d,%d,0;", idx, flag, e, f)
	}
	return b.String()
}

// synthVevCal returns the `vev` field as 3 increasing "type,time" entries, matching hyper's shape
// ("3,1067;2,1388;3,1731;" — 3 entries, ~300-350ms apart). Our pool replay emitted only 1.
func synthVevCal(rng *rand.Rand) string {
	a := 1000 + rng.Intn(300)
	bb := a + 280 + rng.Intn(120)
	c := bb + 280 + rng.Intn(120)
	return fmt.Sprintf("3,%d;2,%d;3,%d;", a, bb, c)
}

// randDvcPrefix returns a 20-char token shaped like hyper's per-post `dvc` prefix (mostly lowercase + digits,
// occasional uppercase — e.g. "adkmf9f7kkdgYmiByvwB"). It only needs to differ each post, not be recomputable.
func randDvcPrefix(rng *rand.Rand) string {
	// The vendor's dvc prefix is a 20-char decoder token, NOT free-form random. Across the cleared
	// session its characters come only from a restricted set — no 0/4/5/6/8, no e/n/o/q/t/u/x/z — because
	// it is emitted by the script's string decoder over a fixed alphabet. The old full-[a-z0-9] draw
	// produced characters the real token never contains, a cheap tell. Charset taken from the union of
	// the fixture's eight prefixes; length and the digit/Q/B mix match their shape.
	const charset = "123679acdfghijklmprsvwy" // observed lowercase + digits
	const upper = "BQY"                       // the only uppercase the vendor used
	b := make([]byte, 20)
	for i := range b {
		if rng.Intn(11) == 0 {
			b[i] = upper[rng.Intn(len(upper))]
		} else {
			b[i] = charset[rng.Intn(len(charset))]
		}
	}
	// STRUCTURE: the real dvc prefix is not free-form — it carries a mirrored core (a designed
	// redundancy / checksum). Confirmed alphabet-independent on the CLEARED 20-char fixture across all 8
	// posts: char[1]==char[5] AND char[2]==char[4] (positions 1-5 palindromic). A LIVE 21-char delivery
	// showed char[3]==char[5] instead (mirror shifts with length). We can't reproduce the exact per-build
	// hash offline (dvc is a validated hash of the telemetry; see RE_STATE cont.14/15 + jsrun/_dvc_corpus),
	// but emitting the palindrome removes the crudest structural tell. Match the 20-char cleared invariant.
	b[5] = b[1]
	b[4] = b[2]
	return string(b)
}

// synthVev synthesizes the `vev` timing-triples field ("3,<a>;2,<b>;3,<c>;", a<b<c), per hyper's working shape.
func synthVev(rng *rand.Rand) string {
	a := 800 + rng.Intn(400)
	return fmt.Sprintf("3,%d;2,%d;3,%d;", a, a+300+rng.Intn(250), a+600+rng.Intn(350))
}

// newTID returns a random v4-shaped UUID for the per-POST `tid` field.
func newTID(rng *rand.Rand) string {
	var b [16]byte
	for i := range b {
		b[i] = byte(rng.Intn(256))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// devlRe matches the login grid's `"devl":"<token>"` value for per-session replacement.
var devlRe = regexp.MustCompile(`"devl":"[^"]*"`)

// deriveDevl best-guesses the per-delivery devl token from the akamai scriptUrl. hyper's devl "MHNfInI"
// is the first SHORT path segment (len 6–11, [A-Za-z0-9_-]) of its scriptUrl — the longer >=12-char
// segment is used elsewhere (scriptToken). This is a single-sample heuristic: if it turns out wrong for a
// delivery, pin the true value via SensorInput.Devl / GOFAST_DEVL (learned from a same-session capture).
func deriveDevl(scriptURL string) string {
	if scriptURL == "" {
		return ""
	}
	segs := strings.Split(scriptURL, "/")
	for _, s := range segs {
		if n := len(s); n >= 6 && n <= 11 && segOK.MatchString(s) {
			return s
		}
	}
	return ""
}

// halfEpoch renders ms/2 the way akamai's `signals` field does: integer if even, "N.5" if odd.
func halfEpoch(ms int64) string {
	if ms%2 == 0 {
		return strconv.FormatInt(ms/2, 10)
	}
	return strconv.FormatInt(ms/2, 10) + ".5"
}

// loginKey extracts the 12-letter transpose-permutation key already present in the s153 object (session-constant).
var s153KeyRe = regexp.MustCompile(`,([a-l]\+){10,14}`)

func loginKey(obj string) string {
	if m := s153KeyRe.FindString(obj); m != "" {
		return strings.TrimPrefix(m, ",")
	}
	return "g+l+e+d+h+i+a+c+k+f+j+b+" // hyper's observed default
}
