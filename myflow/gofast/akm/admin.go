package akm

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed web
var webFiles embed.FS

const sessionCookie = "akm_admin"

// sign makes the admin session cookie: expiry + HMAC under the admin token. Changing the token signs everyone out.
func (s *Service) sign(exp int64) string {
	m := hmac.New(sha256.New, []byte(s.opt.AdminToken))
	fmt.Fprintf(m, "akm-admin|%d", exp)
	return strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(m.Sum(nil))
}

func (s *Service) isAdmin(r *http.Request) bool {
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		got := strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
		return subtle.ConstantTimeCompare([]byte(got), []byte(s.opt.AdminToken)) == 1
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expStr, _, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(s.sign(exp)))
}

type apiFunc func(r *http.Request) (any, error)

type httpErr struct {
	code int
	msg  string
}

func (e httpErr) Error() string { return e.msg }

func bad(msg string) error { return httpErr{http.StatusBadRequest, msg} }

func (s *Service) admin(fn apiFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		out, err := fn(r.WithContext(ctx))
		if err != nil {
			var he httpErr
			if errors.As(err, &he) {
				writeJSON(w, he.code, map[string]string{"error": he.msg})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Service) registerAdmin(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/api/login", s.handleLogin)
	mux.HandleFunc("POST /admin/api/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /admin/api/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"admin": s.isAdmin(r)})
	})
	mux.HandleFunc("GET /admin/api/status", s.admin(s.apiStatus))
	mux.HandleFunc("GET /admin/api/overview", s.admin(s.apiOverview))
	mux.HandleFunc("GET /admin/api/attempts", s.admin(s.apiAttempts))
	mux.HandleFunc("GET /admin/api/attempts/{id}", s.admin(s.apiAttempt))
	mux.HandleFunc("GET /admin/api/attempts/{id}/failure", s.admin(s.apiFailure))
	mux.HandleFunc("GET /admin/api/attempts/{id}/sensor", s.admin(s.apiSensorCapture))
	mux.HandleFunc("GET /admin/api/runs", s.admin(s.apiRuns))
	mux.HandleFunc("GET /admin/api/runs/{id}", s.admin(s.apiRun))
	mux.HandleFunc("GET /admin/api/keys", s.admin(s.apiKeys))
	mux.HandleFunc("POST /admin/api/keys", s.admin(s.apiCreateKey))
	mux.HandleFunc("PATCH /admin/api/keys/{id}", s.admin(s.apiUpdateKey))
	mux.HandleFunc("POST /admin/api/keys/{id}/revoke", s.admin(s.apiRevokeKey))
	mux.HandleFunc("GET /admin/api/builds", s.admin(s.apiBuilds))
	mux.HandleFunc("GET /admin/api/logs", s.admin(s.apiLogs))
	mux.HandleFunc("GET /admin/api/events", s.handleEvents)

	sub, _ := fs.Sub(webFiles, "web")
	files := http.FileServer(http.FS(sub))
	page := versionedPage(sub)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		// assets are linked as name?v=<content hash>: a deploy changes the URL, so caching them is safe
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// versionedPage is index.html with its scripts and stylesheets linked as file?v=<hash of every web file>.
// Without it a browser or Cloudflare keeps serving the previous app.js next to the new page, and the page
// breaks halfway (it did, 10-26: new cards, old script, empty charts).
func versionedPage(web fs.FS) []byte {
	page, err := fs.ReadFile(web, "index.html")
	if err != nil {
		return []byte("index.html missing")
	}
	h := sha256.New()
	fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(web, p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	v := hex.EncodeToString(h.Sum(nil))[:10]
	for _, name := range []string{"app.js", "kubap.css", "akm.css"} {
		page = bytes.ReplaceAll(page, []byte(`"`+name+`"`), []byte(`"`+name+`?v=`+v+`"`))
	}
	return page
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	if subtle.ConstantTimeCompare([]byte(in.Token), []byte(s.opt.AdminToken)) != 1 {
		time.Sleep(700 * time.Millisecond) // slows guessing
		fmt.Fprintf(os.Stderr, "akm: admin sign-in refused from %s\n", clientIP(r))
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong token"})
		return
	}
	exp := time.Now().Add(14 * 24 * time.Hour).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: s.sign(exp), Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.Header.Get("X-Forwarded-Proto") == "https" || r.TLS != nil, Expires: time.Unix(exp, 0),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleEvents is the live stream: new attempts, outcomes and log lines as server-sent events.
func (s *Service) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.isAdmin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in"})
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	c, done := s.hub.subscribe()
	defer done()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	fmt.Fprint(w, ": hello\n\n")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case msg := <-c:
			fmt.Fprintf(w, "data: %s\n\n", msg)
		}
		fl.Flush()
	}
}

// ---- API --------------------------------------------------------------------------------------------------------

func (s *Service) apiStatus(r *http.Request) (any, error) {
	dbOK := s.pool.Ping(r.Context()) == nil
	tools := map[string]bool{}
	for _, t := range []string{"node", "python"} {
		_, err := lookPath(t)
		tools[t] = err == nil
	}
	out := map[string]any{
		"build": "", "knobs": "", "started": s.started, "uptimeSec": int(time.Since(s.started).Seconds()),
		"db": dbOK, "tools": tools, "dataDir": abs(s.opt.DataDir), "historyDays": s.opt.HistoryDays,
		"queueDropped": s.rec.dropped.Load(), "queueWritten": s.rec.written.Load(), "queueLen": len(s.rec.q),
		"goroutines": runtime.NumGoroutine(), "allowLocal": s.opt.AllowLocal,
	}
	if s.opt.Build != nil {
		out["build"] = s.opt.Build()
	}
	if s.opt.Knobs != nil {
		out["knobs"] = s.opt.Knobs()
	}
	return out, nil
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func sinceParam(r *http.Request, def time.Duration) time.Time {
	if h, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil && h > 0 && h <= 24*90 {
		return time.Now().Add(-time.Duration(h) * time.Hour)
	}
	return time.Now().Add(-def)
}

// sensorSessions judges sensor work per session (bm_sz) since $1, not per post: the app posts until the cookie
// is valid, so a -1 on an early post is the normal path. A session cleared when any post cleared; it is decided
// once it cleared or none of its posts still waits for a verdict.
const sensorSessions = `SELECT session_key, build, host, min(at) AS first_at, max(at) AS last_at, count(*) AS posts,
	count(*) FILTER (WHERE http_status<>200) AS refused, bool_or(outcome='cleared') AS cleared,
	bool_or(outcome='cleared') OR bool_and(outcome<>'pending') AS decided
	FROM attempts WHERE at >= $1 AND endpoint LIKE 'sensor%' AND session_key<>'' GROUP BY session_key, build, host`

func (s *Service) apiOverview(r *http.Request) (any, error) {
	ctx := r.Context()
	since := sinceParam(r, 24*time.Hour)
	type kpi struct {
		Requests        int     `json:"requests"`
		Errors          int     `json:"errors"`
		SensorSessions  int     `json:"sensorSessions"`
		SensorCleared   int     `json:"sensorCleared"`
		SensorUndecided int     `json:"sensorUndecided"`
		SbsdCalls       int     `json:"sbsdCalls"`
		SbsdPassed      int     `json:"sbsdPassed"`
		SbsdFailed      int     `json:"sbsdFailed"`
		Challenges      int     `json:"challenges"`
		ChallengePassed int     `json:"challengePassed"`
		ChallengeFailed int     `json:"challengeFailed"`
		RunsTotal       int     `json:"runsTotal"`
		RunsPassed      int     `json:"runsPassed"`
		RunsFailed      int     `json:"runsFailed"`
		P50             float64 `json:"p50Ms"`
		P95             float64 `json:"p95Ms"`
	}
	var k kpi
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE http_status<>200),
		count(*) FILTER (WHERE endpoint='sbsd' AND via NOT LIKE 'challenge%'),
		count(*) FILTER (WHERE endpoint='sbsd' AND via NOT LIKE 'challenge%' AND outcome='passed'),
		count(*) FILTER (WHERE endpoint='sbsd' AND via NOT LIKE 'challenge%' AND outcome IN ('failed','error')),
		count(*) FILTER (WHERE endpoint='sbsd' AND via LIKE 'challenge%'),
		count(*) FILTER (WHERE endpoint='sbsd' AND via LIKE 'challenge%' AND outcome='passed'),
		count(*) FILTER (WHERE endpoint='sbsd' AND via LIKE 'challenge%' AND outcome IN ('failed','error')),
		COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY took_ms), 0),
		COALESCE(percentile_cont(0.95) WITHIN GROUP (ORDER BY took_ms), 0)
		FROM attempts WHERE at >= $1`, since).Scan(&k.Requests, &k.Errors, &k.SbsdCalls, &k.SbsdPassed, &k.SbsdFailed,
		&k.Challenges, &k.ChallengePassed, &k.ChallengeFailed, &k.P50, &k.P95)
	if err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE cleared), count(*) FILTER (WHERE NOT decided)
		FROM (`+sensorSessions+`) s`, since).Scan(&k.SensorSessions, &k.SensorCleared, &k.SensorUndecided)
	if err != nil {
		return nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status='passed'), count(*) FILTER (WHERE status='failed')
		FROM runs WHERE started_at >= $1`, since).Scan(&k.RunsTotal, &k.RunsPassed, &k.RunsFailed)
	if err != nil {
		return nil, err
	}

	series, err := s.overviewSeries(ctx, since)
	if err != nil {
		return nil, err
	}
	// where runs fail: the step a failed run's reason names ("usernameLookup: http 403 …" -> usernameLookup); a
	// reason with no step carries its values in brackets ("accounts _abck [-1 -1 …]"), cut there so those group
	type failStep struct {
		Step  string `json:"step"`
		Count int    `json:"count"`
	}
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(NULLIF(trim(regexp_replace(split_part(error, ':', 1), '\[.*$', '')), ''), 'no reason'), count(*)
		FROM runs WHERE status='failed' AND started_at >= $1 GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 8`, since)
	if err != nil {
		return nil, err
	}
	failSteps, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (failStep, error) {
		var f failStep
		return f, row.Scan(&f.Step, &f.Count)
	})
	if err != nil {
		return nil, err
	}
	if failSteps == nil {
		failSteps = []failStep{}
	}

	type build struct {
		Endpoint string    `json:"endpoint"`
		Build    string    `json:"build"`
		Host     string    `json:"host"`
		Requests int       `json:"requests"`
		Errors   int       `json:"errors"`
		Good     int       `json:"good"`
		Bad      int       `json:"bad"`
		Last     time.Time `json:"last"`
	}
	// sensor rows count sessions (passed / failed), sbsd rows count calls
	rows, err = s.pool.Query(ctx, `SELECT * FROM (
		SELECT 'sensor' AS ep, build, host, sum(posts)::int, sum(refused)::int, count(*) FILTER (WHERE cleared),
			count(*) FILTER (WHERE decided AND NOT cleared), max(last_at) AS last
			FROM (`+sensorSessions+`) s GROUP BY build, host
		UNION ALL
		SELECT 'sbsd', build, host, count(*), count(*) FILTER (WHERE http_status<>200), count(*) FILTER (WHERE outcome='passed'),
			count(*) FILTER (WHERE outcome IN ('failed','error')), max(at)
			FROM attempts WHERE at >= $1 AND endpoint='sbsd' GROUP BY build, host) b
		ORDER BY last DESC LIMIT 40`, since)
	if err != nil {
		return nil, err
	}
	builds, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (build, error) {
		var b build
		err := row.Scan(&b.Endpoint, &b.Build, &b.Host, &b.Requests, &b.Errors, &b.Good, &b.Bad, &b.Last)
		return b, err
	})
	if err != nil {
		return nil, err
	}
	canary, err := s.canaryHealth(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"since": since, "kpi": k, "bucketSec": int(series.step.Seconds()), "series": series.points,
		"failSteps": failSteps, "builds": builds, "canary": canary}, nil
}

