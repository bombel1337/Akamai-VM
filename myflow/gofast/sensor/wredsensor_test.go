package sensor

import (
	"os"
	"strings"
	"testing"
)

// TestWredSourceBuildsASessionOfSensors exercises the path `gofast serve --source wred` takes: one
// sandbox session seeded with a caller's cookies, then a sensor per post.
//
// It checks the properties a caller depends on:
//   - every post returns a payload with the v3 wire prefix,
//   - the posts are DISTINCT (a repeated payload is the replay tell the nudge exists to avoid),
//   - the cipher seed is STABLE across them, because all three belong to one session's bm_sz,
//   - the endpoint the script named comes back, so the caller knows where to post.
//
//	WREDPAGE=<login url> go test ./sensor -run TestWredSourceBuildsASessionOfSensors -v -count=1
func TestWredSourceBuildsASessionOfSensors(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	src, err := NewWredSource()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer src.Close()

	const key = "test-session"
	seeds := map[string]bool{}
	var wires []string
	for post := 0; post < 3; post++ {
		// No caller cookies on this run: the sandbox's own navigation supplies bm_sz, which is the same
		// code path a caller's seeded cookie takes (TestWredBuildsForAnInjectedSession covers seeding).
		b, berr := src.Build(key, page, "", "", 0)
		if berr != nil {
			t.Fatalf("post%d: %v", post, berr)
		}
		if !strings.HasPrefix(b.SensorData, "3;") {
			t.Errorf("post%d: not a v3 payload: %.40s", post, b.SensorData)
		}
		f := strings.Split(b.SensorData, ";")
		if len(f) > 4 {
			seeds[f[4]] = true
		}
		if b.Endpoint == "" {
			t.Errorf("post%d: no endpoint returned; the caller would not know where to post", post)
		}
		if b.PostIndex != post {
			t.Errorf("post%d: PostIndex=%d", post, b.PostIndex)
		}
		// A session opens with the script's REDUCED sensor (f3=2048), not an ordinary one. Calling
		// `payload` for post 0 skipped it and started the session the way no browser does; the solve's
		// own payloads are handed out first so the opening sequence is the script's.
		if len(f) > 3 {
			if post == 0 && f[3] != "2048" {
				t.Errorf("post0 f3=%s, want 2048 — the session must open with the reduced sensor", f[3])
			}
			if post > 0 && f[3] == "2048" {
				t.Errorf("post%d f3=2048; only the opening sensor is the reduced one", post)
			}
		}
		t.Logf("post%d: %d bytes  seed=%s  endpoint=%.58s", post, len(b.SensorData), f[4], b.Endpoint)
		wires = append(wires, b.SensorData)
	}
	src.Release(key)

	for i := 1; i < len(wires); i++ {
		if wires[i] == wires[i-1] {
			t.Errorf("post%d repeats post%d byte for byte — the clock nudge did not take", i, i-1)
		}
	}
	if len(seeds) != 1 {
		t.Errorf("cipher seed changed across the session (%v); all posts must belong to one bm_sz", seeds)
	}
}
