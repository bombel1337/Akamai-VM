package main

import (
	"bufio"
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

// The SBSD oracle (jsrun/sbsdrun.js) is run once per /sbsd checksum call. Spawning a fresh `node` per body paid
// node's startup — process create + V8 init + snapshot — every time (hundreds of ms on Windows; ROADMAP P0 D1, the
// gate on the 1-2 s target). nodeWorker keeps ONE node process alive (jsrun/sbsdworker.js) and hands it each request
// over stdin/stdout, so only the actual script run costs anything after the first call.
//
// The worker is ON by default (GOFAST_NODE_WORKER=0 opts out). When off — or when the worker dies, hangs, or errs —
// the caller (runSbsdOracle) falls back to the per-request spawn, so nothing regresses: the warm path is byte-identical
// and degrades gracefully. It was made the default on 2026-11-29 after an ours-vs-Hyper A/B showed our per-request
// `node` spawn costing ~1.5-2 s per SBSD body vs Hyper's ~75 ms; the worker removes node's per-call startup.

func nodeWorkerEnabled() bool { return config.Get("GOFAST_NODE_WORKER") != "0" }

type nodeWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	nextID int64
}

// sbsdOracleWorker is the one warm host for the SBSD oracle.
var sbsdOracleWorker nodeWorker

type workerReq struct {
	ID         int64             `json:"id"`
	ScriptFile string            `json:"scriptFile"`
	UA         string            `json:"ua"`
	Env        map[string]string `json:"env"`
	TimeoutMs  int64             `json:"timeoutMs"`
}

type workerResp struct {
	ID     int64  `json:"id"`
	OK     bool   `json:"ok"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Error  string `json:"error"`
}

// ensure starts the host if it is not running. The caller holds w.mu.
func (w *nodeWorker) ensure() error {
	if w.cmd != nil {
		return nil
	}
	host, err := filepath.Abs(filepath.Join(jsrunDirServe(), "sbsdworker.js"))
	if err != nil {
		return err
	}
	cmd := proc.Hidden(exec.Command("node", host))
	cmd.Env = os.Environ() // the host merges each request's SBSD_* additions over this, as the spawn path does
	cmd.Stderr = os.Stderr // host-level crashes are visible; per-request sbsdrun stderr comes back in the response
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
func (w *nodeWorker) stop() {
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

// run sends one oracle request to the warm host and waits for its reply.
//
//   - retry == true  → the host was unavailable/died/hung (the host has been torn down and will respawn on the next
//     call); the caller should fall back to spawning node for THIS request.
//   - retry == false, err == nil → stdout holds sbsdrun's output (scan it for the SBSD= line as the spawn path does).
//   - retry == false, err != nil → the host ran but sbsdrun failed (a spawn would fail the same way); surface it.
func (w *nodeWorker) run(scriptFile, ua string, env []string, timeout time.Duration) (stdout, stderr string, retry bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e := w.ensure(); e != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: node worker start failed, falling back to spawn: %v\n", e)
		return "", "", true, nil
	}
	id := atomic.AddInt64(&w.nextID, 1)
	reqBytes, _ := json.Marshal(workerReq{ID: id, ScriptFile: scriptFile, UA: ua, Env: envMap(env), TimeoutMs: timeout.Milliseconds()})
	reqBytes = append(reqBytes, '\n')

	type outcome struct {
		resp workerResp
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
		var resp workerResp
		if jerr := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); jerr != nil {
			ch <- outcome{err: fmt.Errorf("decode: %w", jerr)}
			return
		}
		ch <- outcome{resp: resp}
	}()

	// The host enforces timeout on sbsdrun itself; give it a little more before we decide it has wedged.
	select {
	case <-time.After(timeout + 3*time.Second):
		w.stop()
		fmt.Fprintf(os.Stderr, "gofast serve: node worker wedged, killed; falling back to spawn\n")
		return "", "", true, nil
	case o := <-ch:
		if o.err != nil {
			w.stop()
			fmt.Fprintf(os.Stderr, "gofast serve: node worker I/O error, respawning; falling back to spawn: %v\n", o.err)
			return "", "", true, nil
		}
		if !o.resp.OK {
			// The host ran but sbsdrun did not finish cleanly (a worker-level timeout or error). A per-request
			// spawn would hit the same thing, so do not fall back; surface it as an oracle error.
			return o.resp.Stdout, o.resp.Stderr, false, fmt.Errorf("worker: %s", o.resp.Error)
		}
		return o.resp.Stdout, o.resp.Stderr, false, nil
	}
}

// envMap turns ["K=V", ...] into {"K":"V"} for the worker request (the SBSD_* additions the spawn path appends).
func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, e := range env {
		if i := strings.IndexByte(e, '='); i > 0 {
			m[e[:i]] = e[i+1:]
		}
	}
	return m
}
