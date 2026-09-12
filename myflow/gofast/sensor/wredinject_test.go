package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestWredBuildsForAnInjectedSession is the feasibility test for an API that RETURNS A SENSOR built by
// akamai's own script but keyed to the CALLER's session.
//
// Round trip, two sessions:
//
//	A: natural — load the page, record the jar's bm_sz and the payload's cipher seed (wire field 4)
//	B: injected — seed A's bm_sz BEFORE loading, build a payload, compare its seed to A's
//
// If B reproduces A's seed, the script keyed the sensor to the cookie we supplied rather than to
// whatever the navigation issued, and a sensor can be built for a caller's own session — the thing that
// makes this an API rather than the proxy `gofast bridge` already is.
//
//	WREDPAGE=<login url> go test ./sensor -run TestWredBuildsForAnInjectedSession -v -count=1
func TestWredBuildsForAnInjectedSession(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	run := func(label, preSeed string) (bmsz, seed string) {
		session, oerr := w.Open("akamai", map[string]any{
			"page_url": page, "keep_payloads": true, "rounds": 1,
			"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		})
		if oerr != nil {
			t.Fatalf("%s open: %v (%s)", label, oerr, w.Stderr(8))
		}
		defer w.Call("close", map[string]any{}, session, 20*time.Second)

		if preSeed != "" {
			if _, cerr := w.Call("cookies", map[string]any{"set": "bm_sz=" + preSeed}, session, 30*time.Second); cerr != nil {
				t.Fatalf("%s pre-seed: %v", label, cerr)
			}
		}
		if _, serr := w.Call("solve", map[string]any{"url": page, "rounds": 1, "post": false}, session, 5*time.Minute); serr != nil {
			t.Fatalf("%s solve: %v (%s)", label, serr, w.Stderr(8))
		}
		raw, cerr := w.Call("cookies", map[string]any{}, session, 30*time.Second)
		if cerr != nil {
			t.Fatalf("%s cookies: %v", label, cerr)
		}
		var c struct {
			Header string `json:"header"`
		}
		_ = json.Unmarshal(raw, &c)
		bmsz = cookieValue(c.Header, "bm_sz")

		praw, perr := w.Call("payload", map[string]any{}, session, 60*time.Second)
		if perr != nil {
			t.Fatalf("%s payload: %v (%s)", label, perr, w.Stderr(8))
		}
		var p struct {
			Payload string `json:"payload"`
		}
		_ = json.Unmarshal(praw, &p)
		if f := strings.Split(p.Payload, ";"); len(f) > 4 {
			seed = f[4]
		}
		t.Logf("%s: bm_sz=%.44s…  cipherSeed=%s", label, bmsz, seed)
		return bmsz, seed
	}

	bmszA, seedA := run("A natural ", "")
	if bmszA == "" || bmszA == "(absent)" {
		t.Fatal("session A produced no bm_sz")
	}
	_, seedB := run("B injected", bmszA)

	if seedA == seedB && seedA != "" {
		t.Logf("RESULT: session B reproduced A's cipher seed (%s) — the script keys the sensor to the "+
			"bm_sz we inject, so sensors CAN be built for a caller's session", seedA)
		return
	}
	t.Errorf("RESULT: injected session produced seed %s, natural session %s — the sensor is keyed to the "+
		"session's OWN cookie, so a payload built here is not postable by a different client", seedB, seedA)
}
