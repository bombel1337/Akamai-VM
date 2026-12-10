package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gofast/sensor"
	"gofast/akamai/config"
)

// sandboxAllowed reports whether THIS request may reach for the wred sandbox to settle what static +
// node could not. /sensor-sandbox (modeSandbox) always may. Plain /sensor (modeStatic) may only when the
// operator opts in with GOFAST_SENSOR_AUTOSANDBOX=1 — off by default, so /sensor stays pure-Go-plus-node
// and behaviour is unchanged unless the flag is set. The sandbox is slow and flaky, but it caches its
// result per version (sandboxSolved + ImportScriptData), so a NEW shape costs one slow first request
// rather than a permanent 422 across the whole endpoint.
func sandboxAllowed(mode serveMode) bool {
	return mode == modeSandbox || config.Get("GOFAST_SENSOR_AUTOSANDBOX") == "1"
}

// newShapeCount is the process total of deliveries refused because NO path — static read, local node run,
// or (when allowed) the sandbox — could name their shape: a genuinely new ajr kind or constant encoding
// the payload parser cannot identify. It is the canary signal B1 exists for: a jump means akamai shipped a
// shape gofast cannot yet read, and the saved artifact is the only reproduction of it. /healthz exposes the
// running total in X-Gofast-New-Shapes so a monitor can watch it without parsing logs.
var newShapeCount atomic.Int64

// sbsdLearnFailCount is the process total of SBSD builds that fail-closed in static learning
// (sbsdStaticLearnLocked). It is NOT a new-shape (no wrong body is ever shipped), so it is tracked
// separately, but a rotation whose builds cannot learn halts protected actions, so /healthz exposes
// it as X-Gofast-Sbsd-Learn-Fails for the canary to watch. See sbsd_static.go.
var sbsdLearnFailCount atomic.Int64

// alertNewShape emits ONE greppable stderr line and bumps newShapeCount. kind is "constants" or "ajr".
// Grep target: "gofast serve: NEW-SHAPE". This fires only on a fail-closed refusal — never when a sensor
// is actually shipped — so an alert always means a request was safely refused, not a wrong sensor served.
func alertNewShape(kind, section0, saved, detail string) {
	n := newShapeCount.Add(1)
	fmt.Fprintf(os.Stderr, "gofast serve: NEW-SHAPE unresolved %s section0=%s saved=%s count=%d detail=%q\n",
		kind, orDash(section0), orDash(saved), n, detail)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// diskSeedFor hot-reads sensor/seed_cache.json (written by `gofast poolbuild`) so a just-captured script version's
// verified transpose seed is usable WITHOUT rebuilding the binary. Returns ok=false if the file/entry is absent.
func diskSeedFor(section0 string) (int, bool) {
	path := "sensor/seed_cache.json"
	if v := config.Get("GOFAST_SEED_CACHE"); v != "" {
		path = v
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var m map[string]int
	if json.Unmarshal(raw, &m) != nil {
		return 0, false
	}
	s, ok := m[section0]
	return s, ok
}

// seedFromRef brutes the transpose seed from a caller-supplied reference sensor (hyper's or a real-browser
// capture) — reliable because that sensor was transposed with the seed the LIVE server expects. The reference
// must be the SAME delivery (its section0 must equal sec0), else it's ignored.
func seedFromRef(refSensor, sec0 string) (int, bool) {
	if refSensor == "" {
		return 0, false
	}
	r := sensor.DecodeV3(refSensor)
	if !r.OK || r.Section0 != sec0 {
		return 0, false
	}
	_, _, ts, ok := sensor.DecodeWire(refSensor)
	return ts, ok
}

// persistSeedCache records a verified section0->transposeSeed mapping to sensor/seed_cache.json (merging with
// existing entries) so later posts and future sessions of the same delivery reuse it without re-bruting.
func persistSeedCache(section0 string, seed int) {
	path := "sensor/seed_cache.json"
	if v := config.Get("GOFAST_SEED_CACHE"); v != "" {
		path = v
	}
	m := map[string]int{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	if m[section0] == seed {
		return
	}
	m[section0] = seed
	if out, err := json.MarshalIndent(m, "", " "); err == nil {
		_ = os.WriteFile(path, out, 0644)
	}
}

// scriptDataFromRef recovers a delivery's constants from a reference sensor — any known-good sensor_data
// for the SAME delivery (a real browser capture, or one this API produced earlier in a cleared session).
//
// This is what makes the service fully offline. The delivery constants are not literals in the script
// source (akamai's decoder emits them at runtime), which is why resolving them used to mean a third-party
// /parse call — but one real payload carries all of them: cipher seed and section0 in the prefix, the
// transpose key brutable against it, din order and the dvc permutation readable off the decoded grid.
//
// On success it is persisted against the script hash, so a delivery costs this recovery exactly once and
// every later session for that script is a pure cache hit.
func scriptDataFromRef(refSensor, script string) (sensor.ScriptData, bool) {
	if strings.TrimSpace(refSensor) == "" {
		return sensor.ScriptData{}, false
	}
	sd, _, err := sensor.DeliveryFromPayload(refSensor)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: refSensor unusable: %v\n", err)
		return sensor.ScriptData{}, false
	}
	if script != "" {
		if ierr := sensor.ImportScriptData(script, sd); ierr != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: WARNING: could not cache scriptData from refSensor: %v\n", ierr)
		}
	}
	return sd, true
}

// jsrunDirServe returns the jsrun directory (mirrors sensor.jsrunDir) for saving debug artifacts.
func jsrunDirServe() string {
	if v := config.Get("GOFAST_JSRUN"); v != "" {
		return v
	}
	return "jsrun"
}

// debugDumpDir is where /sensor records each exchange. GOFAST_DEBUG_DIR relocates it;
// GOFAST_DEBUG_DUMP=0 turns it off.
func debugDumpDir() string {
	if v := config.Get("GOFAST_DEBUG_DIR"); v != "" {
		return v
	}
	return filepath.Join(jsrunDirServe(), "debug")
}

// postCounter numbers the posts within a session. A request with no Context is a session's first post,
// so the count restarts there — which makes the dumped filenames line up with the login flow's post
// indices instead of growing forever.
var postCounter struct {
	sync.Mutex
	n int
}

func nextPostIndex(ctx string) int {
	postCounter.Lock()
	defer postCounter.Unlock()
	if ctx == "" {
		postCounter.n = 0
	} else {
		postCounter.n++
	}
	return postCounter.n
}

// dumpExchange records one /sensor call: the delivery script, the request that asked for a sensor, and
// the sensor that came back.
//
// The point is to make a failure debuggable AFTER the fact. akamai re-randomises the delivery per fetch,
// so the exact script a bad sensor was built from is unreproducible the moment the caller retries — and
// without it neither `gofast validate` nor the pipeline diagnostics can say anything. The script is
// written only when it CHANGES (they are ~600 KB and a login flow posts three times against the same
// one), and the printed command line is the one that scores what was just generated.
//
// Best-effort throughout: a dump that cannot be written is never a reason to fail a request.
func dumpExchange(req *sensorRequest, sensorData, ctxOut string, postIdx int, genErr error) {
	if config.Get("GOFAST_DEBUG_DUMP") == "0" {
		return
	}
	dir := debugDumpDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: debug dump disabled (%v)\n", err)
		return
	}

	scriptPath := filepath.Join(dir, "script.js")
	if req.Script != "" {
		if old, err := os.ReadFile(scriptPath); err != nil || string(old) != req.Script {
			_ = os.WriteFile(scriptPath, []byte(req.Script), 0o644)
		}
	}

	// the request, with the script replaced by its length — the body is kept in script.js
	meta := *req
	meta.Script = fmt.Sprintf("<%d bytes, see script.js>", len(req.Script))
	if b, err := json.MarshalIndent(struct {
		sensorRequest
		PostIndex int    `json:"_postIndex"`
		At        string `json:"_at"`
		Error     string `json:"_error,omitempty"`
	}{meta, postIdx, time.Now().Format(time.RFC3339), errString(genErr)}, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("post%d_input.json", postIdx)), b, 0o644)
	}

	if genErr != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: debug: post%d input saved -> %s (generate failed)\n", postIdx, dir)
		return
	}

	sensorPath := filepath.Join(dir, fmt.Sprintf("post%d_sensor.txt", postIdx))
	_ = os.WriteFile(sensorPath, []byte(sensorData), 0o644)
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("post%d_context.txt", postIdx)), []byte(ctxOut), 0o644)

	fmt.Fprintf(os.Stderr, "gofast serve: debug: post%d saved (%d-byte sensor) — score it with:\n"+
		"    go run . validate --script %s --sensor %s --ascii-fold\n",
		postIdx, len(sensorData), scriptPath, sensorPath)
}

