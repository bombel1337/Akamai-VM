package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gofast/akamai/config"
)

// canary.go is the self-HEALING monitor's eyes (ROADMAP B2). It is a read-only health probe, NOT a flow:
// it GETs <base>/healthz once and reads the B1 signals the server already exposes there —
//
//	X-Gofast-New-Shapes : process total of deliveries refused because no path could name their shape.
//	                      A jump means Akamai shipped a shape we cannot yet read (a new ajr kind or
//	                      constant encoding); the saved _unresolved_*/unsettled_* artifact is the repro.
//	X-Gofast-Build      : the running binary's build stamp (commit, +dirty, mtime).
//
// It warns (non-zero exit) when health is down or new-shapes > 0, and prints the artifact paths an
// operator opens to start the 30-minute shape-tweak playbook (SHAPE_TWEAK_PLAYBOOK.md). It never runs a
// sensor, a flow or any live account action — a bare GET only — so it is safe to schedule every minute.
//
//	gofast canary [--url https://akm.kubap.pl] [--timeout 10] [--quiet]
//
// base URL resolution: --url, else $AKM_REMOTE (from .env / akm\.env like `gofast flow`), else the local
// serve default http://127.0.0.1:18080.
//
// Exit: 0 healthy (new-shapes 0); 1 WARN (health down, non-200, or new-shapes > 0); 2 bad usage.
func runCanary(args []string) error {
	fs := flag.NewFlagSet("canary", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `gofast canary — read-only /healthz probe (ROADMAP B2). No flow, no account action.

Usage:
  gofast canary [--url <base>] [--timeout <seconds>] [--quiet]

Flags:
  --url <base>       health base URL (default: $AKM_REMOTE, else http://127.0.0.1:18080)
  --timeout <secs>   HTTP timeout (default 10)
  --quiet            print only on WARN (for cron/Task Scheduler)

Checks GET <base>/healthz: 200 "ok", then the X-Gofast-New-Shapes header.
Exit 0 = healthy; 1 = WARN (down, non-200, or a new unnameable shape); 2 = usage.
`)
	}
	url := fs.String("url", "", "health base URL (default $AKM_REMOTE, else local serve)")
	timeout := fs.Int("timeout", 10, "HTTP timeout in seconds")
	quiet := fs.Bool("quiet", false, "print only on WARN")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	// AKM_REMOTE comes from .env / akm\.env (repo layout), the real environment winning — same as flow.
	for _, f := range []string{".env", filepath.Join("akm", ".env")} {
		if _, err := os.Stat(f); err == nil {
			_ = config.LoadDotEnv(f)
			break
		}
	}
	base := strings.TrimRight(*url, "/")
	if base == "" {
		if v := config.Get("AKM_REMOTE"); v != "" {
			base = strings.TrimRight(v, "/")
		} else {
			base = "http://127.0.0.1:18080"
		}
	}

	cl := &http.Client{Timeout: time.Duration(*timeout) * time.Second}
	stamp := time.Now().Format("2006-01-02 15:04:05")
	resp, err := cl.Get(base + "/healthz")
	if err != nil {
		fmt.Printf("WARN  %s  gofast canary: %s/healthz DOWN: %v\n", stamp, base, err)
		printArtifacts(base)
		return fmt.Errorf("canary: health check failed")
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	bodyTxt := strings.TrimSpace(string(body))

	if resp.StatusCode != 200 || bodyTxt != "ok" {
		fmt.Printf("WARN  %s  gofast canary: %s/healthz answered %d %.60q (not a healthy gofast server)\n",
			stamp, base, resp.StatusCode, bodyTxt)
		printArtifacts(base)
		return fmt.Errorf("canary: unhealthy (%d)", resp.StatusCode)
	}

	newShapes, _ := strconv.ParseInt(resp.Header.Get("X-Gofast-New-Shapes"), 10, 64)
	sbsdFails, _ := strconv.ParseInt(resp.Header.Get("X-Gofast-Sbsd-Learn-Fails"), 10, 64)
	build := resp.Header.Get("X-Gofast-Build")
	if build == "" {
		build = "(no build stamp — binary older than B1)"
	}

	// An SBSD build that cannot learn fail-closes the /sbsd call (dashboard "sbsd Failed") and halts the
	// protected action — the Dec-3 passcode halt. This is not a wrong-body "new shape", so it does not
	// fail the probe on its own; but a monitor watching this climb catches a rotation wave early, when
	// the builds can still be pulled and settled (gofast sbsd pull/doctor), not days later via halts.
	if sbsdFails > 0 {
		fmt.Printf("NOTE  %s  gofast canary: %s X-Gofast-Sbsd-Learn-Fails=%d — SBSD build(s) fail-closed in static learning since this server started.\n",
			stamp, base, sbsdFails)
		fmt.Printf("      -> on the SERVER: data\\sbsdstatic\\failed.json lists each build + reason; `gofast sbsd pull <build>` then `gofast sbsd doctor <build>` to settle it.\n")
	}

	if newShapes > 0 {
		fmt.Printf("WARN  %s  gofast canary: %s healthy BUT X-Gofast-New-Shapes=%d — Akamai shipped a shape we cannot read yet.\n",
			stamp, base, newShapes)
		fmt.Printf("      build: %s\n", build)
		fmt.Printf("      -> grep the server stderr for 'NEW-SHAPE' for the section0 + saved artifact, then run the playbook:\n")
		fmt.Printf("         SHAPE_TWEAK_PLAYBOOK.md\n")
		printArtifacts(base)
		return fmt.Errorf("canary: %d new unnameable shape(s)", newShapes)
	}

	if !*quiet {
		fmt.Printf("OK    %s  gofast canary: %s healthy, new-shapes=0\n", stamp, base)
		fmt.Printf("      build: %s\n", build)
	}
	return nil
}

// printArtifacts lists the files the server saves when it refuses a new shape (B1), so the operator knows
// exactly what to open for the playbook. The _unresolved_* scripts live under jsrun/; the unsettled_*
// sandbox captures under $GOFAST_HARVEST_DIR (default captures/sandbox). We print the canonical paths and,
// when this host is the server (the files exist), the concrete unsettled_* captures newest-first.
func printArtifacts(base string) {
	fmt.Println("      artifacts to open for the shape-tweak playbook (on the SERVER host):")
	for _, p := range []string{
		filepath.Join("jsrun", "_unresolved_ajr_script.js"),
		filepath.Join("jsrun", "_unresolved_script.js"),
	} {
		mark := ""
		if _, err := os.Stat(p); err == nil {
			mark = "  <- present here"
		}
		fmt.Printf("        %s%s\n", p, mark)
	}
	harvest := config.Get("GOFAST_HARVEST_DIR")
	if harvest == "" {
		harvest = filepath.Join("captures", "sandbox")
	}
	fmt.Printf("        %s%cunsettled_<section0>.json\n", harvest, filepath.Separator)
	if matches, _ := filepath.Glob(filepath.Join(harvest, "unsettled_*.json")); len(matches) > 0 {
		sort.Slice(matches, func(i, j int) bool {
			fi, _ := os.Stat(matches[i])
			fj, _ := os.Stat(matches[j])
			return fi != nil && fj != nil && fi.ModTime().After(fj.ModTime())
		})
		fmt.Println("        present here (newest first):")
		for i, m := range matches {
			if i >= 5 {
				fmt.Printf("          ... and %d more\n", len(matches)-5)
				break
			}
			fmt.Printf("          %s\n", m)
		}
	}
}
