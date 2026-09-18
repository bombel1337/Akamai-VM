package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"gofast/sensor"
)

// solveDeliveryViaWred is the sandbox solve. A variable so tests can stand in for the browser.
var solveDeliveryViaWred = sensor.SolveDeliveryViaWred

var (
	// sandboxLocks serialises cold solves per section0, so parallel first requests launch one browser.
	sandboxLocks sync.Map // section0 -> *sync.Mutex
	// sandboxSolved remembers each section0's solve for this process: the constants step and the ajr
	// step of one request (and later requests) reuse it instead of solving twice.
	sandboxSolved sync.Map // section0 -> sensor.WredDelivery
)

// sandboxDelivery returns the sandbox's solve for the script version wantSection0 ("" when the caller's
// section0 is unknown). A solve of a DIFFERENT version is an error: akamai rotated the script between the
// caller's fetch and the sandbox's, and another version's constants make an unparseable sensor.
func sandboxDelivery(pageURL, ua, wantSection0 string) (sensor.WredDelivery, error) {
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

	start := time.Now()
	solved, err := solveDeliveryViaWred(pageURL, ua)
	if err != nil {
		return sensor.WredDelivery{}, err
	}
	got := solved.Data.Ver
	fmt.Fprintf(os.Stderr, "gofast serve: sandbox solved section0=%s key=%d in %s (ajr=%v)\n",
		got, solved.Data.Key, time.Since(start).Round(time.Millisecond), solved.Data.Ajr)
	if got != "" {
		sandboxSolved.Store(got, solved)
		harvestSandbox(solved)
	}
	if wantSection0 != "" && got != wantSection0 {
		return sensor.WredDelivery{}, fmt.Errorf(
			"the sandbox ran a different script version (%s, wanted %s) — akamai rotated it between fetches; retry",
			got, wantSection0)
	}
	return solved, nil
}

// harvestSandbox saves a solve as a static-extraction fixture (script + the constants the real script
// produced), so every sandbox call adds a case to TestCorpusNeverWrong. Best-effort.
func harvestSandbox(d sensor.WredDelivery) {
	if d.Script == "" || d.Data.Valid() != nil {
		return
	}
	dir := os.Getenv("GOFAST_HARVEST_DIR")
	if dir == "" {
		dir = filepath.Join("captures", "sandbox")
	}
	if dir == "off" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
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
	name := "sandbox_" + unsafeName.ReplaceAllString(d.Data.Ver, "_") + ".json"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o644); err == nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sandbox fixture saved -> %s\n", path)
	}
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9]+`)
