package sensor

import (
	_ "embed"
	"encoding/json"
	"math/rand"
	"os"
	"regexp"
	"strconv"
	"strings"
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
// chromeBuilds maps a Chrome major to a real shipped build ("<build>.<patch>") for the uaFullVersion
// fields (sww.s061/s062). The UA itself carries only "<major>.0.0.0", so the build cannot be derived
// from it — but emitting a build that never shipped for that major is an avoidable contradiction.
//
// 151 is from the cleared session (it carried 7922.138 and 7922.77 across posts); 150 is the build the
// login canonical was captured on. Unknown majors fall back to a major-only rewrite. Override with
// GOFAST_CHROME_BUILD when pinning a specific browser build.
var chromeBuilds = map[string]string{
	"150": "7871.46",
	"151": "7922.138",
}

func chromeBuildFor(major string) string {
	if v := os.Getenv("GOFAST_CHROME_BUILD"); v != "" {
		return v
	}
	return chromeBuilds[major]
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
