package sensor

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/akamai/proc"
)

// wred.go speaks the sidecar protocol of `wred`, the headless-client host from
// github.com/proofofbots/web-re-toolkit (MIT). wred mounts a target's own script in a V8 realm with a
// NATIVE browser surface and lets the vendor's code compute the payload — nothing is reimplemented.
//
// We use it as an ORACLE, not as the product: it tells us what Akamai's script actually emits for a
// delivery, which is the only reference that cannot be wrong about the script's behaviour. Everything
// gofast ships is still built by gofast; wred just says what "right" looks like.
//
// Protocol (reference/protocol.md): frames are
//
//	u32be json_len | u32be bin_len | json | bin
//
// with envelopes discriminated by "t" — req / res / evt / cancel. The first request must be `hello`.
// Sessions are opened with `open` and every target op carries the session id.
//
// The binary is vendored under third_party/wred (pinned release, checksum-verified by fetch.ps1; the
// executable itself is gitignored). Everything that consumes harvested data works offline from committed
// fixtures, so wred is only needed to solve or harvest.

// wredVendored is the vendored binary, relative to the gofast executable or the working directory.
var wredVendored = filepath.Join("third_party", "wred", "wred.exe")

// wredLegacyPath is where the binary lived before it was vendored.
const wredLegacyPath = "D:/wre-bin/wred.exe"

// WredPath returns the wred binary location: GOFAST_WRED, then the vendored copy next to the executable,
// then under the working directory, then the legacy path. The first existing file wins; when none
// exists the vendored path under the working directory is returned so the error names it.
func WredPath() string {
	if v := config.Get("GOFAST_WRED"); v != "" {
		return v
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), wredVendored))
	}
	candidates = append(candidates, wredVendored, wredLegacyPath)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return wredVendored
}

// Wred is a live connection to a wred host process.
type Wred struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader

	mu      sync.Mutex
	nextID  int
	pending map[int]chan wredRes

	stderrMu sync.Mutex
	stderr   []string

	closeOnce sync.Once
}

