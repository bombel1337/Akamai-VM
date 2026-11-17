package akm

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gofast/sbsd"
	"gofast/sensor"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Attempt is one recorded call, as the database and the frontend see it.
type Attempt struct {
	ID            int64      `json:"id"`
	At            time.Time  `json:"at"`
	KeyID         *int64     `json:"keyId"`
	KeyName       string     `json:"keyName,omitempty"`
	RunID         string     `json:"runId"`
	Endpoint      string     `json:"endpoint"`
	Host          string     `json:"host"`
	PageURL       string     `json:"pageUrl"`
	Build         string     `json:"build"`
	SessionKey    string     `json:"sessionKey"`
	Seq           int        `json:"seq"`
	AbckIn        string     `json:"abckIn"`
	HTTPStatus    int        `json:"httpStatus"`
	Error         string     `json:"error"`
	Via           string     `json:"via"`
	TookMs        int        `json:"tookMs"`
	ClientIP      string     `json:"clientIp"`
	Outcome       string     `json:"outcome"`
	OutcomeSource string     `json:"outcomeSource"`
	OutcomeAt     *time.Time `json:"outcomeAt"`
	OutcomeDetail string     `json:"outcomeDetail"`
	FailureRef    string     `json:"failureRef"`
}

// event is one write for the background writer; they run in the order they were queued, so a report always
// lands after the attempt it names.
type event struct {
	attempt *Attempt
	run     *runStart
	infer   *inference
	report  *report
	runLog  *runLog
}

type runStart struct {
	ID, Mode, AppVersion string
	KeyID                *int64
}

// inference: a sensor call carries the _abck the caller now holds, which is the verdict on the session's
// previous post.
type inference struct {
	SessionKey string
	BeforeID   int64
	Cleared    bool
	State      string
}

type report struct {
	KeyID     *int64
	RunID     string `json:"runId"`
	AttemptID int64  `json:"attemptId"`
	Session   string `json:"session"` // the session cookie (bm_sz, sbsd_o): its latest attempt is meant; hashed on arrival
	Kind      string `json:"kind"`
	Passed    bool   `json:"passed"`
	Detail    string `json:"detail"`
}

type recorder struct {
	pool    *pgxpool.Pool
	hub     *hub
	q       chan event
	dropped atomic.Int64
	written atomic.Int64

	idMu        sync.Mutex
	next, limit int64
}

func newRecorder(pool *pgxpool.Pool, h *hub) *recorder {
	return &recorder{pool: pool, hub: h, q: make(chan event, 8192)}
}

func (rc *recorder) push(e event) {
	select {
	case rc.q <- e:
	default:
		rc.dropped.Add(1)
	}
}

// nextID hands out attempt ids from blocks of the sequence, so the id can go back in the response before the row
// exists. One database round trip per 200 calls.
func (rc *recorder) nextID(ctx context.Context) (int64, error) {
	rc.idMu.Lock()
	defer rc.idMu.Unlock()
	if rc.next == 0 || rc.next >= rc.limit {
		rows, err := rc.pool.Query(ctx, `SELECT nextval('attempts_id_seq') FROM generate_series(1, 200)`)
		if err != nil {
			return 0, err
		}
		var ids []int64
		for rows.Next() {
			var v int64
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return 0, err
			}
			ids = append(ids, v)
		}
		rows.Close()
		if len(ids) == 0 {
			return 0, fmt.Errorf("no ids from the sequence")
		}
		// the block is consecutive unless another writer took ids at the same time; use the first run of them
		rc.next, rc.limit = ids[0], ids[0]+1
		for i := 1; i < len(ids) && ids[i] == ids[i-1]+1; i++ {
			rc.limit = ids[i] + 1
		}
	}
	id := rc.next
	rc.next++
	return id, nil
}

// run is the single writer: it drains the queue in batches, in order.
func (rc *recorder) run(ctx context.Context) {
	for {
		var first event
		select {
		case <-ctx.Done():
			rc.drain()
			return
		case first = <-rc.q:
		}
		batch := []event{first}
	more:
		for len(batch) < 500 {
			select {
			case e := <-rc.q:
				batch = append(batch, e)
			default:
				break more
			}
		}
		rc.write(context.Background(), batch)
	}
}

func (rc *recorder) drain() {
	var batch []event
	for {
		select {
		case e := <-rc.q:
			batch = append(batch, e)
		default:
			if len(batch) > 0 {
				rc.write(context.Background(), batch)
			}
			return
		}
	}
}

