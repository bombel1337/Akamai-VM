package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"gofast/akamai/config"
)

// poolinject.go replays REAL captured login behavior. Synthetic mouse trajectories can't pass akamai's server-side
// behavioral scoring (RE_STATE Session 7 cont.10), so instead we decode real cleared login sensors into their
// pre-transpose canonical grids (wiredecode.go), store them as a pool of per-session progressions, and at generate
// time replay a real grid — swapping only the per-session identity (ver/pur/ffl/UA) and refreshing timestamps —
// then transpose+cipher with the live session's seeds. The mouse stream + mst + meta stay REAL and consistent.

// PostBundle is one real captured POST: its pre-transpose canonical grid plus the two out-of-grid values (the meta
// CSV = 7th sensor token, and prefix field[3] = the 0/32768 state flag).
type PostBundle struct {
	Canon  string `json:"canon"`
	Meta   string `json:"meta"`
	Field3 int    `json:"field3"`
}

// Progression is one real captured login session (its ordered POSTs). Cleared marks that the session reached
// _abck ~0~ (only cleared progressions are used for injection).
type Progression struct {
	Posts   []PostBundle `json:"posts"`
	Cleared bool         `json:"cleared"`
}

//go:embed behavior_pool.json
var behaviorPoolRaw []byte

var behaviorPool = func() []Progression {
	var p []Progression
	_ = json.Unmarshal(behaviorPoolRaw, &p)
	return p
}()

// PoolSize reports how many cleared progressions are available for injection.
func PoolSize() int {
	n := 0
	for _, p := range behaviorPool {
		if p.Cleared && len(p.Posts) > 0 {
			n++
		}
	}
	return n
}

// pickProgression returns a cleared progression chosen deterministically by a SESSION-STABLE key (so all POSTs of
// one login session replay the SAME real session — their field3/meta/mev form one consistent progression). ok=false
// if the pool is empty.
func pickProgression(sessionKey int64) (Progression, bool) {
	var avail, withCH []Progression
	for _, p := range behaviorPool {
		if p.Cleared && len(p.Posts) > 0 {
			avail = append(avail, p)
			// prefer captures that carry userAgentData brands (s047), so the caller's Sec-CH-UA header always has a
			// matching sensor. A minority of captures lack s047 (client hints absent) — replaying those alongside a
			// brands-bearing Sec-CH-UA header would be a header<->sensor mismatch. Fall back to all if none qualify.
			if strings.Contains(p.Posts[0].Canon, `"s047":`) {
				withCH = append(withCH, p)
			}
		}
	}
	if len(withCH) > 0 {
		avail = withCH
	}
	if len(avail) == 0 {
		return Progression{}, false
	}
	k := sessionKey % int64(len(avail))
	if k < 0 {
		k += int64(len(avail))
	}
	return avail[k], true
}

var (
	reVer  = regexp.MustCompile(`"ver":"[^"]*"`)
	rePur  = regexp.MustCompile(`"pur":"[^"]*"`)
	reFfl  = regexp.MustCompile(`"ffl":"[^"]*"`)
	reSts  = regexp.MustCompile(`"sts":-?\d+(?:\.\d+)?`)
	reHal  = regexp.MustCompile(`"hal":-?\d+(?:\.\d+)?`) // hal can be `<n>.5` (half of an odd epoch) — consume the decimal
	reTid  = regexp.MustCompile(`"tid":"[0-9a-fA-F-]{36}"`)
	reUA   = regexp.MustCompile(`"ua":"([^"]*)"`)
	reDate = regexp.MustCompile(`(?:Sun|Mon|Tue|Wed|Thu|Fri|Sat) [A-Z][a-z]{2} \d{2} \d{4} \d{2}:\d{2}:\d{2} GMT[^"]*`)
)

// CanonicalLoginUA is the user agent baked into the login canonical — what GenerateLoginSensor emits when
// the caller supplies none. Exported so the vendor harnesses can report the browser our sensor claims to
// be and compare it with the one that actually made the request.
func CanonicalLoginUA() string {
	if v, ok := GetGridField(loginCanonRaw, "ua"); ok {
		return strings.Trim(v, `"`)
	}
	return ""
}