type wredEnvelope struct {
	T          string          `json:"t"`
	V          int             `json:"v"`
	ID         int             `json:"id"`
	Op         string          `json:"op,omitempty"`
	Session    string          `json:"session,omitempty"`
	Params     any             `json:"params,omitempty"`
	DeadlineMs int             `json:"deadline_ms,omitempty"`
	OK         *bool           `json:"ok,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      *wredError      `json:"error,omitempty"`
	Event      string          `json:"event,omitempty"`
}

type wredError struct {
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type wredRes struct {
	result json.RawMessage
	err    error
}

// OpenWred starts a wred host and completes the handshake.
func OpenWred() (*Wred, error) {
	path := WredPath()
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("wred not found at %s — run third_party/wred/fetch.ps1 or set GOFAST_WRED: %w", path, err)
	}
	// The workspace root is where wred's clients look for the `profiles/` library that
	// `wre sandbox capture` writes. Without it only the built-in profile (a Mac) is mountable, so
	// --wred-profile cannot name a captured Windows device. Unset => wred's own default.
	args := []string{"--stdio"}
	root := config.Get("GOFAST_WRED_ROOT")
	if root == "" && WredProfile() != "" {
		// A captured profile is mounted by name out of <root>/profiles, and `wre sandbox capture` writes
		// it beside the binary that will use it. Asking for a profile with no root is always a mistake, so
		// default to the working directory rather than failing with "profile not found".
		if cwd, err := os.Getwd(); err == nil {
			root = cwd
		}
	}
	if root != "" {
		args = append(args, "--root", root)
	}
	cmd := proc.Hidden(exec.Command(path, args...))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start wred: %w", err)
	}
	w := &Wred{
		cmd:     cmd,
		stdin:   stdin,
		stdout:  bufio.NewReaderSize(stdout, 1<<20),
		nextID:  1,
		pending: make(map[int]chan wredRes),
	}
	go w.readLoop()
	go w.drainStderr(stderr)

	if _, err := w.Call("hello", map[string]any{}, "", 30*time.Second); err != nil {
		w.Close()
		return nil, fmt.Errorf("wred handshake: %w", err)
	}
	return w, nil
}

func (w *Wred) drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		w.stderrMu.Lock()
		w.stderr = append(w.stderr, sc.Text())
		if len(w.stderr) > 400 {
			w.stderr = w.stderr[len(w.stderr)-400:]
		}
		w.stderrMu.Unlock()
	}
}

// Stderr returns the tail of wred's log stream, for diagnosing a failed call.
func (w *Wred) Stderr(n int) string {
	w.stderrMu.Lock()
	defer w.stderrMu.Unlock()
	if n > len(w.stderr) {
		n = len(w.stderr)
	}
	return strings.Join(w.stderr[len(w.stderr)-n:], "\n")
}

func (w *Wred) readLoop() {
	for {
		var head [8]byte
		if _, err := io.ReadFull(w.stdout, head[:]); err != nil {
			w.failAll(err)
			return
		}
		jsonLen := binary.BigEndian.Uint32(head[0:4])
		binLen := binary.BigEndian.Uint32(head[4:8])
		if jsonLen > 64<<20 || binLen > 512<<20 {
			w.failAll(fmt.Errorf("wred: oversized frame"))
			return
		}
		buf := make([]byte, jsonLen)
		if _, err := io.ReadFull(w.stdout, buf); err != nil {
			w.failAll(err)
			return
		}
		if binLen > 0 { // we never send binary, and no op we use returns any
			if _, err := io.CopyN(io.Discard, w.stdout, int64(binLen)); err != nil {
				w.failAll(err)
				return
			}
		}
		var env wredEnvelope
		if err := json.Unmarshal(buf, &env); err != nil {
			continue
		}
		if env.T != "res" {
			continue // events are informational; responses are what we wait on
		}
		w.mu.Lock()
		ch := w.pending[env.ID]
		delete(w.pending, env.ID)
		w.mu.Unlock()
		if ch == nil {
			continue
		}
		if env.OK != nil && *env.OK {
			ch <- wredRes{result: env.Result}
		} else {
			msg := "unknown error"
			kind := ""
			if env.Error != nil {
				msg, kind = env.Error.Message, env.Error.Kind
			}
			ch <- wredRes{err: fmt.Errorf("wred %s: %s", kind, msg)}
		}
	}
}

func (w *Wred) failAll(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, ch := range w.pending {
		ch <- wredRes{err: fmt.Errorf("wred connection lost: %w", err)}
		delete(w.pending, id)
	}
}

// Call sends one request and waits for its response. session may be empty for base ops.
func (w *Wred) Call(op string, params any, session string, timeout time.Duration) (json.RawMessage, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	w.mu.Lock()
	id := w.nextID
	w.nextID++
	ch := make(chan wredRes, 1)
	w.pending[id] = ch
	w.mu.Unlock()

	env := wredEnvelope{T: "req", V: 1, ID: id, Op: op, Params: params, Session: session,
		DeadlineMs: int(timeout / time.Millisecond)}
	body, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(frame[0:4], uint32(len(body)))
	binary.BigEndian.PutUint32(frame[4:8], 0)
	copy(frame[8:], body)
	if _, err := w.stdin.Write(frame); err != nil {
		return nil, fmt.Errorf("wred write: %w", err)
	}

	select {
	case res := <-ch:
		return res.result, res.err
	case <-time.After(timeout + 15*time.Second): // grace over the declared deadline
		w.mu.Lock()
		delete(w.pending, id)
		w.mu.Unlock()
		return nil, fmt.Errorf("wred %s: timed out after %s", op, timeout)
	}
}

// Open starts a target session and returns its id.
func (w *Wred) Open(target string, config map[string]any) (string, error) {
	raw, err := w.Call("open", map[string]any{"target": target, "config": config}, "", 60*time.Second)
	if err != nil {
		return "", err
	}
	var out struct {
		Session string `json:"session"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.Session == "" {
		return "", fmt.Errorf("wred open %s: no session in reply", target)
	}
	return out.Session, nil
}

// Close shuts the host down.
func (w *Wred) Close() {
	w.closeOnce.Do(func() {
		if w.stdin != nil {
			_ = w.stdin.Close()
		}
		if w.cmd != nil && w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
			_, _ = w.cmd.Process.Wait()
		}
	})
}
