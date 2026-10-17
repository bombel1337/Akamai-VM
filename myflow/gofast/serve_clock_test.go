package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"gofast/sensor"
)

// Use recorded delivery constants so these HTTP clock tests never start extraction
// or a browser. Keep all writable artifacts away from the operator's caches/dumps.
func serveClockFixture(t *testing.T) sensorRequest {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "debug"))
	t.Setenv("GOFAST_JSRUN", tmp)
	t.Setenv("GOFAST_NO_AKRUN", "1")
	t.Setenv("GOFAST_NO_WRED", "1")
	t.Setenv("GOFAST_NOW_MS", "")
	t.Setenv("GOFAST_TSEED", "")
	t.Setenv("GOFAST_POOL", "0")

	raw, err := os.ReadFile("sandbox_dump.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Script        string `json:"script"`
		ScriptURL     string `json:"scriptUrl"`
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
		Din           []int  `json:"din"`
		Dvc           string `json:"dvc"`
	}
	if err := json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	constants := &sensor.ScriptData{
		Ver: capture.Section0, Key: capture.TransposeSeed, Din: capture.Din, Dvc: capture.Dvc,
		Ajr: &sensor.AjrEncoding{Kind: "sha256-sum"},
	}
	if err := constants.Valid(); err != nil {
		t.Fatalf("fixture constants: %v", err)
	}
	if capture.Script == "" {
		t.Fatal("fixture script is empty")
	}
	return sensorRequest{
		// This fixture isolates clock behavior; AJR inference has its own tests.
		AjrEncoding: constants.Ajr,
		Script:      capture.Script, ScriptUrl: capture.ScriptURL, ScriptData: constants,
		PageUrl: "https://accounts.zalando.com/authenticate", Bmsz: "3224898~YAAQxyz~1~ABCDEF",
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36",
	}
}

type serveClockResponse struct {
	SensorData string `json:"sensorData"`
	Context    string `json:"context"`
}

func decodeServeClockResponse(t *testing.T, w *httptest.ResponseRecorder) (serveClockResponse, sensor.Context, string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("POST /sensor = %d: %s", w.Code, w.Body.String())
	}
	var response serveClockResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(response.Context)
	if err != nil {
		t.Fatal(err)
	}
	var session sensor.Context
	if err := json.Unmarshal(raw, &session); err != nil {
		t.Fatal(err)
	}
	decoded := sensor.DecodeV3(response.SensorData)
	if !decoded.OK || session.TSeed == 0 {
		t.Fatal("response has no decodable sensor or transpose seed")
	}
	grid := sensor.InvTransposeGrid(decoded.Plain, session.TSeed)
	if !json.Valid([]byte(grid)) {
		t.Fatal("response grid is invalid JSON")
	}
	return response, session, grid
}

func serveClockField(t *testing.T, grid, name string) int64 {
	t.Helper()
	raw, ok := sensor.GetGridField(grid, name)
	if !ok {
		t.Fatalf("sensor omits %s", name)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		t.Fatalf("sensor %s = %s: %v", name, raw, err)
	}
	return n
}

type serveClockBody struct {
	io.Reader
	firstRead time.Time
}

func (b *serveClockBody) Read(p []byte) (int, error) {
	if b.firstRead.IsZero() {
		b.firstRead = time.Now()
	}
	return b.Reader.Read(p)
}

