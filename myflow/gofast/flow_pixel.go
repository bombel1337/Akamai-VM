package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	http "github.com/bogdanfinn/fhttp"

	"gofast/akamai/config"
	"gofast/sensor"
)

// flow_pixel.go — the /akam/13/pixel_<id> POST real Chrome fires between the first sensor and the first
// SBSD (2026-11-18 live Chrome capture, browser12listopadflow.har). gofast has no offline pixel generator,
// so the body comes from Hyper Solutions (sensor/hyperpixel.go). The POST itself is sent through the
// flow's own tls-client, with Chrome header order, same as our other Akamai POSTs.
//
// This is an A/B DEBUG path — flag-gated behind --pixel-provider hyper (default off). Hyper's own docs:
// "Not required by most sites — the presence of the pixel script does not mean pixel is enforced." So on
// ANY error (parse miss, Hyper refused, POST failed) we log and continue — the flow stays on its feet.
//
// Mirrors the pattern in flow_gtm.go: one method on *flowRun, short header helpers, non-fatal.

// flowPixelScriptVarExpr pulls the dynamic script var Hyper's /pixel takes as scriptVar. Pixel scripts
// alias their obfuscated string table into `_`, then bind a dozen locals from it; the ONE named `g`
// always points at the dynamic index, e.g. `g=_[134]` (www) / `g=_[196]` (accounts) in the 2026-11-18
// capture. Hyper's helper (hyper-sdk-go `ParsePixelScriptVar`) reads the same spot and returns the
// index as a decimal string; we match that so sensor.GenerateHyperPixel's request body is identical.
var flowPixelScriptVarExpr = regexp.MustCompile(`\bg\s*=\s*_\[(\d+)\]`)

// flowParsePixelScriptVar returns the dynamic script-var value hyper's /pixel takes, or "" when the
// pattern is not found (Hyper's docs call parse misses out as a real possibility — "the presence of
// the pixel script does not mean pixel is enforced"). The script bytes are the raw JS as served.
func flowParsePixelScriptVar(script string) string {
	m := flowPixelScriptVarExpr.FindStringSubmatch(script)
	if m == nil {
		return ""
	}
	return m[1]
}

// flowPixelPostURL rewrites the pixel script URL into its POST URL: Akamai prefixes the last path
// segment with `pixel_` (e.g. `/akam/13/173e97df` → `/akam/13/pixel_173e97df`), per Hyper's docs.
// Returns "" when scriptURL is empty or its path has no segments.
func flowPixelPostURL(scriptURL string) string {
	if scriptURL == "" {
		return ""
	}
	u, err := url.Parse(scriptURL)
	if err != nil || u.Path == "" {
		return ""
	}
	i := strings.LastIndex(u.Path, "/")
	if i < 0 || i == len(u.Path)-1 {
		return ""
	}
	u.Path = u.Path[:i+1] + "pixel_" + u.Path[i+1:]
	return u.String()
}

// postPixel calls Hyper Solutions' /pixel endpoint for one body and POSTs it to the target's
// /akam/13/pixel_<id>. Non-fatal on every miss (see the file header). Needs the pixel script URL
// (r.pixelURL), the cached pixel script body (r.pixelScript), and the HTML var the page wrote next to
// the script tag (r.pixelHTMLVar) — all resolved by visitShopPage / followToAuthenticate +
// loadPageScripts. origin is the host scheme+authority the POST's Origin header carries; the referer
// is whichever page loaded the pixel (r.pageURL).
func (r *flowRun) postPixel(origin string) error {
	if r.pixelURL == "" {
		return fmt.Errorf("pixel: no script url on this page")
	}
	if r.pixelScript == "" {
		return fmt.Errorf("pixel: script body not cached (loadPageScripts was not called with pixel=true)")
	}
	if r.pixelHTMLVar == "" {
		return fmt.Errorf("pixel: html var (bazadebezolkohpepadr) not found on the page")
	}
	scriptVar := flowParsePixelScriptVar(r.pixelScript)
	if scriptVar == "" {
		return fmt.Errorf("pixel: script var (g=_[<n>]) not found in the pixel script")
	}
	postURL := flowPixelPostURL(r.pixelURL)
	if postURL == "" {
		return fmt.Errorf("pixel: cannot derive POST url from %s", r.pixelURL)
	}
	apiKey := config.Get("HYPER_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("pixel: HYPER_API_KEY not set")
	}

	// Hyper's own HTTP call gets 10 s; the end-to-end budget (api call + target POST) is a bit more.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	t0 := time.Now()
	body, err := sensor.GenerateHyperPixel(ctx, apiKey, sensor.HyperPixelRequest{
		UserAgent:      flowUA,
		HTMLVar:        r.pixelHTMLVar,
		ScriptVar:      scriptVar,
		AcceptLanguage: flowAcceptLanguage,
		IP:             r.ip,
	})
	if err != nil {
		return fmt.Errorf("pixel: hyper: %w", err)
	}

	req, _ := http.NewRequest(http.MethodPost, postURL, bytes.NewReader([]byte(body)))
	req.Header = r.pixelPostHeaders(origin)
	resp, respBody, err := r.do(req)
	if err != nil {
		return fmt.Errorf("pixel: POST %s: %w", flowShortURL(postURL), err)
	}
	r.fedPixel = true
	if r.pixelPostedHost != nil {
		r.pixelPostedHost[r.domain] = true
	}
	r.logf("pixel: POST %s %d  body=%d bytes  (hyper %dms)",
		flowShortURL(postURL), resp.StatusCode, len(respBody), time.Since(t0).Milliseconds())
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("pixel: POST %s HTTP %d", flowShortURL(postURL), resp.StatusCode)
	}
	return nil
}

// pixelPostHeaders are the headers Chrome sends on the /akam/13/pixel_<id> POST (2026-11-18 capture,
// browser12listopadflow.har): a short form-encoded CORS request, same-origin, Chrome's canonical set.
// Matches flow.go/akamaiPostHeaders (same order and fields), with the content-type adjusted.
func (r *flowRun) pixelPostHeaders(origin string) http.Header {
	return flowHeaders(
		"content-length", "", "sec-ch-ua-platform", `"Windows"`, "dpr", "1", "viewport-width", flowViewport,
		"user-agent", flowUA, "sec-ch-ua", flowSecChUa, "content-type", "application/x-www-form-urlencoded",
		"sec-ch-ua-mobile", "?0", "accept", "*/*", "origin", origin, "sec-fetch-site", "same-origin",
		"sec-fetch-mode", "cors", "sec-fetch-dest", "empty", "referer", r.pageURL,
		"accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage,
		"cookie", "", "priority", "u=1, i")
}
