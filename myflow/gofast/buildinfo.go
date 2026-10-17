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

	dirty := ""
	if s.Dirty {
		dirty = "+dirty"
	}
	s.Summary = fmt.Sprintf("%s%s exe=%s built=%s", s.Commit, dirty, s.ExeSha, s.ExeTime)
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
