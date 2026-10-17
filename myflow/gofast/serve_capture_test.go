package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"gofast/sensor"
)

// The API fixture supplies validated delivery constants without extraction. The
// independent cleared Windows capture supplies the browser identity, client-hint
// arrays, and the URL change that must survive continuation through the API.
func TestServeWindowsCaptureURLAndClientHints(t *testing.T) {
	type brand struct {
		Brand   string `json:"brand"`
		Version string `json:"version"`
	}
	type capture struct {
		PageURL string `json:"pur"`
		Sww     struct {
			UserAgent string  `json:"s041"`
			Brands    []brand `json:"s047"`
			Full      []brand `json:"s065"`
		} `json:"sww"`
	}
	loadCapture := func(post int) capture {
		t.Helper()
		path := fmt.Sprintf("captures/win_cleared/win_cleared_p%d.txt", post)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// Raw ciphertext includes its final quote; no trimming or unquoting.
		decoded := sensor.DecodeV3(string(raw))
		if !decoded.OK {
			t.Fatalf("%s: %s", path, decoded.Reason)
		}
		grid := sensor.InvTransposeGrid(decoded.Plain, 5577796)
		var ref capture
		if err := json.Unmarshal([]byte(grid), &ref); err != nil {
			t.Fatalf("%s: invalid decoded JSON: %v", path, err)
		}
		if ref.PageURL == "" {
			t.Fatalf("%s: missing page URL", path)
		}
		return ref
	}
	references := []capture{loadCapture(0), loadCapture(1)}
	if references[0].PageURL == references[1].PageURL ||
		!strings.Contains(references[0].PageURL, "redirect_uri=https://") ||
		!strings.Contains(references[1].PageURL, "redirect_uri=https%3A%2F%2F") {
		t.Fatal("capture no longer exercises decoded then percent-encoded page URLs")
	}
	identity := references[1].Sww
	if !strings.Contains(identity.UserAgent, "Windows NT 10.0") ||
		!strings.Contains(identity.UserAgent, "Chrome/153.") {
		t.Fatal("reference is not the captured Windows Chrome 153 identity")
	}
	header := func(brands []brand) string {
		t.Helper()
		if len(brands) == 0 {
			t.Fatal("reference contains no client-hint brands")
		}
		parts := make([]string, len(brands))
		for i, b := range brands {
			if b.Brand == "" || b.Version == "" {
				t.Fatal("reference contains an incomplete client-hint brand")
			}
			parts[i] = strconv.Quote(b.Brand) + ";v=" + strconv.Quote(b.Version)
		}
		return strings.Join(parts, ", ")
	}
	wantBrands, wantFull := header(identity.Brands), header(identity.Full)
	input := serveClockFixture(t)
	t.Setenv("GOFAST_PACE_MS", "0")
	input.UserAgent = identity.UserAgent
	for post, ref := range references {
		input.PageUrl = ref.PageURL
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handleSensor(w, httptest.NewRequest(http.MethodPost, "/sensor", bytes.NewReader(body)))
		response, session, grid := decodeServeClockResponse(t, w)
		var output struct {
			UserAgent string `json:"userAgent"`
			Brands    string `json:"secChUa"`
			Full      string `json:"secChUaFullVersionList"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &output); err != nil {
			t.Fatal(err)
		}
		var generated struct {
			PageURL string `json:"pur"`
		}
		if err := json.Unmarshal([]byte(grid), &generated); err != nil {
			t.Fatal(err)
		}
		if generated.PageURL != ref.PageURL {
			t.Errorf("post%d: pur changed the supplied captured URL: got %q, want %q", post, generated.PageURL, ref.PageURL)
		}
		if output.UserAgent != identity.UserAgent {
			t.Errorf("post%d: response changed the captured Windows user agent", post)
		}
		if output.Brands != wantBrands || output.Full != wantFull {
			t.Errorf("post%d: client hints differ from captured arrays\nSec-CH-UA: %q, want %q\nFull-Version-List: %q, want %q",
				post, output.Brands, wantBrands, output.Full, wantFull)
		}
		if response.Context == "" || session.Seq != post {
			t.Fatalf("post%d: missing continuation context or incorrect sequence %d", post, session.Seq)
		}
		input.Context = response.Context
		input.Script = ""
		input.ScriptData = nil
	}
}