// normalizeUAVersion rewrites EVERY browser-version token in a canonical grid `g` to the Chrome build of `ua`:
// the full UA (din.ua, s041/s042), the UA tail (s043/s044), and userAgentData brand versions (s047 "150" /
// s048 "150.0.7871.46"). akamai cross-checks UA <-> UA-CH(brands) <-> TLS, so all must agree on one build. Used by
// both the pool-replay (genFromBundle) and the synthesis (GenerateLoginSensor) paths. No-op if ua is empty or the
// grid's own UA already matches. reUA finds the grid's current din.ua value.
//
// NOTE it only rewrites the VERSION. Handed a UA from a different PLATFORM it rewrites the whole UA string
// but leaves navigator.platform, the OS fields and the WebGL renderer alone — so a macOS UA lands on a grid
// still claiming Win32 and a Direct3D11 Radeon. Platform changes need a matching capture, not this function.
func normalizeUAVersion(g, ua string) string {
	if ua == "" {
		return g
	}
	m := reUA.FindStringSubmatch(g)
	if m == nil {
		return g
	}
	cur := m[1]
	if cur != ua {
		g = strings.ReplaceAll(g, cur, ua)                                                                 // din.ua, s041, s042
		g = strings.ReplaceAll(g, strings.TrimPrefix(cur, "Mozilla/"), strings.TrimPrefix(ua, "Mozilla/")) // s043, s044 tail
	}
	if curMaj, tgtMaj := chromeMajor(cur), chromeMajor(ua); curMaj != "" && tgtMaj != "" && curMaj != tgtMaj {
		brandRe := regexp.MustCompile(`"version":"` + curMaj + `((?:\.\d+)*)"`)
		g = brandRe.ReplaceAllString(g, `"version":"`+tgtMaj+`$1"`)

		// sww.s061/s062 are navigator.userAgentData's uaFullVersion — a BARE version string, not a
		// `"version":"…"` brand entry, so the rewrite above misses them. Left stale they contradict the
		// UA outright: a cleared sensor on Chrome 151 carries s061 "151.0.7922.138" while gofast emitted
		// "150.0.7871.46" alongside a Chrome/151 UA (observed 2026-08-19, sensor/gofast_run.json).
		//
		// Swapping only the major would leave "151.0.7871.46" — a build that never shipped for 151. Use a
		// real build for the target major when we know one, else fall back to the major-only swap.
		full := tgtMaj + ".0." + chromeBuildFor(tgtMaj)
		if chromeBuildFor(tgtMaj) == "" {
			fullVerRe := regexp.MustCompile(`("s06[12]":")` + curMaj + `((?:\.\d+)*")`)
			g = fullVerRe.ReplaceAllString(g, `${1}`+tgtMaj+`$2`)
		} else {
			fullVerRe := regexp.MustCompile(`("s06[12]":")` + curMaj + `(?:\.\d+)*"`)
			g = fullVerRe.ReplaceAllString(g, `${1}`+full+`"`)
		}

		// REBUILD the brand lists rather than patching versions inside them.
		//
		// The version rewrite above cannot fix the GREASE brand: its version is a fixed token ("8", "24",
		// "99"), not the Chrome major, so the regex never matches it — and its NAME and its POSITION in
		// the list are not versions at all. All three change per Chrome release, so a grid captured on one
		// build keeps announcing that build's GREASE brand no matter what UA it is normalised to.
		//
		// That is not cosmetic. The same data goes out as Sec-CH-UA on the request, so the sensor claimed
		// `Not;A=Brand v8` (Chrome 150's) while the client sent `Not?A_Brand v24` (Chrome 152's) — two
		// different browsers in one request, which is what akamai's UA ↔ UA-CH cross-check is for.
		if brands, ok := brandsJSON(tgtMaj, false); ok {
			g = setGridArray(g, "s047", brands)
			g = setGridArray(g, "s048", brands)
		}
		if brandsFull, ok := brandsJSON(tgtMaj, true); ok {
			g = setGridArray(g, "s065", brandsFull)
			g = setGridArray(g, "s066", brandsFull)
		}
	}

	// sww.s059/s060 are platformVersion; the captured canonical left s059 empty while s060 was set. Real
	// sensors carry the same value in both (cleared session: both "10.0.0", both "19.0.0"). An empty
	// s059 next to a populated s060 is a capture artifact, so mirror s060 into it.
	if m := regexp.MustCompile(`"s059":"",("s060":")([^"]*)"`).FindStringSubmatch(g); m != nil && m[2] != "" {
		g = strings.Replace(g, `"s059":"","s060":"`+m[2]+`"`, `"s059":"`+m[2]+`","s060":"`+m[2]+`"`, 1)
	}
	return g
}

