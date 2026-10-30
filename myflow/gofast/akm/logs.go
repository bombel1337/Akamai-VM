package akm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// hub fans live events (new attempts, outcomes, log lines) out to the frontend's open streams.
type hub struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func newHub() *hub { return &hub{subs: map[chan []byte]struct{}{}} }

func (h *hub) subscribe() (chan []byte, func()) {
	c := make(chan []byte, 256)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

func (h *hub) publish(typ string, data any) {
	msg, err := json.Marshal(map[string]any{"type": typ, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- msg:
		default: // a slow viewer misses events rather than slowing the server
		}
	}
}

// LogLine is one line of the server log.
type LogLine struct {
	ID    int64     `json:"id"`
	At    time.Time `json:"at"`
	Level string    `json:"level"`
	Msg   string    `json:"msg"`
}

// logSink tees the process's stderr: every line still reaches the console (pm2 logs), and is also stored and
// streamed to the frontend. The engine logs with fmt.Fprintf(os.Stderr, …), so this needs no change there.
type logSink struct {
	pool *pgxpool.Pool
	hub  *hub
	q    chan LogLine
	orig *os.File
	pipe *os.File
}

func newLogSink(pool *pgxpool.Pool, h *hub) *logSink {
	return &logSink{pool: pool, hub: h, q: make(chan LogLine, 8192)}
}

func (l *logSink) capture() error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	l.orig, l.pipe = os.Stderr, w
	os.Stderr = w
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintln(l.orig, line)
			l.add(line)
		}
	}()
	return nil
}

func (l *logSink) release() {
	if l.orig != nil {
		os.Stderr = l.orig
		l.pipe.Close()
	}
}

func (l *logSink) add(line string) {
	line = strings.TrimRight(line, "\r")
	if strings.TrimSpace(line) == "" {
		return
	}
	if len(line) > 8000 {
		line = line[:8000] + " …"
	}
	ll := LogLine{At: time.Now(), Level: levelOf(line), Msg: line}
	select {
	case l.q <- ll:
	default:
	}
	l.hub.publish("log", ll)
}

// levelOf reads the level off the engine's free-text lines.
func levelOf(line string) string {
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "panic"), strings.Contains(low, " -> 5"), strings.Contains(low, "serve: 5"),
		strings.Contains(low, "error"), strings.Contains(low, "failed"), strings.Contains(low, "mismatch"):
		return "error"
	case strings.Contains(low, "warning"), strings.Contains(low, " -> 4"), strings.Contains(low, "serve: 4"),
		strings.Contains(low, "could not"), strings.Contains(low, "cannot"):
		return "warn"
	}
	return "info"
}

func (l *logSink) run(ctx context.Context) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var buf []LogLine
	flush := func() {
		if len(buf) == 0 {
			return
		}
		rows := make([][]any, len(buf))
		for i, ll := range buf {
			rows[i] = []any{ll.At, ll.Level, ll.Msg}
		}
		if _, err := l.pool.CopyFrom(context.Background(), pgx.Identifier{"logs"}, []string{"at", "level", "msg"}, pgx.CopyFromRows(rows)); err != nil && l.orig != nil {
			fmt.Fprintf(l.orig, "akm: log write: %v\n", err)
		}
		buf = buf[:0]
	}
	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case ll := <-l.q:
					buf = append(buf, ll)
				default:
					flush()
					return
				}
			}
		case ll := <-l.q:
			buf = append(buf, ll)
			if len(buf) >= 500 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}
