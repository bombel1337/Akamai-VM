package sensor

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPostFromAPlainClient answers the question every field-level fix has been dancing around: when the
// SAME sensor is posted by a different HTTP client, does it still clear?
//
// wred's own posts clear every time. The caller's do not, with payloads now within four bytes of the
// vendor's own session on every post. Either the remaining fault is in the grid after all, or it is in
// the transport — and those need separating before another field is touched.
//
// This builds a session's sensors through the sandbox, then posts them from Go's net/http with the
// sandbox's own cookies and user agent. Go's TLS fingerprint is not Chrome's, so:
//
//	clears  -> the transport is not the gate, and the grid still is
//	fails   -> the sensor is fine and the POSTING CLIENT is the gate (JA3), which no grid fix can reach
//
//	WREDPAGE=<login url> go test ./sensor -run TestPostFromAPlainClient -v -count=1
func TestPostFromAPlainClient(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	src, err := NewWredSource()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer src.Close()

	const key = "transport-probe"
	var builds []WredBuild
	for post := 0; post < 3; post++ {
		b, berr := src.Build(key, page, "", "", 0)
		if berr != nil {
			t.Fatalf("build post%d: %v", post, berr)
		}
		builds = append(builds, b)
	}
	last := builds[len(builds)-1]
	if last.Endpoint == "" {
		t.Fatal("no endpoint to post to")
	}

	// RETARGET=1 applies the device splice the serve path applies for a caller whose UA is fixed to
	// Windows. The splice rewrites the machine's identity but CANNOT recompute the device-derived hashes
	// the script produced from the original device (dsi.ico, fwd.ssh), so this arm asks whether the
	// splice itself is what stops a genuine sensor from clearing.
	if os.Getenv("RETARGET") == "1" {
		var payloads []string
		for _, b := range builds {
			payloads = append(payloads, b.SensorData)
		}
		sd, _, derr := DeliveryFromPayloads(payloads)
		if derr != nil {
			t.Fatalf("recover the delivery to retarget: %v", derr)
		}
		const winUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
		for i := range builds {
			out, rerr := RetargetPayloadToPlatform(builds[i].SensorData, sd.Key, "Windows", winUA,
				"pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7")
			if rerr != nil {
				t.Fatalf("retarget post%d: %v", i, rerr)
			}
			builds[i].SensorData = out
			builds[i].UserAgent = winUA
		}
		t.Logf("RETARGETED all %d payloads to Windows (delivery key %d)", len(builds), sd.Key)
	}
	t.Logf("endpoint: %s", last.Endpoint)
	t.Logf("cookies : %.90s", last.Cookies)

	client := &http.Client{Timeout: 30 * time.Second}
	abck := ""
	for i, b := range builds {
		body, _ := json.Marshal(map[string]string{"sensor_data": b.SensorData})
		req, rerr := http.NewRequest(http.MethodPost, last.Endpoint, bytes.NewReader(body))
		if rerr != nil {
			t.Fatalf("post%d: %v", i, rerr)
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("user-agent", b.UserAgent)
		req.Header.Set("accept", "*/*")
		req.Header.Set("origin", "https://accounts.zalando.com")
		req.Header.Set("referer", page)
		if b.Cookies != "" {
			req.Header.Set("cookie", b.Cookies)
		}
		resp, perr := client.Do(req)
		if perr != nil {
			t.Fatalf("post%d: %v", i, perr)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		for _, c := range resp.Cookies() {
			if c.Name == "_abck" {
				abck = c.Value
			}
		}
		status := "?"
		if p := strings.Split(abck, "~"); len(p) > 1 {
			status = p[1]
		}
		t.Logf("post%d: HTTP %d  _abck ~%s~", i, resp.StatusCode, status)
		resp.Body.Close()
	}
	src.Release(key)

	if p := strings.Split(abck, "~"); len(p) > 1 && p[1] == "0" {
		t.Logf("RESULT: CLEARED from a plain Go client — the transport is not the gate")
		return
	}
	t.Logf("RESULT: did NOT clear from a plain Go client. wred's own posts of equivalent payloads DO " +
		"clear, so the posting client's TLS fingerprint is implicated, not the grid.")
}