// chromeMajorRe extracts the Chrome major version from a UA string ("...Chrome/150.0.0.0..." -> "150").
var chromeMajorRe = regexp.MustCompile(`Chrome/(\d+)`)

// chromeMajor returns the Chrome major version of a UA, or "" if absent.
// chromeUACH holds the per-major userAgentData facts the UA string does NOT carry: the real build behind
// "<major>.0.0.0", and the GREASE brand — its name, its version, and its POSITION in the brand list.
//
// All three vary per Chrome release and none is derivable. Getting them wrong is not cosmetic: the same
// data is sent as Sec-CH-UA on the request, so a mismatch means the sensor and the headers describe two
// different browsers — a state no real Chrome can be in, and one akamai cross-checks (RE_STATE cont.35,
// which cost two days of silent ~-1~ while every other value in the grid was already right).
//
// Measured, not guessed:
//
//	150 — the login canonical's own capture: Not;A=Brand v8, GREASE first.
//	151 — the cleared vendor fixture (sensor/vendor/): Not=A?Brand v99, GREASE first, then Chrome,
//	      then Chromium; s061 "151.0.7922.138".
//	152 — the Sec-CH-UA the client actually sends (failed.har): Chromium, Not?A_Brand v24, Google
//	      Chrome. Build 7977.75, seen on two independent Chrome 152 sessions (a browser capture carried
//	      152.0.7977.78, so the 7977 line is right).
//	153 — the ghostwire harvest that produced the current login canonical: a real Chrome on the repo
//	      owner's own Windows machine, navigator.webdriver false, _abck observed at ~0~. Read straight
//	      off that session's userAgentData (sww.s047/s065, s061 "153.0.8010.36") — GREASE is
//	      "Not_A Brand" v8 and sits SECOND, between Google Chrome and Chromium. A GTM beacon in the same
//	      capture independently reported uafvl "Google Chrome;153.0.8010.36|Not_A Brand;8.0.0.0|
//	      Chromium;153.0.8010.36", which agrees on all three.
//	154 — read from the Chrome 154.0.8037.58 installed on the repo owner's machine
//	      (navigator.userAgentData + getHighEntropyValues): GREASE is "Not A(Brand" v99 and sits THIRD,
//	      after Chromium and Google Chrome.
//
// The four measured majors also pin the RULE chrome derives these from, which is why a fifth could be
// added from one reading (TestChromeUACHFollowsChromesOwnRule): the seed is the major, the GREASE name is
// "Not" + chars[seed%11] + "A" + chars[(seed+1)%11] + "Brand" over " (:-./);=?_", the version is
// {8,99,24}[seed%3], and the order is one of six permutations picked by seed%6. It holds for 150-153 and
// predicts 154 exactly as the browser reports it — so the reading is chrome's real brand list, not an
// artifact of how it was read. The rule is NOT used to generate entries: a major still has to be measured
// and listed, because the build number is not derivable from anything.
//
// GOFAST_CHROME_BUILD overrides the build half for a major that is listed. A major that is NOT listed
// cannot be served safely — see KnownChromeUACH, which lets the request path refuse instead of shipping
// a browser that never existed.
var chromeUACH = map[string]struct {
	Build  string
	Brands []brandEntry
}{
	"150": {"7871.46", []brandEntry{{"Not;A=Brand", "8"}, {"Chromium", ""}, {"Google Chrome", ""}}},
	"151": {"7922.138", []brandEntry{{"Not=A?Brand", "99"}, {"Google Chrome", ""}, {"Chromium", ""}}},
	"152": {"7977.75", []brandEntry{{"Chromium", ""}, {"Not?A_Brand", "24"}, {"Google Chrome", ""}}},
	"153": {"8010.36", []brandEntry{{"Google Chrome", ""}, {"Not_A Brand", "8"}, {"Chromium", ""}}},
	"154": {"8037.58", []brandEntry{{"Chromium", ""}, {"Google Chrome", ""}, {"Not A(Brand", "99"}}},
	// 155 — the Chrome 155.0.8059.85 installed on the repo owner's machine; brands as the rule predicts.
	"155": {"8059.85", []brandEntry{{"Google Chrome", ""}, {"Chromium", ""}, {"Not(A:Brand", "24"}}},
	// 156 — bypass.fast's SBSD bodies of 10-28/30 (userAgentData decoded, uaFullVersion 156.0.8078.48); the brands
	// are the rule's for 156. Adding a major: read one real body or browser, add the line, change ChromeMajor.
	"156": {"8078.48", []brandEntry{{"Not:A-Brand", "8"}, {"Chromium", ""}, {"Google Chrome", ""}}},
	// 157 — real Chrome 157.0.8103.51 in browser12listopadflow.har (11-12): sec-ch-ua and
	// sec-ch-ua-full-version-list headers; GREASE "Not-A.Brand" v99 first, as the rule predicts.
	"157": {"8103.51", []brandEntry{{"Not-A.Brand", "99"}, {"Google Chrome", ""}, {"Chromium", ""}}},
	// 158 — real Chrome 158.0.8127.37 in rc_login1.har (11-21): sec-ch-ua decoded as
	// `"Chromium";v="158", "Not.A/Brand";v="24", "Google Chrome";v="158"`. GREASE "Not.A/Brand" v24 in
	// the MIDDLE, Chromium first — exactly what chromeBrandsFor(158) predicts (seed%11=4 -> ".", %3=2 ->
	// "24", order %6=2 -> {1,0,2}). Verified against the live body, not just the rule.
	"158": {"8127.37", []brandEntry{{"Chromium", ""}, {"Not.A/Brand", "24"}, {"Google Chrome", ""}}},
}

