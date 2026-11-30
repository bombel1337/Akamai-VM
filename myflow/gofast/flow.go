package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	stdhttp "net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	http "github.com/bogdanfinn/fhttp"
	"github.com/bogdanfinn/fhttp/cookiejar"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"gofast/sensor"
	"gofast/akamai/config"
)

// flow.go — `gofast flow`: the app's Zalando login flow (zalando-solutions, zalando/new_login.go
// ssoFlow), request for request, so the sensor and SBSD layers can be debugged end to end without the
// app. Same TLS client and profile (tls-client, Chrome_157), same headers and header order, same page
// sequence, same solver calls:
//
//	ipify -> GET www / -> [--www: pixel/sbsd/sensor scripts -> POST /api/consents -> GET /nike/ -> sbsd/sensor
//	scripts -> SBSD x2 + sensors (<=3, until _abck validates)] -> POST /sso/login -> /authorize ->
//	/sso/authenticate -> /authenticate -> pixel/sbsd/sensor scripts -> GET /api/sso/consents ->
//	[SBSD + sensors, 1s, username-lookup] x retries
//
// It stops at username-lookup, the first protected call and the one the sensor layer decides
// (SENSOR_STATUS.md). The default e-mail is random, so the lookup answers "registration" and no account
// is touched.
//
//	gofast flow                                  # one flow: our /sensor and our /sbsd (no external API)
//	gofast flow --flows 10 --alternate           # Round A: alternate ours / bypass sensors per flow
//	gofast flow --sensor bypass --sbsd ours      # any mix of providers
//	gofast flow --flows 10 --sensor hyper --sbsd hyper --alternate --alternate-sbsd  # ours vs Hyper (sensor+SBSD), needs HYPER_API_KEY
//	gofast flow --anchor off                     # what the app sends today: no anchorMs
//	gofast flow --flows 10 --anchor alt          # interleave anchor on / off, totals per arm
//
// NOTE: --anchor only reaches the www sensors. On accounts (the login flow) the server re-anchors every
// session at its first send and ignores anchorMs unless serve runs with GOFAST_ANCHOR=caller
// (sensor/session.go, pinned by sensor/anchor_login_test.go). An on/off A/B is meaningful only with that set.
//	gofast flow --proxy http://127.0.0.1:8888    # through powhttp, so the run lands in a HAR
//	gofast flow --flows 10 --exp-alt "|perf_draw"            # ours vs ours: default arm vs one toggle
//	gofast flow --flows 10 --exp tst_ratio                   # every flow on one arm (sensor/experiment.go)
//	gofast flow --flows 10 --sensor bypass --alternate-sbsd  # SBSD ours (level 1) vs bypass, bypass sensors
//	gofast flow ... --sbsd-lso                   # write bm_lso before the first SBSD post, as the real script does
//	gofast flow --flows 10 --sbsd ours --sbsd-cfi alt  # our SBSD bodies with / without recomputed checksums (sbsd_cfi.go)
//	gofast flow --flows 20 --sbsd ours --sbsd-template alt  # SBSD from a static template / the stored one (Plan v5 S5)
//	gofast flow --flows 50 --emails emails.txt --otp --www   # real accounts: after lookup, request the e-mail OTP
//	gofast flow ... --save-sensors runs/x  then  gofast decodeposts runs/x   # keep + decode every accounts post
//	gofast flow ... --log runs/x.log             # the whole printout (FLOW FAILED causes, SBSD bm_sc) to a file too
//	gofast flow --flows 20 --alternate --exp clone_mouse_shift,clone_pin_7   # replay pool session 7 every time
//	gofast flow --flows 20 --parallel 4 --alternate --proxy-list proxies.txt # 4 flows in flight (1..10), each printed
//	                                             # whole when it ends; --stagger 2s between the workers' first flows
//	gofast flow --flows 20 --parallel 4 --sensor ours --sbsd ours --alternate --alternate-sbsd --proxy-list proxies.txt
//	                                             # sensor+SBSD ours vs bypass. With AKM_REMOTE and AKM_KEY (.env here)
//	                                             # it solves on the hosted server, and every flow is a run in its Runs
//	                                             # tab: mode "flow sensor=… sbsd=…", passed = the accounts _abck cleared
//
// Flow totals add `sbsd ok` (www challenge POSTs answered bm_sc 2 / judged) and `fallback` (sessions where
// grid_clone fell back to the generator); each session line names its www-sbsd verdict and clone=#<pool index>.
//
// Every flow prints its timeline (each request, solver call, `_abck` after each sensor POST, the SBSD
// cookies) and the run ends with the same totals `gofast harclear` prints. The bypass.fast key comes
// from --bypass-key or $BYPASS_API_KEY. The solver is AKM_REMOTE (.env / akm\.env, e.g. https://akm.kubap.pl)
// when set, else --gofast, else a local `gofast serve` on 127.0.0.1:18080, which must already be running.

//go:embed flowdata/consents_initial.json
var flowInitialConsents []byte

// The browser the flow presents: one Chrome release, sensor.ChromeMajor (UA, Sec-CH-UA and the sensors' UA-CH all
// follow it). The app (zalando-solutions utils.UserAgent) must be on the same release.
var (
	flowUA         = sensor.ChromeUA("")
	flowSecChUa, _ = sensor.SecChUaFor(flowUA)
)

const (
	flowAcceptLanguage = "pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7"
	flowViewport       = "2560"
	// Chrome 157 ships JPEG-XL and advertises image/jxl in the navigation Accept. Clients that send a 157
	// user-agent without image/jxl are a cheap wave-filter signal — the 11-18 real-Chrome vs ours diff confirmed
	// real Chrome always carries it. Keep this list in Chrome 157's exact order.
	flowAcceptNav      = "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"
	flowAccounts       = "https://accounts.zalando.com"
	flowFastInitAbck   = "0~-1~-1~-1~-1"
)

type flowConfig struct {
	sensor, sbsd string // "ours" | "bypass"
	alternate    bool   // alternate the sensor provider per flow, starting with --sensor
	altSbsd      bool   // alternate the SBSD provider per flow, starting with --sbsd
	// sbsdLso writes bm_lso before the first SBSD post, as the real SBSD script does at init (B3a, 10-14: NH()
	// runs when bm_lso is absent and bm_so/sbsd_o present, before the script's own POST). Without it bm_lso
	// first appears after the first sensor post, so every SBSD POST we send lacks it.
	sbsdLso bool
	// sbsdCfi: our SBSD bodies' checksum pair (sbsd_cfi.go). "" = the server's default (on), "on"/"off" send cfi,
	// "alt" = odd flows on, even flows off — the A/B for "are recomputed checksums enough".
	sbsdCfi      string
	// sbsdTmpl: the template our SBSD bodies are made from (Plan v5 S5). "" / "stored" = the store's (bypass-learned),
	// "static" = learned from the script alone, "alt" = odd flows static, even flows stored.
	sbsdTmpl     string
	exp          string // experiment arm for our sensors (sensor/experiment.go); "" = the server's default
	expAlt       []string
	saveDir      string   // --save-sensors: every accounts sensor post (wire, _abck after, key) + the script
	logPath      string         // --log: everything the run prints, also written to this file
	proxies      *flowProxyPool // --proxy-list: one exit IP per flow, handed out round robin
	flows        int
	parallel     int           // --parallel: flows in flight at once (1 = one after another, as before)
	stagger      time.Duration // --stagger: gap between the parallel workers' first flows
	anchor       bool // ours: send anchorMs = the sensor script GET
	anchorAlt    bool // --anchor alt: odd flows send anchorMs, even flows do not
	sbsdLevel    int
	retries      int
	delay        time.Duration // pause before the lookup, the app's z.Delay
	pause        time.Duration // between flows
	gofastURL    string
	bypassURL    string
	bypassKey    string
	proxy        string
	email        string
	country      string
	verbose      bool
	stamp        string // when the run started: the akm run ids of its flows are flow-<stamp>-<n>
	akmKey       string // --akm-key: the key a hosted gofast (akm) admits callers by
	canary       bool   // --canary: the runs are filed as mode "canary" (the Overview's health panel)
	// submitSensor: "on" posts a submit-flagged sensor (f3 16384) before username-lookup, as Chrome does; "alt" =
	// odd flows on, even off; "" / "off" = not.
	submitSensor string
	// www: run the shop pages first (scripts, consents, /nike/, their SBSD + sensors) as the app does. Off by
	// default since 10-30: the flow GETs only the homepage (for the frsx xsrf cookie) and goes straight to POST
	// /sso/login, so the www SBSD and sensors are no longer on the path to username-lookup.
	www bool
	// entry: how the flow reaches the login page. "" (default) = GET the homepage for frsx then POST /sso/login.
	// "orders" = start at www.zalando.<cc>/myaccount/orders/ as a deep link (sec-fetch-site: none) and follow the
	// redirect chain Zalando issues for a logged-out user straight to accounts.../authenticate — no homepage, no
	// /sso/login, no frsx. The minimal path to the lookup: just the 2 SBSD + 3 sensor posts and one lookup.
	entry string
	// warmCookies: before any request, seed the accounts.zalando.com jar with the first-party client cookies a
	// real returning browser always carries but a cold headless flow never does: _ga, _ga_<id>, FPID,
	// X-Zalando-Client-Id, g_state, _gcl_au. Captured from a real-Chrome HAR (mainbrowserflow.har), whose lookup
	// 200s during the same wave that 403s our cold jar. These are client-generated (random id + aged timestamp),
	// not server-session tokens, so they are safe to synthesize. Default off so it is a clean A/B on lookup status.
	warmCookies bool
	// lookupNoAbck: expire _abck from the jar right before username-lookup, so the call rides zsso+csrf only.
	// 2026-11-21 (powhttp replay, in-wave): a harvested real-browser jar 403s the lookup WHEN _abck is present
	// (the replayed/low-trust _abck is itself halted), but 200s once _abck is dropped and only zsso+csrf remain.
	// Our cold flow ships its own minted _abck → halted the same way. This tests whether dropping it rides the
	// live zsso the /authenticate hops already gave us. Default off so it is a clean A/B on lookup status.
	lookupNoAbck bool
	// injectZsso / injectCsrf: seed a harvested real-browser zsso (and matching csrf-token) into the
	// accounts.zalando.com jar right before username-lookup. zsso is a server-minted JWE we cannot forge, so the
	// only way to test "does a trusted zsso pass our session in-wave?" is to inject a real one. Pair with
	// --lookup-no-abck (the replay showed a present _abck halts; zsso+csrf alone passes).
	injectZsso string
	injectCsrf string
	// warmPages: before ssoLogin, browse this many extra www.zalando.pl pages (with sensors + a realistic dwell
	// between them) to accumulate _abck/device trust, the way a real shopper does before logging in. 2026-11-21:
	// a cold browser straight to the lookup 403s in-wave, but one that BROWSES first passes => the wave gates on
	// session warmth. Our flow goes straight (homepage + /nike/ only). Needs --www. --warm N.
	warmPages int
	// otp: after a username-lookup that answers "login" (a real account), request the e-mail one-time code by
	// POSTing /api/sso/authentications/passcode, and report whether Akamai sent it or halted it. The flow's own
	// (passing) session is the test: the app halts here (edge_error halt) with a thin/retried session, so this
	// asks whether a clean flow session gets the code where the app does not. Needs real accounts (--emails).
	otp bool
	// emails: real accounts drawn one per flow (round robin) instead of the random "registration" address, so the
	// lookup answers "login" and the otp step has something to request. Loaded from --emails <file>.
	emails []string
	// emailOffset: where in `emails` flow 1 starts. Lets several runs shard the same file without overlap, so
	// the first `gofast flow --flows 10 --emails emails.txt` uses emails[0..9] and a parallel
	// `gofast flow --flows 10 --emails emails.txt --email-offset 10` uses emails[10..19]. Default 0.
	emailOffset int
	// gtmSensor: before the lookup, also feed the SECOND Akamai sensor that real Chrome runs inside Google's GTM
	// service-worker iframe (flow_gtm.go). Under a wave every headless path 403s the lookup while real Chrome passes;
	// this is the one signal we don't send. "on" = every flow feeds it; "alt" = odd flows feed, even flows don't, so
	// ONE run during a wave is a clean A/B (the totals split "/gtm" vs "/no-gtm"); "" = off.
	gtmSensor string
	// pixelProvider: the /akam/13/pixel_<id> POST real Chrome fires between sensor_1 and the first SBSD (2026-11-18
	// live capture). gofast has no offline pixel generator, so the body comes from Hyper Solutions. "off" (the
	// default) skips the POST — our old behaviour; "hyper" posts via sensor.GenerateHyperPixel and needs
	// HYPER_API_KEY; "alt" = odd flows post (one run = a clean A/B, totals split "/pixel" vs "/no-pixel").
	pixelProvider string
}

