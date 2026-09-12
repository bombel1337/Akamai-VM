package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestWredPayloadHonoursInjectedBmsz answers the one question the "wred builds the sensor for the
// caller's session" design rests on: if we seed wred's cookie jar with the CALLER's bm_sz, does the
// payload the script then builds key itself to that bm_sz?
//
// The sensor's cipher seed is the first numeric token of bm_sz, and it is carried in the wire prefix
// (field 4), so this is directly checkable: build one payload, inject a different bm_sz, build another,
// and see whether the prefix seed followed the injection.
//
// If it does, a sensor built here is postable by the caller's own client, which is what makes this an
// API that RETURNS A SENSOR rather than a proxy.
//
//	WREDPAGE=<login url> go test ./sensor -run TestWredPayloadHonoursInjectedBmsz -v -count=1
func TestWredPayloadHonoursInjectedBmsz(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	session, err := w.Open("akamai", map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 1,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	})
	if err != nil {
		t.Fatalf("open: %v (%s)", err, w.Stderr(8))
	}
	defer w.Call("close", map[string]any{}, session, 20*time.Second)

	// Seed the caller's bm_sz BEFORE navigating: the first probe showed the script reads bm_sz at load
	// time, so an injection after solve is too late. The open question now is whether the navigation
	// response overwrites it with a fresh one.
	const preSeed = "bm_sz=9999111~PRESEEDED~before-load"
	if os.Getenv("WRED_PRESEED") == "1" {
		if _, cerr := w.Call("cookies", map[string]any{"set": preSeed}, session, 30*time.Second); cerr != nil {
			t.Fatalf("pre-seed cookies: %v (%s)", cerr, w.Stderr(8))
		}
		t.Logf("pre-seeded bm_sz before load: %s", preSeed)
	}

	// Load the page and mount the script, WITHOUT posting — we only want payloads.
	if _, err := w.Call("solve", map[string]any{"url": page, "rounds": 1, "post": false}, session, 5*time.Minute); err != nil {
		t.Fatalf("solve: %v (%s)", err, w.Stderr(8))
	}

	jar := func() string {
		raw, cerr := w.Call("cookies", map[string]any{}, session, 30*time.Second)
		if cerr != nil {
			return ""
		}
		var c struct {
			Header string `json:"header"`
		}
		_ = json.Unmarshal(raw, &c)
		return c.Header
	}
	build := func(nudge int) (wire string) {
		params := map[string]any{}
		if nudge > 0 {
			params["nudge_ms"] = nudge
		}
		raw, perr := w.Call("payload", params, session, 60*time.Second)
		if perr != nil {
			t.Fatalf("payload: %v (%s)", perr, w.Stderr(8))
		}
		var p struct {
			Payload  string `json:"payload"`
			Endpoint string `json:"endpoint"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Endpoint != "" {
			t.Logf("  endpoint: %s", p.Endpoint)
		}
		return p.Payload
	}
	seedOf := func(wire string) string {
		f := strings.Split(wire, ";")
		if len(f) > 4 {
			return f[4]
		}
		return "(no prefix)"
	}

	before := jar()
	natural := build(0)
	t.Logf("jar bm_sz    : %.60s", cookieValue(before, "bm_sz"))
	t.Logf("natural seed : %s", seedOf(natural))

	// Now inject a DIFFERENT bm_sz — the shape the caller would send — and rebuild.
	const injected = "bm_sz=9999111~PROBEVALUE~injected"
	if _, err := w.Call("cookies", map[string]any{"set": injected}, session, 30*time.Second); err != nil {
		t.Fatalf("cookies set: %v (%s)", err, w.Stderr(8))
	}
	t.Logf("after inject : %.60s", cookieValue(jar(), "bm_sz"))

	after := build(1500)
	t.Logf("injected seed: %s  (want 9999111 if the script re-reads bm_sz)", seedOf(after))

	if seedOf(after) == "9999111" {
		t.Logf("RESULT: the payload FOLLOWS the injected bm_sz — sensors can be built for a caller's session")
	} else {
		t.Logf("RESULT: the payload did NOT follow the injection (seed %s); the script read bm_sz at load time",
			seedOf(after))
	}
}

func cookieValue(header, name string) string {
	for _, part := range strings.Split(header, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && kv[0] == name {
			return kv[1]
		}
	}
	return "(absent)"
}