// ChromeMajor is the Chrome release our own clients present (gofast flow; the default UA of the tools). bypass.fast
// answers SBSD on new builds only for a current Chrome: on 10-29 its 154 UA got `sbsd_missing_signals` where 156
// got bodies. Moving to a new release = add its line above and change this. 157 since 11-13: the 11-12 A-B-B-A
// measured UA 157 over the fork's Chrome_157 TLS at 14/20 lookups vs 156 over the same TLS at 1/20.
// 158 since 11-21: the live app + real-Chrome capture (rc_login1.har) report din.ua = Chrome/158.0.8127.37,
// so our identity must follow. CAVEAT: the tls-client fork has NO Chrome_158 profile (only 150/152/157), so the
// handshake still rides Chrome_157 (flow.go, wredpin.go, tlsfp.go). That is safe ONLY if Chrome's ClientHello is
// unchanged 157->158 (it usually is between majors) — verify live with `gofast tlsfp` against a real 158 before
// trusting it. A/B the identity flip with `flow --chrome 157` (157 stays in chromeUACH above).
const ChromeMajor = "158"

// ChromeUA is the Windows Chrome user agent of a major ("" = ChromeMajor).
func ChromeUA(major string) string {
	if major == "" {
		major = ChromeMajor
	}
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + major + ".0.0.0 Safari/537.36"
}

