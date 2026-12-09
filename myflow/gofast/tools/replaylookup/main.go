// replaylookup fires a harvested username-lookup through the SAME Chrome_157 tls-client the flow uses, with the
// real Chrome wire header order (not DevTools' alphabetical "Copy as fetch" order), to test whether a session
// harvested from a real browser can clear the lookup over plain HTTP.
//
//	1. In the PASSING real Chrome: DevTools > Network > do one lookup > right-click username-lookup >
//	   Copy > Copy as fetch.  Paste into a file, e.g. replay_fetch.txt (do it FRESH right before running:
//	   _abck / bm_sz expire in minutes).
//	2. From myflow/gofast:  go run ./tools/replaylookup replay_fetch.txt
//	   It prints the HTTP status + body. 200 {"next":...} => a harvested session replays over HTTP.
//
// It reads the cookie string, x-csrf-token, x-flow-id, ot-tracer-*, viewport-width, referer and body verbatim from
// the fetch, and supplies the browser-omitted headers (UA, sec-ch-ua*, origin, sec-fetch-*, accept-encoding) itself.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
)

type fetchOpts struct {
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Method  string            `json:"method"`
}

var urlRe = regexp.MustCompile(`fetch\(\s*"([^"]+)"`)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: go run ./tools/replaylookup <fetch-file>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	text := string(raw)

	m := urlRe.FindStringSubmatch(text)
	if m == nil {
		fmt.Println("could not find fetch(\"url\"...) in the file")
		os.Exit(1)
	}
	target := m[1]

	// the options object is the JSON from the first { to the last }
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		fmt.Println("could not find the options object")
		os.Exit(1)
	}
	var opt fetchOpts
	if err := json.Unmarshal([]byte(text[i:j+1]), &opt); err != nil {
		fmt.Println("parse options json:", err)
		os.Exit(1)
	}
	h := func(name string) string { // case-insensitive header lookup
		for k, v := range opt.Headers {
			if strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}

	cookie := h("cookie")
	fmt.Printf("cookies present: ")
	for _, c := range strings.Split(cookie, ";") {
		if n := strings.TrimSpace(strings.SplitN(c, "=", 2)[0]); n != "" {
			fmt.Printf("%s ", n)
		}
	}
	fmt.Printf("\nemail/body: %s\n\n", opt.Body)

	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(),
		tls_client.WithTimeoutSeconds(30),
		tls_client.WithClientProfile(profiles.Chrome_157),
		tls_client.WithRandomTLSExtensionOrder(),
		tls_client.WithNotFollowRedirects(),
	)
	if err != nil {
		fmt.Println("client:", err)
		os.Exit(1)
	}

	fireBody := func(label, cookieStr, body string) {
		req, _ := http.NewRequest(http.MethodPost, target, strings.NewReader(body))
		// real Chrome's wire order for this call (sensor/flow.go usernameLookup), NOT the fetch's alphabetical order.
		set := func(k, v string) { req.Header.Set(k, v) }
		set("ot-tracer-spanid", h("ot-tracer-spanid"))
		set("sec-ch-ua-platform", `"Windows"`)
		set("x-csrf-token", h("x-csrf-token"))
		set("x-flow-id", h("x-flow-id"))
		set("x-xsrf-token", "")
		set("sec-ch-ua", `"Chromium";v="158", "Not.A/Brand";v="24", "Google Chrome";v="158"`)
		set("sec-ch-ua-mobile", "?0")
		set("ot-tracer-sampled", "true")
		set("ot-tracer-traceid", h("ot-tracer-traceid"))
		set("viewport-width", or(h("viewport-width"), "1280"))
		set("dpr", "1")
		set("user-agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36")
		set("content-type", "application/json")
		set("accept", "*/*")
		set("origin", "https://accounts.zalando.com")
		set("sec-fetch-site", "same-origin")
		set("sec-fetch-mode", "cors")
		set("sec-fetch-dest", "empty")
		set("referer", h("referer"))
		set("accept-encoding", "gzip, deflate, br, zstd")
		set("accept-language", or(h("accept-language"), "en-US,en;q=0.9,pl;q=0.8"))
		set("cookie", cookieStr)
		set("priority", "u=1, i")
		req.Header[http.HeaderOrderKey] = []string{
			"content-length", "ot-tracer-spanid", "sec-ch-ua-platform", "x-csrf-token", "x-flow-id", "x-xsrf-token",
			"sec-ch-ua", "sec-ch-ua-mobile", "ot-tracer-sampled", "ot-tracer-traceid", "viewport-width", "dpr",
			"user-agent", "content-type", "accept", "origin", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest",
			"referer", "accept-encoding", "accept-language", "cookie", "priority",
		}
		req.Header[http.PHeaderOrderKey] = []string{":method", ":authority", ":scheme", ":path"}
		resp, err := c.Do(req)
		if err != nil {
			fmt.Printf("%-26s ERROR %v\n", label, err)
			return
		}
		defer resp.Body.Close()
		rb, _ := io.ReadAll(resp.Body)
		fmt.Printf("%-26s HTTP %d  %s\n", label, resp.StatusCode, truncate(strings.TrimSpace(string(rb)), 90))
	}
	// fire replays with the harvested body verbatim.
	fire := func(label, cookieStr string) { fireBody(label, cookieStr, opt.Body) }

	// drop(names...) returns the cookie string with those cookie names removed.
	drop := func(names ...string) string {
		var keep []string
		for _, c := range strings.Split(cookie, ";") {
			n := strings.TrimSpace(strings.SplitN(c, "=", 2)[0])
			skip := false
			for _, d := range names {
				if strings.EqualFold(n, d) {
					skip = true
					break
				}
			}
			if !skip && strings.TrimSpace(c) != "" {
				keep = append(keep, strings.TrimSpace(c))
			}
		}
		return strings.Join(keep, "; ")
	}
	// keepOnly(names...) returns the cookie string with ONLY those cookie names.
	keepOnly := func(names ...string) string {
		var keep []string
		for _, c := range strings.Split(cookie, ";") {
			n := strings.TrimSpace(strings.SplitN(c, "=", 2)[0])
			for _, d := range names {
				if strings.EqualFold(n, d) {
					keep = append(keep, strings.TrimSpace(c))
					break
				}
			}
		}
		return strings.Join(keep, "; ")
	}

	fmt.Println("label                      status  body (200 {\"next\":...} = passed)")
	fire("baseline (full jar)", cookie)
	fire("drop _abck", drop("_abck"))
	fire("drop bm_sz", drop("bm_sz"))
	fire("drop bm_sv", drop("bm_sv"))
	fire("drop zsso", drop("zsso"))
	fire("drop ak_bmsc", drop("ak_bmsc"))
	fire("drop bm_s/so/lso/mi", drop("bm_s", "bm_so", "bm_lso", "bm_mi"))
	fire("drop all analytics", drop("_ga", "_ga_8XX5HBC4Q8", "FPID", "FPLC", "g_state", "X-Zalando-Client-Id"))
	fire("only _abck", keepOnly("_abck"))
	fire("only akamai set", keepOnly("_abck", "bm_sz", "bm_sv", "bm_s", "bm_so", "bm_lso", "bm_mi", "ak_bmsc", "csrf-token"))
	fire("only zsso+csrf", keepOnly("zsso", "csrf-token"))

	// 2026-11-23: the "drop all analytics" 403 localised the gate to the first-party/GA cookie set. Narrow it:
	// drop each one alone to find the single gating cookie, and prove the analytics set ALONE (no akamai, no zsso) passes.
	fmt.Println("\n--- narrow the analytics gate (drop one at a time) ---")
	fire("drop _ga", drop("_ga"))
	fire("drop _ga_<id>", drop("_ga_8XX5HBC4Q8"))
	fire("drop FPID", drop("FPID"))
	fire("drop FPLC", drop("FPLC"))
	fire("drop g_state", drop("g_state"))
	fire("drop X-Zalando-Client-Id", drop("X-Zalando-Client-Id"))
	fire("drop _ga + _ga_<id>", drop("_ga", "_ga_8XX5HBC4Q8"))
	fire("keep ONLY analytics+csrf", keepOnly("_ga", "_ga_8XX5HBC4Q8", "FPID", "FPLC", "g_state", "X-Zalando-Client-Id", "csrf-token"))
	fire("keep ONLY FPID+FPLC+csrf", keepOnly("FPID", "FPLC", "csrf-token"))
	fire("keep ONLY _ga set+csrf", keepOnly("_ga", "_ga_8XX5HBC4Q8", "csrf-token"))
	fire("keep ONLY X-Zalando-Client-Id+csrf", keepOnly("X-Zalando-Client-Id", "csrf-token"))

	// 2026-11-24: single-shot readings are confounded by wave drift (the same jar passed then 403'd 6 min later).
	// REPLAY_PAIRS=N fires a within-seconds CONTROL PAIR (full jar vs analytics-stripped) N times with a short gap,
	// so each pair is decided at one wave intensity. Analytics cookies are a real lever only if `full` beats
	// `no-analytics` consistently ACROSS pairs. If `full` itself is mostly 403, the wave is hard and no HTTP jar passes.
	if n := os.Getenv("REPLAY_PAIRS"); n != "" {
		pairs := 0
		fmt.Sscanf(n, "%d", &pairs)
		noAnalytics := drop("_ga", "_ga_8XX5HBC4Q8", "FPID", "FPLC", "g_state", "X-Zalando-Client-Id")
		fmt.Printf("\n--- interleaved control pairs x%d (full vs no-analytics, ~4s apart) ---\n", pairs)
		for i := 1; i <= pairs; i++ {
			fire(fmt.Sprintf("#%02d full jar", i), cookie)
			fire(fmt.Sprintf("#%02d no-analytics", i), noAnalytics)
			time.Sleep(4 * time.Second)
		}
	}

	// DECISIVE zsso-binding test (doc test-plan #1): reuse the WHOLE passing jar (incl. the real zsso) but
	// swap ONLY the lookup-body email to a different, cold account. Removes every gofast-orchestration and
	// _abck-staleness variable that contaminated the earlier gofast-zsso diff-email run.
	//   200 => zsso is SESSION-level  => harvest-once-replay-many is a real HTTP fix for cold lookups in a wave.
	//   403 => zsso is ACCOUNT-bound  => the gate truly needs one real login per looked-up account.
	// Usage: go run ./tools/replaylookup <fetch-file> <different-email>
	if len(os.Args) >= 3 {
		altEmail := os.Args[2]
		swapped := emailRe.ReplaceAllString(opt.Body, altEmail)
		if swapped == opt.Body {
			fmt.Printf("\nswap-email: no email found in body to replace; body=%q\n", opt.Body)
		} else {
			fmt.Printf("\n=== zsso-binding: same full jar, body email -> %s ===\n", altEmail)
			fmt.Printf("swapped body: %s\n", swapped)
			fireBody("swap email (full jar)", cookie, swapped)
		}
	}
}

var emailRe = regexp.MustCompile(`[\w.+-]+@[\w.-]+\.[A-Za-z]{2,}`)

func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
