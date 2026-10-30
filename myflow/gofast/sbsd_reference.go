package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/sbsd"
	"gofast/sensor"
)

// `gofast sbsd reference <build>... [--n 2] [--push] --home akm\data` (10-30): real first posts of a build from
// bypass.fast, as a reference template for it.
//
// Why: a new generation of the SBSD script (126 signals on 10-29, every real body before had 114/115) defeats the
// static donor match, and the www hard challenge refused every static template of it (0/12). Two real bodies of the
// build are the ground truth for its signals. bypass.fast answers them only for a CURRENT Chrome: the 154 UA got
// `sbsd_missing_signals` where 156 got bodies, so the UA is sensor.ChromeUA (sensor.ChromeMajor).
//
// For each build (its folder is pulled from AKM_REMOTE first when missing):
//   - n bypass.fast answers for the build's own page (www /nike/ or accounts /authenticate), learned into a build
//     (constants + the first post as template, From "reference: …") and saved as <folder>/reference.json, plus the
//     raw answers as reference.har (`gofast sbsd bodies` decodes it);
//   - --push: the same bodies sent to AKM_REMOTE's /sbsd as `learn`, so the hosted store serves the real template and
//     keeps it as a donor for the static learning of the builds that follow (serve_sbsd.go sbsdStaticCacheDonor).
//
// Then compare: `gofast sbsd doctor <build>` makes the static template; the jsrun/sbsdtemplate.py diff against
// reference.json says which signals the static path gets wrong.
func sbsdReference(from string, ids []string, n int, push bool) error {
	key := config.Get("BYPASS_API_KEY")
	if key == "" {
		return fmt.Errorf("BYPASS_API_KEY is not set (akm\\.env)")
	}
	ua := sensor.ChromeUA("")
	for _, id := range ids {
		dir := sbsdLearnedDir(id)
		if _, err := os.Stat(filepath.Join(dir, "script.js")); err != nil {
			if err := sbsdPull(from, id); err != nil {
				return fmt.Errorf("%s: pull: %w", id, err)
			}
		}
		script, err := os.ReadFile(filepath.Join(dir, "script.js"))
		if err != nil {
			return err
		}
		var meta struct {
			ScriptURL string `json:"scriptUrl"`
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "meta.json")); err != nil || json.Unmarshal(raw, &meta) != nil || meta.ScriptURL == "" {
			return fmt.Errorf("%s: no script URL in meta.json", id)
		}
		su, err := url.Parse(meta.ScriptURL)
		if err != nil {
			return err
		}
		page := "https://" + su.Host + "/nike/"
		if !strings.HasPrefix(su.Host, "www.") {
			page = "https://" + su.Host + "/authenticate"
		}
		samples, b, err := sbsdFetchReference(key, script, meta.ScriptURL, n)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		var har []harEntryOut
		for _, s := range samples {
			var get, post harEntryOut
			get.Request.Method, get.Request.URL, get.Response.Content.Text = "GET", meta.ScriptURL, string(script)
			pb, _ := json.Marshal(map[string]string{"body": s.Body})
			post.Request.Method, post.Request.URL, post.Request.PostData.Text = "POST", su.Scheme+"://"+su.Host+su.Path, string(pb)
			get.StartedDateTime = time.Now().UTC().Format(time.RFC3339Nano)
			post.StartedDateTime = get.StartedDateTime
			har = append(har, get, post)
		}
		js, _ := json.MarshalIndent(b, "", " ")
		if err := os.WriteFile(filepath.Join(dir, "reference.json"), js, 0o644); err != nil {
			return err
		}
		hj, _ := json.Marshal(map[string]any{"log": map[string]any{"entries": har}})
		if err := os.WriteFile(filepath.Join(dir, "reference.har"), hj, 0o644); err != nil {
			return err
		}
		fmt.Printf("build %s: %d real bodies (Chrome %s) -> %s\n", id, len(samples), sensor.ChromeMajor, filepath.Join(dir, "reference.json"))
		if push {
			if err := sbsdPushReference(from, script, meta.ScriptURL, page, ua, samples); err != nil {
				return fmt.Errorf("%s: push: %w", id, err)
			}
			fmt.Printf("  pushed to %s: the hosted store now serves its real template\n", from)
		}
	}
	return nil
}

// sbsdReferencePage is the page a build's script runs on: www's /nike/, accounts' /authenticate.
func sbsdReferencePage(scriptURL string) string {
	su, err := url.Parse(scriptURL)
	if err != nil {
		return ""
	}
	if strings.HasPrefix(su.Host, "www.") {
		return "https://" + su.Host + "/nike/"
	}
	return "https://" + su.Host + "/authenticate"
}