// SecChUaFor is the Sec-CH-UA header Chrome sends with ua: its brands, in Chrome's order and GREASE.
func SecChUaFor(ua string) (string, bool) {
	m := chromeMajorRe.FindStringSubmatch(ua)
	if m == nil {
		return "", false
	}
	e, ok := uachFor(m[1])
	if !ok {
		return "", false
	}
	parts := make([]string, len(e.Brands))
	for i, b := range e.Brands {
		v := b.Version
		if v == "" {
			v = m[1]
		}
		parts[i] = fmt.Sprintf("%q;v=%q", b.Brand, v)
	}
	return strings.Join(parts, ", "), true
}

// KnownChromeUACH reports whether the UA's Chrome major has a UA-CH profile — listed above, or learned now
// (chromelearn.go: brands from chrome's rule, build from Google's stable release history). Callers that can
// refuse should refuse when it is false: without one, the grid keeps the template's GREASE brand and a build
// that never shipped.
func KnownChromeUACH(ua string) bool { return LearnChromeUA(ua) }

// BrandsJSON is a major's navigator.userAgentData brand list as Chrome serialises it: full=false the brands form
// (`[{"brand":"Not:A-Brand","version":"8"},…]`), full=true the fullVersionList form. ok is false for a major with
// no UA-CH profile. The SBSD bodies carry both lists (sbsd.SetChrome).
func BrandsJSON(major string, full bool) (string, bool) { return brandsJSON(major, full) }

// ChromeFullVersion is a major's uaFullVersion ("156.0.8078.48"), or "" for a major with no profile.
func ChromeFullVersion(major string) string {
	if b := chromeBuildFor(major); b != "" {
		return major + ".0." + b
	}
	return ""
}

// chromeBuildsSeen are the patch builds of a major real clients were seen on. One build on every session is a
// fingerprint of its own: on 10-31 (runs\vt-ab1031) ours said 156.0.8078.48 on all 10 sessions, sensor and SBSD,
// while bypass.fast's bodies spread over .48/.49/.73/.74/.76/.79 (every one decoded from its userAgentData).
// A major missing here has only its chromeUACH build.
var chromeBuildsSeen = map[string][]string{
	"156": {"8078.48", "8078.49", "8078.73", "8078.74", "8078.76", "8078.79"},
	// 158 — only 8127.37 seen so far (rc_login1.har, 11-21). Add more patch builds as real bodies show them.
	"158": {"8127.37"},
}

// PickChromeFullVersion draws a uaFullVersion of the major from the builds seen on it ("" for a major with no
// profile). GOFAST_CHROME_BUILD pins it, as it pins ChromeFullVersion.
func PickChromeFullVersion(major string, rng *rand.Rand) string {
	builds := chromeBuildsSeen[major]
	if config.Get("GOFAST_CHROME_BUILD") != "" || len(builds) == 0 || rng == nil {
		return ChromeFullVersion(major)
	}
	if _, ok := uachFor(major); !ok {
		return ""
	}
	return major + ".0." + builds[rng.Intn(len(builds))]
}

// BrandsJSONFull is the fullVersionList of a major at one uaFullVersion ("156.0.8078.73").
func BrandsJSONFull(full string) (string, bool) {
	major, build, ok := strings.Cut(full, ".0.")
	if !ok {
		return "", false
	}
	return brandsJSONBuild(major, build, true)
}

// NOTE: the sensor does NOT rotate its Chrome patch build per session. A version was tried on 2026-10-31
// (withSessionChromeBuild) to answer value-table lead 3 (ours pinned .48 vs bypass's .49–.79 spread); it was
// reverted the same day — the grids it produced were byte-identical to the pinned ones in the control, and the
// afternoon's _abck regression was device/IP reputation from pool reuse, not the patch level. PickChromeFullVersion
// stays for SBSD (sbsd/donor.go), where bodies are made fresh, not replayed from a cleared real session.

// ChromeMajorOf is the Chrome major of a UA ("" if it names none).
func ChromeMajorOf(ua string) string { return chromeMajor(ua) }

func chromeBuildFor(major string) string {
	if v := config.Get("GOFAST_CHROME_BUILD"); v != "" {
		return v
	}
	e, _ := uachFor(major)
	return e.Build
}

