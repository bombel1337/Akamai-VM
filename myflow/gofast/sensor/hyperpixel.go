package sensor

// hyperpixel.go calls Hyper Solutions' Akamai BMP pixel API and returns the form-encoded body we POST to
// the target site's /akam/13/pixel_<id>. This is a WAVE A/B TESTING debug path — a flag-gated option in
// gofast flow — NOT a production dependency. serve never reaches this file; offline parity tests do not
// reach it either. A failure here surfaces as an error so the flow driver can log it against our own
// generator.
//
// REAL HTTP CONTRACT (from the Hyper docs skill, references/akamai.md + references/api-reference.md):
//
//   POST https://akm.hypersolutions.co/pixel
//   Headers:
//     x-api-key: <HYPER_API_KEY>
//     Content-Type: application/json
//     Accept-Encoding: gzip        (optional; we skip zstd — stdlib has no decoder)
//
//   Request body (JSON, exact wire field names from the Go SDK's json tags):
//     { "userAgent":      "<Chrome UA>",
//       "htmlVar":        "<bazadebezolkohpepadr integer, as a string>",
//       "scriptVar":      "<dynamic var parsed from the pixel script>",
//       "acceptLanguage": "en-US,en;q=0.9",
//       "ip":             "<our outbound IP>" }
//
//   Response (JSON, api-reference.md §"Response envelope"):
//     { "payload": "<pixel body to POST to /akam/13/pixel_<id>>",
//       "headers": { ... client-hint headers (ignored here) ... },
//       "error":   "" }
//
// On any failure the response carries a non-empty "error"; the docs:
//
//     "On failure the response carries a non-empty `error`; HTTP non-200 is also an error."
//
// WHY THIS STRUCT, NOT (abck, bm_sz, script, pageUrl) — the task's docstring guessed the input, but
// Hyper's /pixel endpoint does NOT want the pixel SCRIPT body or the _abck/bm_sz cookies. It wants two
// values the caller has already PARSED OUT of the page and the script:
//
//   - htmlVar  = the `bazadebezolkohpepadr="(\d+)"` integer in the page HTML
//                (Hyper helper: ParsePixelHtmlVar; a real browser reads window.bazadebezolkohpepadr)
//   - scriptVar = the dynamic variable baked into the pixel script body
//                 (Hyper helper: ParsePixelScriptVar)
//
// The caller resolves those two itself (pixel script path + GET + regex) and passes them here. The _abck
// and bm_sz cookies belong on the subsequent POST to /akam/13/pixel_<id>, not on the Hyper API call.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// hyperPixelEndpoint is the Hyper Solutions Akamai pixel endpoint. Package-level and overridable so
// TestHyperPixelClientRefuses can point it at a httptest server without any live key.
var hyperPixelEndpoint = "https://akm.hypersolutions.co/pixel"

// hyperPixelDefaultTimeout bounds a /pixel call when the caller passes a context without one.
const hyperPixelDefaultTimeout = 10 * time.Second

// HyperPixelRequest is the input to Hyper Solutions' /pixel endpoint. Fill the whole record from the live
// session. Unlike the sensor/SBSD endpoints, /pixel does NOT take the pixel SCRIPT body or the _abck /
// bm_sz cookies — it takes two values the caller parsed out of the HTML + script (see file header).
type HyperPixelRequest struct {
	UserAgent      string // Chrome UA (Windows recommended; must agree with sec-ch-ua on the POST)
	HTMLVar        string // bazadebezolkohpepadr integer, as a string
	ScriptVar      string // dynamic variable parsed from the pixel script body
	AcceptLanguage string // e.g. "en-US,en;q=0.9"
	IP             string // our outbound/proxy IP (required by Hyper)
}

// hyperPixelWireRequest is the JSON body actually posted to /pixel. Field names are the Go SDK's json
// tags (see references/api-reference.md §"Raw HTTP contract").
type hyperPixelWireRequest struct {
	UserAgent      string `json:"userAgent"`
	HTMLVar        string `json:"htmlVar"`
	ScriptVar      string `json:"scriptVar"`
	AcceptLanguage string `json:"acceptLanguage"`
	IP             string `json:"ip"`
}

// hyperPixelWireResponse is the JSON body returned by /pixel. We only read payload+error; the headers
// map is for client hints replayed on the TARGET (not on the Hyper call) and the flow driver already
// owns its own client-hint configuration.
type hyperPixelWireResponse struct {
	Payload string `json:"payload"`
	Error   string `json:"error"`
}

// hyperPixelHTTPClient is the stdlib client used for the /pixel call. This is the Hyper API, not the
// target site, so no tls-client / Chrome fingerprint is required (or desired — net/http with system TLS
// is fine for *.hypersolutions.co).
var hyperPixelHTTPClient = &http.Client{Timeout: hyperPixelDefaultTimeout}

// GenerateHyperPixel calls Hyper Solutions' /pixel endpoint and returns the form-encoded body ready to
// POST to the target's /akam/13/pixel_<id>. apiKey comes from env HYPER_API_KEY (callers resolve). ctx
// is honored; if it has no deadline, hyperPixelDefaultTimeout applies.
//
// This never returns a silent fallback — a bad response is an error. The flow driver that enabled the
// A/B flag must log it, not paper over it.
func GenerateHyperPixel(ctx context.Context, apiKey string, req HyperPixelRequest) (string, error) {
	if apiKey == "" {
		return "", errors.New("HYPER_API_KEY not set")
	}
	if req.UserAgent == "" {
		return "", errors.New("hyper /pixel: UserAgent is required")
	}
	if req.HTMLVar == "" {
		return "", errors.New("hyper /pixel: HTMLVar is required (parse bazadebezolkohpepadr from the HTML)")
	}
	if req.ScriptVar == "" {
		return "", errors.New("hyper /pixel: ScriptVar is required (parse the dynamic var from the pixel script)")
	}
	if req.IP == "" {
		return "", errors.New("hyper /pixel: IP is required (our outbound IP; Hyper rejects missing ip)")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, hyperPixelDefaultTimeout)
		defer cancel()
	}

	body, err := json.Marshal(hyperPixelWireRequest{
		UserAgent:      req.UserAgent,
		HTMLVar:        req.HTMLVar,
		ScriptVar:      req.ScriptVar,
		AcceptLanguage: req.AcceptLanguage,
		IP:             req.IP,
	})
	if err != nil {
		return "", fmt.Errorf("hyper /pixel: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, hyperPixelEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("hyper /pixel: build request: %w", err)
	}
	httpReq.Header.Set("x-api-key", apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := hyperPixelHTTPClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("hyper /pixel: http: %w", err)
	}
	defer resp.Body.Close()

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		return "", fmt.Errorf("hyper /pixel: read response (status %d): %w", resp.StatusCode, rerr)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", fmt.Errorf("hyper /pixel: status %d: %s", resp.StatusCode, string(snippet))
	}

	var wire hyperPixelWireResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", fmt.Errorf("hyper /pixel: decode response: %w (body: %s)", err, string(snippet))
	}
	if wire.Error != "" {
		return "", fmt.Errorf("hyper /pixel: api returned with: %s", wire.Error)
	}
	if wire.Payload == "" {
		return "", errors.New("hyper /pixel: empty payload in response (no error, no payload)")
	}
	return wire.Payload, nil
}
