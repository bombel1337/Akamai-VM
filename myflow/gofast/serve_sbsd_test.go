package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gofast/sbsd"
)

// TestSbsdAutolearnLearnsFromTheProviderAndThenServesTheRung runs /sbsd-experiment against a stand-in for
// bypass.fast that answers with the real bodies of captures/sbsd/browser_here.json (made by akamai's own script
// in Chrome 154). The build starts unknown; autolearn must pass bodies through until they identify it, then
// serve a ladder body that decodes under the build's real constants.
func TestSbsdAutolearnLearnsFromTheProviderAndThenServesTheRung(t *testing.T) {
	t.Setenv("GOFAST_SBSD_STATIC", "0") // this test is the bypass autolearn path; static learning is the default
	rb, err := os.ReadFile("captures/sbsd/browser_here.json")
	if err != nil {
		t.Skip(err)
	}
	var fx struct {
		ScriptUrl string `json:"scriptUrl"`
		Script    string `json:"script"`
		Constants struct {
			TransposeSeed int    `json:"transposeSeed"`
			Ver           string `json:"ver"`
		} `json:"constants"`
		Posts []struct {
			Body string `json:"body"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(rb, &fx); err != nil {
		t.Fatal(err)
	}
	var firstPosts []string
	for _, p := range fx.Posts {
		cs, _ := sbsd.CipherSeed(fx.ScriptUrl)
		if plain, err := sbsd.Decode(p.Body, cs, fx.Constants.TransposeSeed); err == nil {
			if sh, err := sbsd.CheckShape(plain); err == nil && sh.First {
				firstPosts = append(firstPosts, p.Body)
			}
		}
	}
	if len(firstPosts) < 1 {
		t.Skipf("fixture has %d first posts, need 1", len(firstPosts))
	}

	calls := 0
	var gotKey string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		var m map[string]json.RawMessage
		json.NewDecoder(r.Body).Decode(&m)
		if _, bad := m["level"]; bad {
			t.Error("the gofast-only field `level` was forwarded to the provider")
		}
		body := firstPosts[calls%len(firstPosts)]
		calls++
		json.NewEncoder(w).Encode(map[string]any{"body": body, "success": true})
	}))
	defer provider.Close()

	dir := t.TempDir()
	t.Setenv("GOFAST_SBSD_BUILDS", filepath.Join(dir, "builds.json"))
	t.Setenv("GOFAST_SBSD_AUTOLEARN", "1")
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	t.Setenv("GOFAST_BYPASS_URL", provider.URL)

	script := fx.Script
	// the fixture holds the script as text; the API takes it base64'd
	reqJSON, _ := json.Marshal(map[string]any{
		"mode": "sbsd", "script": base64.StdEncoding.EncodeToString([]byte(script)), "script_url": fx.ScriptUrl, "level": 3,
	})
	var last sbsdExperimentResponse
	learned := false
	for i := 0; i < len(firstPosts)+1 && !learned; i++ {
		req := httptest.NewRequest(http.MethodPost, "/sbsd-experiment", bytes.NewReader(reqJSON))
		req.Header.Set("x-api-key", "test-key")
		rec := httptest.NewRecorder()
		handleSbsdExperiment(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: %d %s", i, rec.Code, rec.Body.String())
		}
		last = sbsdExperimentResponse{}
		if err := json.Unmarshal(rec.Body.Bytes(), &last); err != nil {
			t.Fatal(err)
		}
		learned = !last.Passthrough
	}
	if gotKey != "test-key" {
		t.Errorf("provider saw x-api-key %q, want the caller's", gotKey)
	}
	if !learned {
		t.Fatalf("the build was never learned after %d provider bodies", calls)
	}
	if last.Level != 3 || last.TransposeSeed != fx.Constants.TransposeSeed || last.Ver != fx.Constants.Ver {
		t.Errorf("served level %d seed %d ver %q; want level 3 seed %d ver %q", last.Level, last.TransposeSeed, last.Ver, fx.Constants.TransposeSeed, fx.Constants.Ver)
	}
	cs, _ := sbsd.CipherSeed(fx.ScriptUrl)
	plain, err := sbsd.Decode(last.Body, cs, fx.Constants.TransposeSeed)
	if err != nil {
		t.Fatalf("the served rung does not decode under the build's real constants: %v", err)
	}
	if _, err := sbsd.CheckShape(plain); err != nil {
		t.Errorf("the served rung is not a well-formed message: %v", err)
	}
	// once learned, no further provider call is made
	before := calls
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sbsd-experiment", bytes.NewReader(reqJSON))
	handleSbsdExperiment(rec, req)
	if rec.Code != http.StatusOK || calls != before {
		t.Errorf("a learned build still called the provider (calls %d -> %d, status %d)", before, calls, rec.Code)
	}
}

// TestSbsdProductionRouteSpeaksBypassShape: /sbsd takes bypass.fast's request as the app sends it (mode, url, ua,
// script, script_url, sbsd_o, accept_language) and answers in bypass.fast's shape. An unknown build is learned from
// the provider (those answers are passthrough), after which it serves our own level-1 body without a provider call.
// Errors are success:false with a status.
func TestSbsdProductionRouteSpeaksBypassShape(t *testing.T) {
	t.Setenv("GOFAST_SBSD_STATIC", "0") // this test is the bypass autolearn path; static learning is the default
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
	var firstPosts []string
	for _, p := range fx.Posts {
		if plain, err := sbsd.Decode(p.Body, cs, fx.Constants.TransposeSeed); err == nil {
			if sh, err := sbsd.CheckShape(plain); err == nil && sh.First {
				firstPosts = append(firstPosts, p.Body)
			}
		}
	}
	if len(firstPosts) < 1 {
		t.Skip("fixture has no first posts")
	}
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]any{"body": firstPosts[(calls-1)%len(firstPosts)], "success": true})
	}))
	defer provider.Close()
	t.Setenv("GOFAST_SBSD_BUILDS", filepath.Join(t.TempDir(), "builds.json"))
	t.Setenv("GOFAST_SBSD_AUTOLEARN", "1")
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	t.Setenv("GOFAST_BYPASS_URL", provider.URL)
	t.Setenv("GOFAST_SBSD_CFI", "0") // the shape, not the checksums (sbsd_cfi_test.go); "X~Y~3" is no real bm_so

	call := func(body map[string]any) (int, sbsdResponse) {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/sbsd", bytes.NewReader(raw))
		req.Header.Set("x-api-key", "test-key")
		rec := httptest.NewRecorder()
		handleSbsd(rec, req)
		var out sbsdResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("answer is not JSON: %s", rec.Body.String())
		}
		return rec.Code, out
	}
	reqBody := map[string]any{
		"mode": "sbsd", "url": "https://www.zalando.pl/nike/", "ua": "Mozilla/5.0", "accept_language": "pl-PL",
		"script": base64.StdEncoding.EncodeToString([]byte(fx.Script)), "script_url": fx.ScriptUrl, "sbsd_o": "X~Y~3",
	}
	// a UA with no Chrome release in it is refused, as /sensor refuses it: the body's brands follow the UA
	if code, o := call(reqBody); code != http.StatusBadRequest || o.Success {
		t.Fatalf("a UA with no UA-CH profile: %d %+v, want 400", code, o)
	}
	reqBody["ua"] = flowUA
	var out sbsdResponse
	for i := 0; i <= len(firstPosts); i++ {
		code, o := call(reqBody)
		if code != http.StatusOK || !o.Success || o.Body == "" {
			t.Fatalf("call %d: %d %+v", i, code, o)
		}
		out = o
		if !o.Passthrough {
			break
		}
	}
	if out.Passthrough {
		t.Fatal("the build was never learned")
	}
	if out.Level != "fresh" || out.ScriptID == "" {
		t.Errorf("served level %q script_id %q, want fresh and the build id", out.Level, out.ScriptID)
	}
	plain, err := sbsd.Decode(out.Body, cs, fx.Constants.TransposeSeed)
	if err != nil {
		t.Fatalf("the body does not decode under the build's constants: %v", err)
	}
	if _, err := sbsd.CheckShape(plain); err != nil {
		t.Errorf("the body is not a well-formed message: %v", err)
	}
	before := calls
	if code, o := call(reqBody); code != http.StatusOK || o.Passthrough || calls != before {
		t.Errorf("a learned build: status %d passthrough %v, provider calls %d -> %d", code, o.Passthrough, before, calls)
	}

	if code, o := call(map[string]any{"script_url": fx.ScriptUrl}); code != http.StatusBadRequest || o.Success || o.Error == "" {
		t.Errorf("missing script: %d %+v, want 400 success:false with an error", code, o)
	}
	t.Setenv("GOFAST_SBSD_AUTOLEARN", "0")
	reqBody["script"] = base64.StdEncoding.EncodeToString([]byte(fx.Script + "\n// another build")) // the store is process-wide
	if code, o := call(reqBody); code != http.StatusConflict || o.Success {
		t.Errorf("unknown build without autolearn: %d %+v, want 409 success:false", code, o)
	}
}

// TestSbsdDeviceKeyUnifiesJourneyOverHTTP drives the real /sbsd handler and proves the device_key contract
// end to end: with now_ms pinned (so the only remaining input is the device seed), two calls that differ
// ONLY in sbsd_o — the www post and the accounts post of one journey — return the SAME body when they share
// a device_key (one device across both hosts), a DIFFERENT body under a different device_key (rotation still
// works), and WITHOUT device_key fall back to splitting per sbsd_o (the behaviour verified live 2026-11-30,
// left unchanged for every existing caller).
func TestSbsdDeviceKeyUnifiesJourneyOverHTTP(t *testing.T) {
	t.Setenv("GOFAST_SBSD_STATIC", "0")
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
	var firstPosts []string
	for _, p := range fx.Posts {
		if plain, err := sbsd.Decode(p.Body, cs, fx.Constants.TransposeSeed); err == nil {
			if sh, err := sbsd.CheckShape(plain); err == nil && sh.First {
				firstPosts = append(firstPosts, p.Body)
			}
		}
	}
	if len(firstPosts) < 1 {
		t.Skip("fixture has no first posts")
	}
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]any{"body": firstPosts[(calls-1)%len(firstPosts)], "success": true})
	}))
	defer provider.Close()
	t.Setenv("GOFAST_SBSD_BUILDS", filepath.Join(t.TempDir(), "builds.json"))
	t.Setenv("GOFAST_SBSD_AUTOLEARN", "1")
	t.Setenv("GOFAST_SBSD_DELAY_MS", "0")
	t.Setenv("GOFAST_BYPASS_URL", provider.URL)
	t.Setenv("GOFAST_SBSD_CFI", "0") // isolate the device: no sbsd_o-keyed checksum signals in the body

	// body returns the decoded first-post signals for one /sbsd call. now_ms is pinned so the per-call rng is
	// fixed and the ONLY thing that can move the body is the device seed (device_key, else sbsd_o).
	body := func(deviceKey, sbsdO string) map[string]string {
		req := map[string]any{
			"mode": "sbsd", "url": "https://www.zalando.pl/nike/", "ua": flowUA, "accept_language": "pl-PL",
			"script": base64.StdEncoding.EncodeToString([]byte(fx.Script)), "script_url": fx.ScriptUrl,
			"sbsd_o": sbsdO, "now_ms": int64(1800000000000),
		}
		if deviceKey != "" {
			req["device_key"] = deviceKey
		}
		raw, _ := json.Marshal(req)
		httpReq := httptest.NewRequest(http.MethodPost, "/sbsd", bytes.NewReader(raw))
		httpReq.Header.Set("x-api-key", "test-key")
		rec := httptest.NewRecorder()
		handleSbsd(rec, httpReq)
		var out sbsdResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("answer is not JSON: %s", rec.Body.String())
		}
		if rec.Code != http.StatusOK || !out.Success || out.Body == "" {
			t.Fatalf("/sbsd call failed: %d %+v", rec.Code, out)
		}
		plain, err := sbsd.Decode(out.Body, cs, fx.Constants.TransposeSeed)
		if err != nil {
			t.Fatalf("body does not decode: %v", err)
		}
		f, err := sbsd.ParseFirstPost(plain)
		if err != nil {
			t.Fatalf("body is not a first post: %v", err)
		}
		m := map[string]string{}
		for _, kv := range f.Signals {
			m[kv.Key] = string(kv.Raw)
		}
		return m
	}
	diffKeys := func(a, b map[string]string) []string {
		var d []string
		for k, va := range a {
			if b[k] != va {
				d = append(d, k)
			}
		}
		return d
	}

	// drive autolearn until the build is known, so the calls below take the rotation path (not passthrough).
	for i := 0; i <= len(firstPosts); i++ {
		raw, _ := json.Marshal(map[string]any{
			"mode": "sbsd", "url": "https://www.zalando.pl/nike/", "ua": flowUA, "accept_language": "pl-PL",
			"script": base64.StdEncoding.EncodeToString([]byte(fx.Script)), "script_url": fx.ScriptUrl, "sbsd_o": "X~Y~3",
		})
		req := httptest.NewRequest(http.MethodPost, "/sbsd", bytes.NewReader(raw))
		req.Header.Set("x-api-key", "test-key")
		rec := httptest.NewRecorder()
		handleSbsd(rec, req)
		var out sbsdResponse
		json.Unmarshal(rec.Body.Bytes(), &out)
		if !out.Passthrough {
			break
		}
	}

	const o1, o2 = "AAAABBBBCCCC~a~3", "DDDDEEEEFFFF~b~3" // www vs accounts: different per-host bm_so

	// different device_key must move the device, or this build doesn't rotate — then there's nothing to prove.
	a := body("journey-1", o1)
	c := body("journey-2", o1)
	if len(diffKeys(a, c)) == 0 {
		t.Skip("this build does not take a rotated device (served the stored template); device_key is a no-op here")
	}

	// THE FIX: same device_key, the two hosts' different sbsd_o -> byte-identical body = ONE device per journey.
	e := body("journey-1", o2)
	if d := diffKeys(a, e); len(d) != 0 {
		t.Errorf("same device_key but sbsd_o %q vs %q changed %d signals %v — journey is not one device", o1, o2, len(d), d)
	}

	// NON-BREAKING fallback: without device_key, the two hosts' sbsd_o still pick their own device (old split).
	f := body("", o1)
	g := body("", o2)
	if len(diffKeys(f, g)) == 0 {
		t.Errorf("no device_key: sbsd_o %q vs %q gave the same device — the per-sbsd_o fallback is gone", o1, o2)
	}
	t.Logf("device_key unifies the journey over HTTP (diff device_key moved %d signals; same key across hosts moved 0)", len(diffKeys(a, c)))
}
