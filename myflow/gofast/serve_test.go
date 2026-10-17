package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gofast/sensor"
)

// TestReportStaticVsTruth exercises the cross-check the live harness runs on every delivery it warms
// (vendoraccept.go), against a fixture whose constants are known. The harness path itself needs wred, so
// this is the only place the reporting code runs offline — and a panic or a false DIFF there would show
// up mid-run, in the middle of a live session, where it is expensive to notice.
func TestReportStaticVsTruth(t *testing.T) {
	raw, err := os.ReadFile("sandbox_dump.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script        string `json:"script"`
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
		Din           []int  `json:"din"`
		Dvc           string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no capture")
	}
	truth := sensor.ScriptData{Din: cap.Din, Dvc: cap.Dvc, Key: cap.TransposeSeed, Ver: cap.Section0}
	if err := truth.Valid(); err != nil {
		t.Fatalf("fixture constants are not usable as an oracle: %v", err)
	}
	reportStaticVsTruth(cap.Script, truth) // prints to stderr; the assertion is that it agrees
	got := sensor.ExtractStatic(cap.Script)
	if missing := got.MissingConstants(); len(missing) != 0 {
		t.Errorf("static extraction missing %v on a delivery the harness would score", missing)
	}
	if got.Data.Ver != truth.Ver || got.Data.Dvc != truth.Dvc || got.Data.Key != truth.Key {
		t.Errorf("static extraction disagrees with the payload-derived oracle")
	}
}

// TestServeSensorColdStart is the end-to-end gate for the offline generator: POST /sensor with nothing
// but the delivery's script, a bm_sz and a User-Agent — no `scriptData`, no `refSensor`, and an EMPTY
// cache — and get a sensor back.
//
// Until din and dvc became computable this request was answered 422 "cannot resolve delivery constants
// [din dvc]", because serving a grid with another delivery's ordering is structurally dead on arrival.
// Keep caches and debug artifacts in a temp dir, and require static extraction so
// a failed test cannot invoke runtime/browser recovery or replace live captures.
func TestServeSensorColdStart(t *testing.T) {
	raw, err := os.ReadFile("sandbox_dump.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script     string `json:"script"`
		ScriptUrl  string `json:"scriptUrl"`
		CipherSeed int    `json:"cipherSeed"`
		Section0   string `json:"section0"`
		Din        []int  `json:"din"`
		Dvc        string `json:"dvc"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no capture")
	}

	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "debug"))
	t.Setenv("GOFAST_JSRUN", tmp)
	t.Setenv("GOFAST_NO_AKRUN", "1")
	t.Setenv("GOFAST_NO_WRED", "1")
	t.Setenv("GOFAST_PACE_MS", "0") // the login-flow response pacing is not what this test measures

	body, _ := json.Marshal(map[string]any{
		// Isolate static ver/key/din/dvc recovery from runtime AJR inference.
		"ajrEncoding": sensor.AjrEncoding{Kind: "sha256-sum"},
		"script":    cap.Script,
		"scriptUrl": cap.ScriptUrl,
		"pageUrl":   "https://accounts.zalando.com/login",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF",
		"userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
	})
	req := httptest.NewRequest(http.MethodPost, "/sensor", strings.NewReader(string(body)))
	w := httptest.NewRecorder()

	start := time.Now()
	handleSensor(w, req)
	took := time.Since(start)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /sensor = %d, want 200\n%s", w.Code, w.Body.String())
	}
	var resp struct {
		SensorData string `json:"sensorData"`
		Context    string `json:"context"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.SensorData == "" {
		t.Fatal("empty sensorData")
	}
	// The prefix carries the delivery's section0, so a sensor built with the wrong delivery's constants
	// is visible right here rather than only at the server.
	if !strings.Contains(resp.SensorData, cap.Section0) {
		t.Errorf("sensor prefix does not carry this delivery's section0 %s\n  got %.120s", cap.Section0, resp.SensorData)
	}

	// The constants it resolved must have been cached, so the next session of this delivery is instant.
	cached, err := os.ReadFile(filepath.Join(tmp, "scriptdata.json"))
	if err != nil {
		t.Fatalf("scriptData was not cached: %v", err)
	}
	var m map[string]struct {
		Din []int  `json:"din"`
		Dvc string `json:"dvc"`
		Ver string `json:"ver"`
	}
	if err := json.Unmarshal(cached, &m); err != nil {
		t.Fatalf("decode cache: %v", err)
	}
	if len(m) != 1 {
		t.Fatalf("cache holds %d entries, want 1", len(m))
	}
	for _, sd := range m {
		if sd.Ver != cap.Section0 || sd.Dvc != cap.Dvc {
			t.Errorf("cached ver/dvc = %s / %s, want %s / %s", sd.Ver, sd.Dvc, cap.Section0, cap.Dvc)
		}
		if len(sd.Din) != len(cap.Din) {
			t.Fatalf("cached din has %d entries, want %d", len(sd.Din), len(cap.Din))
		}
		for i := range sd.Din {
			if sd.Din[i] != cap.Din[i] {
				t.Errorf("cached din = %v, want %v", sd.Din, cap.Din)
				break
			}
		}
	}
	t.Logf("cold /sensor in %v: %d-byte sensor, constants resolved statically and cached", took, len(resp.SensorData))
}
