package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gofast/sensor"
)

// TestServeSensorServesTheBrowserDivisorsScript is the whole /sensor path on the script a real Chrome 154
// browser was served on 2026-09-29, whose ajr head is neither a rotation nor a checksum:
//
//   - static extraction reads din and dvc (held to the browser's own values below) and the divisors SHAPE,
//     but cannot read section0 or the max/min reducer;
//   - the local node run supplies section0, the transpose seed and the script's own payloads;
//   - the payloads settle max-versus-min, with the static list limit as a hint;
//   - the generated sensor's ajr head must then commit to its own row.
//
// Before this, that script was a 422 "ajr format unknown". Node is REQUIRED for this delivery, so the test
// skips where it is not installed.
func TestServeSensorServesTheBrowserDivisorsScript(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	raw, err := os.ReadFile("captures/delivery_browser154_divisors.json")
	if err != nil {
		t.Skip(err)
	}
	var fx struct {
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
		Dvc           string `json:"dvc"`
		Script        string `json:"script"`
	}
	if json.Unmarshal(raw, &fx) != nil || fx.Script == "" {
		t.Skip("no fixture")
	}

	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "debug"))
	t.Setenv("GOFAST_PACE_MS", "0")
	sensor.ForgetScriptDataMemory()
	sensor.ForgetLocalVerMemory()
	t.Cleanup(func() { sensor.ForgetScriptDataMemory(); sensor.ForgetLocalVerMemory() })

	body, _ := json.Marshal(map[string]any{
		"script":    fx.Script,
		"scriptUrl": "https://accounts.zalando.com/Oa9BB/6it4/_Rm7/Vo2M/crj/DYOYwbuLwiaYJp/JgJmeg/dVNiT/l4_WCE",
		"pageUrl":   "https://accounts.zalando.com/authenticate?redirect_uri=https://www.zalando.pl/sso/callback&client_id=fashion-store-web",
		"bmsz":      "3224898~YAAQxyz~1~ABCDEF",
		"userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
	})
	w := httptest.NewRecorder()
	handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", strings.NewReader(string(body))))
	if w.Code != http.StatusOK {
		t.Fatalf("POST /sensor = %d, want 200\n%s", w.Code, w.Body.String())
	}
	var resp struct {
		SensorData string `json:"sensorData"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.SensorData == "" {
		t.Fatalf("no sensorData: %v\n%s", err, w.Body.String())
	}

	d := sensor.DecodeV3(resp.SensorData)
	if !d.OK {
		t.Fatalf("the served sensor does not decode: %s", d.Reason)
	}
	if d.Section0 != fx.Section0 {
		t.Errorf("section0 = %q, want %q", d.Section0, fx.Section0)
	}
	flat, err := sensor.FlattenGrid(sensor.InvTransposeGrid(d.Plain, fx.TransposeSeed))
	if err != nil {
		t.Fatalf("the served grid does not parse with the delivery's seed %d: %v", fx.TransposeSeed, err)
	}
	if !strings.Contains(flat["mst.dvc"], fx.Dvc) {
		t.Errorf("dvc = %s, want it to carry the browser's %s", flat["mst.dvc"], fx.Dvc)
	}

	// The head must commit to the row beside it, under the rule the script itself follows.
	var ajr string
	json.Unmarshal([]byte(flat["ajr"]), &ajr)
	parts := strings.Split(ajr, "|")
	if len(parts) != 3 {
		t.Fatalf("ajr %q is not head|idx|row", ajr)
	}
	var row []int
	for _, c := range strings.Split(parts[2], ",") {
		n, err := strconv.Atoi(c)
		if err != nil {
			t.Fatalf("row %q: %v", parts[2], err)
		}
		row = append(row, n)
	}
	enc := sensor.AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}
	if want := sensor.HeadFor(enc, row); parts[0] != want {
		t.Errorf("ajr head %q does not commit to row %v: want %q", parts[0], row, want)
	}

	// The resolved format must be cached, so the next session of this version does not run node again.
	cached, err := os.ReadFile(filepath.Join(tmp, "scriptdata.json"))
	if err != nil {
		t.Fatalf("scriptData was not cached: %v", err)
	}
	var m map[string]struct {
		Ajr *sensor.AjrEncoding `json:"ajr"`
	}
	json.Unmarshal(cached, &m)
	found := false
	for _, e := range m {
		if e.Ajr != nil && *e.Ajr == enc {
			found = true
		}
	}
	if !found {
		t.Errorf("the divisors format was not cached: %s", cached)
	}
}