// canaryStep is how one checked step did: in the last canary round and over 24 h.
type canaryStep struct {
	Step    string `json:"step"`
	LastOK  int    `json:"lastOk"`
	LastAll int    `json:"lastAll"`
	DayOK   int    `json:"dayOk"`
	DayAll  int    `json:"dayAll"`
}

// canaryHealth is the Overview's health panel (Plan v6 N3): the steps `gofast flow --canary` runs report (sensor,
// lookup, challenge), for its last round (the runs of the last hour it was seen in) and the last 24 h.
func (s *Service) canaryHealth(ctx context.Context) (map[string]any, error) {
	var last *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT max(started_at) FROM runs WHERE mode='canary'`).Scan(&last); err != nil {
		return nil, err
	}
	out := map[string]any{"last": last, "steps": []canaryStep{}}
	if last == nil {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT e.step,
			count(*) FILTER (WHERE r.started_at >= $1::timestamptz - interval '1 hour' AND e.level='info'),
			count(*) FILTER (WHERE r.started_at >= $1::timestamptz - interval '1 hour'),
			count(*) FILTER (WHERE e.level='info'), count(*)
		FROM run_events e JOIN runs r ON r.id = e.run_id
		WHERE r.mode='canary' AND r.started_at >= now() - interval '24 hours' AND e.step IN ('sensor','lookup','challenge')
		GROUP BY e.step ORDER BY e.step`, *last)
	if err != nil {
		return nil, err
	}
	steps, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (canaryStep, error) {
		var c canaryStep
		err := row.Scan(&c.Step, &c.LastOK, &c.LastAll, &c.DayOK, &c.DayAll)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	out["steps"] = steps
	return out, nil
}

