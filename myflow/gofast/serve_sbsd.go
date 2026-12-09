package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/sbsd"
	"gofast/sensor"
)

// sbsdExperimentRequest asks for the body of one rung of the strictness ladder for a LIVE page load. It is the
// bypass.fast request shape plus `level` (and optionally `learn`), so a client that already calls bypass.fast
// for SBSD only has to change the URL.
//
//	script      base64 of the SBSD script as served (its hash names the build)
//	script_url  the URL it was served from, with v= (and t= on pages that carry one)
//	level       0 replay, 1 fresh, 2 fewer, 3 scrambled, 4 renamed (default 1)
//	learn       optional real bodies of this build, [{script_url, body}], to learn its constants from first
type sbsdExperimentRequest struct {
	Script    string `json:"script"`
	ScriptURL string `json:"script_url"`
	NowMs     int64  `json:"now_ms"` // optional: the edge's current time in ms (a response Date header); else the NTP-corrected clock
	URL       string `json:"url"`    // the page the script runs on (bypass.fast's `url`); goes into the body's page-URL signal
	UA        string `json:"ua"`
	// AcceptLanguage localizes the body's navigator.language/languages (sbsd.SetLanguages). The caller already sends it
	// (flow.go, bypass.fast); previously accepted "for shape compatibility" and ignored, so a Polish session shipped the
	// donor's en-US languages — a navigator.languages that did not match the Accept-Language the client sends, which the
	// www challenge rejects (2026-12-07). Empty keeps the template's languages.
	AcceptLanguage string `json:"accept_language"`
	SbsdO          string `json:"sbsd_o"` // the bm_so cookie value: the checksum pair is keyed on it (sbsd_cfi.go)
	// DeviceKey, when set, seeds the rotated device instead of sbsd_o — so ONE login journey lands on ONE
	// device across BOTH hosts (www.zalando + accounts.zalando). bm_so/sbsd_o differs per host, so keying the
	// device on it splits a journey into two devices (www Intel/1366/DPR1 vs accounts AMD/1536/DPR1.25) — a
	// one-browser-two-machines tell the real browser never shows (bypass's 5/5 flow presents one device). The
	// caller passes a value that is STABLE across the journey's hosts and UNIQUE per session. Empty = fall back
	// to sbsd_o (unchanged for every existing caller; production is untouched until it opts in).
	DeviceKey string `json:"device_key"`
	Cfi       *bool  `json:"cfi"` // recompute the checksum pair (default on for fresh/device; false = the A/B control)
	Level     *int   `json:"level"`
	// Template "static": take the build's template from the static store (sbsd_builds_static.json), learning it from
	// the script if needed with the build's own real template excluded as a donor — the S5 A/B against the stored
	// (bypass-learned) template of the same build. "" / "stored": the store as always.
	Template string `json:"template"`
	Learn    []struct {
		ScriptURL string `json:"script_url"`
		Body      string `json:"body"`
	} `json:"learn"`
}

type sbsdExperimentResponse struct {
	Body          string `json:"body"`
	PostURL       string `json:"postUrl"`
	Level         int    `json:"level"`
	LevelName     string `json:"levelName"`
	Build         string `json:"build"`
	TransposeSeed int    `json:"transposeSeed"`
	Ver           string `json:"ver"`
	// Passthrough is true when the body is bypass.fast's own, returned unchanged because the build is not
	// learned yet (autolearn). Such a body is NOT the requested rung.
	Passthrough bool `json:"passthrough,omitempty"`
}

// Autolearn (GOFAST_SBSD_AUTOLEARN=1): when a build is not known, forward the request to bypass.fast with the
// caller's own x-api-key (or $BYPASS_API_KEY), learn the build's constants from the real body that comes back,
// and keep going. Bodies of a build are kept in memory until they identify it; until then the real bypass body is
// returned as a pass-through, so the client's flow stays valid.
var sbsdAutolearn = struct {
	mu      sync.Mutex
	samples map[string][]sbsd.Sample
}{samples: map[string][]sbsd.Sample{}}

func sbsdBypassURL() string {
	if u := config.Get("GOFAST_BYPASS_URL"); u != "" {
		return u
	}
	return "https://api.bypass.fast/v1/solve/akamai"
}

// externalOn reports whether serve may call a solver outside this machine. Production never does (the user's rule
// since 10-27): every provider call of serve goes through forwardToBypass, which refuses unless
// GOFAST_DEBUG_EXTERNAL=1 is set for a debugging session. A loopback endpoint (the tests' fake provider) is not
// external. The CLI's own comparisons (`gofast sbsd reference`, `gofast flow --sbsd bypass`) are not serve and
// stay as they are.
func externalOn() bool { return config.Get("GOFAST_DEBUG_EXTERNAL") == "1" }

var errExternalOff = errors.New("external solver APIs are off on this server (GOFAST_DEBUG_EXTERNAL=1 only for debugging)")

