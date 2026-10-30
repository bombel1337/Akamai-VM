// Package akm is the hosted gofast service (akm.kubap.pl): API keys for the callers, a history of every
// /sensor and /sbsd call with whether it passed, the server log, and the admin frontend — all around the
// unchanged engine handlers, which it wraps.
//
//	callers  POST /sensor /sensor-sandbox /sbsd   X-Akm-Key (+ X-Akm-Run) → engine; response gains attemptId
//	         POST /v1/report                      {runId, attemptId?, kind, passed, detail}
//	admin    GET  /                               the frontend (embedded)
//	         /admin/api/*                         its JSON API, behind the admin login
package akm

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gofast/akm/db"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Options configures the service. serve fills it from the AKM_* knobs.
type Options struct {
	DBURL       string
	AdminToken  string // the admin login; empty refuses to start
	DataDir     string // failure inputs and scripts are saved under it
	AllowLocal  bool   // 127.0.0.1 may call without a key (dev)
	HistoryDays int    // attempts and logs older than this are deleted
	// Engine facts for the Health and Builds tabs, supplied by serve so this package stays out of package main.
	Build  func() string
	Knobs  func() string
	Builds func() ([]BuildInfo, error)
}

// BuildInfo is one learned SBSD build, for the Builds tab.
type BuildInfo struct {
	ID        string   `json:"id"`
	From      string   `json:"from"`
	LearnedAt string   `json:"learnedAt"`
	Settled   bool     `json:"settled"`
	Pages     []string `json:"pages"`
	// Check is the verdict of the checks run after a static learn: "ok", "failed", "" (not checked), or "not
	// learned" for a build static learning refused (then From holds when it was last tried and Problems the reason).
	Check    string   `json:"check"`
	Problems []string `json:"problems,omitempty"`
}

// Service is the running akm layer.
type Service struct {
	pool    *pgxpool.Pool
	opt     Options
	keys    *keyStore
	rec     *recorder
	hub     *hub
	logs    *logSink
	started time.Time
	stop    context.CancelFunc
	wg      sync.WaitGroup
}

// Open connects to the database, applies migrations and starts the background writers.
func Open(ctx context.Context, opt Options) (*Service, error) {
	if opt.AdminToken == "" {
		return nil, fmt.Errorf("AKM_ADMIN_TOKEN is empty: nobody could sign in to the frontend")
	}
	if len(opt.AdminToken) < 12 {
		return nil, fmt.Errorf("AKM_ADMIN_TOKEN is shorter than 12 characters")
	}
	if opt.HistoryDays <= 0 {
		opt.HistoryDays = 30
	}
	if opt.DataDir == "" {
		opt.DataDir = "."
	}
	pool, err := db.Open(ctx, opt.DBURL)
	if err != nil {
		return nil, fmt.Errorf("akm database: %w", err)
	}
	bg, cancel := context.WithCancel(context.Background())
	s := &Service{pool: pool, opt: opt, hub: newHub(), started: time.Now(), stop: cancel}
	s.keys = newKeyStore(pool)
	if err := s.keys.reload(ctx); err != nil {
		pool.Close()
		cancel()
		return nil, fmt.Errorf("api keys: %w", err)
	}
	s.rec = newRecorder(pool, s.hub)
	s.logs = newLogSink(pool, s.hub)
	s.wg.Add(4)
	go func() { defer s.wg.Done(); s.rec.run(bg) }()
	go func() { defer s.wg.Done(); s.logs.run(bg) }()
	go func() { defer s.wg.Done(); s.keys.run(bg) }()
	go func() { defer s.wg.Done(); s.retention(bg) }()
	return s, nil
}

// CaptureLog tees the process's stderr (where the engine logs) into the logs table and the live tail.
func (s *Service) CaptureLog() error { return s.logs.capture() }

// Close flushes what is queued and stops the background work.
func (s *Service) Close() {
	s.stop()
	s.wg.Wait()
	s.logs.release()
	s.pool.Close()
}

// Wrap guards one engine endpoint: the caller's key, its rate limit, and the attempt record.
func (s *Service) Wrap(endpoint string, h http.HandlerFunc) http.HandlerFunc {
	return s.client(endpoint, h)
}

// AdminOrLocal keeps a research route for the admin (session or bearer token) and for calls made on this machine.
func (s *Service) AdminOrLocal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) && !isLocal(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{"success": false, "error": "research route: admin only"})
			return
		}
		h(w, r)
	}
}

// Register mounts /v1/report, the admin API and the frontend.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/v1/report", s.handleReport)
	mux.HandleFunc("/v1/runs/events", s.handleRunEvents)
	s.registerAdmin(mux)
}

func (s *Service) failureDir() string { return filepath.Join(s.opt.DataDir, "failures") }

// retention deletes old history and closes attempts nobody will report on any more.
func (s *Service) retention(ctx context.Context) {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cut := time.Now().AddDate(0, 0, -s.opt.HistoryDays)
		if _, err := s.pool.Exec(ctx, `DELETE FROM attempts WHERE at < $1`, cut); err != nil {
			fmt.Fprintf(os.Stderr, "akm: retention: %v\n", err)
		}
		s.pool.Exec(ctx, `DELETE FROM logs WHERE at < $1`, cut)
		s.pool.Exec(ctx, `DELETE FROM runs WHERE started_at < $1`, cut)
		s.pool.Exec(ctx, `UPDATE attempts SET outcome='unknown', outcome_source='timeout', outcome_at=now()
			WHERE outcome='pending' AND at < now() - interval '2 hours'`)
		s.pool.Exec(ctx, `UPDATE runs SET status='unknown', error='no report from the app'
			WHERE status='running' AND started_at < now() - interval '6 hours'`)
	}
}
