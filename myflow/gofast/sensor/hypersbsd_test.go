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

// TestHyperSbsdClient — offline refusal cases plus an httptest happy path proving the request contract
// (headers + body) and that we return (payload, context). A/B debug path: silent fallbacks are a bug.
func TestHyperSbsdClient(t *testing.T) {
	validReq := HyperSbsdRequest{
		PageUrl:        "https://www.zalando.pl/nike/",
		UUID:           "dcc78710-14fe-3835-cc6e-b9b5ea3b6010",
		UserAgent:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36",
		O:              "bm_so_value",
		IP:             "203.0.113.42",
		AcceptLanguage: "en-US,en;q=0.9",
		Script:         "/* sbsd script */",
		ScriptUrl:      "https://www.zalando.pl/.well-known/sbsd?v=dcc78710-14fe-3835-cc6e-b9b5ea3b6010&t=99543528",
	}

	t.Run("empty api key", func(t *testing.T) {
		if _, _, err := GenerateHyperSbsd(context.Background(), "", validReq); err == nil ||
			!strings.Contains(err.Error(), "HYPER_API_KEY") {
			t.Fatalf("want HYPER_API_KEY not set error, got %v", err)
		}
	})

	t.Run("missing required inputs", func(t *testing.T) {
		cases := []struct {
			name string
			mut  func(*HyperSbsdRequest)
			want string
		}{
			{"user agent", func(r *HyperSbsdRequest) { r.UserAgent = "" }, "UserAgent is required"},
			{"uuid", func(r *HyperSbsdRequest) { r.UUID = "" }, "UUID is required"},
			{"o", func(r *HyperSbsdRequest) { r.O = "" }, "O is required"},
			{"ip", func(r *HyperSbsdRequest) { r.IP = "" }, "IP is required"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				r := validReq
				c.mut(&r)
				_, _, err := GenerateHyperSbsd(context.Background(), "k", r)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("missing %s: want %q, got %v", c.name, c.want, err)
				}
			})
		}
	})

	t.Run("script and context mutually exclusive", func(t *testing.T) {
		r := validReq
		r.Context = "CTX"
		if _, _, err := GenerateHyperSbsd(context.Background(), "k", r); err == nil ||
			!strings.Contains(err.Error(), "mutually exclusive") {
			t.Fatalf("want mutual-exclusion error, got %v", err)
		}
	})

	t.Run("neither script nor context", func(t *testing.T) {
		r := validReq
		r.Script = ""
		if _, _, err := GenerateHyperSbsd(context.Background(), "k", r); err == nil ||
			!strings.Contains(err.Error(), "either Script") {
			t.Fatalf("want missing-script/context error, got %v", err)
		}
	})

	t.Run("non-2xx surfaces status + body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":"domain not whitelisted"}`)
		}))
		defer srv.Close()
		prev := hyperSbsdEndpoint
		hyperSbsdEndpoint = srv.URL
		defer func() { hyperSbsdEndpoint = prev }()
		if _, _, err := GenerateHyperSbsd(context.Background(), "k", validReq); err == nil ||
			!strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "whitelisted") {
			t.Fatalf("want 403 + body in error, got %v", err)
		}
	})

	t.Run("empty payload is an error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"payload":"","context":"c","error":""}`)
		}))
		defer srv.Close()
		prev := hyperSbsdEndpoint
		hyperSbsdEndpoint = srv.URL
		defer func() { hyperSbsdEndpoint = prev }()
		if _, _, err := GenerateHyperSbsd(context.Background(), "k", validReq); err == nil ||
			!strings.Contains(err.Error(), "empty payload") {
			t.Fatalf("want empty-payload error, got %v", err)
		}
	})

	t.Run("happy path: contract + payload/context", func(t *testing.T) {
		var gotKey, gotCT string
		var gotBody hyperSbsdWireRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-api-key")
			gotCT = r.Header.Get("Content-Type")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Errorf("decode request body: %v", err)
			}
			_, _ = io.WriteString(w, `{"payload":"SBSD_BODY","context":"CTX-NEXT","error":""}`)
		}))
		defer srv.Close()
		prev := hyperSbsdEndpoint
		hyperSbsdEndpoint = srv.URL
		defer func() { hyperSbsdEndpoint = prev }()

		payload, next, err := GenerateHyperSbsd(context.Background(), "the-key", validReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if payload != "SBSD_BODY" || next != "CTX-NEXT" {
			t.Fatalf("payload=%q context=%q", payload, next)
		}
		if gotKey != "the-key" || gotCT != "application/json" {
			t.Errorf("headers: key=%q ct=%q", gotKey, gotCT)
		}
		if gotBody.PageUrl != validReq.PageUrl || gotBody.UUID != validReq.UUID || gotBody.UserAgent != validReq.UserAgent ||
			gotBody.O != validReq.O || gotBody.IP != validReq.IP || gotBody.AcceptLanguage != validReq.AcceptLanguage ||
			gotBody.Script != validReq.Script || gotBody.ScriptUrl != validReq.ScriptUrl {
			t.Errorf("wire request mismatch: %+v", gotBody)
		}
		if gotBody.Context != "" {
			t.Errorf("first post must not send context, got %q", gotBody.Context)
		}
	})
}