func runFlow(args []string) error {
	// BYPASS_API_KEY, AKM_REMOTE, AKM_KEY: from .env in the working folder, else the local install's akm\.env
	// (the repo layout); the real environment wins
	for _, f := range []string{".env", filepath.Join("akm", ".env")} {
		if _, err := os.Stat(f); err == nil {
			if err := config.LoadDotEnv(f); err != nil {
				return fmt.Errorf("flow: %s: %w", f, err)
			}
			break
		}
	}
	gofastURL := "http://127.0.0.1:18080" // serve.ps1's port; 8080 is held by another program on the dev PC
	if v := config.Get("AKM_REMOTE"); v != "" {
		gofastURL = strings.TrimRight(v, "/")
	}
	cfg := flowConfig{
		sensor: "ours", sbsd: "ours", flows: 1, parallel: 1, stagger: 2 * time.Second, anchor: true, sbsdLevel: 1, retries: 3,
		delay: time.Second, pause: 5 * time.Second, gofastURL: gofastURL, akmKey: config.Get("AKM_KEY"),
		bypassURL: "https://api.bypass.fast/v1/solve/akamai", bypassKey: config.Get("BYPASS_API_KEY"), country: "pl",
		stamp: time.Now().Format("0102-150405"), pixelProvider: "off",
	}
	// --canary (Plan v6 N3): the hourly health check — 8 all-ours flows on 2 workers, filed on akm as mode "canary",
	// so the Overview shows the pass rate per step. Later flags still override these defaults.
	for _, a := range args {
		if a == "--canary" {
			cfg.canary, cfg.sensor, cfg.sbsd, cfg.flows, cfg.parallel = true, "ours", "ours", 8, 2
		}
	}
	val := func(i *int) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("flow: %s needs a value", args[*i])
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		var v string
		var err error
		switch a {
		case "--alternate":
			cfg.alternate = true
			continue
		case "--alternate-sbsd":
			cfg.altSbsd = true
			continue
		case "--sbsd-lso":
			cfg.sbsdLso = true
			continue
		case "--canary":
			continue // applied above
		case "--www":
			cfg.www = true
			continue
		case "--otp":
			cfg.otp = true
			continue
		case "--warm-cookies":
			cfg.warmCookies = true
			continue
		case "--lookup-no-abck":
			cfg.lookupNoAbck = true
			continue
		case "-v", "--verbose":
			cfg.verbose = true
			continue
		}
		if v, err = val(&i); err != nil {
			return err
		}
		switch a {
		case "--sensor":
			cfg.sensor = v
		case "--sbsd":
			cfg.sbsd = v
		case "--flows":
			cfg.flows, err = strconv.Atoi(v)
		case "--parallel":
			if cfg.parallel, err = strconv.Atoi(v); err == nil && (cfg.parallel < 1 || cfg.parallel > 10) {
				// More sessions in flight send one fingerprint faster; the 10-11 decay was keyed on something
				// constant in our posts. Up to 5 matched the sequential rounds; 6..10 is the load test (10-17).
				err = fmt.Errorf("want 1..10")
			}
		case "--stagger":
			cfg.stagger, err = time.ParseDuration(v)
		case "--anchor":
			cfg.anchor = v != "off"
			cfg.anchorAlt = v == "alt"
		case "--entry":
			if cfg.entry = v; v != "orders" && v != "sso" && v != "" {
				err = fmt.Errorf("want orders or sso")
			}
		case "--sbsd-level":
			cfg.sbsdLevel, err = strconv.Atoi(v)
		case "--sbsd-cfi":
			if cfg.sbsdCfi = v; v != "on" && v != "off" && v != "alt" {
				err = fmt.Errorf("want on, off or alt")
			}
		case "--sbsd-template":
			if cfg.sbsdTmpl = v; v != "static" && v != "stored" && v != "alt" {
				err = fmt.Errorf("want static, stored or alt")
			}
		case "--retries":
			cfg.retries, err = strconv.Atoi(v)
		case "--delay":
			cfg.delay, err = time.ParseDuration(v)
		case "--pause":
			cfg.pause, err = time.ParseDuration(v)
		case "--gofast":
			cfg.gofastURL = strings.TrimRight(v, "/")
		case "--bypass-url":
			cfg.bypassURL = v
		case "--bypass-key":
			cfg.bypassKey = v
		case "--akm-key":
			cfg.akmKey = v
		case "--submit-sensor":
			if cfg.submitSensor = v; v != "on" && v != "off" && v != "alt" {
				err = fmt.Errorf("want on, off or alt")
			}
		case "--gtm-sensor":
			// "on" = every flow feeds the GTM-iframe 2nd sensor; "alt" = odd flows feed (one run = a clean A/B)
			if cfg.gtmSensor = v; v == "off" {
				cfg.gtmSensor = ""
			} else if v != "on" && v != "alt" {
				err = fmt.Errorf("want on, alt or off")
			}
		case "--pixel-provider":
			// "off" skips the pixel POST (the default); "hyper" calls sensor.GenerateHyperPixel (needs
			// HYPER_API_KEY); "alt" = odd flows post, even flows don't — one run is an A/B (totals split
			// "/pixel" vs "/no-pixel").
			if cfg.pixelProvider = v; v == "" || v == "off" {
				cfg.pixelProvider = "off"
			} else if v != "hyper" && v != "alt" {
				err = fmt.Errorf("want off, hyper or alt")
			}
		case "--chrome":
			// the Chrome major the flow presents (UA, Sec-CH-UA, the sensors' UA-CH); default sensor.ChromeMajor
			ua := sensor.ChromeUA(v)
			if !sensor.KnownChromeUACH(ua) {
				err = fmt.Errorf("no UA-CH profile for Chrome %s (sensor/poolinject.go chromeUACH)", v)
			} else {
				flowUA = ua
				flowSecChUa, _ = sensor.SecChUaFor(ua)
			}
		case "--proxy":
			cfg.proxy = v
		case "--inject-zsso":
			cfg.injectZsso = v
		case "--inject-csrf":
			cfg.injectCsrf = v
		case "--warm":
			if cfg.warmPages, err = strconv.Atoi(v); err != nil {
				return fmt.Errorf("--warm %s: want an integer", v)
			}
		case "--email":
			cfg.email = v
		case "--emails":
			// a file of real accounts (one e-mail per line), drawn one per flow for the otp step
			raw, rerr := os.ReadFile(v)
			if rerr != nil {
				return fmt.Errorf("--emails %s: %w", v, rerr)
			}
			for _, ln := range strings.Split(string(raw), "\n") {
				if ln = strings.TrimSpace(ln); ln != "" && !strings.HasPrefix(ln, "#") {
					cfg.emails = append(cfg.emails, ln)
				}
			}
			if len(cfg.emails) == 0 {
				return fmt.Errorf("--emails %s: no addresses", v)
			}
		case "--email-offset":
			cfg.emailOffset, err = strconv.Atoi(v)
			if err != nil || cfg.emailOffset < 0 {
				return fmt.Errorf("--email-offset: expected a non-negative integer, got %q", v)
			}
		case "--country":
			cfg.country = v
		case "--exp":
			cfg.exp = v
		case "--exp-alt":
			// "a|b": odd flows take arm a, even flows arm b. An empty side is the default arm ("|perf_draw").
			cfg.expAlt = strings.Split(v, "|")
			if len(cfg.expAlt) != 2 {
				err = fmt.Errorf(`want two arms separated by "|", e.g. "|perf_draw" or "perf_draw|perf_draw,tst_ratio"`)
			}
		case "--save-sensors":
			cfg.saveDir = v
		case "--log":
			cfg.logPath = v
		case "--proxy-list":
			// A file with one proxy URL per line (http://user:pass@host:port); blank lines and # comments are
			// skipped. Flow n uses line (n-1) % count, so every flow can leave through its own exit IP.
			var raw []byte
			if raw, err = os.ReadFile(v); err == nil {
				cfg.proxies = &flowProxyPool{dead: map[int]bool{}}
				for _, ln := range strings.Split(string(raw), "\n") {
					if ln = strings.TrimSpace(ln); ln != "" && !strings.HasPrefix(ln, "#") {
						cfg.proxies.urls = append(cfg.proxies.urls, proxyLineURL(ln))
					}
				}
				if len(cfg.proxies.urls) == 0 {
					err = fmt.Errorf("no proxies in the file")
				}
				// Shuffled once per run: taken in file order, flow n got line ~n, so under --alternate every
				// odd line went to one arm and every even line to the other, run after run (e2e-5: the www hard
				// challenge came up 5/9 ours vs 0/10 bypass, served before any SBSD or sensor post, so not by our bodies).
				rand.Shuffle(len(cfg.proxies.urls), func(i, j int) {
					cfg.proxies.urls[i], cfg.proxies.urls[j] = cfg.proxies.urls[j], cfg.proxies.urls[i]
				})
			}
		default:
			return fmt.Errorf("flow: unknown flag %q (see the comment at the top of flow.go)", a)
		}
		if err != nil {
			return fmt.Errorf("flow: %s %q: %w", a, v, err)
		}
	}
	// Both --sensor and --sbsd accept "hyper" (Hyper Solutions' /v2/sensor and /sbsd — wave/A/B debug arms
	// like --pixel-provider hyper). A fair ours-vs-Hyper A/B names the SAME provider for both and alternates
	// both: `--sensor hyper --sbsd hyper --alternate --alternate-sbsd`.
	if cfg.sensor != "ours" && cfg.sensor != "bypass" && cfg.sensor != "hyper" {
		return fmt.Errorf("flow: --sensor %q: want ours, bypass or hyper", cfg.sensor)
	}
	if cfg.sbsd != "ours" && cfg.sbsd != "bypass" && cfg.sbsd != "hyper" {
		return fmt.Errorf("flow: --sbsd %q: want ours, bypass or hyper", cfg.sbsd)
	}
	// --alternate with --alternate-sbsd is one switch, not two: both flip on even flows, so the arms are
	// "sensor+SBSD ours" vs "sensor+SBSD bypass" (Track C) when --sensor and --sbsd name the same provider.
	both := cfg.alternate && cfg.altSbsd
	if both && cfg.sensor != cfg.sbsd {
		return fmt.Errorf("flow: --alternate with --alternate-sbsd needs --sensor and --sbsd to name the same provider")
	}
	alts := 0
	for _, on := range []bool{cfg.alternate || cfg.altSbsd, cfg.anchorAlt, cfg.expAlt != nil, cfg.sbsdCfi == "alt", cfg.sbsdTmpl == "alt", cfg.submitSensor == "alt", cfg.pixelProvider == "alt"} {
		if on {
			alts++
		}
	}
	if alts > 1 {
		return fmt.Errorf("flow: --alternate, --alternate-sbsd, --exp-alt, --anchor alt, --sbsd-cfi alt and --pixel-provider alt each alternate per flow; use one at a time")
	}
	for _, arm := range append([]string{cfg.exp}, cfg.expAlt...) {
		if _, unknown := sensor.NormalizeExperiment(arm); len(unknown) > 0 {
			return fmt.Errorf("flow: unknown experiment toggle(s) %v (see sensor/experiment.go)", unknown)
		}
		// An --exp REPLACES the default arm (clone_mouse_shift,grid_clone). clone_* toggles only modify
		// grid_clone, so naming one without grid_clone or a clone_pin_<n> silently runs the plain generator —
		// e2e-1 (10-14) lost a whole ours arm to `--exp clone_mouse_shift`.
		if arm != "" && strings.Contains(arm, "clone_") && !strings.Contains(arm, "grid_clone") && !strings.Contains(arm, "clone_pin_") {
			return fmt.Errorf("flow: --exp %q names clone_* toggles without grid_clone, so it would run the plain generator; "+
				"add grid_clone (the default arm is clone_mouse_shift,grid_clone — or omit --exp)", arm)
		}
	}
	if cfg.parallel > 1 && (cfg.proxies == nil || len(cfg.proxies.urls) < 2*cfg.parallel) {
		// Flows in flight must not share an exit IP, and a dead line is skipped, so ask for slack.
		return fmt.Errorf("flow: --parallel %d needs a --proxy-list with at least %d lines (one exit IP per flow in flight, plus spares)",
			cfg.parallel, 2*cfg.parallel)
	}
	// bypass.fast is reached when an arm is "bypass": named directly, or produced by --alternate (ours<->bypass)
	// / --alternate-sbsd (ours<->bypass). A hyper arm's counterpart under alternation is ours (not bypass), so
	// `--sensor hyper [--sbsd hyper] --alternate [--alternate-sbsd]` needs no bypass key.
	usesBypass := cfg.sensor == "bypass" || cfg.sbsd == "bypass" ||
		(cfg.alternate && cfg.sensor != "hyper") || (cfg.altSbsd && cfg.sbsd != "hyper")
	if usesBypass && cfg.bypassKey == "" {
		return fmt.Errorf("flow: bypass.fast is used but no key: pass --bypass-key or set BYPASS_API_KEY")
	}
	// --sensor hyper / --sbsd hyper call Hyper Solutions' /v2/sensor and /sbsd; without a key every call 401s and
	// the Hyper arm is indistinguishable from an unreachable network. Refuse before any flow runs (same rule as
	// --pixel-provider hyper).
	if (cfg.sensor == "hyper" || cfg.sbsd == "hyper") && config.Get("HYPER_API_KEY") == "" {
		return fmt.Errorf("flow: --sensor/--sbsd hyper needs HYPER_API_KEY in the environment (or .env / akm/.env)")
	}
	// --pixel-provider hyper calls Hyper Solutions' /pixel; without a key every POST would 401 and the
	// A/B's "hyper" arm would be indistinguishable from an unreachable network. Refuse before any flow runs.
	if (cfg.pixelProvider == "hyper" || cfg.pixelProvider == "alt") && config.Get("HYPER_API_KEY") == "" {
		return fmt.Errorf("flow: --pixel-provider %s needs HYPER_API_KEY in the environment (or .env / akm/.env)", cfg.pixelProvider)
	}

	if cfg.logPath != "" {
		stop, err := flowTeeStdout(cfg.logPath)
		if err != nil {
			return fmt.Errorf("flow: --log: %w", err)
		}
		defer stop()
		fmt.Printf("gofast flow %s  (%s)\n", strings.Join(args, " "), time.Now().Format(time.RFC3339))
	}
	fmt.Printf("gofast flow: %d flow(s) x%d parallel, sensor=%s%s sbsd=%s%s(level %d) anchor=%v exp=%q exp-alt=%q pixel=%s proxy=%q gofast=%s\n",
		cfg.flows, cfg.parallel, cfg.sensor, map[bool]string{true: " (alternating)"}[cfg.alternate], cfg.sbsd,
		map[bool]string{true: " (alternating)"}[cfg.altSbsd], cfg.sbsdLevel, cfg.anchor, cfg.exp, cfg.expAlt, cfg.pixelProvider, cfg.proxy, cfg.gofastURL)
	if cfg.sensor == "ours" || cfg.sbsd == "ours" || cfg.alternate || cfg.altSbsd {
		if err := flowCheckServer(&cfg); err != nil {
			return err
		}
	}

	sessions := make([]*clearSession, cfg.flows)
	if cfg.parallel <= 1 {
		for n := 1; n <= cfg.flows; n++ {
			s, err := cfg.runOne(n, os.Stdout)
			if err != nil {
				return err
			}
			sessions[n-1] = s
			if n < cfg.flows && cfg.pause > 0 {
				time.Sleep(cfg.pause)
			}
		}
	} else {
		sessions = cfg.runParallel()
	}
	var done []*clearSession
	for _, s := range sessions {
		if s != nil {
			done = append(done, s)
		}
	}
	printClearTotals(done)
	return nil
}

