package akm

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// A run is one task of the caller's app (X-Akm-Run on its calls). Besides those calls the app sends its own
// account of the run, in batches: the steps it logged (POST /v1/runs/events), then the verdict (/v1/report,
// kind "run"). The dashboard's Runs tab shows the three together.

type runEvent struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Step  string    `json:"step"`
	Msg   string    `json:"msg"`
}

// runLog is one batch of a run's steps.
type runLog struct {
	KeyID   *int64
	RunID   string     `json:"runId"`
	Mode    string     `json:"mode"`
	Account string     `json:"account"`
	Events  []runEvent `json:"events"`
}

// queueRunLog creates the run on its first batch (or fills in its account and mode) and appends the steps.
// Only the run's own key may write to it.
func queueRunLog(b *pgx.Batch, l *runLog) {
	b.Queue(`INSERT INTO runs (id, key_id, mode, account) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET mode = COALESCE(NULLIF(EXCLUDED.mode, ''), runs.mode),
			account = COALESCE(NULLIF(EXCLUDED.account, ''), runs.account)
		WHERE runs.key_id IS NOT DISTINCT FROM EXCLUDED.key_id`, l.RunID, l.KeyID, l.Mode, l.Account)
	at := make([]time.Time, len(l.Events))
	level, step, msg := make([]string, len(l.Events)), make([]string, len(l.Events)), make([]string, len(l.Events))
	for i, e := range l.Events {
		at[i], level[i], step[i], msg[i] = e.At, e.Level, e.Step, e.Msg
	}
	b.Queue(`INSERT INTO run_events (run_id, at, level, step, msg)
		SELECT $1, e.at, e.level, e.step, e.msg FROM unnest($2::timestamptz[], $3::text[], $4::text[], $5::text[]) AS e(at, level, step, msg)
		WHERE EXISTS (SELECT 1 FROM runs WHERE id = $1 AND key_id IS NOT DISTINCT FROM $6)`,
		l.RunID, at, level, step, msg, l.KeyID)
}

// handleRunEvents takes a batch of a run's steps from the app.
func (s *Service) handleRunEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "POST only"})
		return
	}
	key, st := s.keys.check(r, s.opt.AllowLocal, false)
	if st != authOK {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "error": "a valid API key is required"})
		return
	}
	var l runLog
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&l); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "bad JSON: " + err.Error()})
		return
	}
	l.RunID = strings.TrimSpace(l.RunID)
	if l.RunID == "" || len(l.RunID) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "runId is required (at most 128 characters)"})
		return
	}
	if len(l.Events) > 500 {
		l.Events = l.Events[:500]
	}
	l.Mode, l.Account = trim(l.Mode, 64), trim(l.Account, 200)
	for i := range l.Events {
		e := &l.Events[i]
		if e.At.IsZero() {
			e.At = time.Now()
		}
		e.Level = levelName(e.Level)
		e.Step, e.Msg = trim(e.Step, 80), trim(e.Msg, 2000)
	}
	if key != nil {
		kid := key.ID
		l.KeyID = &kid
	}
	s.rec.push(event{runLog: &l})
	writeJSON(w, http.StatusAccepted, map[string]any{"success": true})
}

// levelName maps the app's log levels (INFO, WARNING, ERROR, DEBUG) onto the dashboard's three.
func levelName(l string) string {
	switch strings.ToLower(l) {
	case "error", "fatal":
		return "error"
	case "warn", "warning":
		return "warn"
	}
	return "info"
}

// apiRun is one run with its steps and its calls, for the run panel.
func (s *Service) apiRun(r *http.Request) (any, error) {
	id := r.PathValue("id")
	var run Run
	err := s.pool.QueryRow(r.Context(), `SELECT `+runCols+` FROM runs r LEFT JOIN api_keys k ON k.id=r.key_id WHERE r.id=$1`, id).Scan(run.fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpErr{http.StatusNotFound, "no such run"}
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(r.Context(), `SELECT at, level, step, msg FROM run_events WHERE run_id=$1 ORDER BY id LIMIT 2000`, id)
	if err != nil {
		return nil, err
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (runEvent, error) {
		var e runEvent
		return e, row.Scan(&e.At, &e.Level, &e.Step, &e.Msg)
	})
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(r.Context(), `SELECT `+attemptCols+` FROM attempts a LEFT JOIN api_keys k ON k.id=a.key_id
		WHERE a.run_id=$1 ORDER BY a.id LIMIT 500`, id)
	if err != nil {
		return nil, err
	}
	attempts, err := pgx.CollectRows(rows, scanAttempt)
	if err != nil {
		return nil, err
	}
	if events == nil {
		events = []runEvent{}
	}
	if attempts == nil {
		attempts = []Attempt{}
	}
	return map[string]any{"run": run, "events": events, "attempts": attempts}, nil
}