// brandsJSON renders a major's brand list. full=false gives the brands[] form ("152"), full=true the
// fullVersionList form ("152.0.7977.75"), with the GREASE brand padded to "<ver>.0.0.0" as Chrome does.
func brandsJSON(major string, full bool) (string, bool) {
	return brandsJSONBuild(major, chromeBuildFor(major), full)
}

// brandsJSONBuild is brandsJSON at a given patch build of the major.
func brandsJSONBuild(major, build string, full bool) (string, bool) {
	e, ok := uachFor(major)
	if !ok {
		return "", false
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, br := range e.Brands {
		if i > 0 {
			b.WriteByte(',')
		}
		ver := br.Version
		switch {
		case ver == "" && full:
			ver = major + ".0." + build
		case ver == "":
			ver = major
		case full:
			ver += ".0.0.0"
		}
		fmt.Fprintf(&b, `{"brand":%q,"version":%q}`, br.Brand, ver)
	}
	b.WriteByte(']')
	return b.String(), true
}

// setGridArray replaces the JSON array stored at `key` — used for the sww brand lists, which are nested
// and so out of reach of SetGridField.
func setGridArray(g, key, val string) string {
	open, closing, ok := findJSONArray(g, key)
	if !ok {
		return g
	}
	return g[:open] + val + g[closing+1:]
}

func chromeMajor(ua string) string {
	if m := chromeMajorRe.FindStringSubmatch(ua); m != nil {
		return m[1]
	}
	return ""
}

// litReplace replaces every match of re in s with the literal repl ($ is NOT expanded).
func litReplace(re *regexp.Regexp, s, repl string) string {
	return re.ReplaceAllStringFunc(s, func(string) string { return repl })
}

// genFromBundle replays one real captured POST as a fresh sensor for the live session: swap per-session identity,
// refresh timestamps to sendMs, then transpose (live transpose seed) + cipher (live cipher seed). meta and the
// prefix field[3] are the real captured values.
func genFromBundle(b PostBundle, cipherSeed, transposeSeed int, section0, pageURL, scriptURL, ua string, sendMs int64, rng *rand.Rand) string {
	g := b.Canon

	// per-session identity swaps (regex, since the real grid's values are session-specific, not template constants)
	if section0 != "" {
		g = litReplace(reVer, g, `"ver":"`+section0+`"`)
	}
	if pageURL != "" {
		g = litReplace(rePur, g, `"pur":"`+pageURL+`"`)
	}
	if seg := fflToken(scriptURL); seg != "" {
		g = litReplace(reFfl, g, `"ffl":"`+seg+`"`)
	}
	// FULL browser-version normalization. The captured grid bakes ONE Chrome version (e.g. 150) into many fields:
	// din.ua + s041/s042 (full UA), s043/s044 (UA tail, no "Mozilla/"), and s047/s048 (userAgentData brand versions
	// "150" / "150.0.7871.46"). akamai cross-checks UA <-> UA-CH(brands) <-> TLS, so EVERY version token must equal
	// the single Chrome build the caller (and its fixed TLS) presents. The old code swapped only the full-UA string,
	// leaving the tail + brand versions at the capture version -> a mixed-version sensor (150/148/146) -> hard ~-1~.
	g = normalizeUAVersion(g, ua)

	// timestamp refresh so the replayed grid isn't stale
	g = litReplace(reSts, g, `"sts":`+strconv.FormatInt(sendMs, 10))
	g = litReplace(reHal, g, `"hal":`+halfEpoch(sendMs))
	g = litReplace(reTid, g, `"tid":"`+newTID(rng)+`"`)
	g = litReplace(reDate, g, akamaiDate(sendMs))

	transposed := transpose(g, ":", transposeSeed)
	return "3;0;1;" + strconv.Itoa(b.Field3) + ";" + strconv.Itoa(cipherSeed) + ";" +
		encodeV3(section0, b.Meta, cipherSeed, transposed)
}
