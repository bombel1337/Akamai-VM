package sensor

// hypersbsd.go calls Hyper Solutions' Akamai SBSD API and returns the `payload` (the body we POST as
// {"body":payload} to the target's SBSD script path) plus the `context` to chain the next post. Like
// hypersensor.go / hyperpixel.go this is a WAVE / A/B DEBUG path — a flag-gated arm in `gofast flow`
// (`--sbsd hyper`), NOT a production dependency. serve never reaches this file. A failure is returned as
// an error so the flow driver logs it rather than papering over it.
//
// REAL HTTP CONTRACT (https://docs.hypersolutions.co/api-reference/akamai, operationId
// generateSbsdPayload; challenge flow at .../sbsd-challenge-flow):
//
//   POST https://akm.hypersolutions.co/sbsd
//   Headers:
//     x-api-key: <HYPER_API_KEY>
//     Content-Type: application/json
//
//   Request body (JSON; required: pageUrl, uuid, userAgent, o, ip, acceptLanguage):
//     { "pageUrl":        "<page URL (also the SBSD POST referer)>",
//       "uuid":           "<the challenge v= UUID from the script URL>",
//       "userAgent":      "<Chrome UA for the whole session>",
//       "o":              "<sbsd_o cookie, or bm_so when sbsd_o is absent>",
//       "ip":             "<outbound IP posting to the target>",
//       "acceptLanguage": "en-US,en;q=0.9",
//       "script":         "<SBSD script body as PLAIN text — first post / hard block>",
//       "scriptUrl":      "<absolute src of the SBSD script tag, query included>",
//       "context":        "<previous response's context — subsequent posts, no script>" }
//
//   `script` and `context` are mutually exclusive. A hard block (429) always starts a NEW chain: send the
//   script with an empty context. context is "optional today, mandatory soon".
//
//   Response (JSON):
//     { "payload": "<SBSD body; POST as {\"body\":payload} to <path>?t=<t>>",
//       "context": "<pass as context on the next SBSD generation of this chain>",
//       "headers": { ... client hints ... },   // ignored here (the flow owns its headers)
//       "error":   "<set on failure>" }
//
//   422 {"error":"script_required"} means a scriptHash-only request needs the script — we always send the
//   full script, so we do not hit it; it is surfaced as an error if it ever occurs.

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

// hyperSbsdEndpoint is Hyper's Akamai SBSD endpoint. Package-level and overridable so tests can point it
// at a httptest server without a live key.
var hyperSbsdEndpoint = "https://akm.hypersolutions.co/sbsd"

// hyperSbsdDefaultTimeout bounds a /sbsd call when the caller's context carries no deadline.
const hyperSbsdDefaultTimeout = 15 * time.Second

// HyperSbsdRequest is the input to Hyper's /sbsd endpoint for one post. On the first post of a chain (and
// on a 429 hard block) fill Script and leave Context empty; on later posts fill Context and leave Script
// empty.
type HyperSbsdRequest struct {
	PageUrl        string // the protected page (also the SBSD POST referer)
	UUID           string // the challenge v= UUID parsed from the script URL
	UserAgent      string // the Chrome UA for the whole session
	O              string // the sbsd_o cookie value, or bm_so when sbsd_o is absent
	IP             string // outbound/proxy IP that posts to the target
	AcceptLanguage string // e.g. "en-US,en;q=0.9"
	Script         string // SBSD script body as PLAIN text — first post / hard block (xor Context)
	ScriptUrl      string // absolute src of the SBSD script tag, query included
	Context        string // previous response's context — later posts (xor Script)
}

type hyperSbsdWireRequest struct {
	PageUrl        string `json:"pageUrl"`
	UUID           string `json:"uuid"`
	UserAgent      string `json:"userAgent"`
	O              string `json:"o"`
	IP             string `json:"ip"`
	AcceptLanguage string `json:"acceptLanguage"`
	Script         string `json:"script,omitempty"`
	ScriptUrl      string `json:"scriptUrl,omitempty"`
	Context        string `json:"context,omitempty"`
}

type hyperSbsdWireResponse struct {
	Payload string `json:"payload"`
	Context string `json:"context"`
	Error   string `json:"error"`
}

var hyperSbsdHTTPClient = &http.Client{Timeout: hyperSbsdDefaultTimeout}

// GenerateHyperSbsd calls Hyper Solutions' /sbsd and returns (payload, nextContext). apiKey comes from env
// HYPER_API_KEY (callers resolve). A nil ctx is context.Background(); a ctx without a deadline gets
// hyperSbsdDefaultTimeout. A bad response is an error, never a silent fallback.
func GenerateHyperSbsd(ctx context.Context, apiKey string, req HyperSbsdRequest) (payload, nextContext string, err error) {
	if apiKey == "" {
		return "", "", errors.New("HYPER_API_KEY not set")
	}
	if req.UserAgent == "" {
		return "", "", errors.New("hyper /sbsd: UserAgent is required")
	}
	if req.UUID == "" {
		return "", "", errors.New("hyper /sbsd: UUID is required (the challenge v= param from the script URL)")
	}
	if req.O == "" {
		return "", "", errors.New("hyper /sbsd: O is required (the sbsd_o or bm_so cookie)")
	}
	if req.IP == "" {
		return "", "", errors.New("hyper /sbsd: IP is required (our outbound IP; Hyper rejects missing ip)")
	}
	if req.Script == "" && req.Context == "" {
		return "", "", errors.New("hyper /sbsd: either Script (first post / hard block) or Context (later posts) is required")
	}
	if req.Script != "" && req.Context != "" {
		return "", "", errors.New("hyper /sbsd: Script and Context are mutually exclusive")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, hyperSbsdDefaultTimeout)
		defer cancel()
	}

	body, err := json.Marshal(hyperSbsdWireRequest{
		PageUrl:        req.PageUrl,
		UUID:           req.UUID,
		UserAgent:      req.UserAgent,
		O:              req.O,
		IP:             req.IP,
		AcceptLanguage: req.AcceptLanguage,
		Script:         req.Script,
		ScriptUrl:      req.ScriptUrl,
		Context:        req.Context,
	})
	if err != nil {
		return "", "", fmt.Errorf("hyper /sbsd: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, hyperSbsdEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("hyper /sbsd: build request: %w", err)
	}
	httpReq.Header.Set("x-api-key", apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := hyperSbsdHTTPClient.Do(httpReq)
	if err != nil {
		return "", "", fmt.Errorf("hyper /sbsd: http: %w", err)
	}
	defer resp.Body.Close()

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if rerr != nil {
		return "", "", fmt.Errorf("hyper /sbsd: read response (status %d): %w", resp.StatusCode, rerr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", "", fmt.Errorf("hyper /sbsd: status %d: %s", resp.StatusCode, string(snippet))
	}

	var wire hyperSbsdWireResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		snippet := raw
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return "", "", fmt.Errorf("hyper /sbsd: decode response: %w (body: %s)", err, string(snippet))
	}
	if wire.Error != "" {
		return "", "", fmt.Errorf("hyper /sbsd: api returned error: %s", wire.Error)
	}
	if wire.Payload == "" {
		return "", "", errors.New("hyper /sbsd: empty payload in response (no error, no payload)")
	}
	return wire.Payload, wire.Context, nil
}
