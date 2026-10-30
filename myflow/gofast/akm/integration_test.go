package akm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestServiceEndToEnd runs the whole akm layer against a real Postgres, in a throwaway schema:
//
//	$env:AKM_TEST_DB_URL = "postgres://postgres:<password>@127.0.0.1:5432/postgres?sslmode=disable"
//	go test -run EndToEnd -v ./akm/
//
// A fake engine stands in for /sensor and /sbsd, so no node, script or provider is involved.
func TestServiceEndToEnd(t *testing.T) {
	base := os.Getenv("AKM_TEST_DB_URL")
	if base == "" {
		t.Skip("set AKM_TEST_DB_URL to a Postgres the test may create a schema in")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("akm_test_%d", time.Now().UnixNano())
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		conn.Close(ctx)
	}()
	u, _ := url.Parse(base)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	const token = "test-admin-token-123"
	svc, err := Open(ctx, Options{DBURL: u.String(), AdminToken: token, DataDir: t.TempDir(), HistoryDays: 30,
		Builds: func() ([]BuildInfo, error) { return []BuildInfo{{ID: "b1", From: "static", Settled: true}}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// the fake engine: a sensor answer with a context, an sbsd answer, and a refusal for a bad request
	mux := http.NewServeMux()
	mux.HandleFunc("/sensor", svc.Wrap("sensor", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		if in["pageUrl"] == "bad" {
			http.Error(w, "generate: no script", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("X-Gofast-Via", "scriptdata")
		w.Header().Set("content-type", "application/json")
		fmt.Fprintln(w, `{"sensorData":"3;0;1","context":""}`)
	}))
	mux.HandleFunc("/sbsd", svc.Wrap("sbsd", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Gofast-Via", "template stored, cfi on")
		fmt.Fprintln(w, `{"body":"x","script_id":"b1","session":"","success":true,"cost":0}`)
	}))
	svc.Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(c *http.Client, method, path string, body any, hdr map[string]string) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	if code, _ := call(admin, "GET", "/admin/api/overview", nil, nil); code != 401 {
		t.Fatalf("overview before sign-in = %d, want 401", code)
	}
	if code, _ := call(admin, "POST", "/admin/api/login", map[string]string{"token": token}, nil); code != 200 {
		t.Fatalf("login = %d", code)
	}
	code, created := call(admin, "POST", "/admin/api/keys", map[string]any{"name": "customer A", "ratePerMin": 4}, nil)
	if code != 200 {
		t.Fatalf("create key = %d %v", code, created)
	}
	secret, _ := created["secret"].(string)
	if !strings.HasPrefix(secret, "akm_") {
		t.Fatalf("secret %q", secret)
	}

	plain := http.DefaultClient
	if code, _ := call(plain, "POST", "/sensor", map[string]any{}, map[string]string{"X-Forwarded-For": "1.2.3.4"}); code != 401 {
		t.Fatalf("sensor without a key = %d, want 401", code)
	}
	key := map[string]string{"X-Akm-Key": secret, "X-Akm-Run": "run-1", "X-Akm-Mode": "login"}
	sensorReq := func(abck string, ctxIn string) map[string]any {
		return map[string]any{"pageUrl": "https://www.zalando.pl/", "bmsz": "BMSZ1", "abck": abck, "context": ctxIn}
	}
	code, first := call(plain, "POST", "/sensor", sensorReq("AB~-1~x~-1~", ""), key)
	if code != 200 || first["attemptId"] == nil {
		t.Fatalf("first sensor = %d %v, want 200 with attemptId", code, first)
	}
	// the second post carries the cookie the first one earned: the first is cleared
	call(plain, "POST", "/sensor", sensorReq("AB~0~x~-1~", "ctx"), key)
	call(plain, "POST", "/sensor", map[string]any{"pageUrl": "bad"}, key)
	code, sb := call(plain, "POST", "/sbsd", map[string]any{"url": "https://www.zalando.pl/", "sbsd_o": "O1"}, key)
	if code != 200 {
		t.Fatalf("sbsd = %d", code)
	}
	call(plain, "POST", "/v1/report", map[string]any{"attemptId": sb["attemptId"], "kind": "sbsd", "passed": true}, key)
	call(plain, "POST", "/v1/report", map[string]any{"runId": "run-1", "kind": "run", "passed": false, "detail": "login refused"}, key)

	// rate limit: 4 per minute, 4 metered calls used (the refused one counts, the reports do not)
	if code, _ := call(plain, "POST", "/sensor", sensorReq("", ""), key); code != 429 {
		t.Errorf("fifth call in a minute = %d, want 429", code)
	}

	// the writer is asynchronous: wait for the rows
	var list []any
	for i := 0; i < 50; i++ {
		_, d := call(admin, "GET", "/admin/api/attempts", nil, nil)
		list, _ = d["attempts"].([]any)
		if len(list) == 4 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(list) != 4 {
		t.Fatalf("%d attempts recorded, want 4", len(list))
	}
	time.Sleep(300 * time.Millisecond)
	_, d := call(admin, "GET", "/admin/api/attempts", nil, nil)
	byID := map[string]map[string]any{}
	for _, a := range d["attempts"].([]any) {
		m := a.(map[string]any)
		byID[fmt.Sprint(m["id"])] = m
	}
	firstRow := byID[fmt.Sprint(first["attemptId"])]
	if firstRow["outcome"] != "cleared" || firstRow["outcomeSource"] != "next_request" {
		t.Errorf("first sensor post: outcome %v from %v, want cleared from next_request", firstRow["outcome"], firstRow["outcomeSource"])
	}
	if firstRow["via"] != "scriptdata" || firstRow["keyName"] != "customer A" || firstRow["runId"] != "run-1" {
		t.Errorf("first sensor post row: %v", firstRow)
	}
	if r := byID[fmt.Sprint(sb["attemptId"])]; r["outcome"] != "passed" || r["outcomeSource"] != "report" {
		t.Errorf("sbsd: outcome %v from %v, want passed from report", r["outcome"], r["outcomeSource"])
	}
	var refused map[string]any
	for _, a := range byID {
		if a["httpStatus"].(float64) == 422 {
			refused = a
		}
	}
	if refused == nil || refused["outcome"] != "error" || !strings.Contains(refused["error"].(string), "no script") || refused["failureRef"] == "" {
		t.Errorf("refused call row: %v", refused)
	}
	if code, f := call(admin, "GET", fmt.Sprintf("/admin/api/attempts/%v/failure", refused["id"]), nil, nil); code != 200 || f["status"] == nil {
		t.Errorf("failure file = %d %v", code, f)
	}
	// the run's verdict filled the attempt nobody reported on (the second sensor post)
	pendingLeft := 0
	for _, a := range byID {
		if a["outcome"] == "pending" {
			pendingLeft++
		}
	}
	if pendingLeft != 0 {
		t.Errorf("%d attempts still pending after the run report", pendingLeft)
	}

	_, runs := call(admin, "GET", "/admin/api/runs", nil, nil)
	rl, _ := runs["runs"].([]any)
	if len(rl) != 1 || rl[0].(map[string]any)["status"] != "failed" || rl[0].(map[string]any)["mode"] != "login" {
		t.Errorf("runs: %v", runs)
	}
	for _, p := range []string{"overview", "overview?hours=168", "keys", "builds", "logs", "status", fmt.Sprintf("attempts/%v", first["attemptId"])} {
		if code, out := call(admin, "GET", "/admin/api/"+p, nil, nil); code != 200 {
			t.Errorf("GET /admin/api/%s = %d %v", p, code, out)
		}
	}
	_, ov := call(admin, "GET", "/admin/api/overview", nil, nil)
	k := ov["kpi"].(map[string]any)
	if k["requests"].(float64) != 4 || k["sensorCleared"].(float64) != 1 || k["sbsdPassed"].(float64) != 1 || k["runsFailed"].(float64) != 1 {
		t.Errorf("overview kpi: %v", k)
	}

	// revoke: the key stops working at once
	call(admin, "POST", fmt.Sprintf("/admin/api/keys/%v/revoke", created["id"]), nil, nil)
	if code, _ := call(plain, "POST", "/sensor", sensorReq("", ""), key); code != 401 {
		t.Errorf("revoked key = %d, want 401", code)
	}
	// an existing key (the app's AKAMAI_API_KEY) registered once, then accepted as x-api-key
	if code, out := call(admin, "POST", "/admin/api/keys", map[string]any{"name": "app", "secret": "existing-app-key-1"}, nil); code != 200 || out["secret"] != "existing-app-key-1" {
		t.Fatalf("register existing key = %d %v", code, out)
	}
	if code, _ := call(admin, "POST", "/admin/api/keys", map[string]any{"name": "again", "secret": "existing-app-key-1"}, nil); code != 409 {
		t.Errorf("registering the same key twice = %d, want 409", code)
	}
	appKey := map[string]string{"x-api-key": "existing-app-key-1", "X-Forwarded-For": "1.2.3.4"}
	if code, _ := call(plain, "POST", "/sbsd", map[string]any{"url": "https://www.zalando.pl/"}, appKey); code != 200 {
		t.Errorf("call with the registered key as x-api-key = %d, want 200", code)
	}

	// the app's report by session: three posts of one session, the last one reported cleared; a challenge reported failed
	for i, abck := range []string{"AB~-1~x~-1~", "AB~-1~x~-1~", "AB~-1~x~-1~"} {
		ctxIn := map[bool]string{true: "", false: "ctx"}[i == 0]
		call(plain, "POST", "/sensor", map[string]any{"pageUrl": "https://www.zalando.pl/", "bmsz": "BMSZ2", "abck": abck, "context": ctxIn}, appKey)
	}
	call(plain, "POST", "/sbsd", map[string]any{"url": "https://www.zalando.pl/", "script_url": "https://www.zalando.pl/x?v=1&t=9", "sbsd_o": "O2"}, appKey)
	call(plain, "POST", "/v1/report", map[string]any{"kind": "sensor", "session": "BMSZ2", "passed": true, "detail": "_abck 0"}, appKey)
	call(plain, "POST", "/v1/report", map[string]any{"kind": "challenge", "session": "O2", "passed": false}, appKey)
	var last map[string]any
	for i := 0; i < 50; i++ {
		_, d := call(admin, "GET", "/admin/api/attempts?session="+sessionKey("BMSZ2"), nil, nil)
		if l, _ := d["attempts"].([]any); len(l) == 3 {
			if last = l[0].(map[string]any); last["outcomeSource"] == "report" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if last["outcome"] != "cleared" || last["outcomeSource"] != "report" {
		t.Errorf("last post of the reported session: %v from %v, want cleared from report", last["outcome"], last["outcomeSource"])
	}
	_, ov = call(admin, "GET", "/admin/api/overview", nil, nil)
	k = ov["kpi"].(map[string]any)
	if k["sensorCleared"].(float64) != 2 || k["challengeFailed"].(float64) != 1 {
		t.Errorf("overview after the reports: %v", k)
	}

	// a run as the app tells it: its steps in a batch, a call tagged with it, then the verdict
	runHdr := map[string]string{"x-api-key": "existing-app-key-1", "X-Forwarded-For": "1.2.3.4", "X-Akm-Run": "run-2"}
	call(plain, "POST", "/v1/runs/events", map[string]any{"runId": "run-2", "mode": "register", "account": "a@b.pl", "events": []map[string]any{
		{"level": "INFO", "step": "ZalandoInit", "msg": "Starting registration flow"},
		{"level": "WARNING", "step": "usernameLookup", "msg": "attempt 1/3 failed"},
	}}, appKey)
	call(plain, "POST", "/sbsd", map[string]any{"url": "https://www.zalando.pl/"}, runHdr)
	call(plain, "POST", "/v1/report", map[string]any{"runId": "run-2", "kind": "run", "passed": false, "detail": "usernameLookup: http 403"}, appKey)
	var run map[string]any
	for i := 0; i < 50; i++ {
		_, run = call(admin, "GET", "/admin/api/runs/run-2", nil, nil)
		if r, ok := run["run"].(map[string]any); ok && r["status"] == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	r2, _ := run["run"].(map[string]any)
	evs, _ := run["events"].([]any)
	atts, _ := run["attempts"].([]any)
	if r2 == nil || r2["status"] != "failed" || r2["account"] != "a@b.pl" || r2["mode"] != "register" || r2["error"] != "usernameLookup: http 403" {
		t.Errorf("run-2: %v", r2)
	}
	if len(evs) != 2 || evs[1].(map[string]any)["level"] != "warn" || len(atts) != 1 {
		t.Errorf("run-2 has %d events (want 2, the second warn) and %d calls (want 1): %v", len(evs), len(atts), evs)
	}

	// the overview charts: hourly buckets for 24 h, and the failed run counted at the step it failed
	_, ov = call(admin, "GET", "/admin/api/overview?hours=24", nil, nil)
	pts, _ := ov["series"].([]any)
	fails, _ := ov["failSteps"].([]any)
	if ov["bucketSec"] != float64(3600) || len(pts) < 24 || len(pts) > 26 {
		t.Errorf("24 h series: bucket %v s, %d points", ov["bucketSec"], len(pts))
	}
	var calls float64
	for _, p := range pts {
		m := p.(map[string]any)
		calls += m["sensor"].(float64) + m["sbsd"].(float64)
	}
	if calls == 0 {
		t.Error("the series counts no calls")
	}
	steps := map[any]bool{}
	for _, f := range fails {
		steps[f.(map[string]any)["step"]] = true
	}
	if !steps["usernameLookup"] || !steps["login refused"] {
		t.Errorf("failSteps = %v, want usernameLookup (run-2) and login refused (run-1)", fails)
	}

	// the health check: two canary flows, their steps counted per step for the Overview's panel
	for i, ok := range []bool{true, false} {
		lvl := map[bool]string{true: "INFO", false: "ERROR"}[ok]
		call(plain, "POST", "/v1/runs/events", map[string]any{"runId": fmt.Sprintf("canary-%d", i), "mode": "canary", "events": []map[string]any{
			{"level": "INFO", "step": "sensor", "msg": "cleared"}, {"level": lvl, "step": "lookup", "msg": "200 or 403"},
		}}, appKey)
	}
	var canary map[string]any
	for i := 0; i < 50; i++ {
		_, ov = call(admin, "GET", "/admin/api/overview", nil, nil)
		if canary, _ = ov["canary"].(map[string]any); canary != nil && len(canary["steps"].([]any)) == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	got := map[string]string{}
	for _, s := range canary["steps"].([]any) {
		m := s.(map[string]any)
		got[m["step"].(string)] = fmt.Sprintf("%v/%v", m["lastOk"], m["lastAll"])
	}
	if got["sensor"] != "2/2" || got["lookup"] != "1/2" {
		t.Errorf("canary steps = %v, want sensor 2/2 and lookup 1/2", got)
	}

	// the frontend is served, its assets linked by content version so no cache can pair a new page with an old script
	resp, err := http.Get(srv.URL + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET / = %v %v", resp, err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	m := regexp.MustCompile(`src="app\.js\?v=([0-9a-f]{10})"`).FindSubmatch(page)
	if m == nil || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("page does not link app.js by version (cache-control %q)", resp.Header.Get("Cache-Control"))
	}
	asset, err := http.Get(srv.URL + "/app.js?v=" + string(m[1]))
	if err != nil || asset.StatusCode != 200 || !strings.Contains(asset.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("versioned app.js = %v %v", asset, err)
	}
}
