package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

// BUILD STAMP. Every run is graded against the binary that served it, and the 10-01 runs could not be:
// nobody knew which exe was listening on :8080 (SENSOR_STATUS.md), and a codex session that edits source
// after building leaves an exe that looks current and is not (memory: check-binary-is-fresh). So the
// binary names itself — VCS revision and dirty flag (stamped by `go build` inside the repo), its own
// sha256 and mtime, and whether any *.go next to it is newer than it is — on the startup line, in the
// X-Gofast-Build header of /healthz, and as JSON on GET /version. Record the `build` string next to the
// HAR of every run.

// buildCommit can be set with -ldflags "-X main.buildCommit=..." when building outside a git checkout.
var buildCommit string

// jsrunWant is jsrunHash of the jsrun/ packed with this exe (deploy-akm.ps1 sets it with -ldflags). An install that
// got the new exe but kept the old jsrun\ (10-27: the fixes of the day were in jsrun\, the server still answered the
// old errors) is then named on the startup line and in /version.
var jsrunWant string

// jsrunHash fingerprints the tools in a jsrun folder: its top-level .js / .py / .json files that do not start with
// "_", by name and content. deploy-akm.ps1 computes the same: sha256 of "<name>\n<sha256 hex of the file>\n" per
// file in ordinal name order, first 12 hex.
func jsrunHash(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		ext := strings.ToLower(filepath.Ext(n))
		if !e.IsDir() && !strings.HasPrefix(n, "_") && (ext == ".js" || ext == ".py" || ext == ".json") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		raw, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return ""
		}
		fh := sha256.Sum256(raw)
		fmt.Fprintf(h, "%s\n%s\n", n, hex.EncodeToString(fh[:]))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

type buildStamp struct {
	Commit  string `json:"commit"`            // VCS revision, short
	Dirty   bool   `json:"dirty"`             // built from a tree with uncommitted changes
	VcsTime string `json:"vcsTime,omitempty"` // commit time
	ExeSha  string `json:"exeSha"`            // sha256 of the running executable, first 12 hex
	ExeTime string `json:"exeTime"`           // mtime of the running executable
	ExePath string `json:"exePath"`           // path of the running executable
	Stale   bool   `json:"stale"`             // a *.go beside the exe is newer than the exe
	StaleBy string `json:"staleBy,omitempty"` // the newest such file
	Started string `json:"started"`           // when this process started
	GoVer   string `json:"go"`                // toolchain
	Jsrun   string `json:"jsrun,omitempty"`   // jsrunHash of the jsrun/ this process runs
	JsrunWant string `json:"jsrunWant,omitempty"` // and of the one packed with the exe (deploys only)
	JsrunStale bool `json:"jsrunStale"`       // they differ: the install's jsrun\ is not the exe's
	Summary string `json:"build"`             // one-line form of all of the above
	goRun   bool   // running under `go run` (temp exe): staleness is meaningless
}

var (
	stampOnce sync.Once
	stamp     buildStamp
	startedAt = time.Now()
)

func currentBuild() buildStamp {
	stampOnce.Do(func() { stamp = computeBuildStamp() })
	return stamp
}

func computeBuildStamp() buildStamp {
	s := buildStamp{Commit: buildCommit, Started: startedAt.Format(time.RFC3339)}
	if bi, ok := debug.ReadBuildInfo(); ok {
		s.GoVer = bi.GoVersion
		for _, kv := range bi.Settings {
			switch kv.Key {
			case "vcs.revision":
				if s.Commit == "" {
					s.Commit = kv.Value
				}
			case "vcs.modified":
				s.Dirty = kv.Value == "true"
			case "vcs.time":
				s.VcsTime = kv.Value
			}
		}
	}
	if len(s.Commit) > 7 {
		s.Commit = s.Commit[:7]
	}
	if s.Commit == "" {
		s.Commit = "unknown"
	}

	var exeMod time.Time
	if exe, err := os.Executable(); err == nil {
		s.ExePath = exe
		s.goRun = strings.Contains(filepath.ToSlash(exe), "/go-build")
		if fi, err := os.Stat(exe); err == nil {
			exeMod = fi.ModTime()
			s.ExeTime = exeMod.Format(time.RFC3339)
		}
		if f, err := os.Open(exe); err == nil {
			h := sha256.New()
			if _, err := io.Copy(h, f); err == nil {
				s.ExeSha = hex.EncodeToString(h.Sum(nil))[:12]
			}
			f.Close()
		}
		if !s.goRun && !exeMod.IsZero() {
			s.StaleBy = newerSource(filepath.Dir(exe), exeMod)
			s.Stale = s.StaleBy != ""
		}
	}

	s.Jsrun, s.JsrunWant = jsrunHash(jsrunDirServe()), jsrunWant
	s.JsrunStale = jsrunWant != "" && s.Jsrun != jsrunWant

	dirty := ""
	if s.Dirty {
		dirty = "+dirty"
	}
	s.Summary = fmt.Sprintf("%s%s exe=%s built=%s jsrun=%s", s.Commit, dirty, s.ExeSha, s.ExeTime, s.Jsrun)
	if s.JsrunStale {
		s.Summary += " JSRUN-STALE(want " + jsrunWant + ")"
	}
	if s.goRun {
		s.Summary += " (go run)"
	}
	if s.Stale {
		s.Summary += " STALE(" + s.StaleBy + " is newer)"
	}
	return s
}

// newerSource returns the newest *.go under dir modified after t, relative to dir, or "" when the binary
// is current. Vendored and generated trees are skipped; they are not this binary's source.
func newerSource(dir string, t time.Time) string {
	newest, newestT := "", t
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "third_party", ".git", "captures", "artifacts":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.ModTime().After(newestT) {
			newest, newestT = p, fi.ModTime()
		}
		return nil
	})
	if newest == "" {
		return ""
	}
	if rel, err := filepath.Rel(dir, newest); err == nil {
		return filepath.ToSlash(rel)
	}
	return newest
}

func handleVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(currentBuild())
}