// logPost prints ONE grep-able line per sensor served, so a run can be graded from the serve log alone and
// joined to the HAR: the post's sequence number, the `_abck` state the caller held when it asked (the
// previous post's verdict), the delivery, where its constants came from, the session's age at send
// (script GET -> this post, from anchorMs) and how long this request took.
func logPost(req *sensorRequest, ctxOut, resolvedVia string, reqStart time.Time) {
	info, ok := sensor.DescribeContext(ctxOut)
	if !ok {
		return
	}
	send := req.SendTimeMs
	if send == 0 {
		send = time.Now().UnixMilli()
	}
	anchor := "caller" // first post: anchorMs sent; later posts carry the first post's anchor in context
	switch {
	case req.Context != "":
		anchor = "context"
	case req.AnchorMs == 0:
		anchor = "none"
	}
	exp := info.Exp
	if exp == "" {
		exp = "default"
	}
	fmt.Fprintf(os.Stderr, "gofast serve: POST seq=%d abck=%s section0=%s via=%s age=%dms anchor=%s exp=%s clone=%d fb=%d took=%dms\n",
		info.Seq, abckState(req.Abck), info.Section0, resolvedVia, send-info.AnchorMs, anchor, exp, info.Clone-1,
		info.Fallback, time.Since(reqStart).Milliseconds())
}

// abckState returns the state token of an `_abck` value (`0` cleared, `-1` not), or "-" when absent.
func abckState(abck string) string {
	parts := strings.SplitN(abck, "~", 3)
	if len(parts) < 3 {
		return "-"
	}
	return parts[1]
}

// diffNames returns the entries of before that are no longer in after — i.e. what a recovery step
// actually supplied, so the log names the fields rather than the tier.
func diffNames(before, after []string) []string {
	still := make(map[string]bool, len(after))
	for _, a := range after {
		still[a] = true
	}
	var got []string
	for _, b := range before {
		if !still[b] {
			got = append(got, b)
		}
	}
	return got
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// runServe starts an HTTP API: POST /sensor with an input.json body returns a v3
// sensor_data string (text/plain). This is the offline generate path (sensor.Generate)
// exposed over HTTP — the same code as `gofast generate`, so the same caveat applies:
// the body round-trips the cipher but is only server-ACCEPTED once the section0/field RE
// (RE_STATE.md M1–M5) lands. The caller POSTs the returned body to the Akamai endpoint
// and reads _abck from the set-cookie response.
func runServe(args []string) error {
	// --print-config before anything moves, so it also works on a half-set-up folder
	for _, a := range args {
		if a == "--print-config" {
			f := serveEnvFile()
			if f != "" {
				_ = config.LoadDotEnv(f)
			}
			home, herr := serveHome(f)
			if herr != nil {
				home = "ERROR: " + herr.Error()
			}
			fmt.Printf("home: %s\n.env: %s\n", home, map[bool]string{true: f, false: "none"}[f != ""])
			config.Print(os.Stdout)
			return nil
		}
	}
	home, envFile, err := enterServeHome()
	if err != nil {
		return fmt.Errorf("gofast serve: %w", err)
	}
	addr := ":8080"
	if v := config.Get("GOFAST_ADDR"); v != "" {
		addr = v
	}
	source := config.Get("GOFAST_SOURCE") // "" = offline generator, "wred" = akamai's own script
	// Unknown flags are an ERROR, not a shrug. Silently ignoring them meant a stale binary took
	// `--source wred` without complaint and quietly served the offline generator instead — the run looked
	// fine and the sensors were the wrong ones.
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--addr":
			if i+1 >= len(args) {
				return fmt.Errorf("--addr needs an address")
			}
			addr = args[i+1]
			i++
		case "--wred-profile":
			if i+1 >= len(args) {
				return fmt.Errorf("--wred-profile needs a sandbox profile id (see `wre sandbox list`)")
			}
			sensor.SetWredProfile(args[i+1])
			i++
		case "--source":
			if i+1 >= len(args) {
				return fmt.Errorf("--source needs a value (wred, or omit it for the offline generator)")
			}
			source = strings.TrimSpace(args[i+1])
			i++
		default:
			return fmt.Errorf("gofast serve: unknown flag %q (want --addr <host:port> [--source wred] [--wred-profile <id>] [--print-config])", args[i])
		}
	}
	if source != "" && source != "wred" {
		return fmt.Errorf("gofast serve: --source %q: want \"wred\" or omit it", source)
	}

	// SOURCE=wred: build each sensor with akamai's own script in the sandbox, keyed to the caller's
	// session (sensor/wredsensor.go). The contract on /sensor does not change — the caller still gets a
	// sensorData string to post itself — but the grid is produced by the real script rather than
	// synthesised, which is what the offline generator cannot yet get past the edge.
	if source == "wred" {
		src, err := sensor.NewWredSource()
		if err != nil {
			return err
		}
		defer src.Close()
		wredSource = src
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			t := time.NewTicker(2 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					if n := src.Reap(10 * time.Minute); n > 0 {
						fmt.Fprintf(os.Stderr, "gofast serve: reaped %d idle sandbox session(s)\n", n)
					}
				}
			}
		}()
		fmt.Fprintln(os.Stderr, "gofast serve: SOURCE=wred — sensors are built by akamai's own script in the sandbox")
	}

	svc, err := openAkm()
	if err != nil {
		return fmt.Errorf("gofast serve: akm: %w", err)
	}
	if svc != nil {
		defer svc.Close()
		if err := svc.CaptureLog(); err != nil {
			return fmt.Errorf("gofast serve: akm log: %w", err)
		}
	}
	mux := http.NewServeMux()
	registerServeRoutes(mux, svc)

	srv := &http.Server{
		Addr:        addr,
		Handler:     withLogging(mux),
		ReadTimeout: 10 * time.Second,
		// Cold recovery can spend five minutes in the bounded WRED solve;
		// allow another minute for extraction, sandbox startup and response encoding.
		WriteTimeout: 6 * time.Minute,
		IdleTimeout:  60 * time.Second,
	}
	fmt.Fprintf(os.Stderr, "gofast serve: listening on %s  (POST /sensor, POST /sensor-sandbox, POST /sbsd, POST /sbsd-experiment, POST /diff, GET /healthz, GET /version)\n", addr)
	b := currentBuild()
	fmt.Fprintf(os.Stderr, "gofast serve: build %s\n", b.Summary)
	// how an SBSD build the store does not hold gets learned: a 409 "not learned" means both are off
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd unknown builds: static learning %s (GOFAST_SBSD_STATIC=%q), bypass autolearn %s\n",
		map[bool]string{true: "ON", false: "OFF"}[sbsdStaticOn()], config.Get("GOFAST_SBSD_STATIC"),
		map[bool]string{true: "ON", false: "off"}[config.Get("GOFAST_SBSD_AUTOLEARN") == "1" && externalAllowed(sbsdBypassURL())])
	if externalOn() {
		fmt.Fprintf(os.Stderr, "gofast serve: WARNING: GOFAST_DEBUG_EXTERNAL=1 — this server may call bypass.fast; debugging only, never in production\n")
	} else {
		fmt.Fprintf(os.Stderr, "gofast serve: external solver APIs: off (production)\n")
	}
	if b.Stale {
		fmt.Fprintf(os.Stderr, "gofast serve: WARNING: this binary is older than %s — rebuild before a measured run\n", b.StaleBy)
	}
	if b.JsrunStale {
		fmt.Fprintf(os.Stderr, "gofast serve: WARNING: %s is not the jsrun\\ this exe was packed with (%s, want %s): extract the whole package, data\\jsrun\\ included\n",
			jsrunDirServe(), b.Jsrun, b.JsrunWant)
	}
	fmt.Fprintf(os.Stderr, "gofast serve: home %s (.env: %s)\n", home, map[bool]string{true: envFile, false: "none"}[envFile != ""])
	fmt.Fprintf(os.Stderr, "gofast serve: %s\n", config.Summary())
	akmStartupLog(svc, addr)
	return srv.ListenAndServe()
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Gofast-Build", currentBuild().Summary)
	w.Header().Set("X-Gofast-Experiments", strings.Join(sensor.ExperimentNames(), ","))
	// Canary: running total of deliveries refused because no path could name their shape (B1). A monitor
	// polling /healthz sees a new-shape outage as a rising number without parsing logs.
	w.Header().Set("X-Gofast-New-Shapes", strconv.FormatInt(newShapeCount.Load(), 10))
	// Running total of SBSD builds that fail-closed in static learning (sbsdStaticLearnLocked). Unlike a
	// new shape this never ships a wrong body — but a rotation whose builds cannot learn silently halts
	// protected actions (the Dec-3 passcode halt), so a monitor watches this climb the same way.
	w.Header().Set("X-Gofast-Sbsd-Learn-Fails", strconv.FormatInt(sbsdLearnFailCount.Load(), 10))
	w.Header().Set("content-type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ok")
}