// bucketFor is the chart resolution for a window: about 12-30 points whatever its length.
func bucketFor(window time.Duration) time.Duration {
	switch {
	case window <= 2*time.Hour:
		return 5 * time.Minute
	case window <= 48*time.Hour:
		return time.Hour
	case window <= 8*24*time.Hour:
		return 6 * time.Hour
	}
	return 24 * time.Hour
}

// seriesPoint is one time bucket of the overview charts.
type seriesPoint struct {
	At               time.Time `json:"at"`
	Sensor           int       `json:"sensor"`        // /sensor and /sensor-sandbox calls
	Sbsd             int       `json:"sbsd"`          // /sbsd calls (posts and challenges)
	Refused          int       `json:"refused"`       // calls answered with an error
	SensorDecided    int       `json:"sensorDecided"` // sensor sessions started in the bucket that have a verdict
	SensorCleared    int       `json:"sensorCleared"`
	ChallengeDecided int       `json:"challengeDecided"`
	ChallengePassed  int       `json:"challengePassed"`
	RunsDecided      int       `json:"runsDecided"`
	RunsPassed       int       `json:"runsPassed"`
	P50              float64   `json:"p50"`
	P95              float64   `json:"p95"`
}

type overviewSeriesResult struct {
	step   time.Duration
	points []seriesPoint
}

