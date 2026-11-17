package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	http "github.com/bogdanfinn/fhttp"
	"github.com/bogdanfinn/fhttp/cookiejar"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"gofast/sensor"
)

// runTLSFP prints the raw TLS/H2 fingerprint the flow's HTTP client presents, to diff against real Chrome 157.
//
// 2026-11-15: the username-lookup 403 was proven to be the TLS/H2 fingerprint — real Chrome 157 logs in 20/20
// while gofast's fork Chrome_157 handshake 403s (both flow arms share this client; only the sensor body differs
// and both bodies clear _abck). This builds the SAME client flow uses (profiles.Chrome_157 fork + random
// extension order) and GETs a fingerprint echo, printing ja3 / ja4 / akamai-h2 / peetprint.
//
//	gofast tlsfp [--url <echo>] [--proxy <url>] [--profile Chrome_157|Chrome_133|…]
//
// Then open the SAME --url in real Chrome 157 and compare: where ja3/ja4/akamai differ is where the fork deviates
// from real Chrome. Try --profile <other> to see whether another stock profile matches real Chrome 157's ja4.
func runTLSFP(args []string) error {
	url := "https://tls.peet.ws/api/all"
	proxy := ""
	profName := "" // default: the exact profile flow uses (profiles.Chrome_157)
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--url":
			i++
			if i < len(args) {
				url = args[i]
			}
		case "--proxy":
			i++
			if i < len(args) {
				proxy = args[i]
			}
		case "--profile":
			i++
			if i < len(args) {
				profName = args[i]
			}
		default:
			return fmt.Errorf("unknown flag %q (--url, --proxy, --profile)", args[i])
		}
	}

	prof := profiles.Chrome_157 // exactly what flow.go uses
	label := "chrome_157 (flow's)"
	if profName != "" {
		p, ok := profiles.MappedTLSClients[profName]
		if !ok {
			return fmt.Errorf("unknown profile %q (e.g. chrome_157, chrome_157_PSK, chrome_152)", profName)
		}
		prof, label = p, profName
	}
	jar, _ := cookiejar.New(nil)
	opts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(30),
		tls_client.WithClientProfile(prof),
		tls_client.WithCookieJar(jar),
		tls_client.WithRandomTLSExtensionOrder(), // as flow.go does
	}
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy), tls_client.WithInsecureSkipVerify())
	}
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	if err != nil {
		return fmt.Errorf("tls client: %w", err)
	}

	req, _ := http.NewRequest(http.MethodGet, url, nil)
	ua := sensor.ChromeUA("")
	secch, _ := sensor.SecChUaFor(ua)
	// Chrome-157-ish request headers; accept-encoding is kept to gzip so the echo's JSON is readable (the
	// ja3/ja4/akamai fingerprints do not depend on it).
	req.Header = http.Header{
		"sec-ch-ua":          {secch},
		"sec-ch-ua-mobile":   {"?0"},
		"sec-ch-ua-platform": {`"Windows"`},
		"user-agent":         {ua},
		"accept":             {"*/*"},
		"accept-encoding":    {"gzip, deflate"},
		"accept-language":    {"pl-PL,pl;q=0.9,en-US;q=0.8,en;q=0.7"},
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	fmt.Printf("profile=%s  ua=%s  url=%s  status=%d\n\n", label, ua, url, resp.StatusCode)
	// Pull the headline fingerprints out of tls.peet.ws's shape if it parses, then print the whole body.
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) == nil {
		get := func(path ...string) string {
			var cur any = parsed
			for _, k := range path {
				m, ok := cur.(map[string]any)
				if !ok {
					return ""
				}
				cur = m[k]
			}
			return fmt.Sprintf("%v", cur)
		}
		for _, line := range []struct{ label, val string }{
			{"ja3", get("tls", "ja3")},
			{"ja3_hash", get("tls", "ja3_hash")},
			{"ja4", get("tls", "ja4")},
			{"peetprint_hash", get("tls", "peetprint_hash")},
			{"akamai_fingerprint", get("http2", "akamai_fingerprint")},
			{"akamai_hash", get("http2", "akamai_fingerprint_hash")},
		} {
			if strings.TrimSpace(line.val) != "" && line.val != "<nil>" {
				fmt.Printf("  %-20s %s\n", line.label+":", line.val)
			}
		}
		fmt.Println()
	}
	fmt.Println(string(body))
	return nil
}
