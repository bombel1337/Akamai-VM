package sensor

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestWredUserAgentOverride measures exactly what the sandbox's `user_agent` config changes in the grid
// the script builds.
//
// This matters because the device CANNOT be rewritten afterwards (posttransport_test.go: splicing it
// stops a genuine sensor clearing), and a caller whose user agent is fixed needs the script to report
// THAT machine while it runs. wred's docs say user_agent "overrides the user agent the sandbox profile
// carries" — so the question is how deep that goes:
//
//	s041 Windows, s045 Win32   -> the override is enough; no splice, genuine hashes, caller's UA
//	s041 Windows, s045 MacIntel -> it is only skin deep and the grid contradicts itself
//	s041 Mac                    -> the override does not reach the grid at all
//
//	WREDPAGE=<login url> go test ./sensor -run TestWredUserAgentOverride -v -count=1
func TestWredUserAgentOverride(t *testing.T) {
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

	session, err := w.Open("akamai", map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		"user_agent": winUA,
	})
	if err != nil {
		t.Fatalf("open: %v (%s)", err, w.Stderr(8))
	}
	defer w.Call("close", map[string]any{}, session, 20*time.Second)

	raw, err := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, session, wredSolveTimeout)
	if err != nil {
		t.Fatalf("solve: %v (%s)", err, w.Stderr(8))
	}
	var solved struct {
		Posts []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	_ = json.Unmarshal(raw, &solved)
	var payloads []string
	for _, p := range solved.Posts {
		if p.Payload != "" {
			payloads = append(payloads, p.Payload)
		}
	}
	if len(payloads) < 2 {
		t.Fatalf("only %d payloads", len(payloads))
	}
	sd, canon, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		t.Fatalf("recover delivery: %v", derr)
	}
	_ = sd

	get := func(f string) string {
		v, _ := GetGridField(canon, f)
		return strings.Trim(v, `"`)
	}
	t.Logf("requested user_agent: %s", winUA)
	t.Logf("  s041 userAgent : %.72s", get("s041"))
	t.Logf("  s045 platform  : %s", get("s045"))
	t.Logf("  s057 OS        : %s", get("s057"))
	t.Logf("  s069 WebGL     : %.60s", get("s069"))
	t.Logf("  s047 brands    : %.86s", get("s047"))

	uaWin := strings.Contains(get("s041"), "Windows")
	platWin := strings.Contains(get("s045"), "Win")
	switch {
	case uaWin && platWin:
		t.Logf("RESULT: the override reaches the GRID — the script reports Windows, so a fixed-UA caller " +
			"can be served a genuine sensor with no splice")
	case uaWin:
		t.Logf("RESULT: only skin deep — s041 is Windows but s045 is %s, so the grid contradicts itself",
			get("s045"))
	default:
		t.Logf("RESULT: the override does not reach the grid; it still reports %s", get("s045"))
	}
}