// overviewSeries buckets the window's calls, sessions, challenges and runs for the charts, empty buckets included.
func (s *Service) overviewSeries(ctx context.Context, since time.Time) (overviewSeriesResult, error) {
	step := bucketFor(time.Since(since))
	rows, err := s.pool.Query(ctx, `WITH b AS (
			SELECT generate_series(date_bin($2, $1::timestamptz, 'epoch'), date_bin($2, now(), 'epoch'), $2) AS t),
		a AS (SELECT date_bin($2, at, 'epoch') AS t,
			count(*) FILTER (WHERE endpoint LIKE 'sensor%') AS sensor, count(*) FILTER (WHERE endpoint='sbsd') AS sbsd,
			count(*) FILTER (WHERE http_status<>200) AS refused,
			count(*) FILTER (WHERE endpoint='sbsd' AND via LIKE 'challenge%' AND outcome IN ('passed','failed','error')) AS chd,
			count(*) FILTER (WHERE endpoint='sbsd' AND via LIKE 'challenge%' AND outcome='passed') AS chp,
			percentile_cont(0.5) WITHIN GROUP (ORDER BY took_ms) AS p50,
			percentile_cont(0.95) WITHIN GROUP (ORDER BY took_ms) AS p95
			FROM attempts WHERE at >= $1 GROUP BY 1),
		ss AS (SELECT date_bin($2, first_at, 'epoch') AS t, count(*) FILTER (WHERE decided) AS dec, count(*) FILTER (WHERE cleared) AS cl
			FROM (`+sensorSessions+`) x GROUP BY 1),
		r AS (SELECT date_bin($2, started_at, 'epoch') AS t, count(*) FILTER (WHERE status IN ('passed','failed')) AS dec,
			count(*) FILTER (WHERE status='passed') AS ok FROM runs WHERE started_at >= $1 GROUP BY 1)
		SELECT b.t, COALESCE(a.sensor,0), COALESCE(a.sbsd,0), COALESCE(a.refused,0), COALESCE(ss.dec,0), COALESCE(ss.cl,0),
			COALESCE(a.chd,0), COALESCE(a.chp,0), COALESCE(r.dec,0), COALESCE(r.ok,0), COALESCE(a.p50,0), COALESCE(a.p95,0)
		FROM b LEFT JOIN a USING (t) LEFT JOIN ss USING (t) LEFT JOIN r USING (t) ORDER BY b.t`, since, step)
	if err != nil {
		return overviewSeriesResult{}, err
	}
	points, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (seriesPoint, error) {
		var p seriesPoint
		err := row.Scan(&p.At, &p.Sensor, &p.Sbsd, &p.Refused, &p.SensorDecided, &p.SensorCleared,
			&p.ChallengeDecided, &p.ChallengePassed, &p.RunsDecided, &p.RunsPassed, &p.P50, &p.P95)
		return p, err
	})
	if points == nil {
		points = []seriesPoint{}
	}
	return overviewSeriesResult{step: step, points: points}, err
}

