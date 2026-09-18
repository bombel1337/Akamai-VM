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

// TestServeDumpsExchange checks that a /sensor call leaves behind everything needed to debug it later:
// the delivery script, the request, and the sensor that came back.
//
// This matters because akamai re-randomises the delivery per fetch — the script a bad sensor was built
// from is gone the moment the caller retries, and without it neither `gofast validate` nor the pipeline
// diagnostics can say anything about what went wrong.
func TestServeDumpsExchange(t *testing.T) {
	// A different DELIVERY from TestServeSensorColdStart's, on purpose — note sandbox_dump2 would not do,
	// it is the same delivery as sandbox_dump (same section0, same script). The scriptdata cache is
	// process-wide and is consulted by section0 as well as by script hash, so two tests resolving one
	// delivery interfere: the second gets a hit, serve never re-imports, and the cold-start test's "was it
	// cached?" assertion fails for a reason that has nothing to do with what it measures.
	raw, err := os.ReadFile("sandbox_dump3.json")
	if err != nil {
		t.Skip(err)
	}
	var cap struct {
		Script    string `json:"script"`
		ScriptUrl string `json:"scriptUrl"`
	}
	if json.Unmarshal(raw, &cap) != nil || cap.Script == "" {
		t.Skip("no capture")
	}

	tmp := t.TempDir()
	dump := filepath.Join(tmp, "dump")
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", dump)
	t.Setenv("GOFAST_PACE_MS", "0")

	body, _ := json.Marshal(map[string]any{
		// /sensor needs a known ajr format; this test is about the dump, not ajr resolution.
		"ajrEncoding": sensor.AjrEncoding{Kind: "sha256-sum"},
		"script":      cap.Script,
		"scriptUrl": cap.ScriptUrl,
		"pageUrl":   "https://accounts.zalando.com/login",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF",
		"userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
	})
	w := httptest.NewRecorder()
	handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", strings.NewReader(string(body))))
	if w.Code != http.StatusOK {
		t.Fatalf("POST /sensor = %d, want 200\n%s", w.Code, w.Body.String())
	}

	// the script must round-trip byte-exactly: a truncated or re-encoded copy will not reproduce the bug
	got, err := os.ReadFile(filepath.Join(dump, "script.js"))
	if err != nil {
		t.Fatalf("script.js not dumped: %v", err)
	}
	if string(got) != cap.Script {
		t.Errorf("dumped script differs from the one posted (%d vs %d bytes)", len(got), len(cap.Script))
	}

	sensorFile := filepath.Join(dump, "post0_sensor.txt")
	sd, err := os.ReadFile(sensorFile)
	if err != nil {
		t.Fatalf("post0_sensor.txt not dumped: %v", err)
	}
	var resp struct {
		SensorData string `json:"sensorData"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if string(sd) != resp.SensorData {
		t.Error("dumped sensor differs from the one returned to the caller")
	}

	// the input must be readable without the 600KB script inlined, and must say which post it was
	inp, err := os.ReadFile(filepath.Join(dump, "post0_input.json"))
	if err != nil {
		t.Fatalf("post0_input.json not dumped: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(inp, &meta); err != nil {
		t.Fatalf("dumped input is not valid JSON: %v", err)
	}
	if s, _ := meta["script"].(string); !strings.HasPrefix(s, "<") {
		t.Errorf("input dump inlined the script instead of eliding it: %.40q", s)
	}
	if meta["bmsz"] != "3224898~YAAQxyz~1~ABCDEF" {
		t.Errorf("input dump lost the request fields: bmsz=%v", meta["bmsz"])
	}
	if idx, _ := meta["_postIndex"].(float64); idx != 0 {
		t.Errorf("_postIndex = %v, want 0 for a session's first post", meta["_postIndex"])
	}
}

// TestPostIndexRestartsPerSession pins the numbering: a request with no Context starts a session.
func TestPostIndexRestartsPerSession(t *testing.T) {
	if got := nextPostIndex(""); got != 0 {
		t.Errorf("first post = %d, want 0", got)
	}
	if got := nextPostIndex("ctx"); got != 1 {
		t.Errorf("second post = %d, want 1", got)
	}
	if got := nextPostIndex("ctx"); got != 2 {
		t.Errorf("third post = %d, want 2", got)
	}
	if got := nextPostIndex(""); got != 0 {
		t.Errorf("new session = %d, want 0", got)
	}
}

// TestDumpDisabled honours the off switch.
func TestDumpDisabled(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("GOFAST_DEBUG_DIR", tmp)
	t.Setenv("GOFAST_DEBUG_DUMP", "0")
	dumpExchange(&sensorRequest{Script: "x"}, "3;0;1;0;1;a;b;c", "", 0, nil)
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("GOFAST_DEBUG_DUMP=0 still wrote %d file(s)", len(entries))
	}
}
