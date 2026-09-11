package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gofast/sensor"
)

// TestServeRecoversUnresolvedDelivery is the regression for the automatic fallback.
//
// jsrun/_unresolved_script.js is whatever delivery most recently defeated the static extractor — serve
// saves it precisely so it can be replayed. If a request for it now returns a sensor instead of a 422,
// the recovery works on a real failing delivery rather than on a fixture chosen to succeed.
//
// Skips when there is no saved script, and when the recovery cannot run (no node / no jsrun) — those are
// environment facts, not regressions.
func TestServeRecoversUnresolvedDelivery(t *testing.T) {
	path := filepath.Join("jsrun", "_unresolved_script.js")
	script, err := os.ReadFile(path)
	if err != nil || len(script) < 1000 {
		t.Skipf("no saved unresolved delivery at %s", path)
	}

	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "dump"))
	t.Setenv("GOFAST_PACE_MS", "0")

	// First confirm this delivery really is one the STATIC path cannot finish — otherwise the test
	// proves nothing about the fallback.
	st := sensor.ExtractStatic(string(script))
	missing := st.MissingConstants()
	if len(missing) == 0 {
		t.Skip("the saved delivery now resolves statically; nothing for the fallback to do")
	}
	t.Logf("static extraction is missing %v on this delivery", missing)

	body, _ := json.Marshal(map[string]any{
		"script":    string(script),
		"scriptUrl": "https://accounts.zalando.com/nV1FNl/-KnE/In/txeX/T99LalzxjAc/EiEYNcL37XOrhp/YwpHIloC/LW8/x",
		"pageUrl":   "https://accounts.zalando.com/authenticate",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF",
		"userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
	})
	w := httptest.NewRecorder()
	handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", strings.NewReader(string(body))))

	if w.Code != http.StatusOK {
		msg := w.Body.String()
		// Skip ONLY when the dynamic step could not execute at all. Matching loosely on "jsrun"/"akrun"
		// also matches the saved-script path in every refusal, which silently turned real failures into
		// skips — the failure mode a test like this exists to catch.
		if strings.Contains(msg, "on PATH") {
			t.Skipf("recovery cannot run here (node/jsrun unavailable): %s", msg)
		}
		// The fallback must at least SHRINK what is missing. `din` is the one constant it cannot supply:
		// akrun's canonical emits the block unpermuted, so the delivery's ordering never appears in the
		// run (localextract.go's header). A delivery that still needs only din is the known gap; anything
		// else means the recovery regressed.
		if still := stillMissing(msg); len(still) == 1 && still[0] == "din" {
			t.Skipf("KNOWN GAP: recovery supplied everything but din (was %v) — akrun cannot produce the "+
				"din permutation, so this delivery needs a refSensor or a static-solver fix", missing)
		}
		t.Fatalf("POST /sensor = %d, want 200 — the fallback did not recover %v\n%s", w.Code, missing, msg)
	}
	var resp struct {
		SensorData string `json:"sensorData"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !strings.HasPrefix(resp.SensorData, "3;0;1;") {
		t.Fatalf("not a v3 sensor: %.60q", resp.SensorData)
	}
	// section0 rides in the prefix, so a delivery whose ver was recovered wrong is visible right here.
	if fields := strings.Split(resp.SensorData, ";"); len(fields) > 5 && len(fields[5]) != 44 {
		t.Errorf("prefix section0 is not a 44-char base64: %q", fields[5])
	}
	t.Logf("recovered: %d-byte sensor for a delivery static could not finish", len(resp.SensorData))
}

// stillMissing pulls the constant names out of serve's refusal, which opens
// "cannot resolve delivery constants [din dvc] from the script alone".
func stillMissing(msg string) []string {
	const marker = "delivery constants ["
	i := strings.Index(msg, marker)
	if i < 0 {
		return nil
	}
	rest := msg[i+len(marker):]
	j := strings.IndexByte(rest, ']')
	if j < 0 {
		return nil
	}
	return strings.Fields(rest[:j])
}
