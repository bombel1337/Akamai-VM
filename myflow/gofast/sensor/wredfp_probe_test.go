package sensor

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestWredResolvedFingerprint asks wred what transport a session ACTUALLY mounts for a given
// `fingerprint` config value, by opening the session and calling `info` (which returns the resolved
// fingerprint and user_agent). This tells us whether `--fingerprint chrome_141:windows` took effect or
// silently fell back to the sandbox's default Mac transport — the difference between "our Windows-grid
// test was valid" and "the knob did nothing".
//
//	WREDFP=chrome_141:windows go test ./sensor -run TestWredResolvedFingerprint -v -count=1
func TestWredResolvedFingerprint(t *testing.T) {
	fp := os.Getenv("WREDFP")
	if fp == "" {
		t.Skip("set WREDFP to a fingerprint value (or 'default' to omit it)")
	}
	page := os.Getenv("WREDPAGE")
	if page == "" {
		page = "https://accounts.zalando.com/authenticate"
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	cfg := map[string]any{"page_url": page, "rounds": 1}
	if fp != "default" {
		cfg["fingerprint"] = fp
	}
	session, err := w.Open("akamai", cfg)
	if err != nil {
		t.Fatalf("open with fingerprint=%q: %v (%s)", fp, err, w.Stderr(8))
	}
	defer w.Call("close", map[string]any{}, session, 20*time.Second)

	raw, err := w.Call("info", map[string]any{}, session, 60*time.Second)
	if err != nil {
		t.Fatalf("info: %v (%s)", err, w.Stderr(8))
	}
	var info struct {
		UserAgent   string `json:"user_agent"`
		Fingerprint string `json:"fingerprint"`
		Profile     string `json:"profile"`
	}
	_ = json.Unmarshal(raw, &info)
	t.Logf("requested fingerprint=%q", fp)
	t.Logf("  resolved fingerprint = %q", info.Fingerprint)
	t.Logf("  resolved user_agent  = %q", info.UserAgent)
	t.Logf("  resolved profile     = %q", info.Profile)
	t.Logf("  full info reply: %s", string(raw))
}