// sensorRequest is the hyper-compatible request shape (matches hyper.SensorInput's JSON tags). The FIRST
// POST of a session carries `script` (the akamai script string) — we decode section0 from it server-side;
// subsequent POSTs carry only `context`.
type sensorRequest struct {
	Abck           string `json:"abck"`
	Bmsz           string `json:"bmsz"`
	Version        string `json:"version"`
	PageUrl        string `json:"pageUrl"`
	UserAgent      string `json:"userAgent"`
	Script         string `json:"script"`
	ScriptUrl      string `json:"scriptUrl"`
	AcceptLanguage string `json:"acceptLanguage"`
	IP             string `json:"ip"`
	Context        string `json:"context"`
	SendTimeMs     int64  `json:"sendTimeMs"` // ms-epoch the client will POST at (login flow timing); 0 => now
	Devl           string `json:"devl"`       // login-flow per-delivery token override; empty => derive from scriptUrl

	// AnchorMs is the session-start ms-epoch: the moment the caller did the page GET that issued this
	// session's bm_sz and _abck. The sensor bakes elapsed timers as `send - anchor`, so the anchor IS the
	// session's age as the server will compute it.
	//
	// Without it the anchor becomes the time of the FIRST /sensor call, which is only right when the caller
	// asks for a sensor the instant it loads the page. A client that fetches the page, parses it, resolves
	// the script and then calls in reports a session younger than the cookies say it is — and RE_STATE's
	// phase-8 work established that the server checks elapsed against session age (the anchor-shift replay
	// was rejected for exactly this).
	//
	// Only the FIRST call in a session needs it; afterwards it is carried in Context and cannot drift.
	AnchorMs int64 `json:"anchorMs"`

	// TransposeSeed lets the caller pass the delivery's KNOWN transpose seed directly (highest priority).
	TransposeSeed int `json:"transposeSeed"`
	// RefSensor is a KNOWN-GOOD sensor_data string for THIS delivery (a real-browser capture, or one this API
	// produced in a session that cleared). It is the offline route to the delivery constants: gofast recovers
	// the FULL ScriptData from it (din, dvc, transpose key, section0) and caches the result against the script,
	// so a delivery costs this once. Must be the same delivery — its section0 must match.
	RefSensor string `json:"refSensor"`

	// ScriptData is the delivery's parsed constants (din order, dvc permutation, transpose key, section0).
	// Pass it if you already have it; otherwise gofast resolves it LOCALLY — from its on-disk cache, or by
	// recovering it from RefSensor. The request path makes no network calls. Highest priority.
	ScriptData *sensor.ScriptData `json:"scriptData"`
	// Optional verified override for deployments that disable local execution.
	AjrEncoding *sensor.AjrEncoding `json:"ajrEncoding,omitempty"`
	// Experiment selects an A/B arm for a NEW session (sensor/experiment.go): comma-separated toggle names.
	// Read on the first call only; the arm is carried in context. Empty = $GOFAST_EXP, else the default.
	Experiment string `json:"experiment,omitempty"`
	// Trigger says why this sensor is sent: "submit" = a form is being submitted (the post right before the
	// credentials POST or username-lookup). Chrome flags that sensor 16384 in the 4th prefix field (lock.har row
	// 51, flow.har row 37); every other accounts post carries 0 (2048 on the page's opening one). Empty = an
	// ordinary post.
	Trigger string `json:"trigger,omitempty"`

	// FieldSensor requests the REGISTRATION keyboard field-sensor mode (a real browser posts one before each
	// protected registration step). The value is the field's DOM name: username | register-password |
	// first_name | last_name. gofast replays a real decoded field-sensor donor into this session — populated
	// kev, EMPTY mev, the `if` summary, f3 from the field (username 32768, the rest 16384). Empty = an
	// ordinary sensor. accounts.zalando.com only. Distinct from Trigger (which only flips f3 on a mouse
	// sensor for login/lookup). See sensor/regfield.go.
	FieldSensor string `json:"fieldSensor,omitempty"`
	// FieldIf optionally overrides the donor's `if` line to report THIS registration's typed field
	// ("<width>,<name>,<len>,0,<len>,0,<timeMs>,<domIndex>"; build with sensor.FieldIf). Empty keeps the
	// donor's own real `if`.
	FieldIf string `json:"fieldIf,omitempty"`
}

// sensorTriggerFlags is the 4th prefix field (`3;0;1;<flags>;`) a trigger sets. Measured from a successful
// registration (db_shoes_server/regacutal.har, POST /api/sso/registrations -> 204): the sensor posted after
// typing the EMAIL/username field carries 32768, the sensors after the password/first_name/last_name fields
// carry 16384. Both are keyboard field-interaction sensors (kev + the `if` field summary, no mouse); the flag
// alone is not the whole signal (see the field-sensor work), but it is the prefix part the caller selects.
var sensorTriggerFlags = map[string]int{"submit": 16384, "field-open": 32768}

// withTrigger sets the 4th prefix field of a sensor to the request's trigger flag. It lies in the plaintext prefix,
// before the cipher seed, so the encrypted part is untouched.
func withTrigger(sd, trigger string) (string, error) {
	if trigger == "" {
		return sd, nil
	}
	flag, ok := sensorTriggerFlags[trigger]
	if !ok {
		return "", fmt.Errorf("trigger %q: want submit", trigger)
	}
	f := strings.SplitN(sd, ";", 5)
	if len(f) < 5 || f[0] != "3" {
		return "", fmt.Errorf("trigger: not a v3 sensor")
	}
	f[3] = strconv.Itoa(flag)
	return strings.Join(f, ";"), nil
}

// serveMode picks how a first request resolves the script's constants.
type serveMode int

const (
	// modeStatic (/sensor): request, caches, reference sensor and static extraction only — pure Go.
	modeStatic serveMode = iota
	// modeSandbox (/sensor-sandbox): as modeStatic, then the wred sandbox for whatever is still missing.
	modeSandbox
)

// handleSensor takes the hyper-style request and returns {sensorData, context}. No Node, no browser.
func handleSensor(w http.ResponseWriter, r *http.Request) { serveSensor(w, r, modeStatic) }