// runParallel runs the flows on cfg.parallel workers. Flow numbers are handed out in order, so the flows in
// flight at any moment are neighbours — under --alternate both arms share the same minutes, and a bad proxy
// hour hits both. Each flow's printout is buffered and printed whole when it ends, so --log stays readable.
func (cfg *flowConfig) runParallel() []*clearSession {
	sessions := make([]*clearSession, cfg.flows)
	jobs := make(chan int)
	var wg sync.WaitGroup
	var printMu sync.Mutex
	say := func(b []byte) {
		printMu.Lock()
		os.Stdout.Write(b)
		printMu.Unlock()
	}
	for w := 0; w < cfg.parallel; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			if w > 0 && cfg.stagger > 0 {
				time.Sleep(time.Duration(w)*cfg.stagger + time.Duration(rand.Int63n(int64(cfg.stagger)/2+1)))
			}
			for n := range jobs {
				say([]byte(fmt.Sprintf("--- flow %d/%d started (worker %d) %s\n", n, cfg.flows, w+1, time.Now().Format("15:04:05"))))
				var buf bytes.Buffer
				s, err := cfg.runOne(n, &buf)
				if err != nil {
					fmt.Fprintf(&buf, "\n=== flow %d/%d  NOT RUN: %v\n", n, cfg.flows, err)
				}
				say(buf.Bytes())
				sessions[n-1] = s
				if cfg.pause > 0 {
					time.Sleep(cfg.pause)
				}
			}
		}(w)
	}
	for n := 1; n <= cfg.flows; n++ {
		jobs <- n
	}
	close(jobs)
	wg.Wait()
	return sessions
}

// runOne runs flow n and writes its timeline and session row to out. The error is a setup failure (no TLS
// client, no live proxy left); a flow that fails on the site still returns its session.
func (cfg *flowConfig) runOne(n int, out io.Writer) (*clearSession, error) {
	prov := cfg.sensor
	if cfg.alternate && n%2 == 0 {
		// The "other" arm --alternate flips to: ours<->bypass, and hyper's counterpart is ours (so
		// `--sensor hyper --alternate` is a clean ours-vs-Hyper clearing A/B, odd flows Hyper, even ours).
		prov = map[string]string{"ours": "bypass", "bypass": "ours", "hyper": "ours"}[cfg.sensor]
	}
	proxy, line := cfg.proxy, -1
	if cfg.proxies != nil {
		if line, proxy = cfg.proxies.take(); line < 0 {
			return nil, fmt.Errorf("every proxy in the list died at ipify")
		}
	}
	// The proxy check below logs before the flow's header exists; hold it and print it under the header.
	var vet bytes.Buffer
	r, err := newFlowRun(cfg, n, prov, proxy, &vet)
	if err != nil {
		cfg.proxies.release(line)
		return nil, err
	}
	// A proxy that fails the ipify check is dead before any site traffic, whatever the provider. Without
	// this, a dead line N in the list failed flow N every run, and under --alternate that is always the
	// same arm: proxies.txt line 5 cost "ours" flow 5 in pin-3, pin-4 and pin-5 (400 at 0.07 s).
	if cfg.proxies != nil && len(cfg.proxies.urls) > 1 {
		for tries := 0; tries < 5; tries++ {
			r.start = time.Now() // logf stamps against it; run() restarts it
			perr := r.publicIP()
			if perr == nil {
				break
			}
			fmt.Fprintf(&vet, "  flow %d: proxy line %d dead at ipify (%v) — moving to the next proxy\n", n, line+1, perr)
			cfg.proxies.kill(line)
			if line, proxy = cfg.proxies.take(); line < 0 {
				out.Write(vet.Bytes())
				return nil, fmt.Errorf("every proxy in the list died at ipify")
			}
			if r, err = newFlowRun(cfg, n, prov, proxy, &vet); err != nil {
				out.Write(vet.Bytes())
				cfg.proxies.release(line)
				return nil, err
			}
		}
	}
	defer cfg.proxies.release(line)
	r.anchor = cfg.anchor && !(cfg.anchorAlt && n%2 == 0)
	r.submitSensor = cfg.submitSensor == "on" || (cfg.submitSensor == "alt" && n%2 == 1)
	if cfg.altSbsd && n%2 == 0 {
		// hyper's counterpart is ours, so `--sbsd hyper --alternate-sbsd` alternates hyper/ours (paired with
		// --sensor hyper --alternate, that is the full-provider ours-vs-Hyper A/B).
		r.sbsdProv = map[string]string{"ours": "bypass", "bypass": "ours", "hyper": "ours"}[cfg.sbsd]
	}
	switch cfg.sbsdCfi {
	case "on", "off":
		r.sbsdCfi = cfg.sbsdCfi
	case "alt":
		r.sbsdCfi = map[bool]string{true: "on", false: "off"}[n%2 == 1]
	}
	switch cfg.sbsdTmpl {
	case "static", "stored":
		r.sbsdTmpl = cfg.sbsdTmpl
	case "alt":
		r.sbsdTmpl = map[bool]string{true: "static", false: "stored"}[n%2 == 1]
	}
	if cfg.expAlt != nil {
		r.exp, _ = sensor.NormalizeExperiment(cfg.expAlt[(n-1)%2])
	} else {
		r.exp, _ = sensor.NormalizeExperiment(cfg.exp)
	}
	fmt.Fprintf(out, "\n=== flow %d/%d  sensor=%s sbsd=%s anchor=%v exp=%q email=%s proxy-line=%d\n", n, cfg.flows, prov, r.sbsdProv, r.anchor, r.exp, r.email, line+1)
	out.Write(vet.Bytes())
	r.out = out
	if ferr := r.run(); ferr != nil {
		r.logf("FLOW FAILED: %v", ferr)
	}
	s := r.session()
	fprintSessions(out, fmt.Sprintf("flow %d", n), []*clearSession{s}, false)
	r.reportToAkm(s)
	return s, nil
}

// flowProxyPool hands out --proxy-list lines round robin, one per flow. A line that dies at the ipify check is
// never handed out again, and a line in use by a running flow is not handed to another (--parallel), so two
// flows in flight never share an exit IP. Sequentially this is the old order: flow n gets the line after
// flow n-1's.
type flowProxyPool struct {
	mu   sync.Mutex
	urls []string
	next int
	dead map[int]bool
	busy map[int]bool
}

// take returns the next live, idle line and its URL, or -1 when every line is dead.
func (p *flowProxyPool) take() (int, string) {
	for {
		p.mu.Lock()
		if p.busy == nil {
			p.busy = map[int]bool{}
		}
		live := 0
		for i := 0; i < len(p.urls); i++ {
			j := (p.next + i) % len(p.urls)
			if p.dead[j] {
				continue
			}
			live++
			if !p.busy[j] {
				p.next = j + 1
				p.busy[j] = true
				p.mu.Unlock()
				return j, p.urls[j]
			}
		}
		p.mu.Unlock()
		if live == 0 {
			return -1, ""
		}
		time.Sleep(time.Second) // every live line is in use: wait for a flow to finish
	}
}

func (p *flowProxyPool) release(i int) {
	if p == nil || i < 0 {
		return
	}
	p.mu.Lock()
	delete(p.busy, i)
	p.mu.Unlock()
}

func (p *flowProxyPool) kill(i int) {
	if p == nil || i < 0 {
		return
	}
	p.mu.Lock()
	p.dead[i] = true
	delete(p.busy, i)
	p.mu.Unlock()
}

// flowTeeStdout copies everything printed to stdout into path as well, until stop is called: the per-flow
// timelines (FLOW FAILED causes, every SBSD bm_sc) exist nowhere else, and six runs lost them to the terminal.
func flowTeeStdout(path string) (stop func(), err error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		f.Close()
		return nil, err
	}
	orig := os.Stdout
	os.Stdout = pw
	done := make(chan struct{})
	go func() {
		io.Copy(io.MultiWriter(orig, f), pr)
		close(done)
	}()
	return func() {
		pw.Close()
		<-done
		os.Stdout = orig
		f.Close()
	}, nil
}

