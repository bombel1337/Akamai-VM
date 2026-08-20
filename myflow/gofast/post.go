package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gofast/sensor"
)

// runPost is the end-to-end ~0~ probe: read script/input.json, generate a sensor for POST #0,
// POST it to the Akamai endpoint (= the script URL) with the session's bm_sz/_abck cookies, and
// report the _abck status that comes back in Set-Cookie.
//
// HONEST CAVEAT: a real verdict needs FRESH cookies (a GET issued seconds ago) + a CURRENT
// section0 (the template's rotates per script version) + ideally a Chrome TLS fingerprint. With
// stale input.json cookies this exercises the plumbing and shows the rejection mode, not validity.
func runPost(args []string) error {
	raw, err := os.ReadFile(inputJSON)
	if err != nil {
		return fmt.Errorf("read %s: %w", inputJSON, err)
	}
	var in sensor.SensorInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return fmt.Errorf("parse %s: %w", inputJSON, err)
	}
	if in.Bmsz == "" || in.ScriptUrl == "" {
		return fmt.Errorf("%s: need Bmsz and ScriptUrl", inputJSON)
	}

	// anchor = now (session-start). With stale cookies this is inconsistent with the cookie age,
	// which is itself a rejection cause — flagged in the caveat above.
	in.AnchorMs = time.Now().UnixMilli()
	sd, _, err := sensor.GenerateSession(in, "")
	if err != nil {
		return fmt.Errorf("generate: %w", err)
	}
	dec := sensor.DecodeV3(sd)
	fmt.Fprintf(os.Stderr, "post: generated sensor (len=%d, seed=%d, section0=%s)\n", len(sd), dec.Seed, dec.Section0)

	cookie := "bm_sz=" + in.Bmsz + "; _abck=" + in.Abck
	body := `{"sensor_data":"` + sd + `"}`

	req, err := http.NewRequest(http.MethodPost, in.ScriptUrl, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "text/plain;charset=UTF-8")
	req.Header.Set("user-agent", in.UserAgent)
	req.Header.Set("accept", "*/*")
	req.Header.Set("accept-language", firstNonEmpty(in.AcceptLanguage, "en-US,en;q=0.9"))
	req.Header.Set("cookie", cookie)
	if in.PageUrl != "" {
		req.Header.Set("referer", in.PageUrl)
		if u, e := url.Parse(in.PageUrl); e == nil {
			req.Header.Set("origin", u.Scheme+"://"+u.Host)
		}
	}

	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	fmt.Fprintf(os.Stderr, "post: POST %s\n", in.ScriptUrl)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("POST: %w", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))

	fmt.Fprintf(os.Stderr, "post: HTTP %s  (resp body %d bytes)\n", resp.Status, len(rb))

	newAbck := ""
	for _, c := range resp.Header["Set-Cookie"] {
		if strings.HasPrefix(c, "_abck=") {
			newAbck = strings.SplitN(strings.TrimPrefix(c, "_abck="), ";", 2)[0]
		}
	}
	if newAbck == "" {
		fmt.Fprintf(os.Stderr, "post: no _abck in Set-Cookie (server did not re-issue it)\n")
		if len(rb) > 0 {
			fmt.Fprintf(os.Stderr, "post: resp head: %s\n", truncate(string(rb), 200))
		}
		return nil
	}
	status := "?"
	if parts := strings.Split(newAbck, "~"); len(parts) > 1 {
		status = parts[1]
	}
	verdict := "REJECTED (not valid)"
	if status == "0" {
		verdict = "✓ VALID (~0~)"
	} else if status == "-1" {
		verdict = "~-1~ (challenge not cleared — not accepted as human yet)"
	}
	fmt.Printf("_abck status = ~%s~  -> %s\n", status, verdict)
	return nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
