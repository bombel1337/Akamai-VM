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

// TestHyperSensorClient — offline refusal cases plus an httptest happy path proving the request contract
// (headers + body) and that we return (payload, context). A/B debug path: silent fallbacks are a bug.
func TestHyperSensorClient(t *testing.T) {
	validReq := HyperSensorRequest{
		Abck:           "ABCK~-1~...",
		Bmsz:           "BMSZ~...",
		PageUrl:        "https://www.zalando.pl/nike/",
		UserAgent:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36",
		ScriptUrl:      "https://www.zalando.pl/x/az9/itz5/o7dDk",
		IP:             "203.0.113.42",
		AcceptLanguage: "en-US,en;q=0.9",
		Script:         "(function(){/* script */})()",
	}

	t.Run("empty api key", func(t *testing.T) {
		if _, _, err := GenerateHyperSensor(context.Background(), "", validReq); err == nil ||
			!strings.Contains(err.Error(), "HYPER_API_KEY") {
			t.Fatalf("want HYPER_API_KEY not set error, got %v", err)
		}
	})

	t.Run("missing required inputs", func(t *testing.T) {
		cases := []struct {
			name string
			mut  func(*HyperSensorRequest)
			want string
		}{
			{"user agent", func(r *HyperSensorRequest) { r.UserAgent = "" }, "UserAgent is required"},
			{"script url", func(r *HyperSensorRequest) { r.ScriptUrl = "" }, "ScriptUrl is required"},
			{"ip", func(r *HyperSensorRequest) { r.IP = "" }, "IP is required"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				r := validReq
				c.mut(&r)
				_, _, err := GenerateHyperSensor(context.Background(), "k", r)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("missing %s: want %q, got %v", c.name, c.want, err)
				}
			})
		}
	})

	t.Run("script and context are mutually exclusive", func(t *testing.T) {
		r := validReq
		r.Context = "CTX"
		if _, _, err := GenerateHyperSensor(context.Background(), "k", r); err == nil ||
			!strings.Contains(err.Error(), "mutually exclusive") {
			t.Fatalf("want mutual-exclusion error, got %v", err)
		}
	})

	t.Run("neither script nor context", func(t *testing.T) {
		r := validReq
		r.Script = ""
		if _, _, err := GenerateHyperSensor(context.Background(), "k", r); err == nil ||
			!strings.Contains(err.Error(), "either Script") {
			t.Fatalf("want missing-script/context error, got %v", err)
		}
	})

	t.Run("bogus endpoint fails fast", func(t *testing.T) {
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = "http://127.0.0.1:1/nope"
		defer func() { hyperSensorEndpoint = prev }()
		if _, _, err := GenerateHyperSensor(context.Background(), "k", validReq); err == nil {
			t.Fatal("want http error for unreachable endpoint, got nil")
		}
	})

	t.Run("non-2xx surfaces status + body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":"domain not whitelisted"}`)
		}))
		defer srv.Close()
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = srv.URL
		defer func() { hyperSensorEndpoint = prev }()
		_, _, err := GenerateHyperSensor(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "whitelisted") {
			t.Fatalf("want 403 + body in error, got %v", err)
		}
	})

	t.Run("api error field surfaced", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"payload":"","context":"","error":"script_required"}`)
		}))
		defer srv.Close()
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = srv.URL
		defer func() { hyperSensorEndpoint = prev }()
		_, _, err := GenerateHyperSensor(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "script_required") {
			t.Fatalf("want api error surfaced, got %v", err)
		}
	})

	t.Run("empty payload is an error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"payload":"","context":"c","error":""}`)
		}))
		defer srv.Close()
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = srv.URL
		defer func() { hyperSensorEndpoint = prev }()
		_, _, err := GenerateHyperSensor(context.Background(), "k", validReq)
		if err == nil || !strings.Contains(err.Error(), "empty payload") {
			t.Fatalf("want empty-payload error, got %v", err)
		}
	})

	t.Run("happy path: contract + payload/context", func(t *testing.T) {
		var gotKey, gotCT string
		var gotBody hyperSensorWireRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-api-key")
			gotCT = r.Header.Get("Content-Type")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Errorf("decode request body: %v", err)
			}
			_, _ = io.WriteString(w, `{"payload":"3;0;1;0;123;VER;13,25,0,0,3,123;...","context":"CTX-NEXT","error":""}`)
		}))
		defer srv.Close()
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = srv.URL
		defer func() { hyperSensorEndpoint = prev }()

		payload, next, err := GenerateHyperSensor(context.Background(), "the-key", validReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(payload, "3;0;1;0;") {
			t.Fatalf("payload: got %q", payload)
		}
		if next != "CTX-NEXT" {
			t.Fatalf("context: got %q", next)
		}
		if gotKey != "the-key" {
			t.Errorf("x-api-key: got %q", gotKey)
		}
		if gotCT != "application/json" {
			t.Errorf("Content-Type: got %q", gotCT)
		}
		if gotBody.Abck != validReq.Abck || gotBody.Bmsz != validReq.Bmsz || gotBody.PageUrl != validReq.PageUrl ||
			gotBody.UserAgent != validReq.UserAgent || gotBody.ScriptUrl != validReq.ScriptUrl ||
			gotBody.IP != validReq.IP || gotBody.AcceptLanguage != validReq.AcceptLanguage ||
			gotBody.Script != validReq.Script || gotBody.Version != "3" {
			t.Errorf("wire request mismatch: %+v", gotBody)
		}
		if gotBody.Context != "" {
			t.Errorf("post 0 must not send context, got %q", gotBody.Context)
		}
	})

	t.Run("continuation post sends context, not script", func(t *testing.T) {
		var gotBody hyperSensorWireRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = io.WriteString(w, `{"payload":"3;0;1;0;123;VER;8,25,0,0,1,123;...","context":"CTX-3","error":""}`)
		}))
		defer srv.Close()
		prev := hyperSensorEndpoint
		hyperSensorEndpoint = srv.URL
		defer func() { hyperSensorEndpoint = prev }()

		r := validReq
		r.Script = ""
		r.Context = "CTX-PREV"
		if _, _, err := GenerateHyperSensor(context.Background(), "k", r); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotBody.Context != "CTX-PREV" || gotBody.Script != "" {
			t.Errorf("continuation must send context and no script, got context=%q script=%q", gotBody.Context, gotBody.Script)
		}
	})
}
