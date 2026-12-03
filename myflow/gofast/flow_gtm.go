package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gofast/akamai/config"
	"net/url"
	"regexp"
	"strings"

	http "github.com/bogdanfinn/fhttp"
)

// flow_gtm.go — the SECOND Akamai sensor (the 2026-11-16 finding).
//
// Under an Akamai "wave" EVERY headless path (gofast AND the paid bypass) 403s the protected username-lookup with
// `_abck` cleared, while real Chrome passes 20/20. TLS/H2/headers are byte-identical to real Chrome, and the sensor
// body is not it (bypass's body fails too). The one thing real Chrome does that no headless client does: it runs a
// SECOND Akamai Bot Manager sensor inside Google's GTM first-party service-worker iframe
// (`/api/t/gtm/_/service_worker/<id>/sw_iframe.html`). That second sensor is the same Akamai script at a second
// edge-assigned scope, and it is reproducible with plain HTTP (confirmed live via ghostwire): GET the fixed-path
// sw_iframe.html, read the second scope's literal path from it, then generate and POST that scope's sensor exactly
// like the main one. feedGtmSensor does that. Opt-in via `--gtm-sensor` while we measure whether it flips the wave.

// flowGtmSwId is the GTM service-worker container id Zalando serves sw_iframe.html under. Identical on www.zalando.pl
// AND accounts.zalando.com across every captured session (GTM container GTM-T3W9FX). It is a value in the GTM
// container config ("11":"<id>"); when Zalando rotates its GTM container this changes.
//   2026-11-16: "6al0". 2026-12-03: rotated to "6c10" (actualrun.har: /api/t/gtm/_/service_worker/6c10/sw.js and
//   every GTM 2nd-sensor POST's referer is .../service_worker/6c10/sw_iframe.html). A stale id fetches the wrong
//   sw_iframe → "no second Akamai scope" → the GTM sensor is never fed, which is exactly the gap on protected actions.
// $GOFAST_GTM_SW_ID overrides it, so the next rotation is a config change on the server, not a rebuild.
var flowGtmSwId = func() string {
	if v := config.Get("GOFAST_GTM_SW_ID"); v != "" {
		return v
	}
	return "6c10"
}()

// flowGtmScopeRe matches a quoted Akamai sensor scope path (a multi-segment random path) as it appears literally in
// sw_iframe.html, e.g. "/74yP/9Elh/BL/K7Z_/Ck3g/t9r5z2cS7rhGVtr9/EmQxAg/WwRNKX5/rcHQ".
var flowGtmScopeRe = regexp.MustCompile(`["'](/[A-Za-z0-9_-]{2,}(?:/[A-Za-z0-9_-]{2,}){3,})["']`)

// feedGtmSensor runs the GTM-iframe second Akamai sensor for one host (www or accounts). Non-fatal: on any miss it
// logs and returns, so the flow continues exactly as before. Cookies for the POSTs are handled by the client's jar
// per-URL, so this must be called after the host's main session exists (its _abck has been seen).
func (r *flowRun) feedGtmSensor(origin string) {
	iframeURL := origin + "/api/t/gtm/_/service_worker/" + flowGtmSwId + "/sw_iframe.html?origin=" + url.QueryEscape(origin) + "&1p=1"
	body, err := r.gtmGet(iframeURL, origin+"/", "iframe")
	if err != nil {
		r.logf("gtm-sensor[%s]: sw_iframe: %v", gtmHost(origin), err)
		return
	}
	// The second Akamai scope is a literal path in the iframe html. Several candidate paths can match the regex;
	// keep the one whose GET actually serves the Akamai sensor script.
	var scopeURL, script string
	seen := map[string]bool{}
	for _, m := range flowGtmScopeRe.FindAllStringSubmatch(body, -1) {
		cand := m[1]
		if seen[cand] {
			continue
		}
		seen[cand] = true
		s, e := r.gtmGet(origin+cand, iframeURL, "script")
		if e == nil && len(s) > 100000 && strings.Contains(s, "Array.prototype.entries") {
			scopeURL, script = origin+cand, s
			break
		}
	}
	if scopeURL == "" {
		r.logf("gtm-sensor[%s]: no second Akamai scope in sw_iframe (%d bytes)", gtmHost(origin), len(body))
		return
	}

	abck := r.cookieOr(origin, "_abck")
	bmsz := r.cookieOr(origin, "bm_sz")
	if bmsz == "" {
		r.logf("gtm-sensor[%s]: no bm_sz for the second scope", gtmHost(origin))
		return
	}
	ctx, posted, lastStatus := "", 0, 0
	for i := 0; i < 3; i++ {
		sd, nctx, e := r.gtmSensorData(iframeURL, scopeURL, script, abck, bmsz, ctx)
		if e != nil {
			r.logf("gtm-sensor[%s]: generate: %v", gtmHost(origin), e)
			break
		}
		ctx = nctx
		b, _ := json.Marshal(map[string]string{"sensor_data": sd})
		req, _ := http.NewRequest(http.MethodPost, scopeURL, bytes.NewReader(b))
		req.Header = r.gtmPostHeaders(origin, iframeURL)
		resp, _, e := r.do(req)
		if e != nil {
			r.logf("gtm-sensor[%s]: post: %v", gtmHost(origin), e)
			break
		}
		posted++
		lastStatus = resp.StatusCode
		abck = r.cookieOr(origin, "_abck")
	}
	r.logf("gtm-sensor[%s]: fed %d second-scope sensors to %s  (last HTTP %d, _abck ~%s~)", gtmHost(origin), posted, flowShortURL(scopeURL), lastStatus, flowAbckState(abck))
}

