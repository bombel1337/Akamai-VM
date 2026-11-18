package sensor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHyperPixelClientRefuses — the offline refusal cases. No live Hyper call; the "happy path" case
// uses httptest to prove we send the right headers/body and return the right field. This is an A/B
// debug path, so silent fallbacks are a bug.
func TestHyperPixelClientRefuses(t *testing.T) {
	validReq := HyperPixelRequest{
		UserAgent:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36",
		HTMLVar:        "1759081477",
		ScriptVar:      "bWw4U21DRGpwWlZCNDVNbGt2",
		AcceptLanguage: "en-US,en;q=0.9",
		IP:             "203.0.113.42",
	}

	t.Run("empty api key", func(t *testing.T) {
		if _, err := GenerateHyperPixel(context.Background(), "", validReq); err == nil ||
			!strings.Contains(err.Error(), "HYPER_API_KEY") {
			t.Fatalf("want HYPER_API_KEY not set error, got %v", err)
		}
	})

	t.Run("missing required inputs", func(t *testing.T) {
		cases := []struct {
			name string
			mut  func(*HyperPixelRequest)
			want string
		}{
			{"user agent", func(r *HyperPixelRequest) { r.UserAgent = "" }, "UserAgent is required"},
			{"html var", func(r *HyperPixelRequest) { r.HTMLVar = "" }, "HTMLVar is required"},
			{"script var", func(r *HyperPixelRequest) { r.ScriptVar = "" }, "ScriptVar is required"},
			{"ip", func(r *HyperPixelRequest) { r.IP = "" }, "IP is required"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				r := validReq
				c.mut(&r)
				_, err := GenerateHyperPixel(context.Background(), "k", r)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("missing %s: want %q, got %v", c.name, c.want, err)
				}
			})
		}
	})

	t.Run("bogus endpoint fails fast", func(t *testing.T) {
		prev := hyperPixelEndpoint
		hyperPixelEndpoint = "http://127.0.0.1:1/nope"
		defer func() { hyperPixelEndpoint = prev }()
		if _, err := GenerateHyperPixel(context.Background(), "k", validReq); err == nil {
			t.Fatal("want http error for unreachable endpoint, got nil")
		}
	})

	t.Run("non-2xx surfaces status + body snippet", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":"bad key"}`)
		}))
		defer srv.Close()
		prev := hyperPixelEndpoint
		hyperPixelEndpoint = srv.URL
		defer func() { hyperPixelEndpoint = prev }()
		_, err := GenerateHyperPixel(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
			t.Fatalf("want 401 + body in error, got %v", err)
		}
	})

	t.Run("api error field is surfaced", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"payload":"","error":"missing script_var"}`)
		}))
		defer srv.Close()
		prev := hyperPixelEndpoint
		hyperPixelEndpoint = srv.URL
		defer func() { hyperPixelEndpoint = prev }()
		_, err := GenerateHyperPixel(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "missing script_var") {
			t.Fatalf("want api error surfaced, got %v", err)
		}
	})

	t.Run("empty payload is an error, not a silent fallback", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"payload":"","error":""}`)
		}))
		defer srv.Close()
		prev := hyperPixelEndpoint
		hyperPixelEndpoint = srv.URL
		defer func() { hyperPixelEndpoint = prev }()
		_, err := GenerateHyperPixel(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "empty payload") {
			t.Fatalf("want empty-payload error, got %v", err)
		}
	})

	t.Run("happy path sends correct contract", func(t *testing.T) {
		var gotKey, gotCT string
		var gotBody hyperPixelWireRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-api-key")
			gotCT = r.Header.Get("Content-Type")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Errorf("decode request body: %v", err)
			}
			_, _ = io.WriteString(w, `{"payload":"FORM_ENCODED_PIXEL_BODY","error":""}`)
		}))
		defer srv.Close()
		prev := hyperPixelEndpoint
		hyperPixelEndpoint = srv.URL
		defer func() { hyperPixelEndpoint = prev }()

		got, err := GenerateHyperPixel(context.Background(), "the-key", validReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "FORM_ENCODED_PIXEL_BODY" {
			t.Fatalf("payload: got %q", got)
		}
		if gotKey != "the-key" {
			t.Errorf("x-api-key: got %q", gotKey)
		}
		if gotCT != "application/json" {
			t.Errorf("Content-Type: got %q", gotCT)
		}
		if gotBody.UserAgent != validReq.UserAgent ||
			gotBody.HTMLVar != validReq.HTMLVar ||
			gotBody.ScriptVar != validReq.ScriptVar ||
			gotBody.AcceptLanguage != validReq.AcceptLanguage ||
			gotBody.IP != validReq.IP {
			t.Errorf("wire request mismatch: %+v", gotBody)
		}
	})
}