// sbsdFetchReference asks bypass.fast for n first posts of the build (current Chrome UA) and learns the build from them.
func sbsdFetchReference(key string, script []byte, scriptURL string, n int) ([]sbsd.Sample, sbsd.Build, error) {
	in := map[string]any{"mode": "sbsd", "url": sbsdReferencePage(scriptURL), "ua": sensor.ChromeUA(""),
		"script": base64.StdEncoding.EncodeToString(script), "script_url": scriptURL, "sbsd_o": sbsdSampleBmSo,
		"accept_language": flowAcceptLanguage}
	var samples []sbsd.Sample
	for i := 0; i < n; i++ {
		raw, err := bypassSolve(key, in)
		if err != nil {
			return nil, sbsd.Build{}, fmt.Errorf("bypass.fast: %w", err)
		}
		var out struct {
			Body string `json:"body"`
		}
		if json.Unmarshal(raw, &out) != nil || out.Body == "" {
			return nil, sbsd.Build{}, fmt.Errorf("bypass.fast answered %.200s", raw)
		}
		samples = append(samples, sbsd.Sample{ScriptURL: scriptURL, Body: out.Body})
	}
	b, err := sbsd.LearnBuild(string(script), samples, "reference: bypass.fast, Chrome "+sensor.ChromeMajor, time.Now())
	if err != nil {
		return nil, sbsd.Build{}, fmt.Errorf("learn: %w", err)
	}
	return samples, b, nil
}

// GOFAST_SBSD_REFERENCE=1 (serve, 10-30): a build the server has not seen gets its reference template in the
// background — two bypass.fast bodies, learned and stored over the static template — so from the next request on it is
// served real values. The builds of 10-29/30 changed every 30-60 minutes, and their static templates were refused
// by the www challenge (0/13) while bypass's bodies of the same builds passed (4/4). The request that met the build
// is answered from the static template as before; one reference per build, BYPASS_API_KEY.
var sbsdReferenceBusy sync.Map

func sbsdReferenceOn() bool { return config.Get("GOFAST_SBSD_REFERENCE") == "1" }

func sbsdReferenceInBackground(st *sbsd.Store, id string, script []byte, scriptURL string) {
	if !sbsdReferenceOn() {
		return
	}
	if _, busy := sbsdReferenceBusy.LoadOrStore(id, true); busy {
		return
	}
	go func() {
		key := config.Get("BYPASS_API_KEY")
		if key == "" {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: reference: no BYPASS_API_KEY\n", id)
			return
		}
		_, b, err := sbsdFetchReference(key, script, scriptURL, 2)
		if err != nil {
			sbsdReferenceBusy.Delete(id) // try again on a later request
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: reference: %v\n", id, err)
			return
		}
		// the request's own static learn (~7 s) stores its template after this (~2 s) would: wait for it, so the
		// reference is not overwritten (a build static learning refuses is stored after the wait)
		for i := 0; i < 90; i++ {
			if sb, ok := st.Get(id); ok && strings.HasPrefix(sb.From, "static") {
				break
			}
			time.Sleep(time.Second)
		}
		if err := st.Put(b); err != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: reference: store: %v\n", id, err)
			return
		}
		sbsdStaticCacheDonor(script, id)
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: reference template stored (bypass.fast, Chrome %s)\n", id, sensor.ChromeMajor)
	}()
}

// bypassSolve posts one request to bypass.fast's solve endpoint (gzip above 8 KB, as the app does).
func bypassSolve(key string, in any) ([]byte, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(body)
	zw.Close()
	req, err := http.NewRequest(http.MethodPost, "https://api.bypass.fast/v1/solve/akamai", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("X-API-Key", key)
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %.200s", resp.StatusCode, raw)
	}
	return raw, nil
}

// sbsdPushReference hands real bodies to the hosted server's /sbsd as `learn` (it learns and stores the build).
func sbsdPushReference(from string, script []byte, scriptURL, page, ua string, samples []sbsd.Sample) error {
	if from == "" {
		return fmt.Errorf("no server: pass --from or set AKM_REMOTE")
	}
	learn := make([]map[string]string, len(samples))
	for i, s := range samples {
		learn[i] = map[string]string{"script_url": s.ScriptURL, "body": s.Body}
	}
	body, _ := json.Marshal(map[string]any{"script": base64.StdEncoding.EncodeToString(script), "script_url": scriptURL,
		"url": page, "ua": ua, "sbsd_o": sbsdSampleBmSo, "learn": learn})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(from, "/")+"/sbsd", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := config.Get("AKM_KEY"); k != "" {
		req.Header.Set("x-api-key", k)
	}
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %.200s", resp.StatusCode, raw)
	}
	return nil
}
