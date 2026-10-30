package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"gofast/akamai/config"
	"gofast/akm"
)

// The hosted service (plan "akm.kubap.pl"): with AKM_DB_URL set, `gofast serve` puts the akm layer around the
// engine handlers — per-customer keys on /sensor, /sensor-sandbox and /sbsd, a history row per call with whether
// it passed, /v1/report for the app's verdicts, the server log in the database, and the admin frontend at /.
// Without AKM_DB_URL nothing here runs and serve is the local API it always was.

// openAkm starts the akm layer when AKM_DB_URL is set; nil, nil when it is not.
func openAkm() (*akm.Service, error) {
	url := config.Get("AKM_DB_URL")
	if url == "" {
		return nil, nil
	}
	days := 30
	if v := config.Get("AKM_HISTORY_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("AKM_HISTORY_DAYS=%q: want a positive number of days", v)
		}
		days = n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return akm.Open(ctx, akm.Options{
		DBURL:       url,
		AdminToken:  config.Get("AKM_ADMIN_TOKEN"),
		DataDir:     config.Get("AKM_DATA_DIR"),
		AllowLocal:  config.Get("AKM_ALLOW_LOCAL") == "1",
		HistoryDays: days,
		Build:       func() string { return currentBuild().Summary },
		Knobs:       config.Summary,
		Builds:      akmBuilds,
	})
}

// akmBuilds lists the learned SBSD builds for the frontend's Builds tab.
func akmBuilds() ([]akm.BuildInfo, error) {
	st, err := openSbsdStore("")
	if err != nil {
		return nil, err
	}
	if err := st.Reload(); err != nil {
		return nil, err
	}
	list := st.Others("")
	out := make([]akm.BuildInfo, 0, len(list))
	// builds static learning refused come first: they are what needs fixing
	for id, f := range sbsdReadFailures() {
		out = append(out, akm.BuildInfo{ID: id, From: fmt.Sprintf("tried %d×, first %s", f.Count, f.FirstSeen), LearnedAt: f.LastSeen,
			Check: "not learned", Problems: []string{f.Reason}})
	}
	for i := len(list) - 1; i >= 0; i-- { // newest first
		b := list[i]
		pages := make([]string, 0, len(b.Bases))
		for host := range b.Bases {
			pages = append(pages, host)
		}
		info := akm.BuildInfo{ID: b.ID, From: b.From, LearnedAt: b.LearnedAt, Settled: b.Settled(), Pages: pages}
		if b.Check != nil {
			info.Check, info.Problems = map[bool]string{true: "ok", false: "failed"}[b.Check.OK], b.Check.Problems
		}
		out = append(out, info)
	}
	return out, nil
}

// registerServeRoutes mounts the API on mux. svc nil: the local API, every route open as before. svc set: the
// caller endpoints go through the key check and the history, the research routes are for the admin (or this
// machine) only, and the frontend is served at /.
func registerServeRoutes(mux *http.ServeMux, svc *akm.Service) {
	open := func(_ string, h http.HandlerFunc) http.HandlerFunc { return h }
	lab := func(h http.HandlerFunc) http.HandlerFunc { return h }
	if svc != nil {
		open = svc.Wrap
		lab = svc.AdminOrLocal
	}
	mux.HandleFunc("/healthz", handleHealth)
	mux.HandleFunc("/version", handleVersion)
	mux.HandleFunc("/sensor", open("sensor", handleSensor))
	mux.HandleFunc("/sensor-sandbox", open("sensor-sandbox", handleSensorSandbox))
	mux.HandleFunc("/sbsd", open("sbsd", handleSbsd))
	mux.HandleFunc("/diff", lab(handleDiff))
	mux.HandleFunc("/release", lab(handleRelease))
	mux.HandleFunc("/sbsd-experiment", lab(handleSbsdExperiment))
	mux.HandleFunc("/debug/sbsd/", lab(handleSbsdBundle))
	if svc != nil {
		svc.Register(mux)
	}
}

// akmStartupLog says whether the hosted layer is on, on the first screen of the log.
func akmStartupLog(svc *akm.Service, addr string) {
	if svc == nil {
		fmt.Fprintln(os.Stderr, "gofast serve: akm layer off (no AKM_DB_URL): every route is open, nothing is recorded")
		return
	}
	fmt.Fprintf(os.Stderr, "gofast serve: akm layer ON: keys required on /sensor /sensor-sandbox /sbsd (local without a key: %v), history %s days\n",
		config.Get("AKM_ALLOW_LOCAL") == "1", map[bool]string{true: config.Get("AKM_HISTORY_DAYS"), false: "30"}[config.Get("AKM_HISTORY_DAYS") != ""])
	host := addr
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	fmt.Fprintf(os.Stderr, "gofast serve: frontend: http://%s/\n", host)
}