func externalAllowed(endpoint string) bool {
	if externalOn() {
		return true
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// readSbsdRequest returns the raw JSON of the request (gunzipped when the client compressed it, as the app does
// for bypass.fast) and whether it was compressed.
func readSbsdRequest(w http.ResponseWriter, r *http.Request) (raw []byte, gz bool, err error) {
	var rd io.Reader = http.MaxBytesReader(w, r.Body, 64<<20)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(rd)
		if err != nil {
			return nil, true, fmt.Errorf("gzip: %w", err)
		}
		rd, gz = zr, true
	}
	raw, err = io.ReadAll(rd)
	return raw, gz, err
}

// forwardToBypass sends the client's own request to the provider, minus the fields only gofast understands, and
// returns the body of the answer.
func forwardToBypass(raw []byte, gz bool, apiKey string) (string, error) {
	if !externalAllowed(sbsdBypassURL()) {
		return "", errExternalOff
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	delete(m, "level")
	delete(m, "learn")
	delete(m, "cfi")
	payload, _ := json.Marshal(m)
	var rd io.Reader = bytes.NewReader(payload)
	if gz {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(payload)
		zw.Close()
		rd = &buf
	}
	req, err := http.NewRequest(http.MethodPost, sbsdBypassURL(), rd)
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	if gz {
		req.Header.Set("content-encoding", "gzip")
	}
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bypass.fast answered %d: %.200s", resp.StatusCode, rb)
	}
	var out struct {
		Body string `json:"body"`
		Data struct {
			Body string `json:"body"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rb, &out); err != nil {
		return "", fmt.Errorf("bypass.fast answer is not JSON: %w", err)
	}
	if out.Body == "" {
		out.Body = out.Data.Body
	}
	if out.Body == "" {
		return "", fmt.Errorf("bypass.fast answer has no body: %.200s", rb)
	}
	return out.Body, nil
}

// handleSbsdExperiment serves the research ladder. It is not the production SBSD endpoint (that is /sbsd): it
// exists to find out how much of a body the edge checks (RE_STATE.md, "SBSD ladder").
func handleSbsdExperiment(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	if r.Method != http.MethodPost {
		httpError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	raw, gz, err := readSbsdRequest(w, r)
	if err != nil {
		httpError(w, http.StatusBadRequest, "sbsd-experiment: reading the request: "+err.Error())
		return
	}
	var req sbsdExperimentRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		httpError(w, http.StatusBadRequest, "sbsd-experiment: bad JSON: "+err.Error())
		return
	}
	level := 1
	if req.Level != nil {
		level = *req.Level
	}
	if (level < 0 || level > int(sbsd.LevelLiveRetimed)) && !sbsdIsLabLevel(level) {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("sbsd-experiment: level %d is not 0..6 (or %d for the A/B variants)", level, sbsdVariantLevel))
		return
	}
	reply, status, err := solveSbsd(req, level, raw, gz, r.Header.Get("x-api-key"), started)
	if err != nil {
		httpError(w, status, "sbsd-experiment: "+err.Error())
		return
	}
	writeSbsdResponse(w, reply)
}

func sbsdIsLabLevel(level int) bool {
	return level == sbsdVariantLevel || level == sbsdLabLevel || level == sbsdBindLevel || level == sbsdInputsLevel
}

// solveSbsd builds the body of one rung for a live page load: the build's constants from the store (learned on
// the spot when the request carries `learn`, or from bypass.fast under GOFAST_SBSD_AUTOLEARN=1), then the body.
// On failure it returns the HTTP status that fits: 400 bad input, 409 build not learned, 422 the body cannot be
// built, 502 the provider failed during autolearn.
func solveSbsd(req sbsdExperimentRequest, level int, raw []byte, gz bool, apiKey string, started time.Time) (sbsdReply, int, error) {
	if req.Script == "" || req.ScriptURL == "" {
		return sbsdReply{}, http.StatusBadRequest, fmt.Errorf("script (base64) and script_url are required")
	}
	script, err := base64.StdEncoding.DecodeString(req.Script)
	if err != nil {
		return sbsdReply{}, http.StatusBadRequest, fmt.Errorf("script is not base64: %w", err)
	}
	// the body's Chrome follows the client's (sbsd.SetChrome): a template is a donor's real body and says the donor's
	// release (154) where the client presents 156 in its UA and Sec-CH-UA. Without a ua the client is ours (flowUA).
	// A major with no UA-CH profile is refused, as /sensor refuses it: the body would name a browser that never existed.
	ua := req.UA
	if ua == "" {
		ua = flowUA
	}
	if !sensor.KnownChromeUACH(ua) {
		return sbsdReply{}, http.StatusBadRequest, fmt.Errorf("no UA-CH profile for this browser (%q): the body would carry a Chrome build that does not match the Sec-CH-UA you send; use a released Chrome, or add the major to sensor.chromeUACH", ua)
	}
	st, err := openSbsdStore("")
	if err != nil {
		return sbsdReply{}, http.StatusInternalServerError, fmt.Errorf("store: %w", err)
	}
	id := sbsd.BuildID(string(script))
	var b sbsd.Build
	var known bool
	autolearn := config.Get("GOFAST_SBSD_AUTOLEARN") == "1" && externalAllowed(sbsdBypassURL())
	// the A/B's "stored" arm asks for a template from a real body. Since static learning is the default, the store
	// holds the static one for a new build, so "stored" alone got the static template (10-27: both arms static).
	// With autolearn on, a statically learned build is learned again from bypass.fast for this arm.
	realBody := req.Template == "stored" && autolearn
	switch req.Template {
	case "", "stored":
		b, known = st.Get(id)
		if !known {
			_ = st.Reload() // learned by the CLI after this server started?
			b, known = st.Get(id)
		}
		if known && !sbsdStaticCurrent(b) {
			known = false // an older builder's static template: learned again below
		}
		if req.Template == "stored" && known && strings.HasPrefix(b.From, "static") {
			if !realBody { // say so, rather than run the A/B arm on the static template (10-27, twice)
				return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("template \"stored\": build %s has only its static template here, and a real one needs GOFAST_SBSD_AUTOLEARN=1 on this server", id)
			}
			known = false
		}
	case "static":
		if st, err = openSbsdStaticStore(); err != nil {
			return sbsdReply{}, http.StatusInternalServerError, fmt.Errorf("static store: %w", err)
		}
		if b, err = sbsdStaticLearnLocked(st, id, script, req.ScriptURL); err != nil {
			return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("build %s cannot be learned statically: %w", id, err)
		}
		known = true
	default:
		return sbsdReply{}, http.StatusBadRequest, fmt.Errorf("template %q: want static or stored", req.Template)
	}
	if len(req.Learn) > 0 {
		samples := make([]sbsd.Sample, len(req.Learn))
		for i, l := range req.Learn {
			samples[i] = sbsd.Sample{ScriptURL: l.ScriptURL, Body: l.Body}
		}
		learned, err := sbsd.LearnBuild(string(script), samples, "serve: learn on request", time.Now())
		if err != nil {
			return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("learn: %w", err)
		}
		if err := st.Put(learned); err != nil {
			return sbsdReply{}, http.StatusInternalServerError, fmt.Errorf("store: %w", err)
		}
		b, known = learned, true
		go sbsdStaticCacheDonor(script, id) // a real template: a donor for the static learning of later builds
	}
	postURL, err := sbsd.PostURL(req.ScriptURL)
	if err != nil {
		return sbsdReply{}, http.StatusBadRequest, err
	}
	if !known && sbsdStaticOn() && !realBody {
		// Plan v5 S4: from the script alone (or the static store, when an A/B round already learned it); bypass
		// only as a fallback when autolearn is also on
		if sst, oerr := openSbsdStaticStore(); oerr == nil {
			if sb, ok := sst.Get(id); ok && sbsdStaticCurrent(sb) {
				_ = st.Put(sb)
				b, known = sb, true
			}
		}
	}
	if !known && sbsdStaticOn() && !realBody {
		if sb, serr := sbsdStaticLearnLocked(st, id, script, req.ScriptURL); serr == nil {
			b, known = sb, true
		} else if !autolearn {
			return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("build %s cannot be learned statically: %w", id, serr)
		} else {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: static learning failed (%v) — falling back to bypass.fast\n", id, serr)
		}
	}
	if !known && autolearn {
		resp, learned, err := sbsdAutolearnStep(st, id, string(script), req.ScriptURL, postURL, raw, gz, apiKey)
		if err != nil {
			return sbsdReply{}, http.StatusBadGateway, fmt.Errorf("autolearn: %w", err)
		}
		if !learned {
			return resp, http.StatusOK, nil
		}
		b, known = resp.build, true
	}
	if !known {
		return sbsdReply{}, http.StatusConflict, fmt.Errorf("build %s is not learned — send one real body of it in `learn`, learn it with `gofast sbsd learn`, or start the server with GOFAST_SBSD_AUTOLEARN=1", id)
	}
	if !b.Settled() {
		// an ambiguous transpose seed is not "safe for same-size messages": the template it decoded is scrambled
		if seed, serr := sbsdSettleByNode(script, req.ScriptURL, b); serr != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: transpose seed still ambiguous %v: %v\n", id, append([]int{b.Constants.TransposeSeed}, b.AltSeeds...), serr)
		} else if rerr := b.Resettle(seed); rerr != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: %v\n", id, rerr)
		} else {
			_ = st.Put(b)
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s SETTLED by node: transposeSeed=%d (templates re-decoded)\n", id, seed)
		}
	}
	lab := sbsdIsLabLevel(level)
	if _, ok := b.Bases[sbsd.HostOf(req.ScriptURL)]; !ok && !lab && strings.HasPrefix(b.From, "static") {
		// a statically learned build on a page its donor had no template for when it was learned
		nb, herr := sbsdStaticAddHost(b, req.ScriptURL)
		if herr != nil {
			return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("static template for %s: %w", sbsd.HostOf(req.ScriptURL), herr)
		}
		if perr := st.Put(nb); perr != nil {
			return sbsdReply{}, http.StatusInternalServerError, fmt.Errorf("store: %w", perr)
		}
		b = nb
	}
	if _, ok := b.Bases[sbsd.HostOf(req.ScriptURL)]; !ok && !lab && autolearn {
		// a build learned on another page: get a real body of THIS page for its template (one provider call per build and page)
		nb, herr := sbsdAddHostTemplate(st, b, req.ScriptURL, raw, gz, apiKey)
		if herr != nil {
			return sbsdReply{}, http.StatusBadGateway, fmt.Errorf("template for %s: %w", sbsd.HostOf(req.ScriptURL), herr)
		}
		b = nb
	}
	if lab {
		resp, err := sbsdVariantBody(level, b, req.ScriptURL, postURL, req.URL, raw, gz, apiKey, started, req.NowMs, st)
		if err != nil {
			return sbsdReply{}, http.StatusBadGateway, fmt.Errorf("variant: %w", err)
		}
		return resp, http.StatusOK, nil
	}
	var live string
	if level == int(sbsd.LevelLiveRetimed) {
		// this page load's own provider body, fetched before the pacing so the retime below happens last
		key := apiKey
		if key == "" {
			key = config.Get("BYPASS_API_KEY")
		}
		if key == "" {
			return sbsdReply{}, http.StatusBadRequest, fmt.Errorf("level 6 (live_retimed) needs the caller's x-api-key or $BYPASS_API_KEY")
		}
		if live, err = forwardToBypass(raw, gz, key); err != nil {
			return sbsdReply{}, http.StatusBadGateway, fmt.Errorf("live_retimed: %w", err)
		}
	}
	sbsdPace(started)
	// buildFor makes a body for a build at this request's level. It is a closure so the CFI self-heal path can
	// rebuild with a freshly re-learned build through the EXACT same logic (no second copy to drift). It returns
	// the (possibly settle-updated) build alongside the body.
	buildFor := func(b sbsd.Build) (sbsd.Build, string, error) {
		var body string
		var err error
		switch sbsd.Level(level) {
		case sbsd.LevelDevice:
			body, err = sbsd.BuildBodyDevice(b, req.ScriptURL, req.URL, ua, req.AcceptLanguage, sbsdNow(req.NowMs), rand.New(rand.NewSource(time.Now().UnixNano())), sbsd.PoolFromStore(st))
		case sbsd.LevelLiveRetimed:
			// GOFAST_SBSD_LIVE_SHIFT_MS=<n>: move the live body's times by exactly n ms instead of placing them at now
			// (0 = the live body re-encoded unchanged, the control; negative = older). Maps the edge's time rule.
			var shift *int64
			if v := config.Get("GOFAST_SBSD_LIVE_SHIFT_MS"); v != "" {
				if n, perr := strconv.ParseInt(v, 10, 64); perr == nil {
					shift = &n
				}
			}
			var moved int64
			body, moved, err = sbsd.RetimeLiveBody(b, req.ScriptURL, live, sbsdNow(req.NowMs), rand.New(rand.NewSource(time.Now().UnixNano())), shift)
			if err == nil {
				mode := "placed at now"
				if shift != nil {
					mode = fmt.Sprintf("fixed shift %d ms", *shift)
				}
				fmt.Fprintf(os.Stderr, "gofast serve: sbsd live_retimed %s: epoch moved %+d ms (%s)\n", sbsd.HostOf(req.ScriptURL), moved, mode)
			}
		case sbsd.LevelFresh:
			// A fresh real device per session, its session-unique values GENERATED (sbsd/donor.go): a donor GPU +
			// media + OS + memory limit, with heap/6-digit-list/hashes generated so nothing is replayed. DEFAULT since
			// 2026-11-04: a 50/50 A/B had all 50 ours bodies on ONE device (RTX 5060 Ti) while bypass drew a new one
			// each session — a cluster signal at the protected call (runs\ab-2026-11-04 valtable: GY122/596/272 "ours
			// fixed ×50"). The 10-31 rotation was off because it copied donors' per-session values verbatim and
			// replayed seen identifiers; generating them is what makes it safe. GOFAST_SBSD_ROTATE=0 reverts to the
			// stored template's one device.
			if config.Get("GOFAST_SBSD_ROTATE") == "0" {
				body, err = sbsdMakeBody(st, b, req.ScriptURL, req.URL, ua, sbsd.Level(level), sbsdNow(req.NowMs))
			} else {
				now := sbsdNow(req.NowMs) // seeds the per-call draws as sbsdMakeBody does, so a pinned nowMs pins the body
				// The DEVICE is seeded from the SESSION, not per-call `now`, so every /sbsd call of one session (www
				// then accounts) lands on the SAME device. Seeding it from `now` made the device jump mid-session
				// (2026-11-29 bypass A/B: www SBSD DPR1/Intel vs accounts SBSD DPR1.25/NVIDIA in ONE session) — an
				// impossible-for-one-browser signal the protected lookup reads.
				// Prefer device_key (stable across the journey's hosts) over sbsd_o: sbsd_o differs per host, so keying
				// on it unifies the device only WITHIN a host and still shows two devices across www+accounts in one
				// journey. device_key makes the whole journey one device, which is what "a fresh real device PER
				// SESSION" always meant. Empty device_key keeps the sbsd_o behaviour verified live on 2026-11-30.
				devSeedKey := req.SbsdO
				if req.DeviceKey != "" {
					devSeedKey = req.DeviceKey
				}
				deviceRng := rand.New(rand.NewSource(sbsdDeviceSeed(devSeedKey)))
				body, err = sbsd.BuildBodyRotated(b, req.ScriptURL, req.URL, ua, req.AcceptLanguage, now, rand.New(rand.NewSource(now.UnixNano())), deviceRng, sbsd.EmbeddedDonors())
				if err != nil { // a build whose device the rotator cannot read: keep serving with the stored template
					fmt.Fprintf(os.Stderr, "gofast serve: sbsd rotate fell back to the stored template: %v\n", err)
					body, err = sbsdMakeBody(st, b, req.ScriptURL, req.URL, ua, sbsd.Level(level), sbsdNow(req.NowMs))
				}
			}
		default:
			body, err = sbsdMakeBody(st, b, req.ScriptURL, req.URL, ua, sbsd.Level(level), sbsdNow(req.NowMs))
		}
		var ambiguous *sbsd.AmbiguousSeedError
		if errors.As(err, &ambiguous) && level == int(sbsd.LevelFewer) && autolearn {
			// this rung changes the piece count and the seed is still ambiguous: get more real bodies until one with
			// another piece count settles it
			if settled, serr := sbsdSettle(st, id, string(script), req.ScriptURL, raw, gz, apiKey); serr != nil {
				fmt.Fprintf(os.Stderr, "gofast serve: sbsd autolearn build %s: %v\n", id, serr)
			} else {
				b = settled
				body, err = sbsdMakeBody(st, b, req.ScriptURL, req.URL, ua, sbsd.Level(level), sbsdNow(req.NowMs))
			}
		}
		return b, body, err
	}

	b, body, err := buildFor(b)
	if err != nil {
		return sbsdReply{}, http.StatusUnprocessableEntity, err
	}
	cfiNote := "cfi off"
	if config.Get("GOFAST_SBSD_CFI_CHECK") == "1" {
		// research: one provider body per request for this same input, checked against the oracle (sbsdCfiCheckProvider)
		key := apiKey
		if key == "" {
			key = config.Get("BYPASS_API_KEY")
		}
		if key != "" {
			go func(b sbsd.Build) {
				if real, ferr := forwardToBypass(raw, gz, key); ferr == nil {
					sbsdCfiCheckProvider(raw, b, real)
				} else {
					fmt.Fprintf(os.Stderr, "gofast serve: sbsd cfi self-check: provider: %v\n", ferr)
				}
			}(b)
		}
	}
	if sbsdCfiWanted(req, level) {
		check := func(bld sbsd.Build, bdy string) (string, sbsdCfi, error) {
			return sbsdFixChecksums(script, req.ScriptURL, req.URL, ua, req.SbsdO, bdy, bld.Constants.TransposeSeed)
		}
		fixed, info, cerr := check(b, body)
		if cerr != nil {
			// A static template that yields a CFI-failing body is a stale/bad learn (an older learner version, or a
			// first-request warm-up on a just-learned build — the 2026-12-05 "no epoch signal" 9/10 window, where the
			// same builds were healthy once re-learned). Self-heal: re-learn the build once and retry through the same
			// buildFor/check, rather than 422 a body we can mint correctly. Strictly additive on the already-failing
			// path — the passing path above never reaches here, so it cannot regress.
			if hb, hbody, hfixed, hinfo, ok := sbsdHealCfi(st, id, b, script, req.ScriptURL, buildFor, check); ok {
				fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: CFI failed on the stored template (%v) — re-learned and recovered\n", id, cerr)
				b, body, fixed, info = hb, hbody, hfixed, hinfo
			} else {
				// no silent fallback: a body with the template's checksums is the known-refused case
				dumpSbsdCfiFailure(id, b, req, ua, body, script, cerr)
				return sbsdReply{}, http.StatusUnprocessableEntity, fmt.Errorf("build %s checksums: %w", id, cerr)
			}
		}
		body = fixed
		cfiNote = fmt.Sprintf("cfi %s=%s %s=%s", info.Chain1Key, info.Chain1, info.Chain2Key, info.Chain2)
	}
	tmplNote := "template stored"
	if strings.HasPrefix(b.From, "static") {
		tmplNote = "template " + b.From
	}
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s level %d (%s, %s, %s) -> %d-char body for %s\n", id, level, sbsd.Level(level), cfiNote, tmplNote, len(body), postURL)
	return sbsdReply{sbsdExperimentResponse: sbsdExperimentResponse{
		Body: body, PostURL: postURL, Level: level, LevelName: sbsd.Level(level).String(), Build: id,
		TransposeSeed: b.Constants.TransposeSeed, Ver: b.Constants.Ver,
	}, via: tmplNote + ", " + map[bool]string{true: "cfi on", false: "cfi off"}[cfiNote != "cfi off"]}, http.StatusOK, nil
}

// sbsdResponse is /sbsd's answer: bypass.fast's shape ({body, script_id, session, success, cost}), so a client that
// posts the same request to bypass.fast only changes the URL — plus gofast's own fields, which such a client ignores.
type sbsdResponse struct {
	Body     string  `json:"body,omitempty"`
	ScriptID string  `json:"script_id,omitempty"`
	Session  string  `json:"session"`
	Success  bool    `json:"success"`
	Cost     float64 `json:"cost"`
	Error    string  `json:"error,omitempty"`
	// gofast's own
	PostURL     string `json:"postUrl,omitempty"`
	Level       string `json:"level,omitempty"`
	Passthrough bool   `json:"passthrough,omitempty"`
}

// handleSbsd is the production SBSD endpoint, in bypass.fast's request and response shape:
//
//	POST /sbsd {mode?, url, ua, script, script_url, sbsd_o, accept_language} -> {body, script_id, success, ...}
//
// It builds the level-1 ("fresh") body, which cleared 18/18 username lookups end to end with no provider call
// (PLAN 10-15, runs\e2e-2/3). ua sets the body's Chrome release (UA, brands, uaFullVersion: sbsd.SetChrome; default
// flowUA); sbsd_o keys the checksum pair; accept_language is accepted for shape compatibility. A build it has not seen is
// learned from one bypass.fast call under GOFAST_SBSD_AUTOLEARN=1 (the caller's x-api-key, else $BYPASS_API_KEY);
// that one answer is bypass's own body, marked `passthrough`. `level` (0..4) overrides the rung for experiments.
// Errors answer success:false with a non-200 status: 400 bad input, 409 build not learned, 422 cannot build, 502
// provider failed.
func handleSbsd(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	fail := func(status int, msg string) {
		w.Header().Set("content-type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(sbsdResponse{Success: false, Error: msg})
	}
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "POST only")
		return
	}
	raw, gz, err := readSbsdRequest(w, r)
	if err != nil {
		fail(http.StatusBadRequest, "reading the request: "+err.Error())
		return
	}
	var req sbsdExperimentRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		fail(http.StatusBadRequest, "bad JSON: "+err.Error())
		return
	}
	level := 1 // fresh
	if req.Level != nil {
		if *req.Level < 0 || *req.Level > int(sbsd.LevelLiveRetimed) {
			fail(http.StatusBadRequest, fmt.Sprintf("level %d is not 0..6", *req.Level))
			return
		}
		level = *req.Level
	}
	reply, status, err := solveSbsd(req, level, raw, gz, r.Header.Get("x-api-key"), started)
	if err != nil {
		fail(status, err.Error())
		return
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	if reply.via != "" {
		w.Header().Set("X-Gofast-Via", reply.via) // the akm layer records it (and strips it); plain callers ignore it
	}
	_ = json.NewEncoder(w).Encode(sbsdResponse{
		Body: reply.Body, ScriptID: reply.Build, Success: true,
		PostURL: reply.PostURL, Level: reply.LevelName, Passthrough: reply.Passthrough,
	})
}

type sbsdReply struct {
	sbsdExperimentResponse
	build sbsd.Build
	via   string // how the body was made (template source, checksums), for the akm history
}

func writeSbsdResponse(w http.ResponseWriter, r sbsdReply) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(r.sbsdExperimentResponse)
}

// sbsdAutolearnStep gets one real body of an unknown build from bypass.fast, adds it to what is known of the
// build and tries to settle the build's constants. learned reports whether the build is now known; if not, the
// returned reply carries bypass's own body as a pass-through.
func sbsdAutolearnStep(st *sbsd.Store, id, script, scriptURL, postURL string, raw []byte, gz bool, headerKey string) (sbsdReply, bool, error) {
	key := headerKey
	if key == "" {
		key = config.Get("BYPASS_API_KEY")
	}
	if key == "" {
		return sbsdReply{}, false, fmt.Errorf("no x-api-key on the request and no $BYPASS_API_KEY")
	}
	real, err := forwardToBypass(raw, gz, key)
	if err != nil {
		return sbsdReply{}, false, err
	}
	sbsdAutolearn.mu.Lock()
	defer sbsdAutolearn.mu.Unlock()
	// another request may have learned it while this one waited for the provider (a static template does not
	// count: the "stored" arm is replacing it)
	if b, ok := st.Get(id); ok && !strings.HasPrefix(b.From, "static") {
		return sbsdReply{build: b}, true, nil
	}
	sbsdAutolearn.samples[id] = append(sbsdAutolearn.samples[id], sbsd.Sample{ScriptURL: scriptURL, Body: real})
	have := sbsdAutolearn.samples[id]
	learned, lerr := sbsd.LearnBuild(script, have, "serve: autolearn from bypass.fast", time.Now())
	if lerr != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd autolearn build %s: %d body(ies), not settled yet (%v) — passing bypass's body through\n", id, len(have), lerr)
		return sbsdReply{sbsdExperimentResponse: sbsdExperimentResponse{
			Body: real, PostURL: postURL, Level: -1, LevelName: "passthrough", Build: id, Passthrough: true,
		}}, false, nil
	}
	if err := st.Put(learned); err != nil {
		return sbsdReply{}, false, err
	}
	if learned.Settled() {
		delete(sbsdAutolearn.samples, id)
	}
	go sbsdCfiCheckProvider(raw, learned, real) // off the request path: the oracle takes ~0.5 s
	go sbsdStaticCacheDonor([]byte(script), id) // its real template becomes a donor for static learning (S4)
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd autolearn build %s LEARNED from %d body(ies): transposeSeed=%d ver=%s settled=%v\n",
		id, len(have), learned.Constants.TransposeSeed, learned.Constants.Ver, learned.Settled())
	return sbsdReply{build: learned}, true, nil
}

// sbsdSettle asks the provider for more real bodies of a build whose transpose seed is still ambiguous, until the
// bodies together decide it (a body with another piece count does). At most four extra provider calls.
func sbsdSettle(st *sbsd.Store, id, script, scriptURL string, raw []byte, gz bool, headerKey string) (sbsd.Build, error) {
	key := headerKey
	if key == "" {
		key = config.Get("BYPASS_API_KEY")
	}
	if key == "" {
		return sbsd.Build{}, fmt.Errorf("no x-api-key on the request and no $BYPASS_API_KEY to settle the seed with")
	}
	for i := 0; i < 4; i++ {
		real, err := forwardToBypass(raw, gz, key)
		if err != nil {
			return sbsd.Build{}, err
		}
		sbsdAutolearn.mu.Lock()
		sbsdAutolearn.samples[id] = append(sbsdAutolearn.samples[id], sbsd.Sample{ScriptURL: scriptURL, Body: real})
		have := sbsdAutolearn.samples[id]
		learned, lerr := sbsd.LearnBuild(script, have, "serve: autolearn from bypass.fast", time.Now())
		if lerr == nil && learned.Settled() {
			delete(sbsdAutolearn.samples, id)
		}
		sbsdAutolearn.mu.Unlock()
		if lerr != nil {
			continue
		}
		if learned.Settled() {
			if err := st.Put(learned); err != nil {
				return sbsd.Build{}, err
			}
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd autolearn build %s SETTLED from %d body(ies): transposeSeed=%d\n", id, len(have), learned.Constants.TransposeSeed)
			return learned, nil
		}
	}
	return sbsd.Build{}, fmt.Errorf("four more bodies did not settle the transpose seed of build %s", id)
}

// sbsdPace holds a response until a browser-like time has passed since the request arrived. Measured 2026-10-01:
// the first SBSD POST of every accepted flow (flow/daa/dee.har — browser-free bypass.fast and the real script) came
// 474-919 ms after the script finished loading, and both runs whose first POST came 2.4 s and 2.6 s after it (the
// first request of a build, slowed by autolearn) got `bm_sc=3`, the rejection marker. A local answer takes ~10 ms,
// far quicker than a script that has to collect signals first, so answer in the window the accepted flows show.
// GOFAST_SBSD_DELAY_MS="min-max" (default "500-900"); "0" turns it off. Time already spent (autolearn) counts.
func sbsdPace(started time.Time) {
	lo, hi := 500, 900
	if v := config.Get("GOFAST_SBSD_DELAY_MS"); v != "" {
		if v == "0" {
			return
		}
		fmt.Sscanf(v, "%d-%d", &lo, &hi)
		if hi < lo {
			hi = lo
		}
	}
	target := time.Duration(lo+rand.Intn(hi-lo+1)) * time.Millisecond
	if d := target - time.Since(started); d > 0 {
		time.Sleep(d)
	}
}

// sbsdVariantLevel is the level that cycles through sbsd.Variant for the A/B experiment: each call asks bypass.fast for a
// live body of the same request (with the caller's own key) and answers with the next variant of it.
const sbsdVariantLevel = 10

// sbsdLabLevel is the first-post lab: the FIRST call for a script URL (a new page load = a new session) gets the next variant of
// sbsd.FirstPostOrder, every later call for that URL gets the live body unchanged, so each session is judged by exactly one variant.
const sbsdLabLevel = 11

// sbsdBindLevel is the binding lab: is a live body tied to the session it was made for (X1), or to the moment it was made (X3)?
const sbsdBindLevel = 12

// sbsdInputsLevel is the inputs lab: see sbsd.InputsOrder.
const sbsdInputsLevel = 13

type sbsdPrevReq struct {
	raw       []byte
	gz        bool
	scriptURL string
	plain     string // the live body's plaintext that session used
}

var sbsdPrev = map[string]sbsdPrevReq{} // per page type: the request of the last new session

var sbsdLabSeen = map[string]bool{}

// scriptURLKey names a page load: the script URL without its t (which only the first POST of a www page carries).
func scriptURLKey(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host + p.Path + "|" + p.Query().Get("v")
	}
	return u
}

var sbsdVariantCounter struct {
	mu sync.Mutex
	n  int
}

func sbsdVariantBody(level int, b sbsd.Build, scriptURL, postURL, pageURL string, raw []byte, gz bool, headerKey string, started time.Time, nowMs int64, st *sbsd.Store) (sbsdReply, error) {
	key := headerKey
	if key == "" {
		key = config.Get("BYPASS_API_KEY")
	}
	if key == "" {
		return sbsdReply{}, fmt.Errorf("variants need the caller's x-api-key (or $BYPASS_API_KEY) to get a live body")
	}
	liveBody, err := forwardToBypass(raw, gz, key)
	if err != nil {
		return sbsdReply{}, err
	}
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		return sbsdReply{}, err
	}
	plain, err := sbsd.Decode(liveBody, cs, b.Constants.TransposeSeed)
	if err != nil {
		return sbsdReply{}, fmt.Errorf("the live body does not decode under the learned seeds: %w", err)
	}
	live, err := sbsd.ParseFirstPost(plain)
	if err != nil {
		return sbsdReply{}, err
	}
	tmplText, ok := b.BaseFor(sbsd.HostOf(scriptURL))
	if !ok {
		tmplText = b.Base // no template of this page yet: the nearest one, which is what the experiment tests
	}
	tmpl, err := sbsd.ParseFirstPost(tmplText)
	if err != nil {
		return sbsdReply{}, err
	}
	if !ok { // remember this page's real body as its template for next time
		if nb := b; nb.AddBase(scriptURL, liveBody) == nil {
			_ = st.Put(nb)
		}
	}
	sbsdVariantCounter.mu.Lock()
	var k int
	var prevReq sbsdPrevReq
	if level == sbsdBindLevel || level == sbsdInputsLevel {
		if sbsdLabSeen[scriptURLKey(scriptURL)] {
			k = 0
		} else {
			sbsdLabSeen[scriptURLKey(scriptURL)] = true
			order := sbsd.BindingOrder
			if level == sbsdInputsLevel {
				order = sbsd.InputsOrder
			}
			k = order[sbsdVariantCounter.n%len(order)]
			sbsdVariantCounter.n++
			host := sbsd.HostOf(scriptURL)
			prevReq = sbsdPrev[host]
			sbsdPrev[host] = sbsdPrevReq{raw: raw, gz: gz, scriptURL: scriptURL, plain: plain}
			if (k == 17 || k == 19 || k == 20) && prevReq.scriptURL == "" {
				k = 0 // no earlier session of this page type yet
			}
		}
	} else if level == sbsdLabLevel {
		if sbsdLabSeen[scriptURLKey(scriptURL)] {
			k = 0 // a later post of a session already under test: the live body, unchanged
		} else {
			sbsdLabSeen[scriptURLKey(scriptURL)] = true
			k = sbsd.FirstPostOrder[sbsdVariantCounter.n%len(sbsd.FirstPostOrder)]
			sbsdVariantCounter.n++
		}
	} else {
		k = sbsd.VariantOrder[sbsdVariantCounter.n%sbsd.VariantCount]
		sbsdVariantCounter.n++
	}
	sbsdVariantCounter.mu.Unlock()
	if k == 17 { // swap the live body for one the provider makes for the PREVIOUS session's inputs, decoded under that session's v
		pb, perr := forwardToBypass(prevReq.raw, prevReq.gz, key)
		if perr != nil {
			return sbsdReply{}, perr
		}
		pcs, perr := sbsd.CipherSeed(prevReq.scriptURL)
		if perr != nil {
			return sbsdReply{}, perr
		}
		pplain, perr := sbsd.Decode(pb, pcs, b.Constants.TransposeSeed)
		if perr != nil {
			return sbsdReply{}, fmt.Errorf("previous-session body: %w", perr)
		}
		if live, perr = sbsd.ParseFirstPost(pplain); perr != nil {
			return sbsdReply{}, perr
		}
		// is the provider deterministic for identical inputs? (if it is, X1 is a byte-for-byte replay of an earlier body)
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd-experiment X1: the provider answered the previous session's inputs again with the SAME plaintext as before: %v\n", pplain == prevReq.plain)
	}
	if k == 19 || k == 20 {
		mod, merr := sbsdSwapInput(raw, prevReq.raw, k)
		if merr != nil {
			return sbsdReply{}, merr
		}
		mb, merr := forwardToBypass(mod.raw, gz, key)
		if merr != nil {
			return sbsdReply{}, merr
		}
		mcs, merr := sbsd.CipherSeed(mod.scriptURL)
		if merr != nil {
			return sbsdReply{}, merr
		}
		mplain, merr := sbsd.Decode(mb, mcs, b.Constants.TransposeSeed)
		if merr != nil {
			return sbsdReply{}, fmt.Errorf("swapped-input body: %w", merr)
		}
		if live, merr = sbsd.ParseFirstPost(mplain); merr != nil {
			return sbsdReply{}, merr
		}
	}
	if k == 18 {
		time.Sleep(3 * time.Second)
	}
	// the time a body claims is taken at the very end, after the provider call and the pacing: a body is only good when its epoch +
	// perf is close to the moment it arrives, and the provider call alone takes 0.6-1.2 s
	sbsdPace(started)
	now := sbsdNow(nowMs)
	m, name, err := sbsd.Variant(k, live, tmpl, pageURL, now, rand.New(rand.NewSource(now.UnixNano())))
	if err != nil {
		return sbsdReply{}, err
	}
	body := sbsd.Encode(m.Marshal(), cs, b.Constants.TransposeSeed)
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd-experiment VARIANT %s -> %d-char body for %s\n", name, len(body), postURL)
	return sbsdReply{sbsdExperimentResponse: sbsdExperimentResponse{
		Body: body, PostURL: postURL, Level: sbsdVariantLevel, LevelName: name, Build: b.ID,
		TransposeSeed: b.Constants.TransposeSeed, Ver: b.Constants.Ver,
	}}, nil
}

// sbsdAddHostTemplate fetches a real body of the page the request is for and stores it as that page's template of the build.
func sbsdAddHostTemplate(st *sbsd.Store, b sbsd.Build, scriptURL string, raw []byte, gz bool, headerKey string) (sbsd.Build, error) {
	key := headerKey
	if key == "" {
		key = config.Get("BYPASS_API_KEY")
	}
	if key == "" {
		return b, fmt.Errorf("no x-api-key on the request and no $BYPASS_API_KEY")
	}
	real, err := forwardToBypass(raw, gz, key)
	if err != nil {
		return b, err
	}
	if err := b.AddBase(scriptURL, real); err != nil {
		return b, err
	}
	if err := st.Put(b); err != nil {
		return b, err
	}
	go sbsdCfiCheckProvider(raw, b, real)
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: template for %s stored (from one provider body)\n", b.ID, sbsd.HostOf(scriptURL))
	return b, nil
}

type sbsdSwapped struct {
	raw       []byte
	scriptURL string
}

// sbsdSwapInput returns this request with ONE of the provider's inputs taken from the previous session's request: k==19 the sbsd_o,
// k==20 the v of the script URL (everything else, including t, stays this session's).
func sbsdSwapInput(cur, prev []byte, k int) (sbsdSwapped, error) {
	var c, p map[string]json.RawMessage
	if err := json.Unmarshal(cur, &c); err != nil {
		return sbsdSwapped{}, err
	}
	if err := json.Unmarshal(prev, &p); err != nil {
		return sbsdSwapped{}, err
	}
	delete(c, "level")
	delete(c, "learn")
	var curURL, prevURL string
	json.Unmarshal(c["script_url"], &curURL)
	json.Unmarshal(p["script_url"], &prevURL)
	switch k {
	case 19:
		c["sbsd_o"] = p["sbsd_o"]
	case 20:
		cu, err1 := url.Parse(curURL)
		pu, err2 := url.Parse(prevURL)
		if err1 != nil || err2 != nil {
			return sbsdSwapped{}, fmt.Errorf("script_url")
		}
		q := cu.Query()
		q.Set("v", pu.Query().Get("v"))
		cu.RawQuery = q.Encode()
		curURL = cu.String()
		c["script_url"], _ = json.Marshal(curURL)
	}
	out, err := json.Marshal(c)
	return sbsdSwapped{raw: out, scriptURL: curURL}, err
}

// sbsdDeviceSeed derives a stable int64 seed from the session's sbsd_o/bm_so cookie, so the rotated SBSD
// device is constant across a session's /sbsd calls (www then accounts) and varies only between sessions.
// Empty o (should not happen — sbsd_o is required) falls back to a fixed seed rather than a per-call one.
func sbsdDeviceSeed(o string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("sbsd-device|" + o))
	return int64(h.Sum64())
}