// gtmGet fetches a GTM-iframe resource with the referer/sec-fetch-dest a real browser sends for it.
func (r *flowRun) gtmGet(u, referer, dest string) (string, error) {
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header = flowHeaders(
		"sec-ch-ua-platform", `"Windows"`, "user-agent", flowUA, "sec-ch-ua", flowSecChUa, "sec-ch-ua-mobile", "?0",
		"accept", "*/*", "sec-fetch-site", "same-origin", "sec-fetch-mode", "no-cors", "sec-fetch-dest", dest,
		"referer", referer, "accept-encoding", "gzip, deflate, br, zstd", "accept-language", flowAcceptLanguage,
		"cookie", "", "priority", "u=2")
	resp, body, err := r.do(req)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GET %s: HTTP %d", flowShortURL(u), resp.StatusCode)
	}
	return string(body), nil
}

// gtmSensorData generates one second-scope sensor via gofast's /sensor (the second sensor is the same Akamai
// bytecode gofast already handles). Its own independent session/context, separate from the main scope's.
func (r *flowRun) gtmSensorData(pageURL, scriptURL, script, abck, bmsz, ctx string) (string, string, error) {
	in := map[string]any{
		"abck": abck, "bmsz": bmsz, "version": "3", "pageUrl": pageURL, "userAgent": flowUA,
		"scriptUrl": scriptURL, "acceptLanguage": flowAcceptLanguage, "ip": r.ip,
	}
	if ctx != "" {
		in["context"] = ctx
	} else {
		in["script"] = script
	}
	raw, err := r.solver(r.cfg.gofastURL+"/sensor", in)
	if err != nil {
		return "", "", err
	}
	var out struct {
		SensorData string `json:"sensorData"`
		Context    string `json:"context"`
	}
	json.Unmarshal(raw, &out)
	if out.SensorData == "" {
		return "", "", fmt.Errorf("empty sensorData: %.120s", raw)
	}
	return out.SensorData, out.Context, nil
}

// gtmPostHeaders are the headers for a second-scope sensor POST: same as a normal Akamai sensor POST but with the
// origin/referer of the GTM iframe.
func (r *flowRun) gtmPostHeaders(origin, referer string) http.Header {
	return flowHeaders(
		"content-length", "", "sec-ch-ua-platform", `"Windows"`, "dpr", "1", "viewport-width", flowViewport,
		"user-agent", flowUA, "sec-ch-ua", flowSecChUa, "content-type", "text/plain;charset=UTF-8", "sec-ch-ua-mobile", "?0",
		"accept", "*/*", "origin", origin, "sec-fetch-site", "same-origin", "sec-fetch-mode", "cors",
		"sec-fetch-dest", "empty", "referer", referer, "accept-encoding", "gzip, deflate, br, zstd",
		"accept-language", flowAcceptLanguage, "cookie", "", "priority", "u=1, i")
}

func gtmHost(origin string) string {
	if i := strings.Index(origin, "://"); i >= 0 {
		origin = origin[i+3:]
	}
	if strings.HasPrefix(origin, "accounts.") {
		return "accounts"
	}
	return "www"
}