func TestServeSensorDefaultClockAtDispatch(t *testing.T) {
	input := serveClockFixture(t)
	t.Setenv("GOFAST_PACE_MS", "1600")
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	reader := &serveClockBody{Reader: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/sensor", reader)
	w := httptest.NewRecorder()
	started := time.Now()
	handleSensor(w, req)
	dispatched := time.Now()
	_, session, grid := decodeServeClockResponse(t, w)

	// The session clock starts when the page SCRIPT starts — just before its first sensor — not at request
	// receipt. The vendor's post0 is 27 ms old on every capture; anchoring at receipt made a cold API
	// post0 claim ~21 s (sensor/session.go).
	if ssts := serveClockField(t, grid, "ssts"); ssts < 5 || ssts > 35 {
		t.Errorf("post0 ssts=%d, want the 5-35ms on-load age", ssts)
	}
	if session.AnchorMs < started.UnixMilli() {
		t.Errorf("anchor %d precedes the request (%d)", session.AnchorMs, started.UnixMilli())
	}
	_ = reader.firstRead
	if sts := serveClockField(t, grid, "sts"); sts != session.AnchorMs {
		t.Errorf("sensor sts=%d differs from context anchor=%d", sts, session.AnchorMs)
	}
	builtMs := session.AnchorMs + serveClockField(t, grid, "ssts")
	// Allow scheduling/encoding overhead, but reject the former 1.6-2.4s stale clock.
	if lag := dispatched.UnixMilli() - builtMs; lag < 0 || lag > 700 {
		t.Errorf("sensor clock is %dms behind dispatch, want 0..700ms", lag)
	}
	if elapsed := dispatched.Sub(started); elapsed < 1600*time.Millisecond {
		t.Errorf("pacing returned after %v, want at least 1.6s", elapsed)
	}
	t.Logf("response took %v; clock lag %dms", dispatched.Sub(started), dispatched.UnixMilli()-builtMs)
}

// TestServeSensorDefaultAnchorIsScriptStart: with no override, an explicit caller anchor (page GET) is
// replaced by the first sensor's send time minus the on-load age, and that origin then holds for the
// whole session.
func TestServeSensorDefaultAnchorIsScriptStart(t *testing.T) {
	input := serveClockFixture(t)
	t.Setenv("GOFAST_PACE_MS", "1")
	// This test is about the clock PLUMBING — the anchor, and ssts following send-anchor exactly. The
	// claimed-age floor (sensor/login.go) deliberately reports a modelled age when a caller outpaces the
	// behaviour the grid describes, which is a different property with its own tests
	// (sensor/agefloor_test.go). Turn it off here so the derivation itself is what is measured.
	t.Setenv("GOFAST_AGE_FLOOR", "0")
	input.AnchorMs = 1789110000000            // page GET, 20 s before the first sensor
	input.SendTimeMs = input.AnchorMs + 20000 // e.g. after a cold delivery recovery
	var anchor int64
	for post := 0; post < 3; post++ {
		body, _ := json.Marshal(input)
		w := httptest.NewRecorder()
		handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", bytes.NewReader(body)))
		response, session, grid := decodeServeClockResponse(t, w)
		if post == 0 {
			anchor = session.AnchorMs
			if age := input.SendTimeMs - anchor; age < 5 || age > 35 {
				t.Fatalf("post0 is %dms into its session, want the 5-35ms on-load age", age)
			}
		}
		if session.AnchorMs != anchor {
			t.Errorf("post%d anchor moved: %d -> %d", post, anchor, session.AnchorMs)
		}
		if got := serveClockField(t, grid, "ssts"); got != input.SendTimeMs-anchor {
			t.Errorf("post%d ssts=%d, want send-origin=%d", post, got, input.SendTimeMs-anchor)
		}
		input.Context = response.Context
		input.Script = ""
		input.SendTimeMs += 2000
	}
}

func TestServeSensorExplicitClockAndContext(t *testing.T) {
	input := serveClockFixture(t)
	t.Setenv("GOFAST_PACE_MS", "1")
	// The caller-anchor mode; the default replaces the anchor with the script start (test above).
	t.Setenv("GOFAST_ANCHOR", "caller")
	// As above: the explicit send/anchor pair is what is under test, not the claimed-age floor.
	t.Setenv("GOFAST_AGE_FLOOR", "0")
	t.Setenv("GOFAST_NOW_MS", "1789100000000")
	input.AnchorMs = 1789110000000
	input.SendTimeMs = input.AnchorMs + 3500
	var first sensor.Context
	for post := 0; post < 2; post++ {
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", bytes.NewReader(body)))
		response, session, grid := decodeServeClockResponse(t, w)
		if post == 0 {
			first = session
			if !reflect.DeepEqual(session.SD, input.ScriptData) {
				t.Error("first response did not preserve explicit delivery constants")
			}
		}
		if session.AnchorMs != first.AnchorMs || session.AnchorMs != 1789110000000 {
			t.Errorf("post%d anchor=%d, want original explicit anchor", post, session.AnchorMs)
		}
		if session.Seq != post || session.Section0 != first.Section0 || session.Profile != first.Profile ||
			session.TSeed != first.TSeed || session.Brands != first.Brands || session.BrandsFull != first.BrandsFull ||
			!reflect.DeepEqual(session.SD, first.SD) {
			t.Errorf("post%d changed session identity/delivery or failed to advance sequence", post)
		}
		if got := serveClockField(t, grid, "ssts"); got != input.SendTimeMs-first.AnchorMs {
			t.Errorf("post%d elapsed=%d, want explicit send-anchor=%d", post, got, input.SendTimeMs-first.AnchorMs)
		}
		if got := serveClockField(t, grid, "sts"); got != first.AnchorMs {
			t.Errorf("post%d sts=%d, want %d", post, got, first.AnchorMs)
		}
		input.Context = response.Context
		input.Script = ""
		input.ScriptData = nil
		input.AnchorMs += 100000 // continuation must keep its existing anchor
		input.SendTimeMs += 2000
	}
}

func TestServeSensorPacingCancellation(t *testing.T) {
	input := serveClockFixture(t)
	t.Setenv("GOFAST_PACE_MS", "1600")
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	req := httptest.NewRequest(http.MethodPost, "/sensor", bytes.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	started := time.Now()
	handleSensor(w, req)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("cancelled request took %v, want pacing interrupted", elapsed)
	}
	if w.Body.Len() != 0 {
		t.Errorf("cancelled request returned a body: %.100s", w.Body.String())
	}
	if files, err := os.ReadDir(debugDumpDir()); err == nil && len(files) != 0 {
		t.Errorf("cancelled request generated %d debug artifacts", len(files))
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
