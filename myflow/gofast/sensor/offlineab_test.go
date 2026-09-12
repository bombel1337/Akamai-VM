package sensor

import (
	"bytes"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// offlineab_test.go is the harness for finishing the OFFLINE GENERATOR — the product.
//
// It exists because every field-level verdict the bisect harness produced this session turned out to be
// an artifact of its own dvc re-derivation (RE_STATE cont.20). What replaces it is simpler and has a
// real control: a genuine wred payload CLEARS when posted by ordinary Go net/http (cont.21), so the
// same client can post ours and the two are directly comparable.
//
// Each arm is its OWN fresh session, because _abck is monotonic:
//
//	genuine  — the sandbox's own payloads              MUST clear (positive control)
//	ours     — our offline generator, same delivery    the thing under test
//	corrupt  — ours with the body mangled              MUST fail (negative control)
//
// Without the negative control a clear cannot be told from drift, which is exactly what produced a
// sweep where six unrelated fields each "fixed" the clear.
//
//	WREDPAGE=<login url> go test ./sensor -run TestOfflineVsGenuine -v -count=1 -timeout 30m

type abSession struct {
	w        *Wred
	id       string
	endpoint string
	cookies  string
	payloads []string
	sd       ScriptData
	seed     int   // cipher seed, from this session's bm_sz
	anchor   int64 // the script's own session epoch (sts)
}

// openABSession loads the page in a fresh sandbox WITHOUT posting, and reads back everything needed to
// build an equivalent sensor of our own for the very same session.
func openABSession(t *testing.T, w *Wred, page, ua string) *abSession {
	t.Helper()
	cfg := map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	}
	if ua != "" {
		cfg["user_agent"] = ua
	}
	id, err := w.Open("akamai", cfg)
	if err != nil {
		t.Fatalf("open: %v (%s)", err, w.Stderr(6))
	}
	raw, err := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout)
	if err != nil {
		t.Fatalf("solve: %v (%s)", err, w.Stderr(6))
	}
	var solved struct {
		Endpoint string `json:"endpoint"`
		Posts    []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	_ = json.Unmarshal(raw, &solved)
	s := &abSession{w: w, id: id, endpoint: solved.Endpoint}
	for _, p := range solved.Posts {
		if p.Payload != "" {
			s.payloads = append(s.payloads, p.Payload)
		}
	}
	if len(s.payloads) < 2 {
		t.Fatalf("only %d payloads built", len(s.payloads))
	}
	craw, _ := w.Call("cookies", map[string]any{}, id, 30*time.Second)
	var ck struct {
		Header string `json:"header"`
	}
	_ = json.Unmarshal(craw, &ck)
	s.cookies = ck.Header

	sd, _, derr := DeliveryFromPayloads(s.payloads)
	if derr != nil {
		t.Fatalf("recover delivery: %v", derr)
	}
	s.sd = sd
	if seed, serr := bmszSeed(cookieValue(s.cookies, "bm_sz")); serr == nil {
		s.seed = seed
	}
	// The session epoch the SCRIPT chose, so ours claims the same session age rather than inventing one.
	for i := len(s.payloads) - 1; i >= 0; i-- {
		d := DecodeV3(s.payloads[i])
		if !d.OK {
			continue
		}
		if v, ok := GetGridField(InvTransposeGrid(d.Plain, sd.Key), "sts"); ok {
			var n int64
			_, _ = fmtSscan(strings.Trim(v, `"`), new(int))
			if _, err := fmtSscan64(strings.Trim(v, `"`), &n); err == nil && n > 0 {
				s.anchor = n
				break
			}
		}
	}
	if s.anchor == 0 {
		s.anchor = time.Now().UnixMilli() - 8000
	}
	return s
}

func (s *abSession) close() { _, _ = s.w.Call("close", map[string]any{}, s.id, 20*time.Second) }

// post sends payloads from a PLAIN Go client — the same client for every arm, so the comparison is of
// the bytes and nothing else. Returns the final _abck status.
func (s *abSession) post(t *testing.T, label, page string, ua string, payloads []string) string {
	t.Helper()
	client := &http.Client{Timeout: 30 * time.Second}
	abck := ""
	for i, p := range payloads {
		body, _ := json.Marshal(map[string]string{"sensor_data": p})
		req, _ := http.NewRequest(http.MethodPost, s.endpoint, bytes.NewReader(body))
		req.Header.Set("content-type", "application/json")
		req.Header.Set("user-agent", ua)
		req.Header.Set("accept", "*/*")
		req.Header.Set("origin", "https://accounts.zalando.com")
		req.Header.Set("referer", page)
		if s.cookies != "" {
			req.Header.Set("cookie", s.cookies)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s post%d: %v", label, i, err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		for _, c := range resp.Cookies() {
			if c.Name == "_abck" {
				abck = c.Value
			}
		}
		resp.Body.Close()
	}
	st := "?"
	if p := strings.Split(abck, "~"); len(p) > 1 {
		st = p[1]
	}
	t.Logf("  %-8s -> _abck ~%s~%s", label, st, map[bool]string{true: "  CLEARED", false: ""}[st == "0"])
	return st
}

func TestOfflineVsGenuine(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	const winUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	// --- positive control: the sandbox's own payloads, posted as the sandbox's machine
	g := openABSession(t, w, page, "")
	t.Logf("genuine session: delivery %.28s key=%d seed=%d", g.sd.Ver, g.sd.Key, g.seed)
	genuineUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"
	got := g.post(t, "genuine", page, genuineUA, g.payloads[:3])
	g.close()
	if got != "0" {
		t.Fatalf("positive control did not clear (~%s~) — the run is void, retry", got)
	}

	// --- ours: our generator, a fresh session of its own, posted as OUR machine (Windows)
	o := openABSession(t, w, page, winUA)
	t.Logf("ours session   : delivery %.28s key=%d seed=%d anchor=%d", o.sd.Ver, o.sd.Key, o.seed, o.anchor)
	var ours []string
	for i := 0; i < 3; i++ {
		rng := rand.New(rand.NewSource(o.anchor + int64(i)*7919))
		ours = append(ours, GenerateLoginSensor(o.seed, o.sd.Key, o.sd, o.sd.Ver, page, o.endpoint, winUA,
			"pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7", o.anchor+int64(i)*2200+1200, o.anchor, i, rng))
	}
	for i, p := range ours {
		t.Logf("  ours post%d: %d bytes  (genuine post%d: %d)", i, len(p), i, len(o.payloads[i]))
	}
	oursStatus := o.post(t, "ours", page, winUA, ours)

	// --- negative control: ours, mangled. MUST fail, or a clear means nothing.
	var corrupt []string
	for _, p := range ours {
		if len(p) > 40 {
			p = p[:len(p)-20] + "AAAAAAAAAAAAAAAAAAAA"
		}
		corrupt = append(corrupt, p)
	}
	c := openABSession(t, w, page, winUA)
	corruptStatus := c.post(t, "corrupt", page, winUA, corrupt)
	c.close()
	o.close()

	if corruptStatus == "0" {
		t.Fatalf("negative control CLEARED — the endpoint is not discriminating right now, run is void")
	}
	if oursStatus == "0" {
		t.Logf("RESULT: OUR OFFLINE GENERATOR CLEARED")
		return
	}
	t.Logf("RESULT: ours ~%s~ while the genuine payloads cleared and the corrupted ones failed — a clean "+
		"failure to work from", oursStatus)
}
