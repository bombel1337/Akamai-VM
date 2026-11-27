package sensor

// hypersensor.go calls Hyper Solutions' Akamai sensor-data API and returns the `payload` (the
// sensor_data string we POST to the target's script URL) plus the `context` to chain the next post.
// Like hyperpixel.go this is a WAVE / A/B DEBUG path — a flag-gated option in `gofast flow`
// (`--sensor hyper`), NOT a production dependency. serve never reaches this file. A failure is returned
// as an error so the flow driver logs it against our own generator rather than papering over it.
//
// REAL HTTP CONTRACT (https://docs.hypersolutions.co/api-reference/akamai, operationId
// generateSensorData):
//
//   POST https://akm.hypersolutions.co/v2/sensor
//   Headers:
//     x-api-key: <HYPER_API_KEY>
//     Content-Type: application/json
//
//   Request body (JSON):
//     { "abck":           "<_abck cookie>",
//       "bmsz":           "<bm_sz cookie>",
//       "pageUrl":        "<page URL (product/login/home)>",
//       "version":        "3",                 // v3 dynamic
//       "userAgent":      "<Chrome UA for the whole session>",
//       "scriptUrl":      "<full sensor script URL (the script tag src)>",
//       "ip":             "<outbound IP posting to the target>",
//       "acceptLanguage": "en-US,en;q=0.9",
//       "script":         "<script contents — FIRST request only>",
//       "context":        "<the previous response's context — subsequent requests only>" }
//
//   `script` and `context` are mutually exclusive: send `script` on post 0 (empty context), then send the
//   returned `context` and no script on every later post.
//
//   Response (JSON):
//     { "payload": "<sensor_data; POST as {\"sensor_data\":payload} to the script URL>",
//       "context": "<pass as context on the next generation>",
//       "headers": { ... client hints ... },   // ignored here; the flow posts both arms with its own
//                                               // headers so only the sensor body differs (fair A/B)
//       "error":   "<set on failure>" }
//
//   422 {"error":"script_required"} means a scriptHash-only request needs the script — we always send the
//   full script on post 0, so we do not hit it; it is surfaced as an error if it ever occurs.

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

// hyperSensorEndpoint is Hyper Solutions' Akamai sensor endpoint. Package-level and overridable so tests
// can point it at a httptest server without a live key.
var hyperSensorEndpoint = "https://akm.hypersolutions.co/v2/sensor"

// hyperSensorDefaultTimeout bounds a /v2/sensor call when the caller's context carries no deadline.
const hyperSensorDefaultTimeout = 15 * time.Second

// HyperSensorRequest is the input to Hyper's /v2/sensor endpoint for one post. On the FIRST post of a
// session fill Script and leave Context empty; on every later post fill Context (the previous response's)
// and leave Script empty.
type HyperSensorRequest struct {
	Abck           string // the _abck cookie from the jar (post 0: from the script GET)
	Bmsz           string // the bm_sz cookie value
	PageUrl        string // the page being protected (product/login/home)
	Version        string // "3" for v3 dynamic; empty defaults to "3"
	UserAgent      string // the Chrome UA for the whole session
	ScriptUrl      string // full sensor-script URL (the script tag src)
	IP             string // outbound/proxy IP that posts to the target
	AcceptLanguage string // e.g. "en-US,en;q=0.9"
	Script         string // script contents — FIRST post only (mutually exclusive with Context)
	Context        string // previous response's context — later posts only (mutually exclusive with Script)
}

// hyperSensorWireRequest is the JSON actually posted. Field names are the documented wire names.
type hyperSensorWireRequest struct {
	Abck           string `json:"abck"`
	Bmsz           string `json:"bmsz"`
	PageUrl        string `json:"pageUrl"`
	Version        string `json:"version"`
	UserAgent      string `json:"userAgent"`
	ScriptUrl      string `json:"scriptUrl"`
	IP             string `json:"ip"`
	AcceptLanguage string `json:"acceptLanguage"`
	Script         string `json:"script,omitempty"`
	Context        string `json:"context,omitempty"`
}

// hyperSensorWireResponse is the JSON returned. We read payload+context+error; headers are for the POST
// to the target and the flow driver already owns its client-hint configuration.
type hyperSensorWireResponse struct {
	Payload string `json:"payload"`
	Context string `json:"context"`
	Error   string `json:"error"`
}

// hyperSensorHTTPClient is the stdlib client for the Hyper API (not the target), so no Chrome TLS
// fingerprint is needed.
var hyperSensorHTTPClient = &http.Client{Timeout: hyperSensorDefaultTimeout}

// GenerateHyperSensor calls Hyper Solutions' /v2/sensor and returns (payload, nextContext). apiKey comes
// from env HYPER_API_KEY (callers resolve). A nil ctx is treated as context.Background(); a ctx without a
// deadline gets hyperSensorDefaultTimeout. A bad response is an error, never a silent fallback.
func GenerateHyperSensor(ctx context.Context, apiKey string, req HyperSensorRequest) (payload, nextContext string, err error) {
	if apiKey == "" {
		return "", "", errors.New("HYPER_API_KEY not set")
	}
	if req.UserAgent == "" {
		return "", "", errors.New("hyper /v2/sensor: UserAgent is required")
	}
	if req.ScriptUrl == "" {
		return "", "", errors.New("hyper /v2/sensor: ScriptUrl is required")
	}
	if req.IP == "" {
		return "", "", errors.New("hyper /v2/sensor: IP is required (our outbound IP; Hyper rejects missing ip)")
	}
	if req.Script == "" && req.Context == "" {
		return "", "", errors.New("hyper /v2/sensor: either Script (first post) or Context (later posts) is required")
	}
	if req.Script != "" && req.Context != "" {
		return "", "", errors.New("hyper /v2/sensor: Script and Context are mutually exclusive (script on post 0, context after)")
	}
	version := req.Version
	if version == "" {
		version = "3"
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, hyperSensorDefaultTimeout)
		defer cancel()
	}

	body, err := json.Marshal(hyperSensorWireRequest{
		Abck:           req.Abck,
		Bmsz:           req.Bmsz,
		PageUrl:        req.PageUrl,
		Version:        version,
		UserAgent:      req.UserAgent,
		ScriptUrl:      req.ScriptUrl,
		IP:             req.IP,
		AcceptLanguage: req.AcceptLanguage,
		Script:         req.Script,
		Context:        req.Context,
	})
	if err != nil {
		return "", "", fmt.Errorf("hyper /v2/sensor: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, hyperSensorEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("hyper /v2/sensor: build request: %w", err)
	}
	httpReq.Header.Set("x-api-key", apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := hyperSensorHTTPClient.Do(httpReq)
	if err != nil {
		return "", "", fmt.Errorf("hyper /v2/sensor: http: %w", err)
	}
	defer resp.Body.Close()

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		return "", "", fmt.Errorf("hyper /v2/sensor: read response (status %d): %w", resp.StatusCode, rerr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", "", fmt.Errorf("hyper /v2/sensor: status %d: %s", resp.StatusCode, string(snippet))
	}

	var wire hyperSensorWireResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", "", fmt.Errorf("hyper /v2/sensor: decode response: %w (body: %s)", err, string(snippet))
	}
	if wire.Error != "" {
		return "", "", fmt.Errorf("hyper /v2/sensor: api returned error: %s", wire.Error)
	}
	if wire.Payload == "" {
		return "", "", errors.New("hyper /v2/sensor: empty payload in response (no error, no payload)")
	}
	return wire.Payload, wire.Context, nil
}
