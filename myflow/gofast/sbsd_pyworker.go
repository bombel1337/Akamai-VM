package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gofast/akamai/config"
	"gofast/akamai/proc"
)

// The SBSD static-learn template builder (jsrun/sbsdtemplate.py) is run once per unknown build, on its first
// request. Spawning `python sbsdtemplate.py build ...` per learn paid python's startup AND the numpy/scipy import
// sbsdcrossval pulls in (~1.2 s cold) every time, so the template step of a first-call learn ran ~1.5-2.5 s — over
// the serve target of learning a new build on the fly in about a second. pythonWorker keeps ONE python process
// alive (jsrun/sbsdtemplateworker.py), paying that import once, and hands it each build over stdin/stdout; warm
// calls measured 0.8-0.9 s and are byte-identical to the spawn. This mirrors nodeWorker (the node SBSD oracle).
//
// ON by default (GOFAST_PYTHON_WORKER=0 opts out). When off — or when the worker dies, hangs, or errs — the caller
// (sbsdStaticTemplates) falls back to the per-request spawn, so nothing regresses: the warm path takes the same
// argv, writes the same --out file, and degrades gracefully. The build mutates no module state, so one long-lived
// process serves many builds identically (verified: three different builds back-to-back == their spawns).

func pythonWorkerEnabled() bool { return config.Get("GOFAST_PYTHON_WORKER") != "0" }

type pythonWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	nextID int64
}

// sbsdTemplateWorker is the one warm host for the static-learn template builder.
var sbsdTemplateWorker pythonWorker

type pyWorkerReq struct {
	ID   int64    `json:"id"`
	Argv []string `json:"argv"`
}

type pyWorkerResp struct {
	ID     int64  `json:"id"`
	OK     bool   `json:"ok"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Error  string `json:"error"`
}

// ensure starts the host if it is not running. The caller holds w.mu.
func (w *pythonWorker) ensure() error {
	if w.cmd != nil {
		return nil
	}
	host, err := filepath.Abs(filepath.Join(jsrunDirServe(), "sbsdtemplateworker.py"))
	if err != nil {
		return err
	}
	cmd := proc.Hidden(exec.Command(sbsdPython(), host))
	cmd.Env = os.Environ()
	cmd.Stderr = os.Stderr // host-level crashes are visible; per-build stderr comes back in the response
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	w.cmd = cmd
	w.stdin = stdin
	w.stdout = bufio.NewReaderSize(stdout, 1<<20)
	return nil
}

// stop tears the host down so the next call respawns a fresh one. The caller holds w.mu.
func (w *pythonWorker) stop() {
	if w.cmd == nil {
		return
	}
	if w.stdin != nil {
		w.stdin.Close()
	}
	if w.cmd.Process != nil {
		w.cmd.Process.Kill()
	}
	w.cmd.Wait()
	w.cmd, w.stdin, w.stdout = nil, nil, nil
}

// run sends one build request to the warm host and waits for its reply. argv is the same argument list the spawn
// path passes to `python sbsdtemplate.py` (including --out); the build writes that file, which the caller reads.
//
//   - retry == true  → the host was unavailable/died/hung (torn down, respawns next call); fall back to a spawn.
//   - retry == false, err == nil → the build wrote its --out file; read it as the spawn path does.
//   - retry == false, err != nil → the host ran but the build failed (a spawn would fail the same way); surface it.
func (w *pythonWorker) run(argv []string, timeout time.Duration) (stderr string, retry bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.ensure(); e != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: python worker start failed, falling back to spawn: %v\n", e)
		return "", true, nil
	}
	id := atomic.AddInt64(&w.nextID, 1)
	reqBytes, _ := json.Marshal(pyWorkerReq{ID: id, Argv: argv})
	reqBytes = append(reqBytes, '\n')

	type outcome struct {
		resp pyWorkerResp
		err  error
	}
	ch := make(chan outcome, 1)
	go func() {
		if _, werr := w.stdin.Write(reqBytes); werr != nil {
			ch <- outcome{err: fmt.Errorf("write: %w", werr)}
			return
		}
		line, rerr := w.stdout.ReadString('\n')
		if rerr != nil {
			ch <- outcome{err: fmt.Errorf("read: %w", rerr)}
			return
		}
		var resp pyWorkerResp
		if jerr := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); jerr != nil {
			ch <- outcome{err: fmt.Errorf("decode: %w", jerr)}
			return
		}
		ch <- outcome{resp: resp}
	}()

	select {
	case <-time.After(timeout):
		w.stop()
		fmt.Fprintf(os.Stderr, "gofast serve: python worker wedged, killed; falling back to spawn\n")
		return "", true, nil
	case o := <-ch:
		if o.err != nil {
			w.stop()
			fmt.Fprintf(os.Stderr, "gofast serve: python worker I/O error, respawning; falling back to spawn: %v\n", o.err)
			return "", true, nil
		}
		if !o.resp.OK {
			// The host ran but the build did not finish cleanly. A per-request spawn would hit the same thing, so
			// do not fall back; surface it as a template error with the build's stderr for diagnostics.
			return o.resp.Stderr, false, fmt.Errorf("%s", o.resp.Error)
		}
		return o.resp.Stderr, false, nil
	}
}

// runSbsdTemplate runs sbsdtemplate.py with buildArgs (the `build ...` arguments, WITHOUT the tool path or python)
// in the warm python worker if enabled, else (or on any worker failure) spawns `python <tool> build ...` exactly as
// before. Either way the build writes its --out file, which the caller reads. ctx bounds the spawn fallback; the
// worker uses the same budget via its own timeout.
func runSbsdTemplate(ctx context.Context, tool string, buildArgs []string) error {
	if pythonWorkerEnabled() {
		budget := 90 * time.Second
		if dl, ok := ctx.Deadline(); ok {
			if d := time.Until(dl); d > 0 {
				budget = d
			}
		}
		if stderr, retry, err := sbsdTemplateWorker.run(buildArgs, budget); !retry {
			if err != nil {
				return fmt.Errorf("sbsdtemplate.py (worker): %w: %s", err, stderrTail(stderr))
			}
			return nil
		}
	}
	var stderr strings.Builder
	cmd := proc.Hidden(exec.CommandContext(ctx, sbsdPython(), append([]string{tool}, buildArgs...)...))
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sbsdtemplate.py: %w: %s", err, stderrTail(stderr.String()))
	}
	return nil
}
