package sensor

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAjrVariesWithoutNewInput narrows WHICH sha256 call site feeds `ajr`, by changing nothing.
//
// The three sites hash: (1) own-enumerable key names of an object, (2) JSON of property names
// enumerated from a browser object, (3) the performance entries. Sites 1 and 2 are a browser-surface
// fingerprint and cannot change within a session; site 3 can only change when new resource timings
// appear.
//
// So: build several payloads back to back, advancing only the page clock, with no navigation and no
// live XHR. Then
//
//	digest CONSTANT across them -> it is a surface/entries hash, and the per-post variation seen in
//	                               captures comes from network activity between posts
//	digest CHANGES              -> it depends on per-post state, and none of the three sites as read
//	                               explains it, so the assembly is elsewhere
//
//	WREDPAGE=<login url> go test ./sensor -run TestAjrVariesWithoutNewInput -v -count=1 -timeout 20m
func TestAjrVariesWithoutNewInput(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	id, err := w.Open("akamai", map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer w.Call("close", map[string]any{}, id, 20*time.Second)
	raw, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout)
	if serr != nil {
		t.Fatalf("solve: %v (%s)", serr, w.Stderr(6))
	}
	var solved struct {
		Posts []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	_ = json.Unmarshal(raw, &solved)
	var first []string
	for _, p := range solved.Posts {
		if p.Payload != "" {
			first = append(first, p.Payload)
		}
	}
	if len(first) == 0 {
		t.Fatal("no payloads")
	}
	sd, _, derr := DeliveryFromPayloads(first)
	if derr != nil {
		t.Fatalf("delivery: %v", derr)
	}

	entryCount := func(label string) {
		r, e := w.Call("eval", map[string]any{"expression": `(performance.getEntries()||[]).length`}, id, 30*time.Second)
		if e != nil {
			return
		}
		var out struct {
			Value json.RawMessage `json:"value"`
		}
		_ = json.Unmarshal(r, &out)
		t.Logf("  %s performance entries: %s", label, string(out.Value))
	}
	ajrOf := func(payload string) (digest, n string) {
		d := DecodeV3(payload)
		if !d.OK {
			return "(decode failed)", ""
		}
		g := InvTransposeGrid(d.Plain, sd.Key)
		v, _ := GetGridField(g, "ajr")
		parts := strings.SplitN(strings.Trim(v, `"`), "|", 3)
		if len(parts) == 0 {
			return "(no ajr)", ""
		}
		hexs := parts[0]
		if b, e := base64.StdEncoding.DecodeString(parts[0]); e == nil {
			hexs = string(b)
		}
		if len(parts) > 1 {
			n = parts[1]
		}
		return hexs, n
	}

	entryCount("before:")
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		params := map[string]any{}
		if i > 0 {
			params["nudge_ms"] = 3000
		}
		praw, perr := w.Call("payload", params, id, 90*time.Second)
		if perr != nil {
			t.Fatalf("payload %d: %v", i, perr)
		}
		var built struct {
			Payload string `json:"payload"`
		}
		_ = json.Unmarshal(praw, &built)
		dg, n := ajrOf(built.Payload)
		seen[dg] = true
		t.Logf("build %d: N=%-4s digest=%.40s", i, n, dg)
	}
	entryCount("after: ")

	if len(seen) == 1 {
		t.Logf("RESULT: the digest is CONSTANT with no new input — it is a surface/entries hash, and the " +
			"per-post variation in captures comes from activity between posts")
	} else {
		t.Logf("RESULT: the digest CHANGED %d times with no navigation and no new entries — it depends on "+
			"per-post state that none of the three sha256 call sites, as read, supplies", len(seen))
	}
}