// flowCheckServer makes sure --gofast is a gofast server and records which binary it is, next to the
// results. Anything else listening on the port is an error, not a warning: on 2026-10-04 Apache (httpd) held
// 0.0.0.0:8080 while gofast held only [::]:8080, so 127.0.0.1:8080 answered every /sensor with Apache's 404.
func flowCheckServer(cfg *flowConfig) error {
	resp, err := stdhttp.Get(cfg.gofastURL + "/healthz")
	if err != nil {
		return fmt.Errorf("flow: %s/healthz: %v (is `gofast serve` running there?)", cfg.gofastURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "ok" {
		return fmt.Errorf("flow: %s is not a gofast server (/healthz answered %d %.80q). Another program holds the port: "+
			"start serve on a free one (`gofast serve --addr 127.0.0.1:18080`) and pass --gofast http://127.0.0.1:18080",
			cfg.gofastURL, resp.StatusCode, body)
	}
	build := resp.Header.Get("X-Gofast-Build")
	if build == "" {
		fmt.Printf("gofast flow: WARNING: %s is a gofast binary older than the build stamp — rebuild it before a measured run\n", cfg.gofastURL)
		return nil
	}
	fmt.Printf("gofast flow: server build %s\n", build)
	if strings.Contains(build, "STALE") {
		fmt.Println("gofast flow: WARNING: the server binary is older than its source — rebuild it before a measured run")
	}
	// Refuse an arm the server does not know: it answers the first /sensor with 400 and every flow of that arm
	// dies before accounts (10-11 and 10-12: an exp7 server fed pool_* and mouse60 arms, 25 flows lost).
	known := map[string]bool{}
	for _, n := range strings.Split(resp.Header.Get("X-Gofast-Experiments"), ",") {
		known[n] = true
	}
	for _, arm := range append([]string{cfg.exp}, cfg.expAlt...) {
		for _, t := range strings.Split(arm, ",") {
			t = strings.TrimSpace(t)
			if strings.HasPrefix(t, "clone_pin_") && known["clone_pin_<n>"] {
				continue
			}
			if t != "" && t != "none" && !known[t] {
				return fmt.Errorf("flow: the server at %s (build %s) does not know the experiment toggle %q — restart it with the newest gofast-exp*.exe",
					cfg.gofastURL, build, t)
			}
		}
	}
	return nil
}

// flowRun is one fresh flow: its own TLS client and cookie jar, like one app task.
type flowRun struct {
	cfg        *flowConfig
	n          int
	sensorProv string
	sbsdProv   string // "ours" | "bypass" for this flow (see --alternate-sbsd)
	sbsdCfi    string // "on" | "off" | "" (server default) for our SBSD bodies (see --sbsd-cfi)
	sbsdTmpl   string // "static" | "stored" | "" for our SBSD bodies (see --sbsd-template)
	exp        string // this flow's experiment arm for our sensors (normalised; "" = default)
	expServed  string // the arm the server actually built the accounts posts with (from the context)
	sensorKey  int    // transpose key of our posts (from the context), for --save-sensors
	clone      int    // 1 + the grid_pool session our accounts posts replay (0 = none), from the context
	fallback   int    // accounts posts that asked for grid_clone but came from the generator
	sbsdWWW    string // bm_sc state after the first www challenge POST: "2" accepted, "3" refused, "-" none set
	anchor     bool   // this flow sends anchorMs (see --anchor)
	// submitSensor posts a sensor flagged as a form submit (f3 16384) right before username-lookup (see
	// --submit-sensor); trigger is the flag the sensor being built carries.
	submitSensor bool
	trigger      string
	sbsdSaved    []harEntryOut // --save-sensors: this flow's SBSD script GETs + POSTs, written as sbsd.har
	email      string
	runID      string    // the akm run this flow's calls are filed under (X-Akm-Run)
	out        io.Writer // this flow's printout: stdout, or a buffer printed whole when the flow ends (--parallel)
	c          tls_client.HttpClient
	api        *stdhttp.Client // solver calls
	start      time.Time

	ip, origin, domain, pageURL string
	xsrf, csrf, flowID          string

	sensorURL, sensorScript string
	sensorScriptAt          time.Time
	sensorCtx, fastSession  string
	fastScriptID            string
	posts                   int
	ctxPage                 string

	sbsdURL, sbsdV, sbsdScript string
	sbsdSolvedFor              string
	pixelURL                   string
	// pixelScript is the body of the /akam/13/<id> script, kept so flow_pixel.go parses the script var once
	// and feeds Hyper's /pixel; pixelHTMLVar is the `bazadebezolkohpepadr="(\d+)"` integer the page HTML
	// writes before the pixel script tag. Both are only read when --pixel-provider hyper is on.
	pixelScript  string
	pixelHTMLVar string
	// fedPixel: this flow posted the Hyper-generated /akam/13/pixel_<id> body on at least one host;
	// labels the arm under --pixel-provider alt ("/pixel" vs "/no-pixel", like gtm). pixelPostedHost is
	// the per-host dedup so a lookup-retry's second solveAkamai does not fire the pixel twice.
	fedPixel        bool
	pixelPostedHost map[string]bool

	// results
	accounts  bool
	ver       string
	abck      []string
	timeline  []string
	firstPost time.Time
	gap       time.Duration
	sbsdWho   map[string]int
	lookups   []int
	otp       []int // --otp: status of each /api/sso/authentications/passcode (OTP request); 200/201 = sent
	fedGtm    bool  // this flow fed the GTM-iframe second sensor (see --gtm-sensor); labels the arm under "alt"
}

// proxyLineURL accepts a proxy as a URL (http://user:pass@host:port) or in the providers' export format
// host:port:user:pass (PacketStream and most residential dashboards), and returns the URL.
func proxyLineURL(ln string) string {
	if strings.Contains(ln, "://") {
		return ln
	}
	if f := strings.SplitN(ln, ":", 4); len(f) == 4 {
		return "http://" + url.UserPassword(f[2], f[3]).String() + "@" + f[0] + ":" + f[1]
	}
	return "http://" + ln
}

func newFlowRun(cfg *flowConfig, n int, sensorProv, proxy string, out io.Writer) (*flowRun, error) {
	jar, _ := cookiejar.New(nil)
	opts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(30),
		tls_client.WithClientProfile(profiles.Chrome_157),
		tls_client.WithCookieJar(jar),
		tls_client.WithRandomTLSExtensionOrder(),
		tls_client.WithNotFollowRedirects(),
	}
	// The site traffic goes through this flow's proxy (--proxy-list rotates it); the solver calls below keep
	// --proxy (powhttp, for the HAR) or go direct, so a residential IP is never spent on localhost/bypass.fast.
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy), tls_client.WithInsecureSkipVerify())
	}
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return nil, fmt.Errorf("flow: tls client: %w", err)
	}
	if cfg.warmCookies {
		flowSeedWarmCookies(c)
	}
	tr := &stdhttp.Transport{Proxy: nil}
	if cfg.proxy != "" {
		if pu, err := url.Parse(cfg.proxy); err == nil {
			// explicit ProxyURL also proxies localhost, so the local solver calls land in the HAR too
			tr.Proxy = stdhttp.ProxyURL(pu)
		}
	}
	email := cfg.email
	if len(cfg.emails) > 0 {
		// Real accounts, one per flow. `--email-offset K` shifts the starting index so parallel runs can
		// shard the same file without overlap: run A uses emails[0..flows-1], run B with --email-offset=flows
		// uses emails[flows..]. Modulo wraps if the slice would run past the file end.
		email = cfg.emails[(cfg.emailOffset+n-1)%len(cfg.emails)]
	} else if email == "" {
		email = fmt.Sprintf("%s%d@pisz.to", flowRandName(), 1000000+rand.Intn(8999999))
	}
	return &flowRun{
		cfg: cfg, n: n, sensorProv: sensorProv, sbsdProv: cfg.sbsd, email: email, c: c, out: out,
		runID:  fmt.Sprintf("flow-%s-%d", cfg.stamp, n),
		api:    &stdhttp.Client{Timeout: 6 * time.Minute, Transport: tr},
		origin: "https://www.zalando." + cfg.country, sbsdWho: map[string]int{},
		pixelPostedHost: map[string]bool{},
	}, nil
}

func flowRandName() string {
	first := []string{"Natalia", "Ewa", "Anna", "Marta", "Piotr", "Jakub", "Kamil", "Ola"}
	last := []string{"Kubiak", "Sokolowski", "Nowak", "Wisniewski", "Lewandowski", "Zielinski"}
	return first[rand.Intn(len(first))] + last[rand.Intn(len(last))]
}

func (r *flowRun) logf(format string, a ...any) {
	fmt.Fprintf(r.out, "  [%6.2fs] %s\n", time.Since(r.start).Seconds(), fmt.Sprintf(format, a...))
}

// session turns the flow's result into the row `gofast harclear` prints, so the totals are the same table.
func (r *flowRun) session() *clearSession {
	// With --anchor alt the two arms are told apart in the totals: "ours/anchor" vs "ours/none".
	arm := r.sensorProv
	if r.sensorProv == "ours" && r.cfg.anchorAlt {
		arm += map[bool]string{true: "/anchor", false: "/none"}[r.anchor]
	}
	// --exp-alt / --exp: the experiment arm; --alternate-sbsd: the SBSD provider. Both name the arm in the
	// totals so each round reads off one table.
	if r.sensorProv == "ours" && (r.cfg.expAlt != nil || r.exp != "" || r.expServed != "") {
		exp := r.expServed
		if exp == "" && len(r.abck) == 0 && r.exp != "" {
			exp = r.exp // never reached accounts: label it with the arm it asked for, not "default"
		}
		if exp == "" {
			exp = "default"
		}
		arm += "/" + exp
		if r.exp != "" && r.expServed != r.exp && len(r.abck) > 0 {
			arm += "(asked:" + r.exp + ")" // the server did not build the arm the flow asked for
		}
	}
	if r.cfg.gtmSensor == "alt" {
		arm += map[bool]string{true: "/gtm", false: "/no-gtm"}[r.fedGtm]
	}
	// --pixel-provider: "hyper" every flow gets /pixel so the whole round reads as one arm vs older
	// --pixel=off runs; "alt" splits per flow (one run = a clean A/B).
	if r.cfg.pixelProvider == "hyper" {
		arm += "/pixel"
	} else if r.cfg.pixelProvider == "alt" {
		arm += map[bool]string{true: "/pixel", false: "/no-pixel"}[r.fedPixel]
	}
	if r.cfg.altSbsd {
		arm += "/sbsd-" + r.sbsdProv
	}
	if r.cfg.sbsdCfi == "alt" {
		arm += "/cfi-" + r.sbsdCfi
	}
	if r.cfg.sbsdTmpl == "alt" {
		arm += "/tmpl-" + r.sbsdTmpl
	}
	s := &clearSession{har: "flow", idx: r.n, start: r.start, posts: r.abck, origins: map[string]int{arm: 1 + len(r.abck)},
		ver: r.ver, timeline: r.timeline, gap: r.gap, sbsd: r.sbsdWho, lookups: r.lookups, otp: r.otp,
		clone: r.clone, fallback: r.fallback, sbsdWWW: r.sbsdWWW, flow: true}
	if r.sensorProv == "ours" {
		s.anchor = map[bool]string{true: "sent", false: "none"}[r.anchor]
	}
	for i, st := range r.abck {
		if st == "0" {
			s.clearedAt = i + 1
			break
		}
	}
	return s
}

// ---- the flow (zalando/new_login.go ssoFlow) -----------------------------------------------------------

func (r *flowRun) run() error {
	r.start = time.Now()
	if r.ip == "" { // already checked when the flow loop vetted the proxy
		if err := r.publicIP(); err != nil {
			return err
		}
	}
	r.domain = r.origin
	var err error
	if r.cfg.entry == "orders" {
		// deep-link entry: /myaccount/orders/ -> follow redirects -> accounts/authenticate. No homepage, no
		// /sso/login, no frsx, no www pages. The minimal path to the lookup (2 SBSD + 3 sensor + 1 lookup).
		if err := r.enterViaOrders(); err != nil {
			return err
		}
	} else {
		// the homepage stays: it alone sets frsx, and /sso/login without its x-xsrf-token is a 401 "Xsrf Error" (10-30)
		if err := r.visitShopPage(r.origin+"/", "none", "", 0); err != nil {
			return fmt.Errorf("homepage: %w", err)
		}
		if r.xsrf, err = r.cookie(r.origin, "frsx"); err != nil {
			return err
		}
		if r.cfg.www {
			if err := r.loadPageScripts(true); err != nil {
				return err
			}
			if err := r.postConsents(); err != nil {
				return err
			}
			if err := r.visitShopPage(r.origin+"/nike/", "same-origin", r.origin+"/", 0); err != nil {
				return fmt.Errorf("/nike/: %w", err)
			}
			if err := r.loadPageScripts(false); err != nil {
				return err
			}
			if err := r.solveAkamai(); err != nil {
				return err
			}
			if r.cfg.warmPages > 0 {
				if err := r.warmBrowse(r.cfg.warmPages); err != nil {
					return fmt.Errorf("warm browse: %w", err)
				}
			}
		}
		authorize, err := r.ssoLogin()
		if err != nil {
			return err
		}
		r.domain = flowAccounts
		r.accounts = true
		if err := r.followToAuthenticate(authorize); err != nil {
			return err
		}
	}
	if err := r.loadPageScripts(true); err != nil {
		return err
	}
	if r.csrf, err = r.cookie(flowAccounts, "csrf-token"); err != nil {
		return err
	}
	if err := r.accountsConsents(); err != nil {
		return err
	}
	for i := 1; i <= r.cfg.retries; i++ {
		if err := r.solveAkamai(); err != nil {
			return err
		}
		time.Sleep(r.cfg.delay)
		if r.submitSensor && r.sensorProv == "ours" {
			// Chrome posts one more sensor as the form is submitted, flagged 16384 (lock.har row 51, flow.har row 37)
			if _, err := r.postSensor("submit"); err != nil {
				return err
			}
		}
		// The second Akamai sensor real Chrome runs in the GTM service-worker iframe (flow_gtm.go). Fed once, after
		// the main sensors cleared _abck and right before the protected lookup, as real Chrome does. "alt" feeds
		// only odd-numbered flows so one run is an A/B (the totals split "/gtm" vs "/no-gtm"). Non-fatal.
		if i == 1 && (r.cfg.gtmSensor == "on" || (r.cfg.gtmSensor == "alt" && r.n%2 == 1)) {
			r.fedGtm = true
			if r.cfg.www {
				r.feedGtmSensor(r.origin)
			}
			r.feedGtmSensor(flowAccounts)
		}
		next, status, err := r.usernameLookup()
		r.lookups = append(r.lookups, status)
		sent := flowAbckState(r.cookieOr(flowAccounts, "_abck"))
		r.timeline = append(r.timeline, fmt.Sprintf("L%d@%s", status, sent))
		if err == nil {
			r.logf("username-lookup %d next=%q  (attempt %d)", status, next, i)
			if r.cfg.otp {
				if next != "login" {
					r.logf("otp skipped: lookup next=%q (need a real account; use --emails)", next)
				} else if st, oerr := r.requestOTP(); oerr != nil {
					r.otp = append(r.otp, st)
					r.logf("otp request failed: %v", oerr)
				} else {
					r.otp = append(r.otp, st)
					r.logf("otp SENT (passcode %d) email=%s", st, r.email)
				}
			}
			return nil
		}
		r.logf("username-lookup attempt %d/%d: %v", i, r.cfg.retries, err)
		if status != 403 && status != 429 {
			return err
		}
	}
	return fmt.Errorf("username-lookup still refused after %d attempts", r.cfg.retries)
}

func (r *flowRun) publicIP() error {
	req, _ := http.NewRequest(http.MethodGet, "https://api.ipify.org?format=json", nil)
	resp, body, err := r.do(req)
	if err != nil {
		return fmt.Errorf("ipify: %w", err)
	}
	var out struct{ IP string }
	json.Unmarshal(body, &out)
	r.ip = out.IP
	r.logf("ipify %d ip=%s", resp.StatusCode, r.ip)
	return nil
}

// flowWarmPages are www.zalando.pl brand pages a shopper would browse before logging in (brand slugs like
// /nike/ are reliably valid; category slugs vary and 404). Same-origin GETs.
var flowWarmPages = []string{
	"/nike/", "/adidas/", "/puma/", "/new-balance/", "/vans/",
	"/converse/", "/reebok/", "/tommy-hilfiger/", "/calvin-klein/", "/asics/",
}

