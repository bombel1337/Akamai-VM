package sensor

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestBmszSecondKey asks what the SECOND bm_sz key is for.
//
// fxnatic/abck-tools reads the last TWO tilde fields of bm_sz as key1 and key2. key1 is the cipher seed
// we already use (the wire prefix's field 4). key2 we ignore entirely — so either it is not needed, or
// something in the payload depends on it and every sensor we build is missing that dependency.
//
// This opens a sandbox session WITHOUT posting, reads the jar's real bm_sz, and searches the grid the
// script built for any trace of key2 — as a field value, inside a string, or as the transpose seed.
//
//	WREDPAGE=<login url> go test ./sensor -run TestBmszSecondKey -v -count=1
func TestBmszSecondKey(t *testing.T) {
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

	raw, err := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout)
	if err != nil {
		t.Fatalf("solve: %v (%s)", err, w.Stderr(6))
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
	craw, _ := w.Call("cookies", map[string]any{}, id, 30*time.Second)
	var ck struct {
		Header string `json:"header"`
	}
	_ = json.Unmarshal(craw, &ck)
	bmsz := cookieValue(ck.Header, "bm_sz")
	parts := strings.Split(bmsz, "~")
	if len(parts) < 3 {
		t.Fatalf("bm_sz has %d parts: %.60s", len(parts), bmsz)
	}
	key1, key2 := parts[len(parts)-2], parts[len(parts)-1]
	t.Logf("bm_sz parts=%d", len(parts))
	t.Logf("  key1 (last-1) = %s", key1)
	t.Logf("  key2 (last)   = %s", key2)

	ours, _ := bmszSeed(bmsz)
	d := DecodeV3(payloads[1])
	if !d.OK {
		t.Fatal("payload does not decode")
	}
	t.Logf("  our bmszSeed  = %d", ours)
	t.Logf("  wire seed     = %d   (matches key1: %v)", d.Seed, strconv.Itoa(d.Seed) == key1)

	sd, canon, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		t.Fatalf("recover delivery: %v", derr)
	}
	t.Logf("  transpose key = %d   (is it key2? %v)", sd.Key, strconv.Itoa(sd.Key) == key2)

	// Does key2 appear anywhere in the grid the script built?
	if strings.Contains(canon, key2) {
		t.Logf("  key2 APPEARS in the grid — searching for where:")
		var top map[string]json.RawMessage
		_ = json.Unmarshal([]byte(canon), &top)
		for k, v := range top {
			if strings.Contains(string(v), key2) {
				t.Logf("      field %q contains it: %.100s", k, string(v))
			}
		}
	} else {
		t.Logf("  key2 does NOT appear anywhere in the decoded grid")
	}
	// ...or in the wire, outside the encrypted body?
	for i, p := range payloads {
		head := strings.SplitN(p, ";", 8)
		if len(head) >= 7 && strings.Contains(strings.Join(head[:7], ";"), key2) {
			t.Logf("  key2 appears in post%d's PREFIX", i)
		}
	}

	// Save the whole session — cookies included — so the ajr digest's preimage can be hunted offline,
	// without spending a sandbox solve per hypothesis.
	if out := os.Getenv("GOFAST_SAVE_SESSION"); out != "" {
		var grids []string
		for _, p := range payloads {
			if d := DecodeV3(p); d.OK {
				grids = append(grids, InvTransposeGrid(d.Plain, sd.Key))
			}
		}
		blob, _ := json.MarshalIndent(map[string]any{
			"bmsz": bmsz, "key1": key1, "key2": key2, "cookies": ck.Header,
			"transposeSeed": sd.Key, "section0": sd.Ver, "payloads": payloads, "grids": grids,
		}, "", " ")
		if err := os.WriteFile(out, blob, 0o644); err == nil {
			t.Logf("  saved session (%d payloads, %d grids) -> %s", len(payloads), len(grids), out)
		}
	}
}
