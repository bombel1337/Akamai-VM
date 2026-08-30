package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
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

// IsLoginFlow reports whether the request targets the accounts.zalando.com login sensor.
func IsLoginFlow(pageURL, scriptURL string) bool {
	return strings.Contains(pageURL, "accounts.zalando.com") || strings.Contains(scriptURL, "accounts.zalando.com")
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

// akamaiDate renders ms as `new Date(ms).toString()` for Europe/Warsaw summer time (CEST, +0200) — the format
// akamai's sww.s025/s026 carry. Fixed +0200 zone + Polish DST name (no tzdata dependency).
func akamaiDate(ms int64) string {
	t := time.UnixMilli(ms).In(time.FixedZone("CEST", 2*3600))
	return t.Format("Mon Jan 02 2006 15:04:05") + " GMT+0200 (czas środkowoeuropejski letni)"
}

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
func GenerateLoginSensor(cipherSeed, transposeSeed int, sd ScriptData, section0, pageURL, scriptURL, ua, acceptLanguage string, sendMs, anchorMs int64, postIdx int, rng *rand.Rand) string {
	// DEFAULT = fresh SYNTHESIS calibrated to hyper's WORKING sensors. A same-session A/B (sensor/hyper.json vs
	// our.json, RE_STATE) proved hyper GENERATES fresh, self-consistent, per-post-evolving sensors — its mouse is
	// synthesized, not real — while replaying a captured session's stale aggregates (frozen dme/doe/fct, mc≠mev, wrong
	// meta) fails. Pool replay is still available behind GOFAST_POOL=1 for experiments.
	if os.Getenv("GOFAST_POOL") == "1" {
		if prog, okp := pickProgression(anchorMs); okp && len(prog.Posts) > 0 {
			pi := postIdx
			if pi >= len(prog.Posts) {
				pi = len(prog.Posts) - 1
			}
			return genFromBundle(prog.Posts[pi], cipherSeed, transposeSeed, section0, pageURL, scriptURL, ua, sendMs, rng)
		}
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

	// per-session identity
	if section0 != "" {
		g = strings.Replace(g, tmplVer, section0, 1)
	}
	if pageURL != "" {
		g = replaceBetween(g, `"pur":"`, `","pev":`, pageURL)
	}
	if seg := fflToken(scriptURL); seg != "" {
		g = strings.Replace(g, `"ffl":"`+tmplFfl+`"`, `"ffl":"`+seg+`"`, 1)
	}
	g = normalizeUAVersion(g, ua)           // full browser-version normalization (UA + tail + userAgentData brand versions)
	g = applyLoginLocale(g, acceptLanguage) // locale: nal/s031/s032 + languages (s033/s034) match Accept-Language

	// SESSION-CONSTANT identity/clock block. Every value here is fixed for the whole session in the
	// vendor's output, so it is derived once from sessRng / anchorMs and never from the per-post rng.
	// tid: ONE uuid for the whole session. The vendor script repeats the same uuid on every post; the
	// "fresh per post" reading came from RooLink's output, not the script's.
	g = strings.Replace(g, `"tid":"`+tmplTid+`"`, `"tid":"`+sc.Tid+`"`, 1)
	// sts is the SESSION epoch, EXACTLY constant: the vendor script emits the identical value on all 8
	// posts of the fixture. (An earlier reading allowed ±250ms of jitter because RooLink's posts varied
	// by 441ms — that was RooLink's synthesis, not the script.) din.hal == sts/2 exactly, so it follows.
	// The device-clock Date strings (sww.s025/s026) are inside `sww`, which the vendor also holds
	// constant for the session, so they render from the anchor rather than each post's send time.
	stsMs := anchorMs
	g = strings.Replace(g, `"sts":`+tmplSts, `"sts":`+strconv.FormatInt(stsMs, 10), 1)
	g = strings.ReplaceAll(g, tmplDate, akamaiDate(anchorMs))
	g = strings.Replace(g, `"hal":`+tmplHal, `"hal":`+halfEpoch(stsMs), 1)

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
		mev   string
		M     int
		ssts  int
		lastT int
	)
	if postIdx <= 1 {
		// NO interaction on the first TWO posts. The vendor's post 0 fires within a few ms of page load,
		// and its first FULL post is still idle — mc=0, mev empty, tovl=93 — with real activity only from
		// post 2. gofast started reporting mouse movement on post 1, i.e. before the vendor's own script
		// has any to report.
		mev, M = "", 0
		if postIdx == 0 {
			ssts = 5 + rng.Intn(4)
		} else {
			ssts = 1100 + rng.Intn(300) // vendor's first full post: ssts ~1190-1240
		}
	} else {
		// session clock grows ~1.0-1.3s per post after the first (measured 1725 -> 2694)
		ssts = 1500 + (postIdx-1)*(900+rng.Intn(400)) + rng.Intn(400)
		mev, M, lastT = synthMevCursory(rng, ssts)
		if M < 8 { // guard: cursory occasionally picks a degenerate trajectory
			M = 20 + rng.Intn(5)
			mev, lastT = synthMevCal(rng, M, ssts)
		}
		// Cap at the length the VENDOR session that cleared actually carried: 21-24 samples, not the ~100
		// taken from hyper. Emitting 100 also forced mc (floored at the sample count) far above the 21-54
		// the cleared session reported.
		if M > 26 {
			mev, M = truncateMev(mev, 21+rng.Intn(4))
			lastT = lastMevT(mev)
		}
		// ssts is the session clock and must COVER the mouse stream: the cleared session has
		// ssts == lastT (post1) and ssts > lastT (post2), never below it. synthMev can overshoot the
		// target, so raise ssts rather than emit a stream that ends after the session did.
		if lastT > ssts {
			ssts = lastT + rng.Intn(12)
		}
	}

	// mc = TOTAL mouse events, recalibrated to the VENDOR session that CLEARED: 0, 21, 24, 54 — an order
	// of magnitude below what gofast was emitting (103/152/158/184, from RooLink's 100-138). A cleared
	// sensor therefore does NOT need heavy mouse activity, and over-reporting it is its own tell.
	// Still floored at the sample count: a total below its own sample is self-contradictory.
	mc := 0
	if postIdx >= 2 {
		mc = 16 + (postIdx-2)*(6+rng.Intn(18)) + rng.Intn(10)
		if mc < M {
			mc = M + rng.Intn(4)
		}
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
	// Post 0 is a SPECIAL CASE: the vendor's first sensor has tovl=0 (mevl=32, tovl=0), not mevl+77. The
	// +77 relation begins on the first FULL post.
	mevl, tovl, tst := 32, 0, 0
	if postIdx == 1 {
		tovl, tst = mevl+tovlOverMevl, mevl+tovlOverMevl // first full post is idle: 32 / 109
	}
	if postIdx >= 2 {
		grow := 1 << uint(postIdx-2) // 1, 2, 4 — the observed near-doubling once activity starts
		mevl = (60000 + rng.Intn(30000)) * grow
		// tovl - mevl is EXACTLY 77 in the vendor's cleared session, on every post before the submit
		// (32/109, 74202/74279, 86102/86179). It is not a range. A live bisect — substituting one of our
		// fields at a time into the vendor's cleared grid — showed `tovl` ALONE breaks the clear while
		// mc, mevl and tst each pass, and the reason is visible here: our randomised `mevl + 60..260`
		// both misses the constant AND could land tovl BELOW mevl, i.e. a total smaller than the
		// component it contains.
		tovl = mevl + tovlOverMevl
		tst = tovl * (90 + rng.Intn(25)) / 100
	}

	// dme/doe are DeviceMotion/DeviceOrientation collection durations, and they are SESSION-CONSTANT:
	// the vendor emits 0 on the first post then one fixed value (55/54) on every post after. Neither the
	// "~200 constant" nor the later sqrt ramp was right — both came from RooLink, whose 147/504/656 does
	// grow. Small, session-scoped, and zero on the idle first post.
	// Draw UNCONDITIONALLY so the sessRng stream stays in lockstep across posts, then decide whether to
	// use the values. Consuming sessRng only when postIdx > 0 desynchronises the stream and every later
	// session-constant draw (s148/s150/s151/s153, wsl) lands on a different value for post 0 — which is
	// exactly the class violation this rng exists to prevent.
	dmvl, devl := 0, 0
	if postIdx > 0 {
		dmvl, devl = sc.Dmvl, sc.Devl
	}

	delt := ssts // cleared: delt == ssts exactly on the interaction posts
	if postIdx == 0 {
		delt = ssts - 1
	}
	fct := 1 // cleared: fct == 1 on ALL posts (gofast emitted 61-116)

	if mev != "" {
		g = strings.Replace(g, `"mev":""`, `"mev":"`+mev+`"`, 1)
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
	if cur, ok := fieldValue(g, "ffs"); ok {
		ffsVal := ffsSecondFieldToMinusOne(cur)
		g = replaceBetween(g, `"ffs":"`, `"`, ffsVal)
		g = replaceBetween(g, `"inf":"`, `"`, ffsVal)
	}
	// vev: empty until post 2, then one entry held constant for the rest of the session
	// (vendor: "", "3,2187;", "3,2187;", "3,2187;").
	if postIdx >= 2 {
		g = replaceBetween(g, `"vev":"`, `"`, fmt.Sprintf("3,%d;", sc.VevMs))
	} else {
		g = replaceBetween(g, `"vev":"`, `"`, "")
	}

	// TYPING. From the submit post onward the visitor has filled the form, so the sensor carries the
	// keyboard block. gofast previously emitted kc=0, kev/if empty and tcd {} on every post — a login
	// submitted without a single keystroke. Modelled on the vendor's cleared session (synthKeyboard).
	kc, kevl, te := 0, 1, 0
	if emitSynthKeyboard && postIdx >= 2 {
		kb := synthKeyboard(rng, ffsLayoutWidth(g), 3800+rng.Intn(600), sc.FieldHash)
		g = replaceBetween(g, `"kev":"`, `"`, kb.Kev)
		g = replaceBetween(g, `"if":"`, `"`, kb.If)
		g = replaceBetween(g, `"tcd":`, `,"`, kb.Tcd)
		kc, kevl, te = kb.Kc, kb.Kevl, kb.Te
	}
	g = strings.Replace(g, `"kc":0`, `"kc":`+strconv.Itoa(kc), 1)
	g = strings.Replace(g, `"kevl":1`, `"kevl":`+strconv.Itoa(kevl), 1)
	g = strings.Replace(g, `"te":0`, `"te":`+strconv.Itoa(te), 1)
	g = strings.Replace(g, `"pte":0`, `"pte":`+strconv.Itoa(te), 1)
	g = strings.Replace(g, `"dme":"0,192,-1,-1,-1,-1,-1,-1,-1,-1,-1;"`, `"dme":"0,`+strconv.Itoa(dmvl)+`,-1,-1,-1,-1,-1,-1,-1,-1,-1;"`, 1)
	g = strings.Replace(g, `"doe":"0,192,-1,-1,-1;"`, `"doe":"0,`+strconv.Itoa(devl)+`,-1,-1,-1;"`, 1)
	ajrVal := synthAjr(rng, postIdx, mc, ssts) // captured: dvc's phase-2 hash (w5) is this exact ajr string
	g = strings.Replace(g, `"ajr":"2026|384"`, `"ajr":"`+ajrVal+`"`, 1)
	// ajt = "<a>,<postIdx>". Vendor's cleared session: 0,0 | 10,1 | 11,2 | 1,3 | 1,4. Second field is the
	// post index; the first is 0 on the idle first post, ~10-11 on the next two, then 1. The old
	// "rng(15),postIdx" scattered the first field over a range the vendor never uses.
	ajtA := 1
	switch postIdx {
	case 0:
		ajtA = 0
	case 1, 2:
		ajtA = 10 + rng.Intn(2)
	}
	g = strings.Replace(g, `"ajt":"10,2"`, `"ajt":"`+strconv.Itoa(ajtA)+`,`+strconv.Itoa(postIdx)+`"`, 1)
	g = strings.Replace(g, `"mc":0`, `"mc":`+strconv.Itoa(mc), 1)
	// ran = a fresh Math.random() each POST (hyper regenerates it: 0.388…/0.515…/0.919…). The template froze it,
	// which is a replay tell (identical random across a session). Emit a new 12-digit 0.xxx per post.
	g = strings.Replace(g, `"ran":"0.17541156687"`, `"ran":"0.`+strconv.Itoa(100000000000+rng.Intn(899999999999))+`"`, 1)
	g = strings.Replace(g, `"mevl":32`, `"mevl":`+strconv.Itoa(mevl), 1)
	g = strings.Replace(g, `"tovl":384`, `"tovl":`+strconv.Itoa(tovl), 1)
	g = strings.Replace(g, `"tst":384`, `"tst":`+strconv.Itoa(tst), 1)
	g = strings.Replace(g, `"dmvl":192`, `"dmvl":`+strconv.Itoa(dmvl), 1)
	g = strings.Replace(g, `"devl":192`, `"devl":`+strconv.Itoa(devl), 1)
	g = strings.Replace(g, `"ssts":23058`, `"ssts":`+strconv.Itoa(ssts), 1)
	g = strings.Replace(g, `"delt":23057`, `"delt":`+strconv.Itoa(delt), 1)
	g = strings.Replace(g, `"fct":1`, `"fct":`+strconv.Itoa(fct), 1)
	// dd2 / ww8: leave the canonical's captured values alone. They ARE session constants in the vendor's
	// output (dd2=19118 on every post, ww8=3186 after the first) — the canonical's 19074/3179 are the
	// same quantities from our own device. Forcing them to 0 was fitting RooLink, which zeroes them.
	// pc (pointer/click count): cleared session had 0, 0, 3 — no clicks until the submit post.
	pc := 0
	if postIdx >= 2 {
		pc = 2 + rng.Intn(3)
	}
	g = strings.Replace(g, `"pc":0`, `"pc":`+strconv.Itoa(pc), 1)
	// jsrf1/jsrf2 ranges narrowed to the cleared session's (jsrf1 56498-100119, jsrf2 52-96). The old
	// bands (10k-99k, 15-98) reached well below anything observed and produced values like 13967/27.
	g = strings.Replace(g, `"jsrf1":82841`, `"jsrf1":`+strconv.Itoa(50000+rng.Intn(50000)), 1)
	g = strings.Replace(g, `"jsrf2":72`, `"jsrf2":`+strconv.Itoa(45+rng.Intn(55)), 1)
	// per-session perf counters — FROZEN in the template but hyper varies them every post (ranges from hyper.json:
	// s148/s150/s151/s153 are PER-SESSION perf figures, not per-post: the vendor emits one value for each
	// on every post of the session. Drawn from sessRng so they vary between sessions and never within one.
	g = strings.Replace(g, `"s148":"4588"`, `"s148":"`+strconv.Itoa(sc.S148)+`"`, 1)
	g = strings.Replace(g, `"s150":"356"`, `"s150":"`+strconv.Itoa(sc.S150)+`"`, 1)
	g = strings.Replace(g, `"s151":"5210"`, `"s151":"`+strconv.Itoa(sc.S151)+`"`, 1)
	g = strings.Replace(g, `"s153":"729"`, `"s153":"`+strconv.Itoa(sc.S153)+`"`, 1)
	// s127: the vendor emits "10.00" on every post — the canonical's value was right all along. The
	// 3.49/3.34/3.95 that prompted randomising it is RooLink's, not the script's.
	// wsl: heap figures, session-constant.
	g = strings.Replace(g, `"wsl":"4395630592,43425484,33545940,`,
		`"wsl":"4395630592,`+strconv.Itoa(sc.WslUsed)+`,`+strconv.Itoa(sc.WslTotal)+`,`, 1)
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
	if primary == "" || primary == "pl-PL" {
		return g
	}
	arr := loginLangArray(acceptLanguage, primary)
	g = strings.ReplaceAll(g, `"nal":"pl-PL"`, `"nal":"`+primary+`"`)
	g = strings.ReplaceAll(g, `"s031":"pl-PL"`, `"s031":"`+primary+`"`)
	g = strings.ReplaceAll(g, `"s032":"pl-PL"`, `"s032":"`+primary+`"`)
	g = strings.ReplaceAll(g, `"s033":["pl-PL","pl","en-US","en"]`, `"s033":`+arr)
	g = strings.ReplaceAll(g, `"s034":["pl-PL","pl","en-US","en"]`, `"s034":`+arr)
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
func synthAjr(rng *rand.Rand, postIdx, mc, ssts int) string {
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
	const maxV = 1 << 55 // keep any session length inside int64; an earlier V^1.5 model overflowed

	// K is the ajax-request count of the login flow, and it is CONSTANT at 3: the vendor's real ajr uses
	// index 3 as the third pair on every post (1,V,2,V/2,3,V/3), where earlier "3,4,5" came from decoding
	// a different-delivery fixture. Emitting K=4/5 puts a third index the login flow never produces —
	// caught by the cross-post diagnostic (a real ajr from ANY post clears, ours did not).
	k := int64(3)
	// V sits in a BOUNDED band, it does not compound to infinity. The vendor's real V: idle ~4-7M, active
	// ~2.7-10.8B, and CONSTANT ~10.18B on the submit reposts — it plateaus around 1e10, never grows past
	// ~1.1e10. The old per-post multiply pushed later posts to 1e11+, well outside anything observed,
	// which is what the cross-post diagnostic pinned (a real ajr clears; ours, with a runaway V, did not).
	_ = maxV
	var v float64
	if postIdx <= 1 {
		v = float64(4_000_000 + rng.Intn(4_000_000)) // idle: ~4-8M
	} else {
		v = float64(2_500_000_000 + rng.Intn(8_500_000_000)) // active: ~2.5-11B, no compounding
	}
	iv := int64(v)
	iv -= iv % (2 * k) // keep V/2 and V/K exact, as they are in every observed post
	pairs := fmt.Sprintf("1,%d,2,%d,%d,%d", iv, iv/2, k, iv/k)

	if postIdx <= 1 {
		// idle: N is -1, tail = [T0,1,col3,col4,col5]. Direct producer capture (wred solve, THIS delivery)
		// plus the cleared fixture agree on the magnitudes:
		//   [3,1,42,114,202] [2,1,31,103,213]  (fresh)   [4,1,37,212,288] [2,1,23,144,291]  (fixture)
		// => T0 in {2,3,4}; col3 ~23-42 (NOT ~55 — the old reading was from an inflated-clock sandbox);
		//    col4 ~103-212; col5 ~202-291. Ranges span both sources.
		return pairs + fmt.Sprintf("|-1|%d,1,%d,%d,%d",
			2+rng.Intn(3), 22+rng.Intn(22), 100+rng.Intn(120), 200+rng.Intn(95))
	}
	// active: tail = [N,1,COL3,COL4,COL5], with N repeated as tail[0].
	//
	// ★ N tracks mc from just below it. Fixture N/mc: 14/15, 21/24, 49/54; the fresh producer capture on
	// this delivery gave N = 16,17,33 — well above the "single digit" I had assumed, and consistent with
	// the mc-derived reading. So N = mc minus a few, not a fixed 3-9.
	//
	// ★ COL3 ≈ ssts (session ELAPSED TIME). Fixture col3 3241/3369/12581 tracks ssts 3337/3714/12943; the
	// fresh capture's col3 ~70883/75066 matched its own inflated ssts. Keep col3 = ssts minus a few hundred.
	//
	// ★ COL4/COL5 magnitudes: fresh [344,111][340,109][372,107][514,92] AND fixture [325,103][344,111]
	// [512,92] agree — col4 ~325-515, col5 ~92-111. My earlier 215-265 / 60-80 were both too low (from a
	// mis-decoded fixture) and are corrected here.
	n := mc - (1 + rng.Intn(4))
	if n < 0 {
		n = rng.Intn(4)
	}
	col3 := ssts - (80 + rng.Intn(320))
	if col3 < 1 {
		col3 = ssts
	}
	return pairs + fmt.Sprintf("|%d|%d,1,%d,%d,%d",
		n, n, col3, 320+rng.Intn(200), 90+rng.Intn(22))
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
	// MetaB / MetaF are the two session-constant meta fields (observed 6/211 and 5/164).
	MetaB int
	MetaF int
}

func drawSessionConstants(sessRng *rand.Rand) sessionConstants {
	return sessionConstants{
		Tid:       newTID(sessRng),
		Dmvl:      45 + sessRng.Intn(30),
		Devl:      45 + sessRng.Intn(32),
		S148:      3000 + sessRng.Intn(2000),
		S150:      300 + sessRng.Intn(5700),
		S151:      400 + sessRng.Intn(5600),
		S153:      500 + sessRng.Intn(499),
		WslUsed:   40000000 + sessRng.Intn(100000000),
		WslTotal:  30000000 + sessRng.Intn(45000000),
		FieldHash: sessionFieldHash(sessRng),
		VevMs:     1800 + sessRng.Intn(900),
		MetaB:     4 + sessRng.Intn(4),
		MetaF:     150 + sessRng.Intn(90),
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

// keyboardBlock is the typing evidence a login sensor carries once the visitor has filled the form.
type keyboardBlock struct {
	Kev  string // key-event stream
	If   string // input-field summary
	Tcd  string // per-field counters
	Kc   int    // total key EVENTS (3 per character)
	Kevl int    // keyboard time accumulator
	Te   int    // text-event count
}

// synthKeyboard models the vendor's typing block, decoded from the session that cleared:
//
//	kc   = 63                                     (21 characters x 3 events each)
//	kev  = "0,1,4049,-2,0,0,864;1,3,4050,…"       idx,type,t,-2,0,0,<layoutW> with type cycling 1,3,2
//	if   = "864,username,21,3,18,0,11997,1;"      layoutW, field name, chars typed, …, time, 1
//	tcd  = {"<h>_k":[21,0,0],"<h>_i":[21,0,0],"<h>_c":[1,0,0]}
//	te   = pte = 43
//
// gofast emitted NONE of this: every sensor claimed the login form was submitted with no keystrokes,
// which is not a thing a human session can look like. 864 is a page-layout width, not a device value —
// it appears identically in our own captured canonical's ffs — so it carries over unchanged.
//
// HONEST SCOPE: one cleared session. The stream's SHAPE and the kc = 3 x chars and tcd = [chars,chars,1]
// relations are read straight off it; the exact meaning of the fixed 3/18/0/1 columns in `if` is not
// established, so they are reproduced as observed rather than derived.
func synthKeyboard(rng *rand.Rand, layoutW, startT int, fieldHash string) keyboardBlock {
	chars := 18 + rng.Intn(8) // cleared session typed 21
	var b strings.Builder
	t := startT
	for i := 0; i < chars; i++ {
		// keydown, keypress, keyup — the 1,3,2 cycle the vendor emits per character. The index column is
		// filled in by the renumbering pass below, so a placeholder is fine here.
		for _, typ := range []int{1, 3, 2} {
			fmt.Fprintf(&b, "0,%d,%d,-2,0,0,%d;", typ, t, layoutW)
			t += rng.Intn(3)
		}
		t += 90 + rng.Intn(180) // inter-keystroke gap
	}
	// renumber sequentially: the index column counts EVENTS, not characters
	entries := strings.Split(strings.TrimSuffix(b.String(), ";"), ";")
	for i, e := range entries {
		f := strings.Split(e, ",")
		if len(f) > 0 {
			f[0] = strconv.Itoa(i)
			entries[i] = strings.Join(f, ",")
		}
	}
	kev := strings.Join(entries, ";") + ";"

	return keyboardBlock{
		Kev:  kev,
		If:   fmt.Sprintf("%d,username,%d,3,18,0,%d,1;", layoutW, chars, t+2000+rng.Intn(4000)),
		Tcd:  fmt.Sprintf(`{"%s_k":[%d,0,0],"%s_i":[%d,0,0],"%s_c":[1,0,0]}`, fieldHash, chars, fieldHash, chars, fieldHash),
		Kc:   chars * 3,
		Kevl: chars * (24000 + rng.Intn(6000)), // cleared: 572463 for 21 chars ~= 27k each
		Te:   chars*2 + rng.Intn(4),            // cleared: te = pte = 43 for 21 chars
	}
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

// ffsSecondFieldToMinusOne rewrites field[1] of every `;`-separated ffs entry to -1.
//
// The vendor emits `0,-1,0,1,864,864,0;…` where our captured canonical has `0,2,0,1,864,864,0;…` — same
// entries, same coordinates, only that field differs. Everything else about the stream is already right
// because the canonical came from this same login page.
func ffsSecondFieldToMinusOne(ffs string) string {
	entries := strings.Split(strings.TrimSuffix(ffs, ";"), ";")
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		f := strings.Split(e, ",")
		if len(f) < 2 {
			continue
		}
		f[1] = "-1"
		out = append(out, strings.Join(f, ","))
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ";") + ";"
}

// firstPostOmits are the top-level keys the vendor's FIRST post does not carry.
//
// The session's opening sensor (the f3=2048 one) is a reduced 39-key grid, not the full 55: the whole
// device/perf block is absent because none of it has been collected yet. Measured from the vendor
// fixture (sensor/vendor/), where post 0 has 39 keys and every later post has exactly the 55 our
// canonical carries. gofast emitted all 55 on every post, so its opening sensor claimed measurements
// the script could not yet have taken.
// emitSynthKeyboard controls whether the submit post carries a synthesized keyboard block.
//
// Measured OFF against the reference: in a live session where the browser really did type an address into
// the form, the vendor's script still posted `kev:""`, `if:""`, `tcd:{}`, `te:0`, `pte:0`, `kc:0` on every
// post — and that session cleared on post 2. We were emitting 1189 bytes of keystrokes, the largest single
// discrepancy on the post where the clear happens. Matching the thing that clears beats reasoning about
// what a "realistic" login ought to contain.
//
// Flip to true to restore synthKeyboard if a flow is found whose real script does populate the block.
const emitSynthKeyboard = false

var firstPostOmits = []string{
	"dsi", "wsl", "hls", "s017", "s148", "s151", "s153",
	"s003", "s002", "s150", "s157", "s158", "s127", "s162", "s163", "s173",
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

// tovlOverMevl is how far `mst.tovl` sits above `mst.mevl`, on EVERY full post.
//
// The constant matters less than the invariant. A cleared vendor session holds this gap fixed for the whole
// session — the delivery measured on 2026-08-24 shows tovl-mevl = 64 on posts 1, 2 AND 3 (96/32,
// 1415862/1415798, 1619406/1619342) — and an earlier cleared capture holds 77 the same way. The gap itself
// varies by session; that it does not MOVE within a session is what both captures agree on.
//
// This replaced a branch that made tovl diverge from post 3 on:
//
//	if postIdx >= 3 { tovl = mevl * (210 + rng.Intn(40)) / 100 }
//
// which was fitted to a single capture whose post 3 happened to be the form submit (mevl 458086 ->
// tovl 1030625). Keyed on postIdx alone it fired on every session, randomised, and pushed tovl to ~2.3x
// mevl while the live vendor sat at 1.00004x. `vendor bisect --carrier ours --dvc-sync --repeat 3` had
// `counters` FIX THE CLEAR 3/3 (4/4 with an earlier pass), and tovl is the field in that group whose value
// contradicts the generator's own documented model (gridfield.go:150: delt == ssts, tst ~ 0.9*tovl).
//
// NOT settled: whether a real submit post does make tovl pull away. The older capture says it can. If a
// future session shows the gap moving mid-session, this becomes a function of the submit rather than a
// constant — key it on the submit, never on postIdx.
const tovlOverMevl = 77
