package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"gofast/sensor"
	"gofast/akamai/config"
)

// solveDeliveryViaWred is the sandbox solve. A variable so tests can stand in for the browser.
var solveDeliveryViaWred = sensor.SolveDeliveryViaWredPinned

var (
	// sandboxLocks serialises cold solves per section0, so parallel first requests launch one browser.
	sandboxLocks sync.Map // section0 -> *sync.Mutex
	// sandboxSolved remembers each section0's solve for this process: the constants step and the ajr
	// step of one request (and later requests) reuse it instead of solving twice.
	sandboxSolved sync.Map // section0 -> sensor.WredDelivery
)

// sandboxDelivery returns the sandbox's solve of the caller's script (script, served at scriptURL) for the
// version wantSection0 ("" when the caller's section0 is unknown).
//
// The sandbox runs the CALLER'S bytes: wred has no script override, so it is pointed at a local proxy that
// answers the script URL with them (sensor/wredpin.go). Before that it fetched the page and ran whatever
// version akamai served it, which differs per fetch — 3 solves of 3 landed on another version on LvaRmD7U
// (2026-10-13, runs\pin-2), each costing ~25 s and the request.
//
// When the pin is missed (no script given, or the page fetched it some way the proxy could not answer) the
// solve is of whatever akamai served: an off-version solve is cached for the sessions that get THAT version
// and the wanted one gets up to GOFAST_SANDBOX_TRIES solves. A PINNED solve that reports another section0
// is not retried — it ran the caller's own script, so the disagreement is in our reading of that script.
func sandboxDelivery(pageURL, ua, scriptURL, script, wantSection0 string) (sensor.WredDelivery, error) {
	if wantSection0 != "" {
		if v, ok := sandboxSolved.Load(wantSection0); ok {
			return v.(sensor.WredDelivery), nil
		}
	}
	lk, _ := sandboxLocks.LoadOrStore(wantSection0, &sync.Mutex{})
	mu := lk.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	if wantSection0 != "" {
		if v, ok := sandboxSolved.Load(wantSection0); ok {
			return v.(sensor.WredDelivery), nil
		}
	}

	var pin *sensor.ScriptPin
	if script != "" && scriptURL != "" && config.Get("GOFAST_SANDBOX_PIN") != "0" {
		pin = &sensor.ScriptPin{URL: scriptURL, Source: script}
	}
	var seen []string
	for try := 1; ; try++ {
		start := time.Now()
		solved, err := solveDeliveryViaWred(pageURL, ua, pin)
		if err != nil {
			return sensor.WredDelivery{}, err
		}
		got := solved.Data.Ver
		how := "fetched by the sandbox"
		if solved.Pinned {
			how = "caller's script"
		} else if pin != nil {
			how = "PIN MISSED, fetched by the sandbox"
		}
		fmt.Fprintf(os.Stderr, "gofast serve: sandbox solved section0=%s key=%d in %s (ajr=%v, %s, try %d)\n",
			got, solved.Data.Key, time.Since(start).Round(time.Millisecond), solved.Data.Ajr, how, try)
		if got != "" {
			sandboxSolved.Store(got, solved)
			harvestSandbox(solved)
		}
		if wantSection0 == "" || got == wantSection0 {
			return solved, nil
		}
		if solved.Pinned {
			return sensor.WredDelivery{}, fmt.Errorf(
				"the sandbox ran the caller's own script and it reports section0 %s, but static extraction read %s from it", got, wantSection0)
		}
		seen = append(seen, got)
		if try >= sandboxTries() {
			return sensor.WredDelivery{}, fmt.Errorf(
				"the sandbox ran a different script version %d time(s) (%v, wanted %s) — akamai rotated it between fetches; retry",
				try, seen, wantSection0)
		}
	}
}

// sandboxTries is how many solves a request may spend looking for its own script version when the pin is
// missed ($GOFAST_SANDBOX_TRIES, default 3; each solve is ~25 s).
func sandboxTries() int {
	if n, err := strconv.Atoi(config.Get("GOFAST_SANDBOX_TRIES")); err == nil && n >= 1 {
		return n
	}
	return 3
}

// harvestSandbox saves a solve as a static-extraction fixture (script + the constants the real script
// produced), so every sandbox call adds a case to TestCorpusNeverWrong. Best-effort.
func harvestSandbox(d sensor.WredDelivery) {
	if d.Script == "" || d.Data.Valid() != nil {
		return
	}
	path := sandboxCapturePath(d.Data.Ver)
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	fixture := map[string]any{
		"note":          "Solved by /sensor-sandbox: akamai's own script in the wred sandbox; constants read off its payloads.",
		"source":        "wred",
		"capturedAt":    time.Now().UTC().Format(time.RFC3339),
		"script":        d.Script,
		"section0":      d.Data.Ver,
		"transposeSeed": d.Data.Key,
		"din":           d.Data.Din,
		"dvc":           d.Data.Dvc,
		"ajr":           d.Data.Ajr,
		"payloads":      d.Payloads,
	}
	body, err := json.Marshal(fixture)
	if err != nil {
		return
	}
	if err := os.WriteFile(path, body, 0o644); err == nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sandbox fixture saved -> %s\n", path)
	}
}

// sandboxCapturePath is where the sandbox solve of a script version (its section0) is kept; "" when harvesting is
// off. The dashboard's debug download reads it from the same place.
func sandboxCapturePath(section0 string) string {
	dir := config.Get("GOFAST_HARVEST_DIR")
	if dir == "" {
		dir = filepath.Join("captures", "sandbox")
	}
	if dir == "off" || section0 == "" {
		return ""
	}
	return filepath.Join(dir, "sandbox_"+unsafeName.ReplaceAllString(section0, "_")+".json")
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9]+`)