func (rc *recorder) write(ctx context.Context, events []event) {
	b := &pgx.Batch{}
	for _, e := range events {
		switch {
		case e.run != nil:
			b.Queue(`INSERT INTO runs (id, key_id, mode, app_version) VALUES ($1, $2, $3, $4) ON CONFLICT (id) DO NOTHING`,
				e.run.ID, e.run.KeyID, e.run.Mode, e.run.AppVersion)
		case e.attempt != nil:
			a := e.attempt
			b.Queue(`INSERT INTO attempts (id, at, key_id, run_id, endpoint, host, page_url, build, session_key, seq, abck_in,
				http_status, error, via, took_ms, client_ip, outcome, failure_ref)
				VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
				a.ID, a.At, a.KeyID, a.RunID, a.Endpoint, a.Host, a.PageURL, a.Build, a.SessionKey, a.Seq, a.AbckIn,
				a.HTTPStatus, a.Error, a.Via, a.TookMs, a.ClientIP, a.Outcome, a.FailureRef)
		case e.infer != nil:
			in := e.infer
			outcome := "not_cleared"
			if in.Cleared {
				outcome = "cleared"
			}
			b.Queue(`UPDATE attempts SET outcome=$3, outcome_source='next_request', outcome_at=now(), outcome_detail=$4
				WHERE id = (SELECT id FROM attempts WHERE session_key=$1 AND id < $2 AND endpoint LIKE 'sensor%'
				            ORDER BY id DESC LIMIT 1)
				  AND outcome_source <> 'report' AND http_status = 200`,
				in.SessionKey, in.BeforeID, outcome, "_abck state "+in.State+" on the next call")
		case e.report != nil:
			queueReport(b, e.report)
		case e.runLog != nil:
			queueRunLog(b, e.runLog)
		}
	}
	res := rc.pool.SendBatch(ctx, b)
	for i := 0; i < b.Len(); i++ { // one result per queued statement (a run log queues two)
		if _, err := res.Exec(); err != nil {
			fmt.Fprintf(os.Stderr, "akm: history write: %v\n", err)
		}
	}
	res.Close()
	rc.written.Add(int64(len(events)))
	for _, e := range events {
		switch {
		case e.attempt != nil:
			rc.hub.publish("attempt", e.attempt)
		case e.report != nil || e.infer != nil:
			rc.hub.publish("outcome", nil)
		}
		if e.runLog != nil || (e.report != nil && e.report.Kind == "run") {
			rid := ""
			if e.runLog != nil {
				rid = e.runLog.RunID
			} else {
				rid = e.report.RunID
			}
			rc.hub.publish("run", map[string]string{"id": rid})
		}
	}
}

// queueReport applies one report from the app. Only the reporting key's own rows change.
func queueReport(b *pgx.Batch, r *report) {
	switch r.Kind {
	case "run":
		status := "failed"
		if r.Passed {
			status = "passed"
		}
		b.Queue(`WITH up AS (
			INSERT INTO runs (id, key_id, status, error, finished_at) VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (id) DO UPDATE SET status=EXCLUDED.status, error=EXCLUDED.error, finished_at=now()
			WHERE runs.key_id IS NOT DISTINCT FROM EXCLUDED.key_id
			RETURNING id)
			UPDATE attempts SET
				outcome = CASE WHEN endpoint LIKE 'sensor%' THEN (CASE WHEN $5 THEN 'cleared' ELSE 'not_cleared' END)
				               ELSE (CASE WHEN $5 THEN 'passed' ELSE 'failed' END) END,
				outcome_source='run', outcome_at=now(), outcome_detail='run ' || $3
			WHERE run_id IN (SELECT id FROM up) AND outcome='pending' AND http_status=200`,
			r.RunID, r.KeyID, status, r.Detail, r.Passed)
	default: // sensor, sbsd, challenge: one attempt, by id or the session's latest
		outcome, endpoint := map[bool]string{true: "passed", false: "failed"}[r.Passed], "sbsd"
		if r.Kind == "sensor" {
			outcome, endpoint = map[bool]string{true: "cleared", false: "not_cleared"}[r.Passed], "sensor%"
		}
		b.Queue(`UPDATE attempts SET outcome=$3, outcome_source='report', outcome_at=now(), outcome_detail=$4
			WHERE id = CASE WHEN $1 > 0 THEN $1 ELSE
				(SELECT id FROM attempts WHERE session_key=$5 AND endpoint LIKE $6 AND key_id IS NOT DISTINCT FROM $2
				 ORDER BY id DESC LIMIT 1) END
			  AND key_id IS NOT DISTINCT FROM $2`,
			r.AttemptID, r.KeyID, outcome, strings.TrimSpace(r.Kind+" "+r.Detail), r.Session, endpoint)
	}
}

// ---- the request path -------------------------------------------------------------------------------------------

// bufferWriter holds the engine's answer so the attempt id can be added to it.
type bufferWriter struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (b *bufferWriter) Header() http.Header         { return b.header }
func (b *bufferWriter) WriteHeader(code int)        { b.status = code }
func (b *bufferWriter) Write(p []byte) (int, error) { return b.buf.Write(p) }

func (s *Service) client(endpoint string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.Method != http.MethodPost {
			h(w, r)
			return
		}
		key, st := s.keys.check(r, s.opt.AllowLocal, true)
		if st != authOK {
			code, msg := http.StatusUnauthorized, "missing X-Akm-Key"
			switch st {
			case authBad:
				msg = "unknown X-Akm-Key"
			case authRevoked:
				msg = "this key was revoked"
			case authLimited:
				code, msg = http.StatusTooManyRequests, "rate limit of this key reached; try again in a minute"
			}
			writeJSON(w, code, map[string]any{"success": false, "error": msg})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "read body: " + err.Error()})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		id, idErr := s.rec.nextID(r.Context())
		if idErr != nil {
			fmt.Fprintf(os.Stderr, "akm: attempt id: %v (this call is not recorded)\n", idErr)
		}

		bw := &bufferWriter{header: http.Header{}, status: http.StatusOK}
		h(bw, r)
		body := bw.buf.Bytes()
		via := bw.header.Get("X-Gofast-Via")
		bw.header.Del("X-Gofast-Via")
		for k, v := range bw.header {
			w.Header()[k] = v
		}
		if id > 0 {
			w.Header().Set("X-Akm-Attempt", strconv.FormatInt(id, 10))
			body = withAttemptID(body, id)
		}
		w.WriteHeader(bw.status)
		w.Write(body)
		if id == 0 {
			return
		}

		a := &Attempt{
			ID: id, At: start, Endpoint: endpoint, HTTPStatus: bw.status, Via: via, ClientIP: clientIP(r),
			TookMs: int(time.Since(start).Milliseconds()), RunID: strings.TrimSpace(r.Header.Get("X-Akm-Run")),
			Outcome: "pending",
		}
		if key != nil {
			kid := key.ID
			a.KeyID, a.KeyName = &kid, key.Name
		}
		if len(a.RunID) > 128 {
			a.RunID = a.RunID[:128]
		}
		req := decodeBody(raw, r.Header.Get("Content-Encoding") == "gzip")
		var inf *inference
		if endpoint == "sbsd" {
			fillSbsd(a, req, body)
		} else {
			inf = fillSensor(a, req, body)
			if a.HTTPStatus == http.StatusOK {
				s.saveSensorCapture(a, req, body)
			}
		}
		if a.HTTPStatus != http.StatusOK {
			a.Outcome = "error"
			a.FailureRef = s.saveFailure(a, req)
		}
		if a.RunID != "" {
			s.rec.push(event{run: &runStart{ID: a.RunID, KeyID: a.KeyID,
				Mode: trim(r.Header.Get("X-Akm-Mode"), 64), AppVersion: trim(r.Header.Get("X-Akm-App"), 64)}})
		}
		s.rec.push(event{attempt: a})
		if inf != nil {
			s.rec.push(event{infer: inf})
		}
	}
}

// withAttemptID adds "attemptId" to a JSON object answer; anything else is returned unchanged (the id is in the
// X-Akm-Attempt header either way).
func withAttemptID(body []byte, id int64) []byte {
	t := bytes.TrimSpace(body)
	if len(t) < 2 || t[0] != '{' || t[len(t)-1] != '}' {
		return body
	}
	field := `"attemptId":` + strconv.FormatInt(id, 10)
	inner := bytes.TrimSpace(t[1 : len(t)-1])
	out := make([]byte, 0, len(t)+len(field)+2)
	out = append(out, '{')
	out = append(out, inner...)
	if len(inner) > 0 {
		out = append(out, ',')
	}
	out = append(out, field...)
	out = append(out, '}', '\n')
	return out
}

func decodeBody(raw []byte, gz bool) map[string]json.RawMessage {
	if gz {
		if zr, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
			if plain, err := io.ReadAll(io.LimitReader(zr, 64<<20)); err == nil {
				raw = plain
			}
		}
	}
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &m)
	return m
}

func str(m map[string]json.RawMessage, k string) string {
	var s string
	if v, ok := m[k]; ok {
		_ = json.Unmarshal(v, &s)
	}
	return s
}

func num(m map[string]json.RawMessage, k string) int64 {
	var n int64
	if v, ok := m[k]; ok {
		_ = json.Unmarshal(v, &n)
	}
	return n
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func sessionKey(cookie string) string {
	if cookie == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:8])
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host
	}
	return ""
}

// abckState is the state token of an _abck value: "0" cleared, "-1" not, "" when absent.
func abckState(abck string) string {
	parts := strings.SplitN(abck, "~", 3)
	if len(parts) < 3 {
		return ""
	}
	return parts[1]
}

func fillSensor(a *Attempt, req map[string]json.RawMessage, resp []byte) *inference {
	a.PageURL = trim(str(req, "pageUrl"), 512)
	a.Host = hostOf(a.PageURL)
	a.SessionKey = sessionKey(str(req, "bmsz"))
	a.AbckIn = str(req, "abck")
	a.AbckIn = abckState(a.AbckIn)
	ctxIn := str(req, "context")
	var out struct {
		Context string `json:"context"`
	}
	_ = json.Unmarshal(resp, &out)
	ctx := out.Context
	if ctx == "" {
		ctx = ctxIn
	}
	if info, ok := sensor.DescribeContext(ctx); ok {
		a.Seq, a.Build = info.Seq, info.Section0
	}
	if a.HTTPStatus != http.StatusOK {
		a.Error = trim(strings.TrimSpace(string(resp)), 2000)
	}
	// a later post of a session: the cookie it carries is the verdict on the post before it
	if ctxIn != "" && a.SessionKey != "" && a.AbckIn != "" {
		return &inference{SessionKey: a.SessionKey, BeforeID: a.ID, Cleared: a.AbckIn != "-1", State: a.AbckIn}
	}
	return nil
}

func fillSbsd(a *Attempt, req map[string]json.RawMessage, resp []byte) {
	a.PageURL = trim(str(req, "url"), 512)
	scriptURL := str(req, "script_url")
	a.Host = hostOf(scriptURL)
	if a.Host == "" {
		a.Host = hostOf(a.PageURL)
	}
	a.SessionKey = sessionKey(str(req, "sbsd_o"))
	var out struct {
		ScriptID    string `json:"script_id"`
		Error       string `json:"error"`
		Passthrough bool   `json:"passthrough"`
	}
	_ = json.Unmarshal(resp, &out)
	a.Build = out.ScriptID
	if a.Build == "" {
		if script, err := base64.StdEncoding.DecodeString(str(req, "script")); err == nil && len(script) > 0 {
			a.Build = sbsd.BuildID(string(script))
		}
	}
	if out.Passthrough && a.Via == "" {
		a.Via = "passthrough (bypass.fast)"
	}
	if strings.Contains(scriptURL, "t=") {
		if u, err := url.Parse(scriptURL); err == nil && u.Query().Get("t") != "" {
			a.Via = strings.TrimSpace("challenge " + a.Via)
		}
	}
	if a.HTTPStatus != http.StatusOK {
		a.Error = trim(out.Error, 2000)
		if a.Error == "" {
			a.Error = trim(strings.TrimSpace(string(resp)), 2000)
		}
	}
}

// saveFailure keeps the request of a refused call (minus the _abck and sbsd_o cookies) so the failure can be
// reproduced; the script goes beside it once per hash. Returns the path relative to the data dir.
func (s *Service) saveFailure(a *Attempt, req map[string]json.RawMessage) string {
	dir := s.failureDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		return ""
	}
	clean := map[string]json.RawMessage{}
	for k, v := range req {
		clean[k] = v
	}
	delete(clean, "abck")
	delete(clean, "sbsd_o")
	if script := str(req, "script"); script != "" {
		sum := sha256.Sum256([]byte(script))
		name := hex.EncodeToString(sum[:12])
		ext := ".js"
		if a.Endpoint == "sbsd" {
			ext = ".b64"
		}
		p := filepath.Join(dir, "scripts", name+ext)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = os.WriteFile(p, []byte(script), 0o644)
		}
		clean["script"], _ = json.Marshal("scripts/" + name + ext)
	}
	out, _ := json.MarshalIndent(map[string]any{
		"attemptId": a.ID, "at": a.At, "endpoint": a.Endpoint, "status": a.HTTPStatus, "error": a.Error, "request": clean,
	}, "", "  ")
	name := fmt.Sprintf("%d.json", a.ID)
	if err := os.WriteFile(filepath.Join(dir, name), out, 0o644); err != nil {
		return ""
	}
	return "failures/" + name
}

// sensorCaptureHost is the page whose FIRST sensor post is retained for after-the-fact diagnosis.
// "bad body on post sensor" — the caller's app rejecting a posted sensor (Akamai answered the POST 201 with a
// body other than {"success": true}, i.e. it did not accept the sensor) — concentrates on the first
// accounts.zalando.com post right after an SBSD /myaccount/ challenge. The caller errors before it saves that
// sensor, and akm never hears the verdict (it is the app's, not a gofast status), so gofast's serve dump
// (keyed by post index, overwritten every call) has long since lost it. We retain the risky post proactively
// and correlate it to the run once that run fails.
const sensorCaptureHost = "accounts.zalando.com"

// maxSensorCaptures bounds the retained set. The service is busy, so this is a ring by attempt id.
const maxSensorCaptures = 500

func (s *Service) sensorDir() string { return filepath.Join(s.opt.DataDir, "sensors") }

// saveSensorCapture retains the sensor gofast just emitted for a session's first post on sensorCaptureHost,
// keyed by attempt id, so a later bad-body run's post can be decoded and scored with `gofast validate`. The
// delivery script is deduped beside it exactly as saveFailure does. Best-effort and a no-op for any other
// post: a capture that cannot be written never affects the response.
func (s *Service) saveSensorCapture(a *Attempt, req map[string]json.RawMessage, resp []byte) {
	if a.Host != sensorCaptureHost || str(req, "context") != "" {
		return
	}
	var out struct {
		SensorData string `json:"sensorData"`
		Context    string `json:"context"`
	}
	if json.Unmarshal(resp, &out); out.SensorData == "" {
		return
	}
	dir := s.sensorDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		return
	}
	scriptRef := ""
	if script := str(req, "script"); script != "" {
		sum := sha256.Sum256([]byte(script))
		name := hex.EncodeToString(sum[:12]) + ".js"
		p := filepath.Join(dir, "scripts", name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = os.WriteFile(p, []byte(script), 0o644)
		}
		scriptRef = "scripts/" + name
	}
	rec, _ := json.MarshalIndent(map[string]any{
		"attemptId": a.ID, "at": a.At, "sessionKey": a.SessionKey, "host": a.Host, "pageUrl": a.PageURL,
		"scriptUrl": str(req, "scriptUrl"), "build": a.Build, "seq": a.Seq, "abck": str(req, "abck"),
		"bmsz": str(req, "bmsz"), "anchorMs": num(req, "anchorMs"), "via": a.Via, "script": scriptRef,
		"sensorData": out.SensorData, "context": out.Context,
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", a.ID)), rec, 0o644); err != nil {
		return
	}
	s.pruneSensorCaptures(dir)
}

// pruneSensorCaptures keeps the most recent maxSensorCaptures by attempt id and drops any deduped script no
// surviving capture still names, so the ring cannot grow without bound on the hosted service.
func (s *Service) pruneSensorCaptures(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var ids []int64
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if id, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".json"), 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) <= maxSensorCaptures {
		return
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	survivors := ids[len(ids)-maxSensorCaptures:]
	for _, id := range ids[:len(ids)-maxSensorCaptures] {
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("%d.json", id)))
	}
	keep := map[string]bool{}
	for _, id := range survivors {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.json", id)))
		if err != nil {
			continue
		}
		var c struct {
			Script string `json:"script"`
		}
		if json.Unmarshal(b, &c); c.Script != "" {
			keep[filepath.Base(c.Script)] = true
		}
	}
	scripts, _ := os.ReadDir(filepath.Join(dir, "scripts"))
	for _, e := range scripts {
		if !e.IsDir() && !keep[e.Name()] {
			_ = os.Remove(filepath.Join(dir, "scripts", e.Name()))
		}
	}
}

// handleReport takes the app's verdict on a call or on a whole run.
func (s *Service) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "POST only"})
		return
	}
	key, st := s.keys.check(r, s.opt.AllowLocal, false)
	if st != authOK {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "error": "a valid X-Akm-Key is required"})
		return
	}
	var rep report
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&rep); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "bad JSON: " + err.Error()})
		return
	}
	switch rep.Kind {
	case "run":
		if rep.RunID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "runId is required for kind run"})
			return
		}
	case "sensor", "sbsd", "challenge":
		if rep.AttemptID <= 0 && rep.Session == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "attemptId or session is required for kind " + rep.Kind})
			return
		}
		rep.Session = sessionKey(rep.Session) // only the hash is kept, as on the attempt rows
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "kind must be run, sensor, sbsd or challenge"})
		return
	}
	rep.RunID = trim(rep.RunID, 128)
	rep.Detail = trim(rep.Detail, 2000)
	if key != nil {
		kid := key.ID
		rep.KeyID = &kid
	}
	s.rec.push(event{report: &rep})
	writeJSON(w, http.StatusAccepted, map[string]any{"success": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
