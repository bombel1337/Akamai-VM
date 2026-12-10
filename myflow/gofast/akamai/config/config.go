// Package config is the one list of every environment knob gofast reads: its name, its default and what it does.
//
// Code never calls os.Getenv for a knob; it calls config.Get with a name registered below, and a test
// (config_test.go) fails the build of any knob read that is not in this file. Get returns exactly what os.Getenv
// would — each call site keeps its own reading of an empty value — so moving a read here never changes behaviour.
//
// What this buys: `gofast serve --print-config` (and the startup log) shows every knob that is set, and names any
// GOFAST_* variable in the environment that no code reads (a typo, or a knob that was removed). A stale
// `GOFAST_SBSD_STATIC=0` left in a shell once cost an evening; it is now on the first screen of the log.
package config

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
)

// Knob is one environment variable gofast reads.
type Knob struct {
	Name    string
	Default string // what an unset variable means, in words or as a value
	Area    string // serve, sensor, sbsd, sandbox, research
	Meaning string
}

var knobs = map[string]Knob{}

func def(area, name, dflt, meaning string) {
	if _, dup := knobs[name]; dup {
		panic("config: knob registered twice: " + name)
	}
	knobs[name] = Knob{Name: name, Default: dflt, Area: area, Meaning: meaning}
}

