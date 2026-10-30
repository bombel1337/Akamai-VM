package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"gofast/sensor"
	"gofast/akamai/config"
)

// bridge.go is the WORKING api (path "B"): instead of gofast synthesising a sensor, it warms a real
// Akamai session with the vendor's OWN script in the web-re-toolkit sandbox — which clears _abck ~0~
// from here — and then relays the caller's real requests THROUGH that warmed session, cookies and
// transport included.
//
// Why a bridge rather than "return a sensor": a sandbox-built payload is bound to the sandbox's own
// session (its bmak.startTs, section0, cookie jar and TLS transport). It cannot be posted from a
// different client. So the whole flow has to travel through the sandbox: warm once, then send the
// protected requests over the same warmed session with `request`.
//
// This needs wred (GOFAST_WRED). It is the honest counterpart to the offline generator, which is still
// two computed fields (dvc, ajr) short of clearing on its own.
//
//	gofast bridge [--addr :8090]
//
// HTTP API:
//	POST /warm    {"url": "<protected page>", "userAgent"?, "typed"?}
//	              -> {"session": "<id>", "cleared": bool, "abck": "~0~", "cookies": "<header>"}
//	POST /request {"session": "<id>", "url", "method"?, "headers"?, "body"?, "json"?, "form"?}
//	              -> {"status", "headers", "body", "cookies"}
//	POST /cookies {"session": "<id>"}  -> {"cookies": "<header>"}
//	POST /close   {"session": "<id>"}  -> {"closed": true}
//	GET  /healthz

type bridge struct {
	w  *sensor.Wred
	mu sync.Mutex
	// sessions we have opened, so /request and /close can find them. wred pins each to a worker.
	sessions map[string]bool
}

func runBridge(args []string) error {
	addr := ":8090"
	for i := 0; i < len(args); i++ {
		if args[i] == "--addr" && i+1 < len(args) {
			addr = args[i+1]
			i++
		}
	}
	if v := config.Get("GOFAST_BRIDGE_ADDR"); v != "" {
		addr = v
	}

	w, err := sensor.OpenWred()
	if err != nil {
		return fmt.Errorf("bridge: %w", err)
	}
	defer w.Close()
	b := &bridge{w: w, sessions: map[string]bool{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(rw, "ok")
	})
	mux.HandleFunc("/warm", b.handleWarm)
	mux.HandleFunc("/request", b.handleRequest)
	mux.HandleFunc("/cookies", b.handleCookies)
	mux.HandleFunc("/close", b.handleClose)

	srv := &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 6 * time.Minute, // a warm runs the sensor + posts, ~2-10s, plus slack
		IdleTimeout:  2 * time.Minute,
	}
	fmt.Fprintf(os.Stderr, "gofast bridge: listening on %s (wred=%s)\n", addr, sensor.WredPath())
	fmt.Fprintln(os.Stderr, "  POST /warm {url} -> session; POST /request {session,url,...} -> response")
	return srv.ListenAndServe()
}

func (b *bridge) handleWarm(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		URL       string `json:"url"`
		UserAgent string `json:"userAgent"`
		Typed     string `json:"typed"`
		Rounds    int    `json:"rounds"`
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(rw, 400, err.Error())
		return
	}
	if in.URL == "" {
		httpErr(rw, 400, "url is required")
		return
	}
	if in.Rounds == 0 {
		in.Rounds = 3
	}
	if in.Typed == "" {
		in.Typed = "user@example.com"
	}

	cfg := map[string]any{
		"page_url": in.URL, "keep_payloads": true, "rounds": in.Rounds,
		"behaviour": true, "typed": in.Typed, "live_xhr": true,
	}
	if in.UserAgent != "" {
		cfg["user_agent"] = in.UserAgent
	}
	session, err := b.w.Open("akamai", cfg)
	if err != nil {
		httpErr(rw, 502, "warm: open: "+err.Error())
		return
	}
	if _, err := b.w.Call("solve", map[string]any{"url": in.URL, "rounds": in.Rounds, "post": true}, session, 5*time.Minute); err != nil {
		_, _ = b.w.Call("close", map[string]any{}, session, 20*time.Second)
		httpErr(rw, 502, "warm: solve: "+err.Error())
		return
	}
	b.mu.Lock()
	b.sessions[session] = true
	b.mu.Unlock()

	header := b.jar(session)
	abck := cookieField(header, "_abck")
	status := abckStat(abck)
	fmt.Fprintf(os.Stderr, "gofast bridge: warmed session %s -> _abck ~%s~\n", session, status)

	writeJSON(rw, map[string]any{
		"session": session,
		"cleared": status == "0",
		"abck":    abck,
		"cookies": header,
	})
}

