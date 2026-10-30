package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gofast/sbsd"
	"gofast/sensor"
)

// The golden test pins what the API answers, byte for byte, for a fixed set of requests with a fixed clock. It is
// the guard for the restructure (plan "akm.kubap.pl", step A0): moving code, reading knobs from one config and
// relocating files must not change a single sensor or SBSD body. Every source of variation is pinned by the
// request itself (anchorMs, sendTimeMs, now_ms; the sensor and SBSD generators seed their randomness from those),
// the delivery constants are supplied so neither node nor the sandbox runs, and every GOFAST_* knob of the
// developer's shell is cleared.
//
//	go test -run TestGolden .            compare against testdata/golden/
//	go test -run TestGolden . -update    rewrite testdata/golden/ (only when a change is MEANT to alter output)
var updateGolden = flag.Bool("update", false, "rewrite testdata/golden")

const goldenUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"

// goldenEnv clears every knob that could change an answer and points every file the server writes at a temp dir.
func goldenEnv(t *testing.T) string {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GOFAST_") || name == "BYPASS_API_KEY" {
			t.Setenv(name, "")
		}
	}
	tmp := t.TempDir()
	t.Setenv("GOFAST_SCRIPTDATA_CACHE", filepath.Join(tmp, "scriptdata.json"))
	t.Setenv("GOFAST_SEED_CACHE", filepath.Join(tmp, "seed.json"))
	t.Setenv("GOFAST_DEBUG_DIR", filepath.Join(tmp, "debug"))
	t.Setenv("GOFAST_JSRUN", tmp)
	t.Setenv("GOFAST_NO_AKRUN", "1")
	t.Setenv("GOFAST_AKRUN", "0")
	t.Setenv("GOFAST_NO_WRED", "1")
	t.Setenv("GOFAST_PACE_MS", "0")
	t.Setenv("GOFAST_SBSD_BUILDS", filepath.Join(tmp, "sbsd_builds.json"))
	t.Setenv("GOFAST_SBSD_STATIC", "0")
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	t.Setenv("GOFAST_SBSD_CFI", "0") // the checksum pair runs node; sbsd_cfi_test.go covers it
	return tmp
}

// goldenCase is one recorded exchange.
type goldenCase struct {
	Name     string          `json:"name"`
	Path     string          `json:"path"`
	Request  json.RawMessage `json:"request"`
	Status   int             `json:"status"`
	Response json.RawMessage `json:"response"`
}

func goldenCall(t *testing.T, h http.HandlerFunc, path string, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw)))
	return rec.Code, bytes.TrimSpace(rec.Body.Bytes())
}

// goldenSensorSession posts a three-post session the way the app does: the script on the first call, context after.
func goldenSensorSession(t *testing.T, name, pageURL string, anchorMs int64) []goldenCase {
	raw, err := os.ReadFile("sandbox_dump.json")
	if err != nil {
		t.Skip(err)
	}
	var capture struct {
		Script        string `json:"script"`
		ScriptURL     string `json:"scriptUrl"`
		Section0      string `json:"section0"`
		TransposeSeed int    `json:"transposeSeed"`
		Din           []int  `json:"din"`
		Dvc           string `json:"dvc"`
	}
	if err := json.Unmarshal(raw, &capture); err != nil || capture.Script == "" {
		t.Skip("no sandbox_dump.json capture")
	}
	constants := &sensor.ScriptData{
		Ver: capture.Section0, Key: capture.TransposeSeed, Din: capture.Din, Dvc: capture.Dvc,
		Ajr: &sensor.AjrEncoding{Kind: "sha256-sum"},
	}
	var out []goldenCase
	ctx := ""
	abck := "0~-1~-1~-1~-1"
	for i := 0; i < 3; i++ {
		req := map[string]any{
			"pageUrl": pageURL, "scriptUrl": capture.ScriptURL, "userAgent": goldenUA,
			"bmsz": "3224898~YAAQxyz~1~ABCDEF", "abck": abck, "acceptLanguage": "pl-PL,pl;q=0.9",
			"sendTimeMs": anchorMs + 400 + int64(i)*1200,
		}
		if ctx == "" {
			req["script"] = capture.Script
			req["scriptData"] = constants
			req["ajrEncoding"] = constants.Ajr
			req["anchorMs"] = anchorMs
		} else {
			req["context"] = ctx
		}
		status, body := goldenCall(t, handleSensor, "/sensor", req)
		if status == http.StatusOK {
			var resp struct {
				Context string `json:"context"`
			}
			_ = json.Unmarshal(body, &resp)
			ctx = resp.Context
		}
		// the recorded request leaves the ~600 KB script out; it is the fixture's
		if _, ok := req["script"]; ok {
			req["script"] = "<sandbox_dump.json>"
		}
		rq, _ := json.Marshal(req)
		out = append(out, goldenCase{Name: name, Path: "/sensor", Request: rq, Status: status, Response: body})
		if status != http.StatusOK {
			break
		}
	}
	return out
}