func init() {
	// serve: the HTTP server and its files
	def("serve", "GOFAST_ADDR", ":8080", "listen address when --addr is not given")
	def("serve", "GOFAST_SOURCE", "offline generator", `"wred" builds sensors with akamai's own script in the sandbox`)
	def("serve", "GOFAST_JSRUN", "jsrun", "folder of the node tools (akrun.js, sbsdrun.js, …) and of saved failure scripts")
	def("serve", "GOFAST_DEBUG_DIR", "<jsrun>/debug", "where each /sensor exchange and SBSD checksum input is saved")
	def("serve", "GOFAST_DEBUG_DUMP", "on", `"0" stops saving the per-request debug files`)
	def("serve", "GOFAST_SAVE_SCRIPTS", "off", "folder that keeps every delivery script handed to /sensor, named by hash")
	def("serve", "GOFAST_NOW_MS", "wall clock", "tests: the anchor of a session that sends no anchorMs (ms epoch)")
	def("serve", "GOFAST_CLOCK_OFFSET_MS", "measured by NTP", "fixed offset added to the clock for SBSD times")
	def("serve", "GOFAST_NTP", "on", `"off" skips the NTP clock check`)
	def("serve", "GOFAST_BRIDGE_ADDR", "127.0.0.1:8090", "`gofast bridge` listen address (research)")

	// sensor: building /sensor answers
	def("sensor", "GOFAST_CHROME_UA", "none", "User-Agent used only when a request sends none")
	def("sensor", "GOFAST_CHROME_BUILD", "from the UA-CH table", "force the full Chrome build baked into the grid")
	def("sensor", "GOFAST_CHROME_BUILDS", "sensor/chrome_builds.json", "builds learned for Chrome majors the table does not list")
	def("sensor", "GOFAST_CHROME_LOOKUP", "on", `"0" never asks Google's release history for an unlisted major's build (unlisted majors answer 400)`)
	def("sensor", "GOFAST_EXP", "default arm", "comma-separated experiment toggles for new sessions (sensor/experiment.go)")
	def("sensor", "GOFAST_GTM_SW_ID", "6c10", "GTM service-worker container id for the 2nd Akamai sensor (flow_gtm.go); overrides on rotation")
	def("sensor", "GOFAST_PACE_MS", "0 (off)", "login-flow response pacing base in ms (+0-800 ms)")
	def("sensor", "GOFAST_TSEED", "from the script", "tests: force the transpose seed")
	def("sensor", "GOFAST_SEED_CACHE", "sensor/seed_cache.json", "section0 → transpose seed cache file")
	def("sensor", "GOFAST_SCRIPTDATA_CACHE", "sensor/scriptdata_cache.json", "script → delivery constants cache file")
	def("sensor", "GOFAST_AKRUN", "on", `"0" forbids the local node run that completes section0 / the ajr format (those versions answer 422)`)
	def("sensor", "GOFAST_ANCHOR", "server", `"caller" keeps the caller's anchorMs on the login flow instead of re-anchoring at the first send`)
	def("sensor", "GOFAST_DEVL", "derived from scriptUrl", "login-flow per-delivery token override")
	def("sensor", "GOFAST_POOL", "off", `"1" replays captured progressions instead of synthesising (experiments)`)
	def("sensor", "GOFAST_AGE_FLOOR", "on", `"0" claims a strictly wall-clock session age`)
	def("sensor", "GOFAST_INF", "canonical", `"empty" blanks the ffs/inf pair`)
	def("sensor", "GOFAST_AJR", "from the delivery", `"numeric" forces the old numeric ajr head`)
	def("sensor", "GOFAST_SWW", "current", `"legacy" keeps the canonical's sww field as captured`)
	def("sensor", "GOFAST_S1XX", "on", `"off" skips inserting the current script generation's new fields`)
	def("sensor", "GOFAST_GEN1030", "on", `"off" skips the fields the 2026-10-30 script added (oed, rext, sww.ext)`)
	def("sensor", "GOFAST_GEN1205", "off (per-delivery)", `the DOUBLED SWW (even members s026..s074 = their odd twins) + sww.ext — the marker that clears _abck on a GEN1205 delivery (ECdASLc2 A/B 12-10). PER-DELIVERY, sandbox-detected (ScriptData.Gen1205); this env is a debug override only ("on"/"off"). Set "on" to force the doubled-sww shape when the sandbox can't run`)
	def("sensor", "GOFAST_SCRIPTGENV2", "off (per-delivery)", `the top-level s219..s240 block — a generation feature INDEPENDENT of the doubled sww (some GEN1205 deliveries carry it, ECdASLc2 does not; 12-10 split). PER-DELIVERY, sandbox-detected (ScriptData.ScriptGenV2); this env is a debug override only ("on"/"off")`)
	def("sensor", "GOFAST_RANDOM_PROFILE", "off", `"1" picks a random device profile per session`)
	def("sensor", "GOFAST_RETARGET", "off", `"1" rewrites a sandbox sensor's device to the caller's platform (breaks the clear; experiments)`)
	def("sensor", "GOFAST_VENDOR_DIR", "sensor/vendor", "vendor fixture folder")
	def("sensor", "ROOLINK_API_KEY", "none", "roolink /parse key (operator tool `gofast parse` only)")
	def("sensor", "ROOLINK_BASE_URL", "roolink.io", "roolink API base URL")
	def("sensor", "HYPER_API_KEY", "none", "Hyper Solutions key `gofast flow --pixel-provider hyper` posts the /akam/13/pixel_<id> body with")

	// sandbox: /sensor-sandbox and wred
	def("sandbox", "GOFAST_WRED", "D:/wre-bin/wred.exe", "path of the wred sandbox binary")
	def("sandbox", "GOFAST_WRED_ROOT", "wred default", "wred workspace root (holds captured profiles)")
	def("sandbox", "GOFAST_WRED_PROFILE", "built-in", "sandbox profile id to mount")
	def("sandbox", "GOFAST_WRED_FINGERPRINT", "profile's", "fingerprint override passed to wred")
	def("sandbox", "GOFAST_NO_WRED", "off", `"1" never starts wred (tests)`)
	def("sandbox", "GOFAST_SENSOR_AUTOSANDBOX", "off", `"1" lets plain /sensor fall back to the sandbox once (cached per version) when static+node cannot resolve a new shape, instead of a hard 422`)
	def("sandbox", "GOFAST_SANDBOX_PIN", "on", `"0" lets the sandbox fetch the script itself instead of the caller's bytes`)
	def("sandbox", "GOFAST_SANDBOX_TRIES", "3", "sandbox solves per request when the pin is missed")
	def("sandbox", "GOFAST_HARVEST_DIR", "captures/sandbox", "where sandbox solves are saved")
	def("sandbox", "GOFAST_GRIDPOOL_WRED_MAC_OK", "off", `"1" lets `+"`gofast gridpool --from-wred`"+` harvest Mac grids without a Windows profile (A/B or Mac callers only)`)

	// sbsd: /sbsd
	def("sbsd", "GOFAST_SBSD_BUILDS", "sbsd_builds.json", "the SBSD build store")
	def("sbsd", "GOFAST_SBSD_STATIC", "on", `"0" stops learning unknown builds from their script (they answer 409/422)`)
	def("sbsd", "GOFAST_SBSD_STATIC_DIR", "sbsdstatic", "static reads of stored builds (donors) and learned work files")
	def("sbsd", "GOFAST_SBSD_STATIC_BUILDS", "sbsd_builds_static.json", "the static store of the S5 A/B (`template: \"static\"`)")
	def("sbsd", "GOFAST_SBSD_STATIC_EXCLUDE", "none", "tests: a build that may not be its own donor")
	def("sbsd", "GOFAST_PYTHON", "python", "python used by jsrun/sbsdtemplate.py")
	def("sbsd", "GOFAST_SBSD_AUTOLEARN", "off", `"1" learns unknown builds from one bypass.fast body (fallback after static); needs GOFAST_DEBUG_EXTERNAL=1`)
	def("sbsd", "GOFAST_DEBUG_EXTERNAL", "off", `"1" lets serve call bypass.fast (autolearn, experiments, CFI check) — debugging only, never in production`)
	def("sbsd", "BYPASS_API_KEY", "none", "bypass.fast key for autolearn when the request carries no x-api-key")
	def("sbsd", "GOFAST_BYPASS_URL", "https://api.bypass.fast/v1/solve/akamai", "bypass.fast endpoint")
	def("sbsd", "GOFAST_SBSD_CFI", "on", `"0" sends the template's checksum pair uncorrected (A/B control only)`)
	def("sbsd", "GOFAST_SBSD_FAIL_DUMP", "on", `"0" stops dumping a CFI-422 failing body/plain/script to debug/sbsd_fail (sbsd_cfi.go)`)
	def("sbsd", "GOFAST_NODE_WORKER", "on", `DEFAULT ON: runs the SBSD oracle (jsrun/sbsdrun.js) in one warm, persistent node worker instead of spawning node per request (~1.5-2 s/body -> ~fast); "0" opts out; falls back to a per-request spawn if the worker fails`)
	def("sbsd", "GOFAST_PYTHON_WORKER", "on", `DEFAULT ON: runs the SBSD static-learn template builder (jsrun/sbsdtemplate.py) in one warm, persistent python worker instead of spawning python per learn, paying the numpy/scipy import once (~1.5-2.5 s cold -> ~0.8 s warm); "0" opts out; falls back to a per-request spawn if the worker fails`)
	def("sbsd", "GOFAST_SBSD_CFI_CHECK", "off", `"1" checks every request's checksums against a provider body (one provider call each)`)
	def("sbsd", "GOFAST_SBSD_DELAY_MS", "500-900", `response pacing "min-max" in ms; "0" turns it off`)
	def("sbsd", "GOFAST_SBSD_ROTATE", "off", `"1" gives every level-1 body a donor device + drawn Chrome patch + rtt fix (research; off by default, see serve_sbsd.go)`)
	def("sbsd", "GOFAST_SBSD_LIVE_SHIFT_MS", "place at now", "level 6: move the live body's times by exactly n ms")

	// akm: the hosted service (akm.kubap.pl) around the engine; off unless AKM_DB_URL is set
	def("serve", "GOFAST_HOME", "<exe>/data, else the exe's folder", "the folder serve works in: jsrun/, the stores, dumps, failures (relative = from the .env's folder)")
	def("akm", "AKM_ENV_FILE", ".env beside the exe", "KEY=VALUE file loaded at start (the real environment wins)")
	def("akm", "AKM_DB_URL", "off", "Postgres URL of the akm database; set = keys, history, logs and the frontend are on")
	def("akm", "AKM_ADMIN_TOKEN", "none (required with AKM_DB_URL)", "the frontend's sign-in token, at least 12 characters")
	def("akm", "AKM_DATA_DIR", "the working folder", "where refused requests are saved (failures/)")
	def("akm", "AKM_ALLOW_LOCAL", "off", `"1" lets 127.0.0.1 call without X-Akm-Key (dev, `+"`gofast flow`"+`)`)
	def("akm", "AKM_HISTORY_DAYS", "30", "attempts, runs and logs older than this are deleted")
	def("akm", "AKM_REMOTE", "none", "the hosted server `gofast sbsd pull` downloads a build's folder from (with AKM_ADMIN_TOKEN), and `gofast flow` solves on")
	def("akm", "AKM_KEY", "none", "the key `gofast flow` sends to the hosted server (the app's AKAMAI_API_KEY)")
}