// handleSensorSandbox is /sensor with the wred sandbox allowed to solve missing constants. The sensor is
// still built by gofast.
func handleSensorSandbox(w http.ResponseWriter, r *http.Request) { serveSensor(w, r, modeSandbox) }

func serveSensor(w http.ResponseWriter, r *http.Request, mode serveMode) {
	if r.Method != http.MethodPost {
		httpError(w, http.StatusMethodNotAllowed, "use POST with a SensorInput body")
		return
	}
	reqStart := time.Now()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20)) // 4 MiB cap (the script can be ~600KB)
	if err != nil {
		httpError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var req sensorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		httpError(w, http.StatusBadRequest, "parse input json: "+err.Error())
		return
	}
	if req.Bmsz == "" {
		httpError(w, http.StatusBadRequest, "bmsz is required (its first numeric token is the cipher seed)")
		return
	}

	// The CALLER's user agent wins, always. akamai cross-checks UA <-> UA-CH(brands) <-> TLS, so the
	// sensor's baked version and the app's actual headers and TLS must be ONE Chrome build — and the app is
	// the only party that knows what it posts with.
	//
	// GOFAST_CHROME_UA used to override the request. That is a footgun of exactly the kind that cost this
	// project two days (cont.35): the server would silently build a sensor for a different browser than the
	// caller sends, and nothing in the response says so. It is now only a FALLBACK for callers that supply
	// no UA at all, so setting it can never contradict an explicit request.
	ua := req.UserAgent
	if ua == "" {
		ua = config.Get("GOFAST_CHROME_UA")
	}
	// REQUIRED, not optional. With no UA, normalizeUAVersion is a no-op and the grid ships the login
	// canonical's baked Chrome build — and a build that disagrees with the caller's real client hints is
	// FATAL: it is the single thing that kept `vendor accept` from clearing for two days, silently, while
	// every value in the grid was already right (cont.35). Emitting a sensor we know will be rejected is
	// worse than refusing, so refuse and say why.
	if ua == "" {
		httpError(w, http.StatusBadRequest,
			"userAgent is required: the sensor bakes the browser version into the grid, and akamai "+
				"cross-checks it against the request's Sec-CH-UA. Send the exact User-Agent you will POST "+
				"with (or set GOFAST_CHROME_UA as a fallback for callers that send none).")
		return
	}
	// Same reason, one step further: knowing the major is not enough. The UA string does not carry the
	// build behind "<major>.0.0.0", nor the GREASE brand's name, version and position — and all of those
	// ride in the grid as navigator.userAgentData AND on the request as Sec-CH-UA. Without a profile for
	// this major the grid keeps the canonical's, so the sensor describes one browser and the request
	// announces another. Refuse: that mismatch is silent, and it burns the session, proxy and account.
	if !sensor.KnownChromeUACH(ua) {
		httpError(w, http.StatusBadRequest, fmt.Sprintf(
			"no UA-CH profile for this browser (%q): this Chrome major has no stable release in Google's "+
				"version history yet (or the lookup is off / offline: GOFAST_CHROME_LOOKUP), so the sensor would "+
				"ship a build that never existed, which akamai cross-checks against the Sec-CH-UA you send. "+
				"Use a released Chrome, or add the major to sensor.chromeUACH from one real browser.", ua))
		return
	}

	in := sensor.SensorInput{
		ScriptUrl:      req.ScriptUrl,
		PageUrl:        req.PageUrl,
		UserAgent:      ua,
		Abck:           req.Abck,
		Bmsz:           req.Bmsz,
		AcceptLanguage: req.AcceptLanguage,
		SendTimeMs:     req.SendTimeMs,
		AnchorMs:       req.AnchorMs,
		Devl:           req.Devl,
		Experiment:     req.Experiment,
		FieldSensor:    req.FieldSensor,
		FieldIf:        req.FieldIf,
	}
	if _, unknown := sensor.NormalizeExperiment(req.Experiment + "," + config.Get("GOFAST_EXP")); len(unknown) > 0 {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("unknown experiment toggle(s) %v (see sensor/experiment.go)", unknown))
		return
	}
	if req.Context == "" && in.AnchorMs == 0 {
		// Include body parsing, delivery extraction and pacing in this session's age.
		// An explicit caller anchor always wins over the deterministic test override.
		in.AnchorMs = reqStart.UnixMilli()
		// Say so. Without anchorMs the session's age starts when THIS request arrived, not when the page
		// loaded the script — so a caller that fetches the script, does other work, and only then calls
		// /sensor gets a first post claiming a session tens of milliseconds old that akamai receives
		// seconds after it served the script (measured 2026-09-29: claimed 13ms, arrived 8.55s after the
		// script fetch, where a real Chrome and hyper both post within 0.3-1.4s). Silent before now.
		if config.Get("GOFAST_NOW_MS") == "" {
			fmt.Fprintln(os.Stderr, "gofast serve: note: no anchorMs — the session age starts now, not at your script fetch. "+
				"Send anchorMs (ms-epoch of the script GET) and post the sensor to akamai right after this reply.")
		}
		if v := config.Get("GOFAST_NOW_MS"); v != "" {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil {
				in.AnchorMs = n
			}
		}
	}

	// FIRST POST: resolve everything that is a constant of THIS script delivery. Subsequent POSTs omit
	// `script` and carry `context`, which already holds what was chosen here.
	//
	// SOURCE=wred builds the grid with akamai's own script, which needs none of these constants — it
	// applies its own din/dvc and transpose. Resolving them anyway would refuse a delivery the sandbox
	// can serve perfectly well, so skip the whole stage in that mode.
	// GOFAST_SAVE_SCRIPTS=<dir> keeps every delivery the server is handed, named by its own hash.
	//
	// The unresolved-script dumps only fire on a REFUSAL, so a version that serves fine leaves nothing to
	// look at — and akamai re-randomises the bytes per fetch, so once the caller moves on that exact body
	// is gone. This exists for the question "they changed the script again, what is different now?", which
	// cannot be answered from a version that already scrolled past.
	if dir := config.Get("GOFAST_SAVE_SCRIPTS"); dir != "" && req.Script != "" && req.Context == "" {
		if err := os.MkdirAll(dir, 0755); err == nil {
			name := filepath.Join(dir, "delivery_"+sensor.ScriptFingerprint(req.Script)+".js")
			if _, err := os.Stat(name); os.IsNotExist(err) {
				if werr := os.WriteFile(name, []byte(req.Script), 0644); werr == nil {
					fmt.Fprintf(os.Stderr, "gofast serve: saved this delivery -> %s\n", name)
				}
			}
		}
	}

	// staticAjrInferred: this request's ajr format came from static extraction with its push/unshift
	// INFERRED rather than stated (pipeline/ajrformat.go). It is confirmed against the payloads below.
	staticAjrInferred := false
	// staticAjrPartial: an ajr shape static extraction read but could not finish (a divisors head: the limit
	// is known, the max/min reducer is not). It is passed to the payload inference as a hint.
	var staticAjrPartial *sensor.AjrEncoding
	// resolvedVia names where this session's delivery constants came from, for the per-post log line.
	resolvedVia := "context"
	if wredSource == nil && req.Context == "" && req.Script != "" {
		// (1) PER-DELIVERY ScriptData (din order + dvc permutation + transpose key + section0).
		//
		// section0 and the transpose key ARE recoverable from the script source (see sensor/staticextract.go);
		// an earlier note here said none of the four were, which was wrong for those two. din and dvc really
		// are not literals — the din block is emitted UNPERMUTED and a function defined in VM bytecode applies
		// the ordering at runtime (RE_STATE cont.66) — so those two still come from the caller or our cache.
		// Without them the grid ships another delivery's din/dvc ordering, which is structurally wrong however
		// good the values are.
		//
		// Resolution order: request -> cache (by script hash) -> reference sensor -> static extraction.
		sdSrc := ""
		switch {
		case req.ScriptData != nil && req.ScriptData.Valid() == nil:
			in.ScriptData, sdSrc = *req.ScriptData, "request"
		default:
			if got, ok := sensor.ScriptDataFor(req.Script); ok {
				in.ScriptData, sdSrc = got, "cache"
			} else if got, ok := scriptDataFromRef(req.RefSensor, req.Script); ok {
				// FULLY OFFLINE. One real sensor for this delivery carries every constant we need — cipher
				// seed and section0 in its prefix, the transpose key brutable, din and dvc readable off the
				// decoded grid. This is the same recovery `vendor accept` runs on, and that is the path the
				// verified 3/3 clear went through, so it is not a second-class fallback: it is the primary
				// one for anyone who can supply a reference sensor. Tried BEFORE roolink so the request path
				// never reaches for a third-party API it does not need.
				in.ScriptData, sdSrc = got, "ref-sensor"
			}
			// NO NETWORK ON THE REQUEST PATH. Serving a sensor must not depend on a third-party API being
			// reachable, correct, or willing — so the roolink /parse call that used to sit here is gone.
			// Every remaining source is local: the request itself, the on-disk cache, or a reference sensor.
			// `gofast parse --import` still exists as an OPERATOR tool to prime the cache out-of-band.
		}

		// (2) section0. ScriptData.ver IS section0, so when we have it there is no need to shell out to
		// Node at all — that path stays as the fallback for when no scriptData is available.
		sec0 := ""
		if sdSrc != "" && in.ScriptData.Ver != "" {
			sec0 = in.ScriptData.Ver
			fmt.Fprintf(os.Stderr, "gofast serve: scriptData via %s (section0=%s key=%d dvc=%s)\n",
				sdSrc, sec0, in.ScriptData.Key, in.ScriptData.Dvc)
		} else {
			// STATIC EXTRACTION — pure Go, nothing executed. All four constants are now recoverable from
			// the script BYTES (sensor/staticextract.go): section0 and the transpose seed are read out of
			// the string/number tables, and din/dvc are computed by replaying the delivery's integrity
			// checks. The Node spawn that used to sit here is gone — it cost seconds, and the script could
			// see it running. This is the several-second path, so its result is cached below.
			st := sensor.ExtractStatic(req.Script)
			if st.Confidence.Ver {
				sec0 = st.Data.Ver
				// A cached scriptData may still exist for this delivery under its section0 — that is where
				// din and dvc come from once section0 identifies the delivery.
				if got, ok := sensor.ScriptDataForSection0(sec0); ok {
					st = st.Merge(got)
					sdSrc = "static+cache-by-section0"
				}
			} else if st.Confidence.Din && st.Confidence.Dvc {
				// SECTION0 IS THE ONLY THING MISSING on one live class: its script stores section0 in some
				// form the table crack cannot read, while din, dvc and the seed all resolve. The seed is
				// still refused on its own (a partial crack cannot be told from a complete one), so match
				// the cache on the three constants that ARE readable — `gofast prime` writes exactly such
				// an entry, and akamai re-randomising the bytes per fetch would otherwise make a primed
				// version last a single session.
				if got, ok := sensor.ScriptDataForFingerprint(st.Data.Din, st.Data.Dvc, st.SeedCandidate); ok {
					st = st.Merge(got)
					sec0 = st.Data.Ver
					sdSrc = "static+cache-by-fingerprint"
				}
			}
			// SECTION0 ONLY, AND ONLY LOCALLY. One live class carries no section0 string at all — static
			// reads din, dvc, the ajr format and the transpose seed off it, and there is simply nothing to
			// read for ver (sensor/localver.go). Rather than 422 a delivery that is otherwise fully solved,
			// run the script once under node — no browser, ~2.7s, once per version because the result is
			// cached below. GOFAST_AKRUN=0 turns it off and restores the pure-Go refusal.
			if st.Confidence.Din && st.Confidence.Dvc && (!st.Confidence.Ver || !st.Confidence.Key) {
				if merged, ran, lerr := sensor.CompleteVerLocally(req.Script, st, ua, req.Bmsz); lerr != nil {
					st.Notes = append(st.Notes, "node: "+lerr.Error())
					fmt.Fprintf(os.Stderr, "gofast serve: node could not supply section0: %v\n", lerr)
				} else if ran {
					st, sec0, sdSrc = merged, merged.Data.Ver, "static+node"
					fmt.Fprintf(os.Stderr, "gofast serve: section0/key from a local node run (no browser): %s key=%d\n", sec0, st.Data.Key)
				}
			}
			// DIN/DVC FROM NODE, AND ONLY LOCALLY. The hard delivery class carries din/dvc neither as a
			// static-readable table nor via a seed — the integrity checks do not solve, so static refuses.
			// node's own run of the script DOES build a sensor with the real permutation applied, so read
			// din/dvc off that posted body (sensor/localver.go ResolveDinLocally), accepted only when it is a
			// non-identity selection that matches one of the delivery's baked Ht candidate tables. Shares the
			// cached node run with the section0/key step above; ~2.7s once per version, then cached below.
			if !st.Confidence.Din || !st.Confidence.Dvc {
				if merged, ran, derr := sensor.ResolveDinLocally(req.Script, st, ua, req.Bmsz); derr != nil {
					st.Notes = append(st.Notes, "node din: "+derr.Error())
					fmt.Fprintf(os.Stderr, "gofast serve: node could not supply din/dvc: %v\n", derr)
				} else if ran {
					st, sdSrc = merged, "static+node"
					if sec0 == "" {
						sec0 = st.Data.Ver
					}
					fmt.Fprintf(os.Stderr, "gofast serve: din/dvc from a local node run (no browser): din=%v\n", st.Data.Din)
				}
			}
			// /sensor stops here: it reads what the script states and, for the classes above, asks node for
			// what is not stated. A delivery neither can resolve is a fast 422.
			// /sensor-sandbox has akamai's own script solve the page in the wred sandbox and reads the
			// missing constants off the payloads it built (serve_sandbox.go). Only missing fields are
			// filled — Merge never overwrites a confident one.
			if missing := st.MissingConstants(); len(missing) > 0 && sandboxAllowed(mode) {
				if mode != modeSandbox {
					fmt.Fprintf(os.Stderr, "gofast serve: /sensor AUTOSANDBOX — static+node missing %v, trying the sandbox once (cached per version)\n", missing)
				}
				fmt.Fprintf(os.Stderr, "gofast serve: static extraction missing %v — solving the page in the sandbox\n", missing)
				for _, n := range st.Notes {
					fmt.Fprintf(os.Stderr, "gofast serve:   static said: %s\n", n)
				}
				if solved, werr := sandboxDelivery(req.PageUrl, ua, req.ScriptUrl, req.Script, sec0); werr != nil {
					st.Notes = append(st.Notes, "sandbox: "+werr.Error())
				} else {
					before := st.MissingConstants()
					st = st.Merge(solved.Data)
					if got := st.MissingConstants(); len(got) < len(before) {
						sdSrc = "static+sandbox"
						if sec0 == "" {
							sec0 = st.Data.Ver
						}
						fmt.Fprintf(os.Stderr, "gofast serve: recovered %v from the sandbox (section0=%s)\n",
							diffNames(before, got), st.Data.Ver)
					}
				}
			}

			if missing := st.MissingConstants(); len(missing) > 0 {
				// REFUSE. Serving a grid with another delivery's din/dvc ordering is structurally wrong
				// however good the field values are: akamai cannot inverse-transpose it, so the sensor is
				// dead on arrival and the session, proxy and account are burned for nothing. Name exactly
				// what is missing so the caller knows which input to supply.
				//
				// KEEP THE SCRIPT. A delivery that does not resolve is the only thing that can improve the
				// extractor, and it is gone the moment the caller retries — akamai re-randomises per fetch,
				// so this exact body is unreproducible. Saving it costs nothing and turns "it failed on my
				// machine once" into a fixture. Same move as the seed path's _failed_seed_script.js.
				dbg := filepath.Join(jsrunDirServe(), "_unresolved_script.js")
				if werr := os.WriteFile(dbg, []byte(req.Script), 0644); werr == nil {
					fmt.Fprintf(os.Stderr, "gofast serve: unresolved delivery saved -> %s (%d bytes)\n", dbg, len(req.Script))
				}
				// Canary: no path could name this delivery's constants. Fail THIS request closed (shipping a
				// guessed din/dvc is worse than refusing) but make the new shape loud and countable.
				alertNewShape("constants", sec0, dbg, fmt.Sprintf("missing %v: %s", missing, strings.Join(st.Notes, "; ")))
				httpError(w, http.StatusUnprocessableEntity, fmt.Sprintf(
					"cannot resolve delivery constants %v from the script alone; call /sensor-sandbox once for "+
						"this script version (it caches them for /sensor), or supply `scriptData` or `refSensor` "+
						"(any known-good sensor for this delivery). the script was saved to %s. detail: %s",
					missing, dbg, strings.Join(st.Notes, "; ")))
				return
			}
			in.ScriptData = st.Data
			staticAjrInferred = st.AjrInferred && st.Data.Ajr != nil
			staticAjrPartial = st.AjrPartial
			if sdSrc == "" {
				sdSrc = "static"
			}
			// Cache it against the script. Solving the integrity checks deobfuscates a ~550 KB delivery, so
			// it is the slow part of a first POST; persisting means a delivery costs it ONCE rather than
			// once per session. Best-effort — a cache we cannot write is not a reason to refuse a sensor.
			if err := sensor.ImportScriptData(req.Script, st.Data); err != nil {
				fmt.Fprintf(os.Stderr, "gofast serve: warning: could not cache scriptData: %v\n", err)
			}
			fmt.Fprintf(os.Stderr, "gofast serve: scriptData via %s (section0=%s key=%d dvc=%s)\n", sdSrc, sec0, in.ScriptData.Key, in.ScriptData.Dvc)
		}
		in.Section0 = sec0
		resolvedVia = sdSrc

		// LOGIN flow also needs the per-delivery transpose seed (baked constant) extracted from the script.
		// This is NOT optional: without the exact seed the grid transposes with the wrong permutation and akamai
		// cannot invert it -> the sensor is structurally invalid (hard _abck ~-1~). So FAIL LOUDLY rather than
		// silently falling back to the cipher seed (which ships a guaranteed-broken sensor). Save the offending
		// script for offline debugging of the extractor. GOFAST_TSEED still force-overrides for tests.
		if sensor.IsLoginFlow(req.PageUrl, req.ScriptUrl) && config.Get("GOFAST_TSEED") == "" {
			// Seed priority (most reliable first): explicit request seed -> section0 cache (disk then embedded,
			// populated by poolbuild from REAL cleared captures) -> brute from a caller-supplied reference sensor
			// (hyper's / real browser, same delivery) -> refuse. akrun used to be the last resort, but its Node env
			// computes an env-dependent seed (RE_STATE S11cont2: 1394051 against the real 7275061), which
			// guarantees a hard ~-1~.
			var ts int
			var ok bool
			src := ""
			if req.TransposeSeed > 0 {
				ts, ok, src = req.TransposeSeed, true, "request"
			}
			if !ok && in.ScriptData.Key > 0 {
				// /parse hands back the delivery's transpose key directly — authoritative, no brute, no akrun.
				ts, ok, src = in.ScriptData.Key, true, "scriptdata"
			}
			if !ok {
				if ts, ok = diskSeedFor(sec0); ok {
					src = "disk-cache"
				}
			}
			if !ok {
				if ts, ok = sensor.SeedForSection0(sec0); ok {
					src = "embedded-cache"
				}
			}
			if !ok {
				if s, o := seedFromRef(req.RefSensor, sec0); o {
					ts, ok, src = s, true, "ref-sensor"
				}
			}
			if !ok {
				// No Node fallback: akrun's seed is environment-dependent (see above), so a delivery with no
				// trustworthy key is refused rather than shipped with a guess.
				dbg := filepath.Join(jsrunDirServe(), "_failed_seed_script.js")
				_ = os.WriteFile(dbg, []byte(req.Script), 0644)
				fmt.Fprintf(os.Stderr, "gofast serve: no transpose seed for section0 %s (script saved -> %s)\n", sec0, dbg)
				httpError(w, http.StatusUnprocessableEntity, "no transpose seed for section0="+sec0+
					"; call /sensor-sandbox once for this script version, or pass transposeSeed/refSensor (script saved to "+dbg+")")
				return
			}
			in.TransposeSeed = ts
			// Persist a TRUSTWORTHY seed (request/cache/ref — not akrun's) by section0 so later posts & sessions of
			// this delivery reuse it without re-bruting.
			if ok && src != "disk-cache" {
				persistSeedCache(sec0, ts)
			}
			fmt.Fprintf(os.Stderr, "gofast serve: login version section0=%s tseed=%d (%s)\n", sec0, ts, src)
		}
	}

	// AJR's head is delivery-dependent too (sensor/ajr_encoding.go), and old cache entries lack it, so a
	// cached entry is never read as proof of a SHA-256 head. /sensor takes it from the request or the cache
	// (a sibling script of the same section0 counts) and refuses otherwise; /sensor-sandbox reads it off the
	// sandbox's payloads and caches it, so the next /sensor on this version finds it.
	if req.Context == "" && wredSource == nil && sensor.IsLoginFlow(req.PageUrl, req.ScriptUrl) {
		encoding := req.AjrEncoding
		source := "request"
		if encoding == nil {
			encoding = in.ScriptData.Ajr
			source = "scriptdata"
		}
		if encoding == nil {
			if got, ok := sensor.ScriptDataForSection0(in.ScriptData.Ver); ok && got.Ajr != nil {
				encoding, source = got.Ajr, "cache-by-section0"
			}
		}
		// LOCAL NODE, NOT THE SANDBOX. The static reader names the head builder by statement shape, and new
		// deliveries keep finding new spellings of it. Rather than 422 a version whose constants are all
		// known, read the format off the payloads the script itself builds under node — no browser, a
		// couple of seconds, shared with the section0 run when both are needed, and cached below so the
		// version pays it once. The payloads are checked against this delivery's ver and key before any are
		// read. GOFAST_AKRUN=0 turns it off.
		// CONFIRM AN INFERRED FORMAT. When static had to infer push vs unshift, the script's own payloads
		// settle it: node's reading is the script's actual output, so it wins on a disagreement (and says so,
		// because that disagreement is a new delivery shape worth knowing about). Without node, the inference
		// stands — it held on every delivery with payloads to check it against.
		if encoding != nil && source == "scriptdata" && staticAjrInferred && req.Script != "" {
			if got, lerr := sensor.ResolveAjrLocally(req.Script, ua, req.Bmsz, in.ScriptData, staticAjrPartial); lerr == nil {
				if *got != *encoding {
					fmt.Fprintf(os.Stderr, "gofast serve: ajr: static inferred %+v but the script's own payloads say %+v — using the payloads\n",
						*encoding, *got)
				}
				encoding, source = got, "node"
			} else {
				fmt.Fprintf(os.Stderr, "gofast serve: ajr: could not confirm the inferred format (%v); keeping it\n", lerr)
			}
		}
		if encoding == nil && req.Script != "" {
			if got, lerr := sensor.ResolveAjrLocally(req.Script, ua, req.Bmsz, in.ScriptData, staticAjrPartial); lerr != nil {
				fmt.Fprintf(os.Stderr, "gofast serve: node could not read the ajr format: %v\n", lerr)
			} else {
				encoding, source = got, "node"
				fmt.Fprintf(os.Stderr, "gofast serve: ajr format from a local node run (no browser): %s\n", got.Describe())
			}
		}
		if encoding == nil && sandboxAllowed(mode) {
			if mode != modeSandbox {
				fmt.Fprintf(os.Stderr, "gofast serve: /sensor AUTOSANDBOX — static+node could not read the ajr format, trying the sandbox once (cached per version)\n")
			}
			solved, serr := sandboxDelivery(req.PageUrl, ua, req.ScriptUrl, req.Script, in.ScriptData.Ver)
			switch {
			case serr != nil:
				httpError(w, http.StatusUnprocessableEntity, "ajr encoding: sandbox: "+serr.Error())
				return
			case solved.Data.Ajr == nil:
				// Keep the script and payloads of a variant we cannot settle (e.g. the btoa-wrapped two-part
				// head "MA==|R" akamai A/B-serves) so the format can be pinned against real posts, not guessed.
				harvestUnsettled(solved)
				// A genuinely new ajr KIND the payload parser cannot name: fail THIS request closed and raise
				// the canary. harvestUnsettled wrote the script + payloads next to the sandbox fixtures.
				alertNewShape("ajr", in.ScriptData.Ver, sandboxCapturePathUnsettled(in.ScriptData.Ver), fmt.Sprintf("sandbox payloads do not settle it: %v", solved.AjrErr))
				httpError(w, http.StatusUnprocessableEntity, fmt.Sprintf("ajr encoding: the sandbox payloads do not settle it: %v", solved.AjrErr))
				return
			}
			encoding, source = solved.Data.Ajr, "sandbox"
			// The same solve reveals the delivery's GEN1205 generation (a per-delivery shape only a real
			// browser's sensor shows). Carry it through so the block below finds it already classified and
			// does not launch a second sandbox.
			if solved.Data.Gen1205Known {
				in.ScriptData.Gen1205, in.ScriptData.ScriptGenV2, in.ScriptData.Gen1205Known = solved.Data.Gen1205, solved.Data.ScriptGenV2, true
			}
		}
		if encoding == nil {
			// KEEP THE SCRIPT, for the same reason the constants path does: a version whose ajr format the
			// static reader cannot name is the only thing that can improve that reader, and akamai
			// re-randomises per fetch, so this exact body is unreproducible once the caller retries.
			dbg := filepath.Join(jsrunDirServe(), "_unresolved_ajr_script.js")
			if req.Script != "" {
				if werr := os.WriteFile(dbg, []byte(req.Script), 0644); werr == nil {
					fmt.Fprintf(os.Stderr, "gofast serve: script with an unreadable ajr format saved -> %s\n", dbg)
				}
			}
			// Canary: static read the constants but no path (static shape-match, node payloads, or the
			// sandbox when allowed) could name the ajr format. Fail THIS request closed; raise the signal.
			alertNewShape("ajr", in.ScriptData.Ver, dbg, "no static/node/sandbox reading named the ajr format")
			httpError(w, http.StatusUnprocessableEntity,
				"ajr format unknown for this script version (section0="+in.ScriptData.Ver+"); run `gofast prime --page <url>` "+
					"or call /sensor-sandbox once for this version (either caches the format for /sensor), "+
					"or supply a verified ajrEncoding")
			return
		}
		if err := encoding.Valid(); err != nil {
			httpError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		in.ScriptData.Ajr = encoding
		if (source == "sandbox" || source == "node") && req.Script != "" {
			if err := sensor.ImportScriptData(req.Script, in.ScriptData); err != nil {
				fmt.Fprintf(os.Stderr, "gofast serve: warning: could not cache the ajr format: %v\n", err)
			}
		}
		fmt.Fprintf(os.Stderr, "gofast serve: ajr encoding via %s: %s\n", source, encoding.Describe())
	}

	// GEN1205 generation (the perf + s219..s240 + doubled-sww field block) is PER-DELIVERY and cannot be read
	// statically — only a sensor the delivery's own code built reveals it. Classify each login-flow version
	// ONCE via the sandbox (reusing the ajr solve when it already ran — cached per section0 — so this launches
	// no second browser), memoise it on ScriptData.Gen1205Known, and persist it so every later request on this
	// version adapts with no sandbox and no static env flag. When the sandbox is not allowed/available the
	// verdict stays at its false zero value (the current, non-GEN1205 generation), exactly as before.
	if req.Context == "" && wredSource == nil && sensor.IsLoginFlow(req.PageUrl, req.ScriptUrl) && !in.ScriptData.Gen1205Known {
		if got, ok := sensor.ScriptDataForSection0(in.ScriptData.Ver); ok && got.Gen1205Known {
			in.ScriptData.Gen1205, in.ScriptData.ScriptGenV2, in.ScriptData.Gen1205Known = got.Gen1205, got.ScriptGenV2, true
		} else if sandboxAllowed(mode) {
			if solved, serr := sandboxDelivery(req.PageUrl, ua, req.ScriptUrl, req.Script, in.ScriptData.Ver); serr != nil {
				fmt.Fprintf(os.Stderr, "gofast serve: gen1205: could not classify the delivery via the sandbox: %v (serving the current, non-GEN1205 shape)\n", serr)
			} else if solved.Data.Gen1205Known {
				in.ScriptData.Gen1205, in.ScriptData.ScriptGenV2, in.ScriptData.Gen1205Known = solved.Data.Gen1205, solved.Data.ScriptGenV2, true
				fmt.Fprintf(os.Stderr, "gofast serve: gen1205: section0=%s classified sww-doubled=%v scriptGenV2=%v via the sandbox (cached per version)\n", in.ScriptData.Ver, in.ScriptData.Gen1205, in.ScriptData.ScriptGenV2)
				if req.Script != "" {
					if err := sensor.ImportScriptData(req.Script, in.ScriptData); err != nil {
						fmt.Fprintf(os.Stderr, "gofast serve: warning: could not cache the gen1205 verdict: %v\n", err)
					}
				}
			}
		} else if sensor.IsLoginFlow(req.PageUrl, req.ScriptUrl) {
			// The sandbox is the ONLY way to read this per-delivery shape; without it we serve the non-doubled
			// sww, which does not clear _abck on a GEN1205 delivery. Warn loudly so a missing AUTOSANDBOX/wred on
			// the server is visible instead of silently serving the wrong shape (2026-12-10 hosted regression).
			fmt.Fprintf(os.Stderr, "gofast serve: gen1205: section0=%s NOT classified — sandbox disabled (set GOFAST_SENSOR_AUTOSANDBOX=1 and install wred); serving the non-doubled-sww shape, which may not clear _abck on a GEN1205 delivery\n", in.ScriptData.Ver)
		}
	}

	// PACING, now OFF by default (2026-09-18). It was added on the reasoning that firing three posts
	// ~200ms apart is a hard bot tell the edge sees server-side, since real inter-arrival times cannot be
	// faked from inside the sensor. It cost the caller ~8s per session.
	//
	// hyper refutes the premise, measured here: its three posts land 0.2-0.4s apart and it cleared 8 of 8
	// and 7 of 7 on the same deliveries and IP where we were pacing at 4s. What it does instead is claim a
	// plausible session age in the grid (ssts 11 / 1871 / 7270 while posting in under a second), which is
	// what sensor/login.go's claimed-age floor now does too — so the sensor still describes a session in
	// which the form was filled, without the caller waiting for it.
	//
	// GOFAST_PACE_MS restores it (e.g. 1600 for the old behaviour). Waiting happens BEFORE generation so
	// an omitted sendTimeMs is sampled close to dispatch; disconnected callers stop waiting.
	if sensor.IsLoginFlow(req.PageUrl, req.ScriptUrl) {
		base := 0
		if v := config.Get("GOFAST_PACE_MS"); v != "" {
			if n, e := strconv.Atoi(v); e == nil {
				base = n
			}
		}
		if base > 0 {
			target := time.Duration(base+int(time.Now().UnixNano()%800)) * time.Millisecond
			if d := target - time.Since(reqStart); d > 0 {
				timer := time.NewTimer(d)
				select {
				case <-r.Context().Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}
	}
	if r.Context().Err() != nil {
		return
	}

	// SOURCE=wred: akamai's own script builds the sensor for the caller's session. Same response shape,
	// so a caller does not change; `context` here just names the sandbox session to keep using.
	if wredSource != nil {
		key := req.Context
		if key == "" {
			key = newWredSessionKey()
		}
		build, werr := wredSource.Build(key, req.PageUrl, ua, sensor.CookieHeader(req.Bmsz, req.Abck), in.ScriptData.Key)
		if werr != nil {
			// The caller gets this in the response body, but the operator is watching the log — a bare
			// "502" with the reason only in a body the client swallows is not diagnosable.
			fmt.Fprintf(os.Stderr, "gofast serve: sandbox build failed: %v\n", werr)
			httpError(w, http.StatusBadGateway, werr.Error())
			return
		}

		// RETARGET the device to the CALLER's platform. The sandbox mounts its own profile (a Mac) and
		// that wins over the user_agent we pass, so the grid describes the sandbox's machine. A caller
		// whose flow is fixed to one user agent cannot change it to suit us, and posting a Mac grid behind
		// a Windows UA is the contradiction akamai cross-checks. Swap the device half for a real capture
		// of the caller's platform; everything the script measured is left exactly as it built it.
		// RETARGETING IS OFF BY DEFAULT because it BREAKS THE CLEAR. Measured with one client, one
		// session, one delivery, changing only the splice (sensor/posttransport_test.go):
		//
		//	without the splice   _abck ~-1~ ~-1~ ~0~   CLEARED
		//	with the splice      _abck ~-1~ ~-1~ ~-1~  failed
		//
		// The grid attests its own device through values the script derived from it (dsi.ico, fwd.ssh and
		// the integrity fields). Rewriting the device leaves those describing a machine that is no longer
		// in the grid, and the edge recomputes them. A genuine sensor cannot be re-pointed at another
		// machine after the fact; the machine has to be right when the script runs — which means giving
		// the sandbox a captured profile of that machine (--wred-profile).
		//
		// GOFAST_RETARGET=1 re-enables it for experiments only.
		respUA := ua
		want := sensor.UAPlatformHint(ua)
		if config.Get("GOFAST_RETARGET") == "1" && ua != "" && build.TransposeSeed > 0 && want != "unknown" {
			out, rerr := sensor.RetargetPayloadToPlatform(build.SensorData, build.TransposeSeed, want, ua, req.AcceptLanguage)
			if rerr != nil {
				// Not fatal, but the caller must know which identity to post behind, so fall back to
				// advertising the sandbox's rather than silently shipping a mismatched pair.
				fmt.Fprintf(os.Stderr, "gofast serve: could not retarget the device to %s: %v\n", want, rerr)
				if build.UserAgent != "" {
					respUA = build.UserAgent
				}
			} else {
				build.SensorData = out
			}
		} else if build.UserAgent != "" {
			// The sensor describes the SANDBOX's machine and must be posted as that machine. Say so once
			// per session rather than letting the caller discover it from a ~-1~.
			if build.PostIndex == 0 && ua != "" && want != sensor.UAPlatformHint(build.UserAgent) {
				fmt.Fprintf(os.Stderr,
					"gofast serve: this sensor describes %s (the sandbox's profile), not the %s you asked for.\n"+
						"  POST it with the userAgent this API returns. The device CANNOT be rewritten\n"+
						"  afterwards — the grid attests it through hashes only the script can produce, and\n"+
						"  doing so measurably stops it clearing. To get %s sensors, capture a %s profile\n"+
						"  (`wre sandbox capture`) and start serve with --wred-profile <id>.\n",
					sensor.UAPlatformHint(build.UserAgent), want, want, want)
			}
			respUA = build.UserAgent
		}
		if sd, terr := withTrigger(build.SensorData, req.Trigger); terr == nil {
			build.SensorData = sd
		}
		dumpExchange(&req, build.SensorData, key, build.PostIndex, nil)
		resp := map[string]string{
			"sensorData":      build.SensorData,
			"context":         key,
			"userAgent":       respUA,
			"endpoint":        build.Endpoint,
			"cookies":         build.Cookies,
			"secChUaPlatform": `"` + sensor.UAPlatformHint(respUA) + `"`,
		}
		w.Header().Set("content-type", "application/json; charset=utf-8")
		w.Header().Set("X-Gofast-Via", "wred sandbox")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	postIdx := nextPostIndex(req.Context)
	sd, ctxOut, err := sensor.GenerateSession(in, req.Context)
	dumpExchange(&req, sd, ctxOut, postIdx, err)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, "generate: "+err.Error())
		return
	}
	if sd, err = withTrigger(sd, req.Trigger); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	logPost(&req, ctxOut, resolvedVia, reqStart)
	w.Header().Set("X-Gofast-Via", resolvedVia) // the akm layer records it (and strips it); plain callers ignore it

	// Client-hint headers the caller MUST send on the sensor POST so the request's Sec-CH-UA agrees with the
	// sensor's userAgentData brands (akamai cross-checks them). Derived from the sensor we just built. Empty for
	// non-login flows (product page) — caller can ignore them there.
	resp := map[string]string{"sensorData": sd, "context": ctxOut, "userAgent": ua}
	if secChUa, fvl := sensor.SecChUaHeaders(sd, ctxOut); secChUa != "" {
		resp["secChUa"] = secChUa
		resp["secChUaFullVersionList"] = fvl
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// wredSource is non-nil when serve runs with --source wred. A sandbox realm is expensive, so the
// sessions it holds are shared across a caller's posts and reaped when idle.
var wredSource *sensor.WredSource

// newWredSessionKey names one caller login flow. It only has to be unique to this process — it is
// handed back as `context` and returned on the next post.
func newWredSessionKey() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("s%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// handleRelease closes the sandbox session behind a context once the caller's flow is done. Optional —
// idle sessions are reaped anyway — but releasing promptly frees a realm.
func handleRelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Context string `json:"context"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(body, &req)
	if wredSource != nil && req.Context != "" {
		wredSource.Release(req.Context)
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]bool{"released": true})
}

// handleDiff takes a real captured sensor_data and returns a field-by-field diff against
// what we'd generate for the same seed/anchor — the iteration aid for closing the last
// dynamic-field deltas. Body: {"sensor_data":"3;0;1;0;..."} or the raw sensor_data string.
func handleDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpError(w, http.StatusMethodNotAllowed, "use POST with a captured sensor_data body")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		httpError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	// accept either {"sensor_data":"..."} or the bare string
	sd := string(raw)
	var wrap struct {
		SensorData string `json:"sensor_data"`
	}
	if json.Unmarshal(raw, &wrap) == nil && wrap.SensorData != "" {
		sd = wrap.SensorData
	}
	res, err := sensor.Diff(sd)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, "diff: "+err.Error())
		return
	}
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(res)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	// The reason goes to the caller, but the OPERATOR is watching the log and most clients swallow the
	// body — a bare "-> 422" with the cause invisible is not diagnosable (measured twice today: a 502
	// whose sandbox error never surfaced, and a 422 whose ajr reason never surfaced).
	fmt.Fprintf(os.Stderr, "gofast serve: %d %s\n", code, msg)
	w.Header().Set("content-type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n")
}

// withLogging logs method/path/status/duration and recovers panics as 500s.
func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				if !sw.wrote {
					sw.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(sw, "internal error\n")
				}
				fmt.Fprintf(os.Stderr, "gofast serve: panic %v\n", rec)
			}
			// the frontend's files and its polling of /admin/api would bury the API calls in the log
			if r.Method == http.MethodGet && sw.status < 400 && r.URL.Path != "/healthz" && r.URL.Path != "/version" {
				return
			}
			fmt.Fprintf(os.Stderr, "gofast serve: %s %s -> %d (%v)\n",
				r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
		}()
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.wrote = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

// Flush lets the akm live stream (server-sent events) through the logging wrapper.
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