// warmBrowse visits up to n extra www pages (each: GET page -> load its akamai scripts -> post sensors),
// dwelling a few seconds between them, to accumulate _abck/device trust before login — the "browse first" a
// real shopper does. 2026-11-21: the in-wave lookup gate is session warmth; a cold straight-to-login flow
// 403s. Pages that don't 200 (404 etc.) are skipped, not fatal. See flowConfig.warmPages. r.domain is still
// the www origin here (set before the --www block).
func (r *flowRun) warmBrowse(n int) error {
	ref := r.origin + "/nike/"
	done := 0
	for i := 0; done < n && i < len(flowWarmPages); i++ {
		page := flowWarmPages[i]
		if err := r.visitShopPage(r.origin+page, "same-origin", ref, 0); err != nil {
			r.logf("warm: skip %s (%v)", page, err)
			continue
		}
		if err := r.loadPageScripts(false); err != nil {
			r.logf("warm: scripts %s (%v)", page, err)
			continue
		}
		if err := r.solveAkamai(); err != nil {
			return err
		}
		ref = r.origin + page
		done++
		// Dwell like a human reading a page (3–8s) before the next navigation, so sensor timing looks real.
		time.Sleep(time.Duration(3000+rand.Intn(5000)) * time.Millisecond)
	}
	r.logf("warm: browsed %d page(s) before login", done)
	return nil
}