// Get returns the value of a registered knob exactly as os.Getenv does. Reading an unregistered name panics: that
// is a programming error the config test catches before it ships.
func Get(name string) string {
	if _, ok := knobs[name]; !ok {
		panic("config: unregistered knob " + name + " (add it to akamai/config/config.go)")
	}
	return os.Getenv(name)
}

// Known reports whether name is a registered knob.
func Known(name string) bool {
	_, ok := knobs[name]
	return ok
}

// All returns every knob, by area then name.
func All() []Knob {
	out := make([]Knob, 0, len(knobs))
	for _, k := range knobs {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Area != out[j].Area {
			return out[i].Area < out[j].Area
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Set returns the knobs that have a value in the environment, by name.
func Set() []Knob {
	var out []Knob
	for _, k := range All() {
		if os.Getenv(k.Name) != "" {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Unknown returns the GOFAST_* and AKM_* variables in the environment that no code reads.
func Unknown() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if (strings.HasPrefix(up, "GOFAST_") || strings.HasPrefix(up, "AKM_")) && !Known(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Print writes the table `--print-config` shows: every knob with its value (or default) and meaning.
func Print(w io.Writer) {
	area := ""
	for _, k := range All() {
		if k.Area != area {
			area = k.Area
			fmt.Fprintf(w, "\n[%s]\n", area)
		}
		v := os.Getenv(k.Name)
		shown := "(default: " + k.Default + ")"
		if v != "" {
			shown = "= " + redact(k.Name, v)
		}
		fmt.Fprintf(w, "  %-28s %-34s %s\n", k.Name, shown, k.Meaning)
	}
	if u := Unknown(); len(u) > 0 {
		fmt.Fprintf(w, "\nWARNING: set but read by nothing: %s\n", strings.Join(u, ", "))
	}
}

// Summary is the startup log's one line: the knobs that are set, and any unknown GOFAST_* variable.
func Summary() string {
	var parts []string
	for _, k := range Set() {
		parts = append(parts, k.Name+"="+redact(k.Name, os.Getenv(k.Name)))
	}
	s := "knobs set: none (all defaults)"
	if len(parts) > 0 {
		s = "knobs set: " + strings.Join(parts, " ")
	}
	if u := Unknown(); len(u) > 0 {
		s += " | WARNING unknown: " + strings.Join(u, " ")
	}
	return s
}

func redact(name, v string) string {
	// a URL with credentials (AKM_DB_URL): keep everything but the password
	if u, err := url.Parse(v); err == nil && u.User != nil {
		if _, has := u.User.Password(); has {
			u.User = url.UserPassword(u.User.Username(), "xxxx")
			return strings.Replace(u.String(), "xxxx", "****", 1)
		}
	}
	if strings.Contains(name, "KEY") || strings.Contains(name, "TOKEN") || strings.Contains(name, "PASSWORD") {
		if len(v) <= 4 {
			return "****"
		}
		return v[:4] + "…"
	}
	return v
}

// LoadDotEnv reads KEY=VALUE lines from path into the environment, for the hosted service (pm2 has no .env
// support). Variables already set in the real environment win. A missing file is not an error.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("%s:%d: want KEY=VALUE", path, n)
		}
		name = strings.TrimSpace(strings.TrimPrefix(name, "export "))
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := os.LookupEnv(name); !set {
			os.Setenv(name, value)
		}
	}
	return sc.Err()
}
