package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gofast/sensor"
)

const win153UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"

// isolateServe points every cache and dump at a temp dir and resets the in-process caches.
func isolateServe(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "debug"))
	t.Setenv("GOFAST_JSRUN", tmp)
	t.Setenv("GOFAST_HARVEST_DIR", filepath.Join(tmp, "harvest"))
	t.Setenv("GOFAST_PACE_MS", "0")
	t.Setenv("GOFAST_TSEED", "")
	t.Setenv("GOFAST_POOL", "0")
	sandboxSolved.Range(func(k, _ any) bool { sandboxSolved.Delete(k); return true })
	sensor.ForgetScriptDataMemory()
	t.Cleanup(sensor.ForgetScriptDataMemory)
	return tmp
}

// stubSandbox replaces the browser solve for one test and counts calls.
func stubSandbox(t *testing.T, fn func(pageURL, ua string) (sensor.WredDelivery, error)) *int {
	t.Helper()
	calls := 0
	prev := solveDeliveryViaWred
	solveDeliveryViaWred = func(pageURL, ua string, _ *sensor.ScriptPin) (sensor.WredDelivery, error) {
		calls++
		return fn(pageURL, ua)
	}
	t.Cleanup(func() { solveDeliveryViaWred = prev })
	return &calls
}

func postSensor(t *testing.T, h http.HandlerFunc, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodPost, "/sensor", strings.NewReader(string(raw))))
	return w
}