const attemptCols = `a.id, a.at, a.key_id, COALESCE(k.name,''), COALESCE(a.run_id,''), a.endpoint, a.host, a.page_url, a.build,
	a.session_key, a.seq, a.abck_in, a.http_status, a.error, a.via, a.took_ms, a.client_ip, a.outcome, a.outcome_source,
	a.outcome_at, a.outcome_detail, a.failure_ref`

func scanAttempt(row pgx.CollectableRow) (Attempt, error) {
	var a Attempt
	err := row.Scan(&a.ID, &a.At, &a.KeyID, &a.KeyName, &a.RunID, &a.Endpoint, &a.Host, &a.PageURL, &a.Build,
		&a.SessionKey, &a.Seq, &a.AbckIn, &a.HTTPStatus, &a.Error, &a.Via, &a.TookMs, &a.ClientIP, &a.Outcome,
		&a.OutcomeSource, &a.OutcomeAt, &a.OutcomeDetail, &a.FailureRef)
	return a, err
}

func (s *Service) apiAttempts(r *http.Request) (any, error) {
	q := r.URL.Query()
	where := []string{"TRUE"}
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	switch q.Get("endpoint") {
	case "sensor":
		add("a.endpoint LIKE ?", "sensor%")
	case "sbsd":
		add("a.endpoint = ?", "sbsd")
	}
	switch o := q.Get("outcome"); o {
	case "":
	case "bad":
		add("a.outcome = ANY(?)", []string{"not_cleared", "failed", "error"})
	case "good":
		add("a.outcome = ANY(?)", []string{"cleared", "passed"})
	default:
		add("a.outcome = ?", o)
	}
	if v := q.Get("key"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			add("a.key_id = ?", id)
		}
	}
	if v := q.Get("run"); v != "" {
		add("a.run_id = ?", v)
	}
	if v := q.Get("session"); v != "" {
		add("a.session_key = ?", v)
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		add("(a.host ILIKE ? OR a.build ILIKE ? OR a.error ILIKE ? OR a.via ILIKE ? OR a.run_id ILIKE ?)", "%"+v+"%")
		// the same placeholder serves all five columns
	}
	if v := q.Get("before"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			add("a.id < ?", id)
		}
	}
	limit := 100
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+attemptCols+` FROM attempts a LEFT JOIN api_keys k ON k.id=a.key_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY a.id DESC LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanAttempt)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []Attempt{}
	}
	return map[string]any{"attempts": list}, nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, bad("bad id")
	}
	return id, nil
}

func (s *Service) apiAttempt(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+attemptCols+` FROM attempts a LEFT JOIN api_keys k ON k.id=a.key_id WHERE a.id=$1`, id)
	if err != nil {
		return nil, err
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanAttempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpErr{http.StatusNotFound, "no such attempt"}
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{"attempt": a}
	if a.SessionKey != "" {
		rows, err := s.pool.Query(r.Context(), `SELECT `+attemptCols+` FROM attempts a LEFT JOIN api_keys k ON k.id=a.key_id
			WHERE a.session_key=$1 AND a.endpoint LIKE $2 AND a.at BETWEEN $3 - interval '30 minutes' AND $3 + interval '30 minutes'
			ORDER BY a.id LIMIT 50`, a.SessionKey, map[bool]string{true: "sbsd", false: "sensor%"}[a.Endpoint == "sbsd"], a.At)
		if err == nil {
			if sess, err := pgx.CollectRows(rows, scanAttempt); err == nil {
				out["session"] = sess
			}
		}
	}
	if a.RunID != "" {
		var run Run
		err := s.pool.QueryRow(r.Context(), `SELECT `+runCols+` FROM runs r LEFT JOIN api_keys k ON k.id=r.key_id WHERE r.id=$1`, a.RunID).
			Scan(run.fields()...)
		if err == nil {
			out["run"] = run
			rows, err := s.pool.Query(r.Context(), `SELECT `+attemptCols+` FROM attempts a LEFT JOIN api_keys k ON k.id=a.key_id
				WHERE a.run_id=$1 ORDER BY a.id LIMIT 200`, a.RunID)
			if err == nil {
				if list, err := pgx.CollectRows(rows, scanAttempt); err == nil {
					out["runAttempts"] = list
				}
			}
		}
	}
	return out, nil
}

// apiFailure returns the saved request of a refused call (the script itself stays on disk).
func (s *Service) apiFailure(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(s.failureDir(), fmt.Sprintf("%d.json", id)))
	if err != nil {
		return nil, httpErr{http.StatusNotFound, "no saved request for this attempt"}
	}
	return json.RawMessage(raw), nil
}

// apiSensorCapture returns the sensor gofast emitted for a retained first accounts.zalando.com post
// (saveSensorCapture) — the emitted sensor_data, its context and the inputs, so a bad-body run's post can be
// decoded and scored after the fact.
func (s *Service) apiSensorCapture(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(s.sensorDir(), fmt.Sprintf("%d.json", id)))
	if err != nil {
		return nil, httpErr{http.StatusNotFound, "no retained sensor for this attempt"}
	}
	return json.RawMessage(raw), nil
}

// Run is one run of a caller's script.
type Run struct {
	ID         string     `json:"id"`
	KeyID      *int64     `json:"keyId"`
	KeyName    string     `json:"keyName"`
	Mode       string     `json:"mode"`
	Account    string     `json:"account"`
	AppVersion string     `json:"appVersion"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Status     string     `json:"status"`
	Error      string     `json:"error"`
	Attempts   int        `json:"attempts"`
	Errors     int        `json:"errors"`
}