// visitShopPage loads a www page (the homepage with sec-fetch-site none, /nike/ same-origin) and reads
// its akamai script paths. An SBSD hard challenge served in its place is solved and the page loaded once
// more, as the app does.
func (r *flowRun) visitShopPage(pageURL, site, referer string, challenges int) error {
	var h http.Header
	if site == "none" {
		h = flowHeaders(
			"upgrade-insecure-requests", "1", "user-agent", flowUA, "accept", flowAcceptNav,
			"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "sec-ch-ua-platform", `"Windows"`,
			"sec-fetch-site", "none", "sec-fetch-mode", "navigate", "sec-fetch-user", "?1", "sec-fetch-dest", "document",
			"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "priority", "u=0, i")
	} else {
		h = flowHeaders(
			"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "sec-ch-ua-platform", `"Windows"`,
			"upgrade-insecure-requests", "1", "user-agent", flowUA, "accept", flowAcceptNav,
			"sec-fetch-site", site, "sec-fetch-mode", "navigate", "sec-fetch-user", "?1", "sec-fetch-dest", "document",
			"referer", referer, "accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage,
			"cookie", "", "priority", "u=0, i")
	}
	req, _ := http.NewRequest(http.MethodGet, pageURL, nil)
	req.Header = h
	resp, body, err := r.do(req)
	if err != nil {
		return err
	}
	r.logf("GET %s %d (%d bytes)", flowShortURL(pageURL), resp.StatusCode, len(body))
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if ch, ok := flowParseChallenge(body); ok {
		if challenges > 0 {
			return fmt.Errorf("still served the SBSD challenge after solving it")
		}
		r.logf("SBSD hard challenge t=%s — solving", ch.t)
		r.pageURL = pageURL
		if err := r.solveSbsdChallenge(ch); err != nil {
			return err
		}
		return r.visitShopPage(pageURL, site, referer, challenges+1)
	}
	if p, v, ok := flowParseSbsd(body); ok {
		r.sbsdURL, r.sbsdV = r.origin+p, v
	} else if r.sbsdURL == "" {
		return fmt.Errorf("no SBSD script on the page")
	}
	sp, ok := flowParseSensor(body)
	if !ok {
		return fmt.Errorf("no sensor script on the page")
	}
	r.sensorURL = r.origin + sp
	r.pixelURL = flowParsePixel(body)
	r.pixelHTMLVar = flowParsePixelHTMLVar(body)
	if strings.HasSuffix(pageURL, "/nike/") {
		if r.flowID, err = flowExtractFlowID(body); err != nil {
			return err
		}
	} else if id, err := flowExtractFlowID(body); err == nil && r.flowID == "" {
		r.flowID = id // the homepage carries one too: /sso/login without it is a 400
	}
	r.pageURL = pageURL
	return nil
}

// loadPageScripts downloads the page's akamai scripts as the browser does on load.
func (r *flowRun) loadPageScripts(pixel bool) error {
	if pixel && r.pixelURL != "" {
		body, err := r.getScript(r.pixelURL, false)
		if err != nil {
			return fmt.Errorf("pixel script: %w", err)
		}
		// Keep the script body around only when --pixel-provider is on, so an off run allocates nothing extra.
		if r.cfg.pixelProvider != "" && r.cfg.pixelProvider != "off" {
			r.pixelScript = body
		}
	}
	body, err := r.getScript(r.sbsdURL+"?v="+r.sbsdV, false)
	if err != nil {
		return fmt.Errorf("sbsd script: %w", err)
	}
	r.sbsdScript = body
	body, err = r.getScript(r.sensorURL, true)
	if err != nil {
		return fmt.Errorf("sensor script: %w", err)
	}
	r.sensorScript, r.sensorScriptAt = body, time.Now()
	return nil
}

func (r *flowRun) getScript(u string, priority bool) (string, error) {
	kv := []string{
		"sec-ch-ua-platform", `"Windows"`, "dpr", "1", "viewport-width", flowViewport, "user-agent", flowUA,
		"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "accept", "*/*", "sec-fetch-site", "same-origin",
		"sec-fetch-mode", "no-cors", "sec-fetch-dest", "script", "referer", r.pageURL,
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "cookie", ""}
	if priority {
		// the sensor script: real Chrome 157 (browser12listopadflow.har) sends u=2 on www and u=1 on accounts,
		// not the "u=1, i" of fetch/XHR
		p := "u=2"
		if strings.HasPrefix(u, flowAccounts) {
			p = "u=1"
		}
		kv = append(kv, "priority", p)
	}
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header = flowHeaders(kv...)
	resp, body, err := r.do(req)
	if err != nil {
		return "", err
	}
	if r.cfg.verbose {
		r.logf("GET %s %d (%d bytes)", flowShortURL(u), resp.StatusCode, len(body))
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GET %s: HTTP %d", flowShortURL(u), resp.StatusCode)
	}
	return string(body), nil
}

func (r *flowRun) postConsents() error {
	req, _ := http.NewRequest(http.MethodPost, r.origin+"/api/consents", bytes.NewReader(flowInitialConsents))
	req.Header = flowHeaders(
		"content-length", "", "sec-ch-ua-platform", `"Windows"`, "viewport-width", flowViewport, "x-xsrf-token", r.xsrf,
		"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "dpr", "1", "x-usercentrics-version", "2", "user-agent", flowUA,
		"content-type", "application/json", "accept", "*/*", "origin", r.origin, "sec-fetch-site", "same-origin",
		"sec-fetch-mode", "cors", "sec-fetch-dest", "empty", "referer", r.origin+"/",
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
	resp, _, err := r.do(req)
	if err != nil {
		return fmt.Errorf("consents: %w", err)
	}
	r.logf("POST /api/consents %d", resp.StatusCode)
	if resp.StatusCode != 201 {
		return fmt.Errorf("consents: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (r *flowRun) ssoLogin() (string, error) {
	payload := "original_uri=" + url.QueryEscape(r.origin+"/nike/")
	if r.flowID != "" { // without the www pages (cfg.www off) there is no /nike/ flowId to pass on
		payload += "&original_request_id=" + url.QueryEscape(r.flowID)
	}
	payload += "&view=login"
	req, _ := http.NewRequest(http.MethodPost, r.origin+"/sso/login", strings.NewReader(payload))
	kv := []string{"content-length", "", "sec-ch-ua-platform", `"Windows"`, "viewport-width", flowViewport}
	kv = append(kv, "x-xsrf-token", r.xsrf)
	kv = append(kv,
		"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "dpr", "1", "user-agent", flowUA,
		"content-type", "application/x-www-form-urlencoded", "accept", "*/*", "origin", r.origin,
		"sec-fetch-site", "same-origin", "sec-fetch-mode", "cors", "sec-fetch-dest", "empty", "referer", r.origin+"/nike/",
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
	req.Header = flowHeaders(kv...)
	resp, body, err := r.do(req)
	if err != nil {
		return "", fmt.Errorf("/sso/login: %w", err)
	}
	r.logf("POST /sso/login %d", resp.StatusCode)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "/authorize") {
		return "", fmt.Errorf("/sso/login: HTTP %d: %.200s", resp.StatusCode, body)
	}
	return strings.TrimSpace(string(body)), nil
}

// followToAuthenticate walks /authorize -> /sso/authenticate -> /authenticate and reads the accounts page.
func (r *flowRun) followToAuthenticate(next string) error {
	first := true
	for hop := 0; hop < 6; hop++ {
		var h http.Header
		if first {
			h = flowHeaders(
				"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "sec-ch-ua-platform", `"Windows"`,
				"upgrade-insecure-requests", "1", "user-agent", flowUA, "accept", flowAcceptNav,
				"sec-fetch-site", "cross-site", "sec-fetch-mode", "navigate", "sec-fetch-user", "?1", "sec-fetch-dest", "document",
				"referer", r.origin+"/", "accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage,
				"priority", "u=0, i")
		} else {
			// Hops 2+ stay on accounts.zalando.com (302s from /authorize to /sso/authenticate to /authenticate).
			// Per Chrome's fetch spec, sec-fetch-site is recomputed per hop from the initiator's origin: once we
			// are on the final host and following a same-host 302, the next request is same-origin, not
			// cross-site. The 11-18 real-Chrome diff confirmed this. Keeping cross-site here is a cheap bot tell.
			h = flowHeaders(
				"upgrade-insecure-requests", "1", "user-agent", flowUA, "accept", flowAcceptNav,
				"sec-fetch-site", "same-origin", "sec-fetch-mode", "navigate", "sec-fetch-user", "?1", "sec-fetch-dest", "document",
				"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "sec-ch-ua-platform", `"Windows"`,
				"referer", r.origin+"/", "accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage,
				"cookie", "", "priority", "u=0, i")
		}
		first = false
		req, err := http.NewRequest(http.MethodGet, next, nil)
		if err != nil {
			return err
		}
		req.Header = h
		resp, body, err := r.do(req)
		if err != nil {
			return err
		}
		r.logf("GET %s %d", flowShortURL(next), resp.StatusCode)
		switch {
		case resp.StatusCode == 302:
			loc := resp.Header.Get("Location")
			if strings.HasPrefix(loc, "/") {
				loc = flowAccounts + loc
			}
			next = flowPreserveRequestIDPlus(loc)
			continue
		case resp.StatusCode == 200 && req.URL.Path == "/authenticate":
			return r.readAuthenticatePage(next, body)
		default:
			return fmt.Errorf("GET %s: HTTP %d", flowShortURL(next), resp.StatusCode)
		}
	}
	return fmt.Errorf("too many redirects before /authenticate")
}

// readAuthenticatePage records the accounts /authenticate page: the URL (the lookup's referer and the source of
// the zalando_client_id) and the sensor / SBSD / pixel script references parsed out of its HTML.
func (r *flowRun) readAuthenticatePage(pageURL string, body []byte) error {
	r.pageURL = pageURL
	sp, ok := flowParseSensor(body)
	if !ok {
		return fmt.Errorf("/authenticate: no sensor script")
	}
	p, v, ok := flowParseSbsd(body)
	if !ok {
		return fmt.Errorf("/authenticate: no SBSD script")
	}
	r.sensorURL, r.sbsdURL, r.sbsdV = flowAccounts+sp, flowAccounts+p, v
	r.pixelURL = flowParsePixel(body)
	r.pixelHTMLVar = flowParsePixelHTMLVar(body)
	return nil
}

// enterViaOrders reaches the login page the way a logged-out deep link does: GET www.zalando.<cc>/myaccount/orders/
// as a typed navigation (sec-fetch-site: none) and follow the redirect chain Zalando issues — through /authorize,
// /sso/authenticate — to accounts.../authenticate, with no homepage, no /sso/login and no frsx. It is the --entry
// orders path; on return the flow continues exactly as the /sso path does (loadPageScripts, consents, the posts).
func (r *flowRun) enterViaOrders() error {
	next := r.origin + "/myaccount/orders/"
	referer := ""
	prevHost := ""
	for hop := 0; hop < 10; hop++ {
		req, err := http.NewRequest(http.MethodGet, next, nil)
		if err != nil {
			return err
		}
		u := req.URL
		site := "none" // the deep link itself: typed / bookmarked, no initiator
		if prevHost != "" {
			site = "cross-site"
			if u.Host == prevHost {
				site = "same-origin"
			}
		}
		kv := []string{
			"upgrade-insecure-requests", "1", "user-agent", flowUA, "accept", flowAcceptNav,
			"sec-fetch-site", site, "sec-fetch-mode", "navigate", "sec-fetch-user", "?1", "sec-fetch-dest", "document",
			"sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "sec-ch-ua-platform", `"Windows"`,
			"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "priority", "u=0, i",
		}
		if referer != "" {
			kv = append(kv, "referer", referer)
		}
		// once on accounts.zalando.com this flow is logging in there, like the /sso path after /authorize
		if u.Host == "accounts.zalando.com" && !r.accounts {
			r.domain, r.accounts = flowAccounts, true
		}
		req.Header = flowHeaders(kv...)
		resp, body, err := r.do(req)
		if err != nil {
			return err
		}
		r.logf("GET %s %d", flowShortURL(next), resp.StatusCode)
		switch {
		case resp.StatusCode >= 301 && resp.StatusCode <= 308 && resp.StatusCode != 304:
			loc := resp.Header.Get("Location")
			if loc == "" {
				return fmt.Errorf("GET %s: %d with no Location", flowShortURL(next), resp.StatusCode)
			}
			abs, err := u.Parse(loc) // resolves absolute or relative against the current URL's host
			if err != nil {
				return fmt.Errorf("GET %s: bad Location %q: %w", flowShortURL(next), loc, err)
			}
			prevHost, referer = u.Host, next
			next = flowPreserveRequestIDPlus(abs.String())
		case resp.StatusCode == 200 && u.Path == "/authenticate":
			if !r.accounts { // defensive: the login page should be on accounts
				r.domain, r.accounts = flowAccounts, true
			}
			return r.readAuthenticatePage(next, body)
		default:
			return fmt.Errorf("GET %s: HTTP %d (expected a redirect to /authenticate)", flowShortURL(next), resp.StatusCode)
		}
	}
	return fmt.Errorf("too many redirects from /myaccount/orders/ before /authenticate")
}

func (r *flowRun) accountsConsents() error {
	zcid, _ := flowGetQuery(r.pageURL, "zalando_client_id")
	req, _ := http.NewRequest(http.MethodGet, flowAccounts+"/api/sso/consents", nil)
	req.Header = flowHeaders(
		"x-frontend-type", "browser", "sec-ch-ua-platform", `"Windows"`, "viewport-width", flowViewport,
		"sec-ch-ua", flowSecChUa, "x-zalando-client-id", zcid, "sec-ch-ua-mobile", "?0", "dpr", "1", "user-agent", flowUA,
		"content-type", "application/json", "accept", "*/*", "sec-fetch-site", "same-origin", "sec-fetch-mode", "cors",
		"sec-fetch-dest", "empty", "referer", r.pageURL, "accept-encoding", "gzip, deflate, br, zstd",
		"accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
	resp, _, err := r.do(req)
	if err != nil {
		return fmt.Errorf("accounts consents: %w", err)
	}
	r.logf("GET /api/sso/consents %d", resp.StatusCode)
	// 404 = no consent stored for the session: what a flow that skipped the www consents POST gets (cfg.www off)
	if resp.StatusCode != 200 && !(resp.StatusCode == 404 && !r.cfg.www) {
		return fmt.Errorf("accounts consents: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (r *flowRun) usernameLookup() (next string, status int, err error) {
	if u, perr := url.Parse(flowAccounts); perr == nil {
		// Inject a harvested real-browser zsso (+csrf) before building the jar cookie header.
		if r.cfg.injectZsso != "" {
			r.c.SetCookies(u, []*http.Cookie{{Name: "zsso", Value: r.cfg.injectZsso}})
		}
		if r.cfg.injectCsrf != "" {
			r.c.SetCookies(u, []*http.Cookie{{Name: "csrf-token", Value: r.cfg.injectCsrf}})
			r.csrf = r.cfg.injectCsrf
		}
		if r.cfg.lookupNoAbck {
			// Expire _abck so the lookup rides zsso+csrf only (see flowConfig.lookupNoAbck).
			r.c.SetCookies(u, []*http.Cookie{{Name: "_abck", Value: "", MaxAge: -1, Expires: time.Unix(1, 0)}})
		}
		// Diagnosis: which cookies does our jar actually carry into the lookup?
		var names []string
		for _, c := range r.c.GetCookies(u) {
			names = append(names, c.Name)
		}
		r.logf("username-lookup jar cookies: %s", strings.Join(names, " "))
	}
	body, _ := json.Marshal(map[string]string{"email": r.email})
	req, _ := http.NewRequest(http.MethodPost, flowAccounts+"/api/sso/username-lookup", bytes.NewReader(body))
	req.Header = flowHeaders(
		"content-length", "", "ot-tracer-spanid", fmt.Sprintf("%016x", rand.Uint64()), "sec-ch-ua-platform", `"Windows"`,
		"x-csrf-token", r.csrf,
		"x-flow-id", fmt.Sprintf("rendering-engine-%08x-%04x-%04x-%04x-%012x", rand.Uint32(), rand.Uint32()&0xffff,
			rand.Uint32()&0xffff, rand.Uint32()&0xffff, rand.Uint64()&0xffffffffffff),
		"x-xsrf-token", "", "sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "ot-tracer-sampled", "true",
		"ot-tracer-traceid", fmt.Sprintf("%016x", rand.Uint64()), "viewport-width", flowViewport, "dpr", "1",
		"user-agent", flowUA, "content-type", "application/json", "accept", "*/*", "origin", flowAccounts,
		"sec-fetch-site", "same-origin", "sec-fetch-mode", "cors", "sec-fetch-dest", "empty",
		"referer", flowEncodeReferer(r.pageURL)+"&view=verify-email",
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
	resp, raw, err := r.do(req)
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != 200 {
		return "", resp.StatusCode, fmt.Errorf("HTTP %d: %.120s", resp.StatusCode, raw)
	}
	var out struct{ Next string }
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", resp.StatusCode, err
	}
	return out.Next, resp.StatusCode, nil
}

// flowAuthRequest is the authentication_request block the passcode (OTP) call carries. Its fields are read
// off the /authenticate page URL (r.pageURL), the OAuth params Zalando put there; response_type/view are the
// constants Chrome sends. A struct (not a map) so json.Marshal keeps Chrome's field order.
type flowAuthRequest struct {
	RedirectURI     string `json:"redirect_uri"`
	ClientID        string `json:"client_id"`
	ResponseType    string `json:"response_type"`
	RequestID       string `json:"request_id"`
	Nonce           string `json:"nonce"`
	State           string `json:"state"`
	Premise         string `json:"premise"`
	Scope           string `json:"scope"`
	UILocales       string `json:"ui_locales"`
	ZalandoClientID string `json:"zalando_client_id"`
	TC              string `json:"tc"`
	Appearance      string `json:"appearance"`
	SalesChannel    string `json:"sales_channel"`
	ClientCountry   string `json:"client_country"`
	ClientCategory  string `json:"client_category"`
	View            string `json:"view"`
}

// requestOTP asks Zalando to send the e-mail one-time code for r.email, by POSTing
// /api/sso/authentications/passcode exactly as the app does (the "passcode" IS the e-mail OTP; the halt the app
// hits returns feedback.email=true). Returns the HTTP status: 200/201 = the code was sent, 403 = Akamai halted
// it (edge_error halt), the same gate the app fails. The authentication_request is reconstructed from the
// /authenticate page URL; the headers match usernameLookup's (Chrome's order and csrf/flow-id/tracer set).
func (r *flowRun) requestOTP() (int, error) {
	q := func(k string) string { v, _ := flowGetQuery(r.pageURL, k); return v }
	ar := flowAuthRequest{
		RedirectURI: q("redirect_uri"), ClientID: q("client_id"), ResponseType: "code",
		RequestID: q("request_id"), Nonce: q("nonce"), State: q("state"), Premise: q("premise"),
		Scope: q("scope"), UILocales: q("ui_locales"), ZalandoClientID: q("zalando_client_id"),
		TC: q("tc"), Appearance: q("appearance"), SalesChannel: q("sales_channel"),
		ClientCountry: q("client_country"), ClientCategory: q("client_category"), View: "login",
	}
	if ar.RequestID == "" || ar.ClientID == "" {
		return 0, fmt.Errorf("no authentication_request params on the authenticate page URL")
	}
	body, _ := json.Marshal(map[string]any{
		"selected_language": "pl-PL", "authentication_request": ar, "email": r.email,
	})
	req, _ := http.NewRequest(http.MethodPost, flowAccounts+"/api/sso/authentications/passcode", bytes.NewReader(body))
	req.Header = flowHeaders(
		"content-length", "", "ot-tracer-spanid", fmt.Sprintf("%016x", rand.Uint64()), "sec-ch-ua-platform", `"Windows"`,
		"x-csrf-token", r.csrf,
		"x-flow-id", fmt.Sprintf("rendering-engine-%08x-%04x-%04x-%04x-%012x", rand.Uint32(), rand.Uint32()&0xffff,
			rand.Uint32()&0xffff, rand.Uint32()&0xffff, rand.Uint64()&0xffffffffffff),
		"x-xsrf-token", "", "sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0", "ot-tracer-sampled", "true",
		"ot-tracer-traceid", fmt.Sprintf("%016x", rand.Uint64()), "viewport-width", flowViewport, "dpr", "1",
		"user-agent", flowUA, "content-type", "application/json", "accept", "*/*", "origin", flowAccounts,
		"sec-fetch-site", "same-origin", "sec-fetch-mode", "cors", "sec-fetch-dest", "empty",
		"referer", flowEncodeReferer(r.pageURL)+"&view=verify-email",
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
	resp, raw, err := r.do(req)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return resp.StatusCode, fmt.Errorf("HTTP %d: %.140s", resp.StatusCode, raw)
	}
	return resp.StatusCode, nil
}

// ---- akamai: SBSD x2 then sensors until _abck validates (zalando/akamai.go solveAkamai) ------------------

func (r *flowRun) solveAkamai() error {
	// Real Chrome fires /akam/13/pixel_<id> between sensor_1 and the first SBSD (2026-11-18 live capture).
	// Our order is still SBSD x 2 -> sensors, as before — we ADD the pixel POST at the same pre-SBSD moment
	// (gated on --pixel-provider hyper + --pixel-provider alt on odd flows, like --gtm-sensor alt), never
	// reordering the proven sequence. Non-fatal: a miss logs and the flow continues — Hyper's own docs say
	// the pixel is "not required by most sites", so the A/B compares with vs without, never pass vs fail.
	if r.pixelWanted() && !r.pixelPostedOnceForPage() {
		if err := r.postPixel(r.domain); err != nil {
			r.logf("%v", err)
		}
	}
	if err := r.solveSbsdPassive(); err != nil {
		return err
	}
	return r.solveSensors()
}

// pixelWanted returns true when this flow should post one pixel for the host it is on. "hyper" every
// flow; "alt" only odd-numbered flows (one run = a clean A/B — totals split "/pixel" vs "/no-pixel").
func (r *flowRun) pixelWanted() bool {
	switch r.cfg.pixelProvider {
	case "hyper":
		return true
	case "alt":
		return r.n%2 == 1
	}
	return false
}

// pixelPostedOnceForPage keeps solveAkamai idempotent on retries: with --retries > 1 solveAkamai runs
// again after a halted lookup, and the pixel POST only belongs on the first attempt (real Chrome does
// not re-fire it — it fires once per host, same as the first SBSD).
func (r *flowRun) pixelPostedOnceForPage() bool {
	return r.pixelPostedHost[r.domain]
}

func (r *flowRun) solveSbsdPassive() error {
	key := r.pageURL + "|" + r.sbsdV
	if r.sbsdSolvedFor == key {
		return nil
	}
	for i := 0; i < 2; i++ {
		bmSo, err := r.cookie(r.domain, "bm_so")
		if err != nil {
			if bmSo, err = r.cookie(r.domain, "bm_o"); err != nil {
				return fmt.Errorf("sbsd: no bm_so cookie")
			}
		}
		t0 := time.Now()
		body, err := r.sbsdPayload(r.sbsdURL+"?v="+r.sbsdV, bmSo)
		if err != nil {
			return err
		}
		took := time.Since(t0)
		if err := r.postSbsd(r.sbsdURL+"?v="+r.sbsdV, r.sbsdURL, body, fmt.Sprintf("sbsd#%d %s %dms", i+1, r.sbsdProv, took.Milliseconds())); err != nil {
			return err
		}
	}
	r.sbsdSolvedFor = key
	return nil
}

type flowChallenge struct{ path, v, t string }

func (r *flowRun) solveSbsdChallenge(ch flowChallenge) error {
	scriptURL := fmt.Sprintf("%s%s?v=%s&t=%s", r.domain, ch.path, ch.v, ch.t)
	body, err := r.getScript(scriptURL, false)
	if err != nil {
		return err
	}
	r.sbsdScript = body
	o, err := r.cookie(r.domain, "sbsd_o")
	if err != nil {
		if o, err = r.cookie(r.domain, "bm_so"); err != nil {
			return fmt.Errorf("sbsd challenge: no sbsd_o or bm_so cookie")
		}
	}
	payload, err := r.sbsdPayload(scriptURL, o)
	if err != nil {
		return err
	}
	return r.postSbsd(scriptURL, fmt.Sprintf("%s%s?t=%s", r.domain, ch.path, ch.t), payload, "sbsd challenge "+r.sbsdProv)
}

// sbsdPayload asks the configured SBSD provider for one body, with the input bypass.fast takes.
func (r *flowRun) sbsdPayload(scriptURL, sbsdO string) (string, error) {
	if r.sbsdProv == "hyper" {
		// Hyper Solutions' /sbsd (docs.hypersolutions.co). uuid is the challenge v= param; the script goes as
		// PLAIN text. We send the script each call (context is optional today); the returned context is unused.
		// The flow posts this body with its own {"body":payload} wrapper and headers, like ours/bypass.
		uuid := ""
		if u, err := url.Parse(scriptURL); err == nil {
			uuid = u.Query().Get("v")
		}
		payload, _, err := sensor.GenerateHyperSbsd(nil, config.Get("HYPER_API_KEY"), sensor.HyperSbsdRequest{
			PageUrl: r.pageURL, UUID: uuid, UserAgent: flowUA, O: sbsdO, IP: r.ip,
			AcceptLanguage: flowAcceptLanguage, Script: r.sbsdScript, ScriptUrl: scriptURL,
		})
		if err != nil {
			return "", fmt.Errorf("sbsd hyper: %w", err)
		}
		if r.accounts {
			r.sbsdWho["hyper"]++
		}
		return payload, nil
	}
	in := map[string]any{
		"mode": "sbsd", "url": r.pageURL, "ua": flowUA, "script": base64.StdEncoding.EncodeToString([]byte(r.sbsdScript)),
		"script_url": scriptURL, "sbsd_o": sbsdO, "accept_language": flowAcceptLanguage,
	}
	target := r.cfg.bypassURL
	if r.sbsdProv == "ours" {
		// One device for the whole journey: runID is stable across this flow's hosts (www + accounts) and unique
		// per flow, so our /sbsd seeds the SAME donor device on both hosts instead of one per sbsd_o. A real
		// browser is one machine everywhere; bypass's 5/5 flow shows one device too (device_key in serve_sbsd.go).
		in["device_key"] = r.runID
		in["level"] = r.cfg.sbsdLevel
		if r.sbsdCfi != "" {
			in["cfi"] = r.sbsdCfi == "on"
		}
		if r.sbsdTmpl != "" {
			in["template"] = r.sbsdTmpl
		}
		target = r.cfg.gofastURL + "/sbsd" // the production route; levels 0..6 (the lab levels live on /sbsd-experiment)
		if r.cfg.sbsdLevel > 6 {
			target = r.cfg.gofastURL + "/sbsd-experiment"
		}
	}
	raw, err := r.solver(target, in)
	if err != nil {
		return "", fmt.Errorf("sbsd %s: %w", r.sbsdProv, err)
	}
	var out struct {
		Body      string `json:"body"`
		LevelName string `json:"levelName"` // /sbsd-experiment
		Level     any    `json:"level"`     // /sbsd: the rung's name
	}
	json.Unmarshal(raw, &out)
	if name, ok := out.Level.(string); ok && out.LevelName == "" {
		out.LevelName = name
	}
	if out.Body == "" {
		return "", fmt.Errorf("sbsd %s: empty body: %.200s", r.sbsdProv, raw)
	}
	who := r.sbsdProv
	if out.LevelName != "" {
		who += ":" + strings.Fields(out.LevelName)[0]
	}
	if r.accounts {
		r.sbsdWho[who]++
	}
	return out.Body, nil
}

func (r *flowRun) postSbsd(scriptURL, postURL, payload, label string) error {
	if r.cfg.sbsdLso {
		r.ensureBmLso()
	}
	b, _ := json.Marshal(map[string]string{"body": payload})
	r.saveSbsd(scriptURL, postURL, string(b))
	req, _ := http.NewRequest(http.MethodPost, postURL, bytes.NewReader(b))
	req.Header = r.akamaiPostHeaders("application/json")
	resp, _, err := r.do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	set := flowSetCookies(resp)
	bms := len(set["bm_s"])
	bmsc := set["bm_sc"]
	// The www challenge (`?t=`) POST is the one SBSD verdict that reads off a cookie: bm_sc 2~1~<t> accepted,
	// 3~1~<t> refused. It split ours/bypass 100% on 10-13 (SBSD_STATUS), so the totals count it per session.
	if strings.HasPrefix(label, "sbsd challenge") && r.sbsdWWW == "" {
		r.sbsdWWW = "-"
		if bmsc != "" {
			r.sbsdWWW = bmsc[:1]
		}
	}
	if i := strings.Index(bmsc, "~"); i > 0 && len(bmsc) > 12 {
		bmsc = bmsc[:12] + "…"
	}
	r.logf("%s -> POST %s %d  bm_s=%d bm_sc=%s", label, flowShortURL(postURL), resp.StatusCode, bms, bmsc)
	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		return fmt.Errorf("%s: HTTP %d", label, resp.StatusCode)
	}
	return nil
}

func (r *flowRun) solveSensors() error {
	if r.ctxPage != r.pageURL {
		r.sensorCtx, r.fastSession, r.posts, r.ctxPage = "", "", 0, r.pageURL
	}
	for range 3 {
		i := r.posts
		newAbck, err := r.postSensor("")
		if err != nil {
			return err
		}
		if flowCookieValid(newAbck, i) {
			break
		}
	}
	return nil
}

// postSensor builds the page's next sensor (trigger "submit": the one Chrome sends as a form is submitted, f3 =
// 16384) and posts it; it returns the _abck the post left.
func (r *flowRun) postSensor(trigger string) (string, error) {
	abck, err := r.cookie(r.domain, "_abck")
	if err != nil {
		return "", fmt.Errorf("sensor: no _abck cookie")
	}
	bmsz, err := r.cookie(r.domain, "bm_sz")
	if err != nil {
		return "", fmt.Errorf("sensor: no bm_sz cookie")
	}
	t0 := time.Now()
	r.trigger = trigger
	sd, err := r.sensorData(abck, bmsz)
	r.trigger = ""
	if err != nil {
		return "", err
	}
	took := time.Since(t0)
	b, _ := json.Marshal(map[string]string{"sensor_data": sd})
	req, _ := http.NewRequest(http.MethodPost, r.sensorURL, bytes.NewReader(b))
	req.Header = r.akamaiPostHeaders("text/plain;charset=UTF-8")
	at := time.Now()
	resp, body, err := r.do(req)
	if err != nil {
		return "", fmt.Errorf("sensor post: %w", err)
	}
	r.posts++
	r.ensureBmLso()
	newAbck := r.cookieOr(r.domain, "_abck")
	state := flowAbckState(newAbck)
	since := ""
	if r.posts == 1 {
		since = fmt.Sprintf("  (%.1fs after the script GET)", at.Sub(r.sensorScriptAt).Seconds())
	}
	if trigger != "" {
		since += "  [" + trigger + "]"
	}
	r.logf("sensor#%d %s %dms -> POST %d _abck ~%s~%s", r.posts, r.sensorProv, took.Milliseconds(), resp.StatusCode, state, since)
	if r.accounts {
		if len(r.abck) == 0 {
			r.firstPost, r.gap = at, at.Sub(r.sensorScriptAt)
			if d := sensor.DecodeV3(sd); d.OK {
				r.ver = d.Section0
			}
		}
		r.abck = append(r.abck, state)
		r.timeline = append(r.timeline, state)
		r.savePost(sd, state, at)
	}
	if resp.StatusCode != 201 || !strings.Contains(string(body), "success") {
		return newAbck, fmt.Errorf("sensor post: HTTP %d: %.120s", resp.StatusCode, body)
	}
	return newAbck, nil
}

// sensorData asks the flow's sensor provider for the next sensor of this page's sequence.
func (r *flowRun) sensorData(abck, bmsz string) (string, error) {
	if r.sensorProv == "hyper" {
		// Hyper Solutions' /v2/sensor (docs.hypersolutions.co). Script on the first post, the returned context
		// on every later one. The flow posts this body with the SAME headers it uses for ours/bypass, so only
		// the sensor body differs — a fair clearing A/B.
		req := sensor.HyperSensorRequest{
			Abck: abck, Bmsz: bmsz, Version: "3", PageUrl: r.pageURL, UserAgent: flowUA,
			ScriptUrl: r.sensorURL, AcceptLanguage: flowAcceptLanguage, IP: r.ip,
		}
		if r.sensorCtx != "" {
			req.Context = r.sensorCtx
		} else {
			req.Script = r.sensorScript
		}
		payload, nextCtx, err := sensor.GenerateHyperSensor(nil, config.Get("HYPER_API_KEY"), req)
		if err != nil {
			return "", fmt.Errorf("sensor hyper: %w", err)
		}
		r.sensorCtx = nextCtx
		return payload, nil
	}
	if r.sensorProv == "ours" {
		in := map[string]any{
			"abck": abck, "bmsz": bmsz, "version": "3", "pageUrl": r.pageURL, "userAgent": flowUA,
			"scriptUrl": r.sensorURL, "acceptLanguage": flowAcceptLanguage, "ip": r.ip,
		}
		if r.trigger != "" {
			in["trigger"] = r.trigger
		}
		if r.sensorCtx != "" {
			in["context"] = r.sensorCtx
		} else {
			in["script"] = r.sensorScript
			if r.anchor {
				in["anchorMs"] = r.sensorScriptAt.UnixMilli()
			}
			if r.exp != "" {
				in["experiment"] = r.exp
			}
		}
		raw, err := r.solver(r.cfg.gofastURL+"/sensor", in)
		if err != nil && r.sensorCtx == "" && strings.Contains(err.Error(), "HTTP 422") {
			// A script version /sensor cannot read statically (SERVE_API.md): the sandbox resolves it once and
			// caches the constants, so later sessions on this version stay on /sensor. This session pays the
			// ~25 s solve before its first post, so its gap is not comparable with the others.
			r.logf("sensor ours: 422 on a new script version -> /sensor-sandbox (one-off, ~25 s; this session's timing is skewed)")
			t0 := time.Now()
			raw, err = r.solver(r.cfg.gofastURL+"/sensor-sandbox", in)
			r.logf("sensor-sandbox %dms err=%v", time.Since(t0).Milliseconds(), err)
		}
		if err != nil {
			return "", fmt.Errorf("sensor ours: %w", err)
		}
		var out struct {
			SensorData string `json:"sensorData"`
			Context    string `json:"context"`
		}
		json.Unmarshal(raw, &out)
		if out.SensorData == "" {
			return "", fmt.Errorf("sensor ours: empty sensorData: %.200s", raw)
		}
		r.sensorCtx = out.Context
		// The arm the SERVER built on accounts (the request's, or its $GOFAST_EXP when the request sent none),
		// so the totals name what was posted. Only the login flow carries an arm: a www context always reads
		// back empty, and overwriting r.exp with it lost the arm before the accounts session ever asked for
		// it (10-10 runs a2-1/a2-2: every flow came out "default").
		if info, ok := sensor.DescribeContext(out.Context); ok && r.accounts {
			r.expServed, r.sensorKey, r.clone, r.fallback = info.Exp, info.Key, info.Clone, info.Fallback
		}
		return out.SensorData, nil
	}

	id := sha256.Sum256([]byte(r.sensorScript))
	scriptID := hex.EncodeToString(id[:])
	in := map[string]any{
		"mode": "sensor", "url": r.pageURL, "ua": flowUA, "abck": abck, "bm_sz": bmsz, "script_url": r.sensorURL,
		"accept_language": flowAcceptLanguage, "config": map[string]bool{"mouse": true, "keyboard": true},
	}
	if r.fastSession != "" {
		in["session"] = r.fastSession
	}
	if r.fastScriptID == scriptID {
		in["script_id"] = scriptID
	} else {
		in["script"] = base64.StdEncoding.EncodeToString([]byte(r.sensorScript))
	}
	raw, err := r.solver(r.cfg.bypassURL, in)
	if err != nil && in["script_id"] != nil && (strings.Contains(err.Error(), "script_cache_miss") || strings.Contains(err.Error(), "missing_script") || strings.Contains(err.Error(), "HTTP 409")) {
		delete(in, "script_id")
		in["script"] = base64.StdEncoding.EncodeToString([]byte(r.sensorScript))
		raw, err = r.solver(r.cfg.bypassURL, in)
	}
	if err != nil {
		return "", fmt.Errorf("sensor bypass: %w", err)
	}
	var out struct {
		SensorData string `json:"sensor_data"`
		Session    string `json:"session"`
	}
	json.Unmarshal(raw, &out)
	if out.SensorData == "" {
		return "", fmt.Errorf("sensor bypass: empty sensor_data: %.200s", raw)
	}
	r.fastScriptID, r.fastSession = scriptID, out.Session
	return out.SensorData, nil
}

// mode is this flow's arm as the akm dashboard shows it: its Runs tab splits an A/B run by it.
func (r *flowRun) mode() string {
	if r.cfg.canary {
		return "canary"
	}
	return "flow sensor=" + r.sensorProv + " sbsd=" + r.sbsdProv
}

// akmHeaders marks a call to a hosted gofast: its key (--akm-key, which wins over the X-API-Key bypass.fast
// gets), this flow's run and its arm.
func (r *flowRun) akmHeaders(req *stdhttp.Request) {
	if r.cfg.akmKey != "" {
		req.Header.Set("X-Akm-Key", r.cfg.akmKey)
	}
	req.Header.Set("X-Akm-Run", r.runID)
	req.Header.Set("X-Akm-Mode", r.mode())
}

// reportToAkm files the finished flow as a run on a hosted gofast (akm): its arm, one line saying how it went,
// and the verdict, so a run against akm.kubap.pl lands in the Runs tab per arm, bypass flows included. A
// gofast without the akm layer answers 404, which is ignored, like every error here.
func (r *flowRun) reportToAkm(s *clearSession) {
	post := func(path string, v any) {
		body, _ := json.Marshal(v)
		req, err := stdhttp.NewRequest(stdhttp.MethodPost, r.cfg.gofastURL+path, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", r.cfg.bypassKey)
		r.akmHeaders(req)
		if resp, err := r.api.Do(req); err == nil {
			resp.Body.Close()
		}
	}
	// one event per thing the flow proves, so the dashboard counts them (the canary panel reads the steps by name):
	// sensor = the accounts _abck cleared, lookup = username-lookup answered 200, challenge = the www hard challenge
	// was accepted (only when one came up)
	now := time.Now().UTC()
	ev := func(step string, ok bool, msg string) map[string]any {
		return map[string]any{"at": now, "level": map[bool]string{true: "INFO", false: "ERROR"}[ok], "step": step, "msg": msg}
	}
	lookup := false
	for _, st := range s.lookups {
		lookup = lookup || st == 200
	}
	events := []map[string]any{
		ev("sensor", s.clearedAt > 0, fmt.Sprintf("accounts _abck %v, cleared at post %d", s.posts, s.clearedAt)),
		ev("lookup", lookup, fmt.Sprintf("username-lookup %v", s.lookups)),
	}
	if s.sbsdWWW == "2" || s.sbsdWWW == "3" {
		events = append(events, ev("challenge", s.sbsdWWW == "2", "www hard challenge bm_sc="+s.sbsdWWW))
	}
	passed := s.clearedAt > 0 && lookup && s.sbsdWWW != "3"
	detail := fmt.Sprintf("accounts _abck %v, cleared at post %d, lookups %v, www sbsd %s", s.posts, s.clearedAt, s.lookups, s.sbsdWWW)
	post("/v1/runs/events", map[string]any{"runId": r.runID, "mode": r.mode(), "account": r.email, "events": events})
	post("/v1/report", map[string]any{"runId": r.runID, "kind": "run", "passed": passed, "detail": detail})
}

// solver posts a JSON body to a solver (bypass.fast or the local gofast) and returns the raw answer.
// Bodies over 8 KiB are gzipped for bypass.fast, as its docs ask.
func (r *flowRun) solver(target string, in any) ([]byte, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	toBypass := !strings.HasPrefix(target, r.cfg.gofastURL)
	gz := toBypass && len(body) > 8<<10
	if gz {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(body)
		zw.Close()
		body = buf.Bytes()
	}
	req, err := stdhttp.NewRequest(stdhttp.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if r.cfg.bypassKey != "" {
		req.Header.Set("X-API-Key", r.cfg.bypassKey)
	}
	if !toBypass { // a hosted gofast (akm) files the call under this flow's run and arm
		r.akmHeaders(req)
	}
	resp, err := r.api.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if !toBypass {
			// Our own server's refusals carry the extractor's notes after "detail:", which is the diagnosis.
			return nil, fmt.Errorf("HTTP %d: %.2000s", resp.StatusCode, bytes.TrimSpace(raw))
		}
		return nil, fmt.Errorf("HTTP %d: %.300s", resp.StatusCode, bytes.TrimSpace(raw))
	}
	var st struct {
		Success *bool `json:"success"`
	}
	if json.Unmarshal(raw, &st) == nil && st.Success != nil && !*st.Success {
		return nil, fmt.Errorf("success=false: %.300s", bytes.TrimSpace(raw))
	}
	return raw, nil
}

func (r *flowRun) akamaiPostHeaders(contentType string) http.Header {
	return flowHeaders(
		"content-length", "", "sec-ch-ua-platform", `"Windows"`, "dpr", "1", "viewport-width", flowViewport,
		"user-agent", flowUA, "sec-ch-ua", flowSecChUa, "content-type", contentType, "sec-ch-ua-mobile", "?0",
		"accept", "*/*", "origin", r.domain, "sec-fetch-site", "same-origin", "sec-fetch-mode", "cors",
		"sec-fetch-dest", "empty", "referer", r.pageURL, "accept-encoding", "gzip, deflate, br, zstd",
		"accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
}

// ensureBmLso writes the bm_lso cookie akamai's scripts set client-side: bm_so + "~" + epoch-ms. Nothing
// server-side sets it. The SBSD script writes it at init, before its own POST, from bm_so or (on the hard
// challenge) sbsd_o — read off the real script in Chrome on 10-14 (B3a). Without --sbsd-lso it is only written
// after the first sensor post.
func (r *flowRun) ensureBmLso() {
	if _, err := r.cookie(r.domain, "bm_lso"); err == nil {
		return
	}
	bmSo, err := r.cookie(r.domain, "bm_so")
	if err != nil {
		if bmSo, err = r.cookie(r.domain, "sbsd_o"); err != nil {
			return
		}
	}
	u, _ := url.Parse(r.domain)
	r.c.SetCookies(u, []*http.Cookie{{Name: "bm_lso", Value: fmt.Sprintf("%s~%d", bmSo, time.Now().UnixMilli())}})
}

// flowSeedWarmCookies seeds the jar with the first-party client cookies a real returning browser always carries
// but a cold headless flow never does. Shapes captured from a real-Chrome HAR (mainbrowserflow.har) whose
// username-lookup 200s during the same wave that 403s our cold jar. Only client-generated values are synthesized
// (random id + an aged creation timestamp, so the browser looks days old, not newborn); server-session tokens
// (zsso, _abck, bm_*) are left to the live session. See flowConfig.warmCookies; opt-in via --warm-cookies.
func flowSeedWarmCookies(c tls_client.HttpClient) {
	now := time.Now().Unix()
	created := now - int64(8*24*3600+rand.Intn(6*24*3600)) // 8–14 days old, like a returning visitor
	fpBytes := make([]byte, 32)
	for i := range fpBytes {
		fpBytes[i] = byte(rand.Intn(256))
	}
	uuid := fmt.Sprintf("%08x-%04x-4%03x-%04x-%012x", rand.Uint32(), rand.Uint32()&0xffff,
		rand.Uint32()&0xfff, (rand.Uint32()&0x3fff)|0x8000, rand.Uint64()&0xffffffffffff)
	cookies := []*http.Cookie{
		{Name: "_ga", Value: fmt.Sprintf("GA1.1.%d.%d", 100000000+rand.Int63n(899999999), created)},
		{Name: "_ga_8XX5HBC4Q8", Value: fmt.Sprintf("GS2.1.s%d$o%d$g1$t%d$j%d$l0$h%d",
			now-int64(rand.Intn(300)), 3+rand.Intn(40), now, 30+rand.Intn(29), rand.Int31())},
		{Name: "FPID", Value: fmt.Sprintf("FPID2.2.%s.%d", base64.StdEncoding.EncodeToString(fpBytes), created)},
		{Name: "X-Zalando-Client-Id", Value: uuid},
		{Name: "g_state", Value: `{"i_l":0}`},
		{Name: "_gcl_au", Value: fmt.Sprintf("1.1.%d.%d", 100000000+rand.Int63n(899999999), created)},
	}
	for _, host := range []string{"https://accounts.zalando.com", "https://www.zalando.pl", "https://www.zalando.com"} {
		if u, err := url.Parse(host); err == nil {
			c.SetCookies(u, cookies)
		}
	}
}

// ---- plumbing ----------------------------------------------------------------------------------------

func (r *flowRun) do(req *http.Request) (*http.Response, []byte, error) {
	resp, err := r.c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp, body, err
}

func (r *flowRun) cookie(domain, name string) (string, error) {
	u, err := url.Parse(domain)
	if err != nil {
		return "", err
	}
	for _, c := range r.c.GetCookies(u) {
		if c.Name == name {
			return c.Value, nil
		}
	}
	return "", fmt.Errorf("cookie %s not found on %s", name, domain)
}

func (r *flowRun) cookieOr(domain, name string) string { v, _ := r.cookie(domain, name); return v }

// flowHeaders builds a header set in the given order. "cookie" and "content-length" with an empty value
// only fix their position; the client fills them in.
func flowHeaders(kv ...string) http.Header {
	h := http.Header{}
	var order []string
	for i := 0; i+1 < len(kv); i += 2 {
		k, v := kv[i], kv[i+1]
		order = append(order, k)
		if v == "" && (k == "cookie" || k == "content-length") {
			continue
		}
		h[k] = []string{v}
	}
	h[http.HeaderOrderKey] = order
	h[http.PHeaderOrderKey] = []string{":method", ":authority", ":scheme", ":path"}
	return h
}

func flowSetCookies(resp *http.Response) map[string]string {
	out := map[string]string{}
	for _, c := range resp.Cookies() {
		out[c.Name] = c.Value
	}
	return out
}

// flowAbckState is the state token of an `_abck` value: "0" validated, "-1" not.
func flowAbckState(v string) string {
	parts := strings.Split(v, "~")
	if len(parts) < 2 {
		return "-"
	}
	return parts[1]
}

// flowCookieValid is the app's akamai.IsCookieValid: the cookie's request threshold is set and reached.
func flowCookieValid(cookie string, requestCount int) bool {
	parts := strings.Split(cookie, "~")
	if len(parts) < 2 {
		return false
	}
	t, err := strconv.Atoi(parts[1])
	return err == nil && t != -1 && requestCount >= t
}

func flowShortURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	s := strings.Split(p.Host, ".")[0] + p.Path
	if len(s) > 60 {
		s = s[:28] + "…" + s[len(s)-28:]
	}
	return s
}

var (
	flowSensorExpr    = regexp.MustCompile(`<script type="text/javascript"\s+(?:nonce=".*")?\s+src="((?i)[a-z\d/\-_]+)"></script>`)
	flowSbsdExpr      = regexp.MustCompile(`(?is)\bsrc\s*=\s*["']([^"'\?]+)\?[^"']*?\bv=([^"'&]+)`)
	flowChallengeExpr = regexp.MustCompile(`(?is)\bsrc\s*=\s*["']([^"'\?]+)\?[^"']*?\bv=([^"'&]+)(?:&amp;|&)t=([^"'&]+)`)
	flowPixelExpr     = regexp.MustCompile(`(?is)<script[^>]*\bsrc\s*=\s*"([^"]*/akam/[^"]+)"[^>]*>`)
	// flowPixelHTMLVarExpr pulls the `bazadebezolkohpepadr="<int>"` the page writes next to the pixel
	// script. Hyper's /pixel takes it as htmlVar (references/akamai.md §Pixel challenge).
	flowPixelHTMLVarExpr = regexp.MustCompile(`bazadebezolkohpepadr\s*=\s*["'](\d+)["']`)
	flowFlowIDExpr       = regexp.MustCompile(`"flowId"\s*:\s*("(?:[^"\\]|\\.)*")`)
)

func flowParseSensor(body []byte) (string, bool) {
	m := flowSensorExpr.FindSubmatch(body)
	if m == nil {
		return "", false
	}
	return strings.ReplaceAll(string(m[1]), "&amp;", "&"), true
}

func flowParseSbsd(body []byte) (path, v string, ok bool) {
	m := flowSbsdExpr.FindSubmatch(body)
	if m == nil {
		return "", "", false
	}
	return strings.ReplaceAll(string(m[1]), "&amp;", "&"), string(m[2]), true
}

func flowParseChallenge(body []byte) (flowChallenge, bool) {
	if !bytes.Contains(body, []byte("sec-if-cpt-container")) {
		return flowChallenge{}, false
	}
	m := flowChallengeExpr.FindSubmatch(body)
	if m == nil {
		return flowChallenge{}, false
	}
	return flowChallenge{string(m[1]), string(m[2]), string(m[3])}, true
}

// flowParsePixel returns the pixel script URL (absolute, as the page writes it), or "" when the page has none.
func flowParsePixel(body []byte) string {
	m := flowPixelExpr.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return string(m[1])
}

// flowParsePixelHTMLVar returns the `bazadebezolkohpepadr="<int>"` the page writes before the pixel
// script tag, or "" when it is not there. Hyper's /pixel takes it as htmlVar.
func flowParsePixelHTMLVar(body []byte) string {
	m := flowPixelHTMLVarExpr.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return string(m[1])
}

func flowExtractFlowID(body []byte) (string, error) {
	m := flowFlowIDExpr.FindSubmatch(body)
	if m == nil {
		return "", errors.New("flowId not found on /nike/")
	}
	var id string
	if err := json.Unmarshal(m[1], &id); err != nil || id == "" {
		return "", fmt.Errorf("flowId: bad value %s", m[1])
	}
	return id, nil
}

// flowPreserveRequestIDPlus rewrites a raw "+" in request_id to %2B: /sso/authenticate decodes a raw "+"
// as a space and corrupts the id for every later step (the app's preserveAuthRequestIDPlus).
func flowPreserveRequestIDPlus(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery == "" {
		return raw
	}
	parts := strings.Split(u.RawQuery, "&")
	for i, kv := range parts {
		k, v, found := strings.Cut(kv, "=")
		if dk, err := url.PathUnescape(k); err == nil && dk == "request_id" && found && strings.Contains(v, "+") {
			parts[i] = k + "=" + strings.ReplaceAll(v, "+", "%2B")
		}
	}
	u.RawQuery = strings.Join(parts, "&")
	return u.String()
}

func flowUnescape(s string) string {
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

func flowGetQuery(raw, key string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	for _, kv := range strings.Split(u.RawQuery, "&") {
		k, v, _ := strings.Cut(kv, "=")
		if flowUnescape(k) == key {
			return flowUnescape(v), nil
		}
	}
	return "", nil
}

// flowEncodeReferer re-encodes a URL's query in its original key order, the way the browser holds the
// /authenticate URL; request_id keeps its raw "+" (the app's encodeReferer).
func flowEncodeReferer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	var parts []string
	seen := map[string]bool{}
	for _, kv := range strings.Split(u.RawQuery, "&") {
		if kv == "" {
			continue
		}
		k, v, found := strings.Cut(kv, "=")
		k = flowUnescape(k)
		if seen[k] {
			continue
		}
		seen[k] = true
		if !found {
			parts = append(parts, url.QueryEscape(k))
			continue
		}
		esc := url.QueryEscape(flowUnescape(v))
		if k == "request_id" {
			esc = strings.ReplaceAll(esc, "%2B", "+")
		}
		parts = append(parts, url.QueryEscape(k)+"="+esc)
	}
	u.RawQuery = strings.Join(parts, "&")
	return u.String()
}
