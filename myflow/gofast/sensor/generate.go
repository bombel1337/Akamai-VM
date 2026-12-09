package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SensorInput is the public contract (matches script/input.json and babelflow's
// SensorInput). Only Bmsz is required (its first numeric token is the cipher seed);
// the rest fall back to template values.
type SensorInput struct {
	ScriptUrl      string `json:"ScriptUrl"`
	PageUrl        string `json:"PageUrl"`
	UserAgent      string `json:"UserAgent"`
	Abck           string `json:"Abck"`
	Bmsz           string `json:"Bmsz"`
	Version        string `json:"Version"`
	AcceptLanguage string `json:"AcceptLanguage"`

	// AnchorMs is the session-start ms-epoch = the time the caller did the page GET (when
	// bm_sz/_abck were issued). It becomes the sensor's session anchor (the `ssts` epoch) and
	// MUST be STABLE across every /sensor call for the same session — pass the SAME value on
	// each POST in that session (see sensor.setAnchor / RE_STATE cont.16-17). On the first POST
	// it seeds the session Context; afterwards the anchor is carried in Context. If 0 (and no
	// Context), the server substitutes time.Now().
	AnchorMs int64 `json:"AnchorMs,omitempty"`

	// Context is the opaque session-continuation token (hyper-style). OMIT it on the FIRST
	// /sensor call (the server returns one); echo the returned context back on every subsequent
	// call so the sensors form a coherent progressing sequence. See sensor.GenerateSession.
	Context string `json:"Context,omitempty"`

	// Section0 is the session's section0 token. RE FINDING (RE_STATE cont.23): section0 is NOT a
	// device-fingerprint hash that can be computed from these inputs — it is a STATIC string baked into
	// the akamai script delivery (XOR-decoded from the script's string table; a per-delivery version/
	// integrity token the server checks). It is constant across a session's POSTs. So the caller (which
	// already loads the script in its live session) supplies it once: extract it from one real sensor's
	// section0 field, or by decoding the delivered script. If empty, the template's (stale) section0 is
	// used, which only validates while the script version matches that capture. Carried in Context so it
	// stays stable across a session's POSTs.
	Section0 string `json:"Section0,omitempty"`

	// Profile selects a device profile from profiles.json (e.g. "nvidia-rtx3060-win-en") to vary the
	// device-fingerprint fields (GPU, screen, timezone, locale, platform) per request. Empty/unknown or
	// the baseline name = the captured device. See sensor/profiles.json for names + risk notes. The
	// UserAgent you send should match the chosen profile's platform/GPU family.
	Profile string `json:"Profile,omitempty"`

	// Experiment is the session's A/B arm: a comma-separated list of toggles from experiment.go. Read on the
	// FIRST call only (later calls keep the arm carried in Context); empty falls back to $GOFAST_EXP.
	Experiment string `json:"Experiment,omitempty"`

	// SendTimeMs is the ms-epoch at which the caller will POST this sensor. Used by the LOGIN flow to bake
	// coherent per-POST timing (elapsed = SendTimeMs - anchor). If 0, now() is used. POST at ~this time so
	// the baked elapsed timers match reality.
	SendTimeMs int64 `json:"SendTimeMs,omitempty"`

	// TransposeSeed is the LOGIN-flow per-delivery Fisher-Yates shuffle seed — a constant baked into the akamai
	// script string table (RE_STATE Session 7), the SAME for every session of a delivery. Extract once per
	// delivery with sensor.ExtractSeed(script, num1); carried in Context. If 0, the login path falls back to
	// GOFAST_TSEED, else the cipher seed (a guess). MUST be correct or akamai can't inverse-transpose the grid.
	TransposeSeed int `json:"TransposeSeed,omitempty"`

	// ScriptData is the LOGIN-flow per-delivery constant set decoded out of the akamai script: the `din`
	// device-block ORDER and the `dvc` permutation token (plus `key`/`ver`, which duplicate TransposeSeed
	// and Section0). See scriptdata.go. These are NOT session- or device-bound — they are baked per script
	// delivery — so a sensor built with another delivery's ordering is structurally wrong even when every
	// field VALUE is right. Obtain it with sensor.ParseScript (RooLink /parse) or from cache; it is carried
	// in Context so it stays stable across a session's POSTs. If unset, the canonical's baked (stale)
	// ordering is emitted and a warning is logged.
	ScriptData ScriptData `json:"ScriptData,omitempty"`

	// FieldSensor requests the REGISTRATION keyboard field-sensor mode instead of a mouse sensor: the value
	// is the field's DOM name (username | register-password | first_name | last_name). It replays a real
	// decoded field-sensor donor (regfield.go) into this session — populated kev, EMPTY mev, the `if` summary,
	// f3 flagged from the field (username 32768, the rest 16384). Post ONE of these before each protected
	// registration step, as a real browser does. Empty = an ordinary sensor. accounts.zalando.com only.
	//
	// This is distinct from Trigger ("submit"/"field-open"), which only flips the f3 flag on an ordinary
	// MOUSE sensor for the login/lookup flow — do not confuse the two.
	FieldSensor string `json:"FieldSensor,omitempty"`
	// FieldIf, if set, overrides the donor's `if` line so the sensor reports THIS registration's typed field
	// (format "<width>,<name>,<len>,0,<len>,0,<timeMs>,<domIndex>"; see sensor.FieldIf). Empty keeps the
	// donor's own real `if`, which is already a valid value.
	FieldIf string `json:"FieldIf,omitempty"`

	// Devl is the LOGIN-flow per-delivery "devl" token (RE_STATE cont.24/Session6). It is a short segment
	// of the akamai scriptUrl (hyper's devl "MHNfInI" == a segment of hyper's scriptUrl) — i.e. it is
	// DELIVERY-BOUND, not device-bound, so the login grid must carry THIS session's devl, not the template's
	// (which is baked from a different delivery and gets ~-1~ rejected). If empty, we derive a best-guess
	// segment from ScriptUrl (deriveDevl); set it explicitly (or GOFAST_DEVL) once the correct value is known
	// from a same-session capture. Carried in Context so it stays stable across a session's POSTs.
	Devl string `json:"Devl,omitempty"`
}

// template mirrors template.json. The device profile is fixed; input-derived and
// dynamic fields are substituted at generate time.
type template struct {
	PrefixFixed string `json:"prefixFixed"`
	Section0    string `json:"section0"`
	Meta        string `json:"meta"`
	SeedExample int    `json:"seedExample"`
	OrigInputs  struct {
		UserAgent   string `json:"UserAgent"`
		PageUrlHost string `json:"PageUrlHost"`
		ScriptToken string `json:"ScriptToken"`
		Locale      string `json:"Locale"`
		Bmsz        string `json:"Bmsz"`
	} `json:"origInputs"`
	Plain string `json:"plain"`
}

//go:embed template.json
var templateJSON []byte

var tmpl = func() template {
	var t template
	if err := json.Unmarshal(templateJSON, &t); err != nil {
		panic("sensor: bad embedded template.json: " + err.Error())
	}
	return t
}()

// prefix field layout: <ver>;<a>;<b>;<c>;<seed>;[,…]; — field[4] is the cipher seed.
var prefixRe = regexp.MustCompile(`\d+(;\d+)?;(\d+);(\d+);[\d,]+;`)

const seedField = 4

var (
	scRe     = regexp.MustCompile(`sc:(\d{13})`)
	localeRe = regexp.MustCompile(`^\s*([A-Za-z]{2}(?:-[A-Za-z]{2,})?)`)
	digitsRe = regexp.MustCompile(`^\d+$`)
	segOK    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

// bmszSeed extracts the cipher seed: the first numeric '~'-token, e.g.
// "<hex>~3158840~4605490" -> 3158840. (Not a regex over the whole string — the
// leading hex contains digit runs.)
func bmszSeed(bmsz string) (int, error) {
	parts := strings.Split(bmsz, "~")
	for _, p := range parts[1:] {
		if digitsRe.MatchString(p) {
			return strconv.Atoi(p)
		}
	}
	if len(parts) > 0 && digitsRe.MatchString(parts[0]) {
		return strconv.Atoi(parts[0])
	}
	return 0, fmt.Errorf("cannot extract bm_sz seed token from: %s", bmsz)
}

// scriptToken picks the script-path token from ScriptUrl, matching the template
// token's shape (>=12 chars, [A-Za-z0-9_-]); falls back to the template token.
func scriptToken(scriptURL, tmplToken string) string {
	u, err := url.Parse(scriptURL)
	if err != nil {
		return tmplToken
	}
	for _, s := range strings.Split(u.Path, "/") {
		if len(s) >= 12 && segOK.MatchString(s) {
			return s
		}
	}
	return tmplToken
}

// pageHost strips the scheme (the template stores host+path without scheme).
func pageHost(pageURL string) string {
	return regexp.MustCompile(`^https?://`).ReplaceAllString(pageURL, "")
}

// primaryLocale extracts the primary locale: "en-US,en;q=0.9" -> "en-US".
func primaryLocale(acceptLanguage string) string {
	m := localeRe.FindStringSubmatch(acceptLanguage)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

// Generate builds a v3 sensor_data body from input, using nowMs as the refreshed
// `sc` ms-epoch timestamp. Mirrors generate.js generate().
func Generate(input SensorInput, nowMs int64) (string, error) {
	plain := tmpl.Plain
	o := tmpl.OrigInputs

	// 1) input-derived substitutions (verbatim string replace)
	if input.UserAgent != "" {
		plain = strings.ReplaceAll(plain, o.UserAgent, input.UserAgent)
		// navigator.platform is derived from the UA (not a profile field): keep the grid's platform
		// (template = "Win32") consistent with the UserAgent the caller sent.
		if plat := platformFromUA(input.UserAgent); plat != templatePlatform {
			plain = strings.ReplaceAll(plain, templatePlatform, plat)
		}
	}
	if input.PageUrl != "" {
		plain = strings.ReplaceAll(plain, o.PageUrlHost, pageHost(input.PageUrl))
	}
	if input.ScriptUrl != "" {
		plain = strings.ReplaceAll(plain, o.ScriptToken, scriptToken(input.ScriptUrl, o.ScriptToken))
	}
	if input.AcceptLanguage != "" && o.Locale != "" {
		if loc := primaryLocale(input.AcceptLanguage); loc != "" {
			plain = strings.ReplaceAll(plain, o.Locale, loc)
		}
	}

	// 1b) device profile: vary GPU/screen/timezone/locale/platform per request (profiles.json). Applied
	// after the input-derived swaps so an explicit profile locale wins over the captured one.
	plain, _ = applyProfile(plain, input.Profile)

	// 2) set the stable session anchor. LIVE FINDING (RE_STATE cont.16/17): the single ms-epoch
	// in the grid (`ssts`) is the session anchor and must be the session-start time, identical on
	// every POST in the session — NOT "now" per POST (clobbering it per-POST is rejected). nowMs
	// here is that stable anchor (the caller's GET/session-start time). Other counters stay at
	// template values for the first sensor (they're ~0 / small at session start).
	plain, _ = setAnchor(plain, nowMs)

	// 3) seed from Bmsz, assemble + encrypt. section0 is the caller-supplied per-session token if given
	// (it can't be computed from inputs — RE_STATE cont.23), else the template's stale value.
	seed, err := bmszSeed(input.Bmsz)
	if err != nil {
		return "", err
	}
	sec0 := tmpl.Section0
	if input.Section0 != "" {
		sec0 = input.Section0
	}
	body := encodeV3(sec0, tmpl.Meta, seed, plain)
	return tmpl.PrefixFixed + strconv.Itoa(seed) + ";" + body, nil
}

// epochRe matches a maximal digit run; Regen filters for 13-digit ms-epochs by value.
var digitRunRe = regexp.MustCompile(`\d+`)

func refreshEpochs(plain string, nowMs int64) (string, int) { // refreshEpochs replaces every 13-digit ms-epoch-looking number (1[78]xxxxxxxxxxx,
	// i.e. 2023–2027) with nowMs. We target by VALUE, not by the `sc:` label, because the
	// transposed plaintext de-correlates labels from values (the `sc:` label sits next to
	// junk while the real timestamp is in another slot). delta keeps relative offsets if
	// you later want multiple timestamps staggered; for now all move to nowMs.
	now := strconv.FormatInt(nowMs, 10)
	n := 0
	out := digitRunRe.ReplaceAllStringFunc(plain, func(run string) string {
		if len(run) == 13 && (run[0] == '1') && (run[1] == '7' || run[1] == '8') {
			n++
			return now
		}
		return run
	})
	return out, n
}

var anchorEpochRe = regexp.MustCompile(`1[78]\d{11}`)

// ShiftAnchor implements the coherent-replay transform (TIMING.md): keep section0/seed
// and all relative timers/behavioral offsets, and shift ONLY the session-anchor epoch by
// deltaMs. Replaying a captured body at time T with deltaMs = T − originalSend keeps
// (T − anchorNew) == originalElapsed, so the elapsed field and offsets stay coherent —
// one field changed instead of the whole timing group. Returns body, old/new anchor, and
// how many anchor occurrences were shifted (expect 1). Risk to verify live: if section0
// binds the anchor, shifting it invalidates section0 (then fall back to timer-shifting).
func ShiftAnchor(sensorData string, deltaMs int64) (string, int64, int64, int, error) {
	r := DecodeV3(sensorData)
	if !r.OK {
		return "", 0, 0, 0, fmt.Errorf("decode capture: %s", r.Reason)
	}
	anchorStr := anchorEpochRe.FindString(r.Plain)
	if anchorStr == "" {
		return "", 0, 0, 0, fmt.Errorf("no anchor epoch (1[78]xxxxxxxxxxx) found in plaintext")
	}
	anchor, _ := strconv.ParseInt(anchorStr, 10, 64)
	newAnchor := anchor + deltaMs
	newStr := strconv.FormatInt(newAnchor, 10)
	plain := strings.ReplaceAll(r.Plain, anchorStr, newStr)
	n := strings.Count(r.Plain, anchorStr)
	return r.Prefix + encodeV3(r.Section0, r.Meta, r.Seed, plain), anchor, newAnchor, n, nil
}

// setAnchor sets the session-anchor ms-epoch — the single 1[78]\d{11} value in the
// plaintext (field `ssts` in the current script) — to anchorMs.
//
// LIVE FINDING (RE_STATE cont.16/17, validated against the login flow): this epoch is the
// SESSION ANCHOR (script-init / page-load time), and Akamai checks it for CONSISTENCY across
// a session's sensor POSTs. It MUST be (a) the session's start time and (b) the SAME value on
// every POST in that session. Setting it to "now" per-POST makes the anchor march forward and
// the server rejects every POST (_abck stays ~-1~ — proven over 50 re-encoded sensors). So the
// caller must compute one stable anchor per session (= the page GET time) and reuse it.
func setAnchor(plain string, anchorMs int64) (string, int) {
	a := strconv.FormatInt(anchorMs, 10)
	n := 0
	out := anchorEpochRe.ReplaceAllStringFunc(plain, func(string) string { n++; return a })
	return out, n
}

// Regen is capture-assisted generation: decode a real captured sensor_data, keep its
// section0/meta/seed (section0 is server-checked and session-stable, so it must be a real
// one), set its session-anchor epoch to anchorMs (the TARGET session's stable start time),
// and re-encode. Unlike Generate (template/from-scratch, whose stale section0 fails), this
// reuses a valid captured fingerprint.
//
// anchorMs MUST be stable per session — pass the session's GET/start time, NOT a fresh
// time.Now() per POST (see setAnchor). For prompt same-session replay, the capture's own
// anchor is correct, so passing it is an identity (round-trip), which validates live.
func Regen(sensorData string, anchorMs int64) (string, int, error) {
	r := DecodeV3(sensorData)
	if !r.OK {
		return "", 0, fmt.Errorf("decode capture: %s", r.Reason)
	}
	plain, n := setAnchor(r.Plain, anchorMs)
	return r.Prefix + encodeV3(r.Section0, r.Meta, r.Seed, plain), n, nil
}