const runCols = `r.id, r.key_id, COALESCE(k.name,''), r.mode, r.account, r.app_version, r.started_at, r.finished_at, r.status, r.error,
	(SELECT count(*) FROM attempts a WHERE a.run_id=r.id), (SELECT count(*) FROM attempts a WHERE a.run_id=r.id AND a.http_status<>200)`

func (r *Run) fields() []any {
	return []any{&r.ID, &r.KeyID, &r.KeyName, &r.Mode, &r.Account, &r.AppVersion, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Error, &r.Attempts, &r.Errors}
}

func (s *Service) apiRuns(r *http.Request) (any, error) {
	q := r.URL.Query()
	where := []string{"TRUE"}
	var args []any
	if v := q.Get("status"); v != "" {
		args = append(args, v)
		where = append(where, "r.status = $"+strconv.Itoa(len(args)))
	}
	if v := q.Get("key"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			args = append(args, id)
			where = append(where, "r.key_id = $"+strconv.Itoa(len(args)))
		}
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		args = append(args, "%"+v+"%")
		n := strconv.Itoa(len(args))
		where = append(where, "(r.account ILIKE $"+n+" OR r.mode ILIKE $"+n+" OR r.error ILIKE $"+n+" OR r.id ILIKE $"+n+")")
	}
	if v := q.Get("before"); v != "" {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			args = append(args, t)
			where = append(where, "r.started_at < $"+strconv.Itoa(len(args)))
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+runCols+` FROM runs r LEFT JOIN api_keys k ON k.id=r.key_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY r.started_at DESC LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		var run Run
		return run, row.Scan(run.fields()...)
	})
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []Run{}
	}
	return map[string]any{"runs": list}, nil
}

// Key is an API key as the Keys tab shows it (never the secret).
type Key struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	RatePerMin int        `json:"ratePerMin"`
	Note       string     `json:"note"`
	CreatedAt  time.Time  `json:"createdAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	Requests   int        `json:"requests24h"`
	Errors     int        `json:"errors24h"`
	Good       int        `json:"good24h"`
	Bad        int        `json:"bad24h"`
}