// refusingCapture is a delivery static extraction still REFUSES (din/dvc: no ordering lands) together
// with the payloads akamai's own script built for it in the sandbox.
//
// It was vendor_f3_dump until 2026-09-17, when the forward Aq reader made that delivery resolve
// statically. These tests need one that does not resolve, or they assert nothing.
func refusingCapture(t *testing.T) (script, scriptURL string, payloads []string) {
	t.Helper()
	raw, err := os.ReadFile("sensor-values-real-clock.json")
	if err != nil {
		t.Skip(err)
	}
	var c struct {
		Script    string   `json:"script"`
		ScriptURL string   `json:"scriptUrl"`
		Vendor    []string `json:"vendor"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Script == "" || len(c.Vendor) == 0 {
		t.Skip("capture lacks a script or payloads")
	}
	return c.Script, c.ScriptURL, c.Vendor
}

func refusingBody(script, scriptURL string) map[string]any {
	return map[string]any{
		"script": script, "scriptUrl": scriptURL,
		"pageUrl": "https://accounts.zalando.com/authenticate",
		"bmsz":    "3224898~YAAQxyz~1~ABCDEF", "userAgent": win153UA,
	}
}

// /sensor never reaches for the sandbox, and refuses a script it cannot read quickly.
func TestSensorStaticRefusesWithoutSandbox(t *testing.T) {
	script, scriptURL, _ := refusingCapture(t)
	isolateServe(t)
	calls := stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
		t.Error("/sensor called the sandbox")
		return sensor.WredDelivery{}, nil
	})

	start := time.Now()
	w := postSensor(t, handleSensor, refusingBody(script, scriptURL))
	took := time.Since(start)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /sensor = %d, want 422: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "/sensor-sandbox") {
		t.Errorf("422 should point at /sensor-sandbox: %s", w.Body.String())
	}
	if *calls != 0 {
		t.Errorf("sandbox calls = %d", *calls)
	}
	if took > 10*time.Second {
		t.Errorf("refusal took %s; /sensor must fail fast", took)
	}
	t.Logf("refused in %s", took.Round(time.Millisecond))
}

// /sensor-sandbox fills what static cannot (din/dvc here), caches it, and the next /sensor for that
// script is served from the cache without a sandbox call.
func TestSensorSandboxSolvesThenSensorUsesCache(t *testing.T) {
	script, scriptURL, payloads := refusingCapture(t)
	tmp := isolateServe(t)
	calls := stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
		return sensor.DeliveryFromSandboxPayloads(script, payloads)
	})
	body := refusingBody(script, scriptURL)

	w := postSensor(t, handleSensorSandbox, body)
	if w.Code != http.StatusOK {
		t.Fatalf("/sensor-sandbox = %d: %s", w.Code, w.Body.String())
	}
	if *calls != 1 {
		t.Fatalf("sandbox calls = %d, want 1", *calls)
	}
	var resp struct{ SensorData, Context string }
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !strings.Contains(resp.SensorData, "2crdF+RRLpwbEOhLv9Dp2Dokp6k/nnyjkrILSyH0jIg=") {
		t.Fatalf("sensor does not carry the capture's section0: %.100s", resp.SensorData)
	}

	cached, err := os.ReadFile(filepath.Join(tmp, "scriptdata.json"))
	var entries map[string]sensor.ScriptData
	if err != nil || json.Unmarshal(cached, &entries) != nil || len(entries) != 1 {
		t.Fatalf("cache unreadable (err %v): %s", err, cached)
	}
	wantDin := "[12 4 9 18 6 1 13 11 21 5 16 10 7 0 2 17 14 20 19 8 15 3 22]"
	for _, sd := range entries {
		if got := fmt.Sprint(sd.Din); got != wantDin || sd.Ajr == nil {
			t.Fatalf("cached entry din %s ajr %v, want the sandbox's din %s and an ajr format", got, sd.Ajr, wantDin)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(tmp, "harvest", "*.json")); len(matches) != 1 {
		t.Errorf("harvest files = %v, want one", matches)
	}

	if w := postSensor(t, handleSensor, body); w.Code != http.StatusOK {
		t.Fatalf("warm /sensor = %d: %s", w.Code, w.Body.String())
	}
	if *calls != 1 {
		t.Errorf("warm /sensor reached the sandbox (calls = %d)", *calls)
	}

	// Later posts continue on the context without the script.
	next := map[string]any{"context": resp.Context}
	for k, v := range body {
		if k != "script" {
			next[k] = v
		}
	}
	if w := postSensor(t, handleSensorSandbox, next); w.Code != http.StatusOK {
		t.Fatalf("post1 = %d: %s", w.Code, w.Body.String())
	}
}

// TestSandboxRetriesForItsVersion: when the pin is missed the sandbox runs whatever version the page serves,
// so a solve that lands on another one is cached for that version and the wanted one is tried again, up to
// GOFAST_SANDBOX_TRIES solves. A pinned solve ran the caller's script, so it is never retried.
func TestSandboxRetriesForItsVersion(t *testing.T) {
	const want = "wantedVersion00000000000000000000000000000000="
	const scriptURL, script = "https://accounts.zalando.com/akam/s", "/* the caller's bytes */"
	var gotPin *sensor.ScriptPin
	run := func(serve []string, pinned bool) (sensor.WredDelivery, error, int) {
		sandboxSolved.Range(func(k, _ any) bool { sandboxSolved.Delete(k); return true })
		old := solveDeliveryViaWred
		t.Cleanup(func() { solveDeliveryViaWred = old })
		calls := 0
		solveDeliveryViaWred = func(_, _ string, pin *sensor.ScriptPin) (sensor.WredDelivery, error) {
			gotPin = pin
			v := serve[min(calls, len(serve)-1)]
			calls++
			return sensor.WredDelivery{Data: sensor.ScriptData{Ver: v, Key: 1}, Pinned: pinned}, nil
		}
		d, err := sandboxDelivery("https://accounts.zalando.com/authenticate", "", scriptURL, script, want)
		return d, err, calls
	}
	t.Setenv("GOFAST_HARVEST_DIR", "off")
	if d, err, calls := run([]string{want}, true); err != nil || d.Data.Ver != want || calls != 1 {
		t.Fatalf("pinned solve: got %q, %v after %d solves", d.Data.Ver, err, calls)
	}
	if gotPin == nil || gotPin.URL != scriptURL || gotPin.Source != script {
		t.Fatalf("the caller's script was not pinned: %+v", gotPin)
	}
	if _, err, calls := run([]string{"otherA"}, true); err == nil || calls != 1 || !strings.Contains(err.Error(), "caller's own script") {
		t.Fatalf("pinned off-version solve: %v after %d solves, want one solve and a refusal", err, calls)
	}
	if d, err, calls := run([]string{"otherA", "otherB", want}, false); err != nil || d.Data.Ver != want || calls != 3 {
		t.Fatalf("pin missed, third solve has the version: got %q, %v after %d solves", d.Data.Ver, err, calls)
	}
	if _, ok := sandboxSolved.Load("otherA"); !ok {
		t.Error("an off-version solve was not kept for its own version")
	}
	if _, err, calls := run([]string{"otherA"}, false); err == nil || calls != 3 || !strings.Contains(err.Error(), "different script version") {
		t.Fatalf("never the version: %v after %d solves, want a refusal after 3", err, calls)
	}
	t.Setenv("GOFAST_SANDBOX_TRIES", "1")
	if _, _, calls := run([]string{"otherA", want}, false); calls != 1 {
		t.Errorf("GOFAST_SANDBOX_TRIES=1 made %d solves", calls)
	}
	t.Setenv("GOFAST_SANDBOX_PIN", "0")
	if run([]string{want}, false); gotPin != nil {
		t.Error("GOFAST_SANDBOX_PIN=0 still pinned")
	}
}

// bogusDelivery is a first-post /sensor request whose `script` can never resolve statically (it is not an
// akamai delivery at all), so it exercises the fallback gate deterministically — independent of whether any
// capture fixture still refuses. A valid Chrome UA and bmsz are required before the resolve stage is reached.
func bogusDelivery() map[string]any {
	return map[string]any{
		"script":    "/* not an akamai delivery */ var x = 1; function f(){ return x; }",
		"scriptUrl": "https://accounts.zalando.com/akam/13/abc123",
		"pageUrl":   "https://accounts.zalando.com/authenticate",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF", "userAgent": win153UA,
	}
}

// TestSensorAutosandboxGate covers the B1 self-heal gate on plain /sensor (modeStatic):
//   - default (flag off): an unresolvable shape is refused WITHOUT touching the sandbox, and the refusal
//     bumps the new-shape canary counter;
//   - GOFAST_SENSOR_AUTOSANDBOX=1: the same request now ATTEMPTS the sandbox (mocked) before refusing.
func TestSensorAutosandboxGate(t *testing.T) {
	t.Run("off: refuses without the sandbox and counts the new shape", func(t *testing.T) {
		isolateServe(t)
		calls := stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
			t.Error("/sensor reached the sandbox with the flag off")
			return sensor.WredDelivery{}, nil
		})
		before := newShapeCount.Load()
		w := postSensor(t, handleSensor, bogusDelivery())
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("POST /sensor = %d, want 422: %s", w.Code, w.Body.String())
		}
		if *calls != 0 {
			t.Errorf("sandbox calls = %d, want 0", *calls)
		}
		if got := newShapeCount.Load() - before; got != 1 {
			t.Errorf("newShapeCount rose by %d, want 1", got)
		}
	})

	t.Run("on: attempts the sandbox before refusing", func(t *testing.T) {
		isolateServe(t)
		t.Setenv("GOFAST_SENSOR_AUTOSANDBOX", "1")
		t.Setenv("GOFAST_SANDBOX_TRIES", "1") // one mocked solve, deterministic
		calls := stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
			return sensor.WredDelivery{}, fmt.Errorf("stub: no browser in the test")
		})
		w := postSensor(t, handleSensor, bogusDelivery())
		// The stub cannot solve, so the request still refuses — but it must have TRIED the sandbox, which
		// is the whole point of the flag (a new shape gets one slow attempt, not an instant 422).
		if *calls != 1 {
			t.Fatalf("sandbox calls = %d, want 1 (the flag should route modeStatic through the sandbox)", *calls)
		}
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("POST /sensor = %d, want 422 (stub cannot solve): %s", w.Code, w.Body.String())
		}
	})
}

// TestSandboxAllowed is the pure gate: /sensor-sandbox always may; plain /sensor may only with the flag on.
func TestSandboxAllowed(t *testing.T) {
	t.Setenv("GOFAST_SENSOR_AUTOSANDBOX", "")
	if sandboxAllowed(modeStatic) {
		t.Error("modeStatic should not reach the sandbox by default")
	}
	if !sandboxAllowed(modeSandbox) {
		t.Error("modeSandbox must always reach the sandbox")
	}
	t.Setenv("GOFAST_SENSOR_AUTOSANDBOX", "1")
	if !sandboxAllowed(modeStatic) {
		t.Error("GOFAST_SENSOR_AUTOSANDBOX=1 must let modeStatic reach the sandbox")
	}
}

// A sandbox that ran a different script version must not lend its constants.
func TestSensorSandboxRejectsRotatedScript(t *testing.T) {
	script, scriptURL, payloads := refusingCapture(t)
	isolateServe(t)
	stubSandbox(t, func(string, string) (sensor.WredDelivery, error) {
		d, err := sensor.DeliveryFromSandboxPayloads(script, payloads)
		d.Data.Ver = "someOtherVersion0000000000000000000000000000="
		return d, err
	})
	w := postSensor(t, handleSensorSandbox, refusingBody(script, scriptURL))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "different script version") {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
}