// goldenSbsd asks /sbsd for production bodies of the browser_here.json build, learned from its own real bodies in the
// request (`learn`), so no provider is called.
func goldenSbsd(t *testing.T) []goldenCase {
	rb, err := os.ReadFile("captures/sbsd/browser_here.json")
	if err != nil {
		t.Skip(err)
	}
	var fx struct {
		ScriptUrl string `json:"scriptUrl"`
		Script    string `json:"script"`
		Constants struct {
			TransposeSeed int `json:"transposeSeed"`
		} `json:"constants"`
		Posts []struct {
			Body string `json:"body"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(rb, &fx); err != nil {
		t.Fatal(err)
	}
	cs, _ := sbsd.CipherSeed(fx.ScriptUrl)
	var learn []map[string]string
	for _, p := range fx.Posts {
		if plain, err := sbsd.Decode(p.Body, cs, fx.Constants.TransposeSeed); err == nil {
			if sh, err := sbsd.CheckShape(plain); err == nil && sh.First {
				learn = append(learn, map[string]string{"script_url": fx.ScriptUrl, "body": p.Body})
			}
		}
	}
	if len(learn) == 0 {
		t.Skip("browser_here.json has no first posts")
	}
	var out []goldenCase
	for i, nowMs := range []int64{1792440000000, 1792440061234} {
		req := map[string]any{
			"mode": "sbsd", "url": "https://www.zalando.pl/nike/", "ua": goldenUA, "accept_language": "pl-PL",
			"script": base64.StdEncoding.EncodeToString([]byte(fx.Script)), "script_url": fx.ScriptUrl,
			"sbsd_o": "X~Y~3", "now_ms": nowMs,
		}
		if i == 0 {
			req["learn"] = learn
		}
		status, body := goldenCall(t, handleSbsd, "/sbsd", req)
		req["script"] = "<browser_here.json>"
		if i == 0 {
			req["learn"] = len(learn)
		}
		rq, _ := json.Marshal(req)
		out = append(out, goldenCase{Name: "sbsd-fresh", Path: "/sbsd", Request: rq, Status: status, Response: body})
	}
	return out
}

func TestGolden(t *testing.T) {
	sets := map[string]func(t *testing.T) []goldenCase{
		"sensor_login.json": func(t *testing.T) []goldenCase {
			return goldenSensorSession(t, "sensor-login", "https://accounts.zalando.com/authenticate", 1792440000000)
		},
		"sensor_www.json": func(t *testing.T) []goldenCase {
			return goldenSensorSession(t, "sensor-www", "https://www.zalando.pl/", 1792440123456)
		},
		"sbsd.json": goldenSbsd,
	}
	for file, run := range sets {
		t.Run(file, func(t *testing.T) {
			goldenEnv(t)
			got := run(t)
			// the answer must not depend on anything but the request: a second run in a fresh environment agrees
			goldenEnv(t)
			again := run(t)
			gotJSON, _ := json.MarshalIndent(got, "", "  ")
			againJSON, _ := json.MarshalIndent(again, "", "  ")
			if !bytes.Equal(gotJSON, againJSON) {
				t.Fatalf("%s: two runs of the same requests disagree — an unpinned source of variation", file)
			}
			for _, c := range got {
				if c.Status != http.StatusOK {
					t.Fatalf("%s %s: status %d: %s", c.Name, c.Path, c.Status, c.Response)
				}
			}
			path := filepath.Join("testdata", "golden", file)
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(gotJSON, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (record it with -update)", err)
			}
			if !bytes.Equal(bytes.TrimSpace(want), gotJSON) {
				var w []goldenCase
				_ = json.Unmarshal(want, &w)
				for i := range got {
					if i >= len(w) || !bytes.Equal(w[i].Response, got[i].Response) || w[i].Status != got[i].Status {
						t.Errorf("%s case %d (%s) changed:\n  want %d %.300s\n  got  %d %.300s", file, i, got[i].Name,
							safeStatus(w, i), safeResp(w, i), got[i].Status, got[i].Response)
					}
				}
				if len(w) != len(got) {
					t.Errorf("%s: %d cases, want %d", file, len(got), len(w))
				}
			}
		})
	}
}

func safeStatus(w []goldenCase, i int) int {
	if i < len(w) {
		return w[i].Status
	}
	return 0
}

func safeResp(w []goldenCase, i int) []byte {
	if i < len(w) {
		return w[i].Response
	}
	return nil
}