func (s *Service) apiKeys(r *http.Request) (any, error) {
	rows, err := s.pool.Query(r.Context(), `SELECT k.id, k.name, k.prefix, k.rate_per_min, k.note, k.created_at, k.revoked_at, k.last_used_at,
		COALESCE(st.req,0), COALESCE(st.err,0), COALESCE(st.good,0), COALESCE(st.bad,0)
		FROM api_keys k LEFT JOIN (SELECT key_id, count(*) req, count(*) FILTER (WHERE http_status<>200) err,
			count(*) FILTER (WHERE outcome IN ('cleared','passed')) good,
			count(*) FILTER (WHERE outcome IN ('not_cleared','failed')) bad
			FROM attempts WHERE at >= now() - interval '24 hours' GROUP BY key_id) st ON st.key_id=k.id
		ORDER BY k.revoked_at IS NOT NULL, k.id`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Key, error) {
		var k Key
		err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.RatePerMin, &k.Note, &k.CreatedAt, &k.RevokedAt, &k.LastUsedAt,
			&k.Requests, &k.Errors, &k.Good, &k.Bad)
		return k, err
	})
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []Key{}
	}
	return map[string]any{"keys": list}, nil
}

type keyInput struct {
	Name       *string `json:"name"`
	RatePerMin *int    `json:"ratePerMin"`
	Note       *string `json:"note"`
	Secret     string  `json:"secret"` // create only: register an existing key instead of generating one
}

func decodeKeyInput(r *http.Request) (keyInput, error) {
	var in keyInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		return in, bad("bad JSON")
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 80 {
			return in, bad("name must be 1-80 characters")
		}
		in.Name = &n
	}
	if in.RatePerMin != nil && (*in.RatePerMin < 0 || *in.RatePerMin > 100000) {
		return in, bad("ratePerMin must be 0 (unlimited) to 100000")
	}
	if in.Note != nil && len(*in.Note) > 500 {
		return in, bad("note is longer than 500 characters")
	}
	return in, nil
}