func (b *bridge) handleRequest(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		Session string            `json:"session"`
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
		JSON    json.RawMessage   `json:"json"`
		Form    map[string]string `json:"form"`
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(rw, 400, err.Error())
		return
	}
	if in.Session == "" || in.URL == "" {
		httpErr(rw, 400, "session and url are required")
		return
	}
	if !b.known(in.Session) {
		httpErr(rw, 404, "unknown session (warm one first)")
		return
	}
	if in.Method == "" {
		in.Method = "GET"
	}

	params := map[string]any{"url": in.URL, "method": in.Method}
	if len(in.Headers) > 0 {
		params["headers"] = in.Headers
	}
	if in.Body != "" {
		params["body"] = in.Body
	}
	if len(in.JSON) > 0 {
		params["json"] = in.JSON
	}
	if len(in.Form) > 0 {
		params["form"] = in.Form
	}

	raw, err := b.w.Call("request", params, in.Session, 90*time.Second)
	if err != nil {
		httpErr(rw, 502, "request: "+err.Error())
		return
	}
	rw.Header().Set("content-type", "application/json; charset=utf-8")
	rw.WriteHeader(http.StatusOK)
	_, _ = rw.Write(raw) // pass the sandbox reply through verbatim: {status,url,headers,body,cookies,refused}
}

func (b *bridge) handleCookies(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		Session string `json:"session"`
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(rw, 400, err.Error())
		return
	}
	if !b.known(in.Session) {
		httpErr(rw, 404, "unknown session")
		return
	}
	writeJSON(rw, map[string]any{"cookies": b.jar(in.Session)})
}

func (b *bridge) handleClose(rw http.ResponseWriter, r *http.Request) {
	var in struct {
		Session string `json:"session"`
	}
	if err := readJSON(r, &in); err != nil {
		httpErr(rw, 400, err.Error())
		return
	}
	_, _ = b.w.Call("close", map[string]any{}, in.Session, 20*time.Second)
	b.mu.Lock()
	delete(b.sessions, in.Session)
	b.mu.Unlock()
	writeJSON(rw, map[string]any{"closed": true})
}

func (b *bridge) known(session string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[session]
}

func (b *bridge) jar(session string) string {
	raw, err := b.w.Call("cookies", map[string]any{}, session, 30*time.Second)
	if err != nil {
		return ""
	}
	var ck struct {
		Header string `json:"header"`
	}
	if json.Unmarshal(raw, &ck) != nil {
		return ""
	}
	return ck.Header
}

func cookieField(header, name string) string {
	for _, part := range strings.Split(header, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && kv[0] == name {
			return kv[1]
		}
	}
	return ""
}

func abckStat(abck string) string {
	if p := strings.Split(abck, "~"); len(p) > 1 {
		return p[1]
	}
	return "?"
}

func readJSON(r *http.Request, v any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func writeJSON(rw http.ResponseWriter, v any) {
	rw.Header().Set("content-type", "application/json; charset=utf-8")
	rw.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(rw).Encode(v)
}

func httpErr(rw http.ResponseWriter, code int, msg string) {
	rw.Header().Set("content-type", "application/json; charset=utf-8")
	rw.WriteHeader(code)
	_ = json.NewEncoder(rw).Encode(map[string]string{"error": msg})
}