func (s *Service) apiCreateKey(r *http.Request) (any, error) {
	in, err := decodeKeyInput(r)
	if err != nil {
		return nil, err
	}
	if in.Name == nil {
		return nil, bad("name is required")
	}
	rate, note := 600, ""
	if in.RatePerMin != nil {
		rate = *in.RatePerMin
	}
	if in.Note != nil {
		note = *in.Note
	}
	secret := strings.TrimSpace(in.Secret)
	if secret == "" {
		if secret, err = newSecret(); err != nil {
			return nil, err
		}
	} else if len(secret) < 8 {
		return nil, bad("secret must be at least 8 characters")
	} else if secret == s.opt.AdminToken {
		return nil, bad("that is the admin token, not an API key (did the browser autofill it?)")
	}
	var id int64
	// the shown prefix is at most half of the secret, so a short registered key is not given away
	prefix := secret[:min(10, len(secret)/2)]
	if err := s.pool.QueryRow(r.Context(), `INSERT INTO api_keys (name, prefix, hash, rate_per_min, note) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		*in.Name, prefix, hashSecret(secret), rate, note).Scan(&id); err != nil {
		if strings.Contains(err.Error(), "api_keys_hash_key") {
			return nil, httpErr{http.StatusConflict, "this key is already registered"}
		}
		return nil, err
	}
	if err := s.keys.reload(r.Context()); err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "akm: API key %d (%s) created\n", id, *in.Name)
	return map[string]any{"id": id, "secret": secret}, nil
}

func (s *Service) apiUpdateKey(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	in, err := decodeKeyInput(r)
	if err != nil {
		return nil, err
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE api_keys SET name=COALESCE($2,name), rate_per_min=COALESCE($3,rate_per_min),
		note=COALESCE($4,note) WHERE id=$1`, id, in.Name, in.RatePerMin, in.Note)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpErr{http.StatusNotFound, "no such key"}
	}
	return map[string]bool{"ok": true}, s.keys.reload(r.Context())
}

func (s *Service) apiRevokeKey(r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(r.Context(), `UPDATE api_keys SET revoked_at=COALESCE(revoked_at, now()) WHERE id=$1`, id); err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "akm: API key %d revoked\n", id)
	return map[string]bool{"ok": true}, s.keys.reload(r.Context())
}

func (s *Service) apiBuilds(r *http.Request) (any, error) {
	if s.opt.Builds == nil {
		return map[string]any{"builds": []BuildInfo{}}, nil
	}
	list, err := s.opt.Builds()
	if err != nil {
		return nil, err
	}
	// how each build did over the history kept
	type stat struct {
		Calls  int        `json:"calls"`
		Good   int        `json:"good"`
		Bad    int        `json:"bad"`
		Errors int        `json:"errors"`
		Last   *time.Time `json:"last"`
	}
	stats := map[string]stat{}
	rows, err := s.pool.Query(r.Context(), `SELECT build, count(*), count(*) FILTER (WHERE outcome='passed'),
		count(*) FILTER (WHERE outcome='failed'), count(*) FILTER (WHERE http_status<>200), max(at)
		FROM attempts WHERE endpoint='sbsd' GROUP BY build`)
	if err == nil {
		for rows.Next() {
			var b string
			var st stat
			var last time.Time
			if rows.Scan(&b, &st.Calls, &st.Good, &st.Bad, &st.Errors, &last) == nil {
				st.Last = &last
				stats[b] = st
			}
		}
		rows.Close()
	}
	return map[string]any{"builds": list, "stats": stats}, nil
}

func (s *Service) apiLogs(r *http.Request) (any, error) {
	q := r.URL.Query()
	where := []string{"TRUE"}
	var args []any
	switch q.Get("level") {
	case "warn":
		where = append(where, "level IN ('warn','error')")
	case "error":
		where = append(where, "level = 'error'")
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		args = append(args, "%"+v+"%")
		where = append(where, "msg ILIKE $"+strconv.Itoa(len(args)))
	}
	if v := q.Get("before"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			args = append(args, id)
			where = append(where, "id < $"+strconv.Itoa(len(args)))
		}
	}
	rows, err := s.pool.Query(r.Context(), `SELECT id, at, level, msg FROM logs WHERE `+strings.Join(where, " AND ")+
		` ORDER BY id DESC LIMIT 300`, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (LogLine, error) {
		var l LogLine
		return l, row.Scan(&l.ID, &l.At, &l.Level, &l.Msg)
	})
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []LogLine{}
	}
	return map[string]any{"logs": list}, nil
}
