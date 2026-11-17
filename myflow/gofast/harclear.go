package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"gofast/sensor"
)

// harclear.go grades login flows in a HAR: per accounts session, did `_abck` clear, on which post, and did
// the protected calls pass. It is the measurement behind SENSOR_STATUS.md, in Go so every run is graded
// the same way (it replaces a Python pass that lived in a session scratchpad).
//
//	gofast harclear a.har [b.har ...]       # one row per session, then totals per provider and per delivery
//	gofast harclear --www a.har              # also show the www page's sensor states
//
// A session starts at `GET accounts.../authorize`. Sessions without an accounts sensor POST (the
// post-login SSO hop) are dropped. Each row says:
//
//	provider   who made the accounts sensor bodies: bypass / hyper / ours (byte-matched against the
//	           provider responses in the same HAR), or "?" when no provider call returned that body
//	ver        section0 of the posted sensor (identifies the script delivery)
//	timeline   `_abck` state after each accounts sensor POST, interleaved with the protected calls:
//	           L=username-lookup C=credentials-check R=registrations P=passcode/complete,
//	           written <letter><status>@<_abck state sent with it>
//	cleared    the 1-based post index where `_abck` first came back ~0~
//	gap        script GET -> first accounts sensor POST
//	anchor     ours only: whether the first /sensor call carried anchorMs, and its offset from the script GET
//	sbsd       who made the accounts SBSD bodies
//
// The HAR is decoded as a stream, one entry at a time, so a 600 MB capture (nicehugew.har) fits.

type harEntry struct {
	StartedDateTime string
	Request         struct {
		Method   string
		URL      string
		Headers  []struct{ Name, Value string }
		PostData struct{ Text string }
	}
	Response struct {
		Status  int
		Headers []struct{ Name, Value string }
		Content struct {
			Text     string
			Encoding string
		}
	}
}

// streamHarEntries calls fn for every entry of log.entries without holding the file in memory.
func streamHarEntries(path string, fn func(*harEntry)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	expect := func(want json.Delim) error {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := t.(json.Delim); !ok || d != want {
			return fmt.Errorf("%s: want %q, got %v", path, want, t)
		}
		return nil
	}
	skip := func() error { var r json.RawMessage; return dec.Decode(&r) }
	key := func() (string, error) {
		t, err := dec.Token()
		if err != nil {
			return "", err
		}
		s, _ := t.(string)
		return s, nil
	}
	if err := expect('{'); err != nil {
		return err
	}
	for dec.More() {
		k, err := key()
		if err != nil {
			return err
		}
		if k != "log" {
			if err := skip(); err != nil {
				return err
			}
			continue
		}
		if err := expect('{'); err != nil {
			return err
		}
		for dec.More() {
			k, err := key()
			if err != nil {
				return err
			}
			if k != "entries" {
				if err := skip(); err != nil {
					return err
				}
				continue
			}
			if err := expect('['); err != nil {
				return err
			}
			for dec.More() {
				var e harEntry
				if err := dec.Decode(&e); err != nil {
					return fmt.Errorf("%s: entry: %w", path, err)
				}
				fn(&e)
			}
			if err := expect(']'); err != nil {
				return err
			}
		}
		if err := expect('}'); err != nil {
			return err
		}
	}
	return nil
}

// clearEntry is the part of a HAR entry the grading needs. Bodies are kept only where they are matched.
type clearEntry struct {
	at        time.Time
	method    string
	host      string
	path      string
	query     url.Values
	status    int
	reqBody   string            // POSTs only
	respBody  string            // provider calls only
	setCookie map[string]string // name -> value, response
	sentAbck  string            // `_abck` state on the request's cookie header
}

func slimEntry(e *harEntry) (clearEntry, bool) {
	u, err := url.Parse(e.Request.URL)
	if err != nil {
		return clearEntry{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, e.StartedDateTime)
	if err != nil {
		return clearEntry{}, false
	}
	c := clearEntry{at: at, method: e.Request.Method, host: u.Host, path: u.Path, query: u.Query(), status: e.Response.Status}
	if c.method == "POST" {
		c.reqBody = harBody(e.Request.PostData.Text)
	}
	if isProviderHost(c.host) {
		c.respBody = harText(e.Response.Content.Text, e.Response.Content.Encoding)
	}
	for _, h := range e.Response.Headers {
		if strings.EqualFold(h.Name, "set-cookie") {
			nv := strings.SplitN(strings.SplitN(h.Value, ";", 2)[0], "=", 2)
			if len(nv) == 2 {
				if c.setCookie == nil {
					c.setCookie = map[string]string{}
				}
				c.setCookie[nv[0]] = nv[1]
			}
		}
	}
	// HTTP/2 splits the cookie header into one header per cookie; join them with "; " (joining with ""
	// collapses names, the SBSD_STATUS pitfall).
	var cookies []string
	for _, h := range e.Request.Headers {
		if strings.EqualFold(h.Name, "cookie") {
			cookies = append(cookies, h.Value)
		}
	}
	for _, kv := range strings.Split(strings.Join(cookies, "; "), ";") {
		kv = strings.TrimSpace(kv)
		if strings.HasPrefix(kv, "_abck=") {
			c.sentAbck = abckState(strings.TrimPrefix(kv, "_abck="))
		}
	}
	return c, true
}

func isProviderHost(host string) bool {
	return strings.Contains(host, "bypass") || strings.Contains(host, "hypersolutions") ||
		strings.Contains(host, "localhost") || strings.Contains(host, "127.0.0.1")
}

func providerName(host string) string {
	switch {
	case strings.Contains(host, "bypass"):
		return "bypass"
	case strings.Contains(host, "hypersolutions"):
		return "hyper"
	default:
		return "ours"
	}
}

func isAccounts(host string) bool { return strings.HasPrefix(host, "accounts.") }

// protectedLetter maps the calls a flow is graded on to their timeline letter.
func protectedLetter(path string) string {
	switch {
	case strings.HasSuffix(path, "/username-lookup"):
		return "L"
	case strings.HasSuffix(path, "/credentials-check"):
		return "C"
	case strings.HasSuffix(path, "/registrations"):
		return "R"
	case strings.HasSuffix(path, "/passcode/complete"):
		return "P"
	}
	return ""
}

type clearSession struct {
	har       string
	idx       int
	start     time.Time
	scriptGet map[string]time.Time // sensor-script path -> last GET before the posts
	posts     []string             // `_abck` state after each accounts sensor POST
	origins   map[string]int       // provider of each posted accounts body
	ver       string
	timeline  []string
	clearedAt int // 1-based; 0 = never
	firstPost time.Time
	gap       time.Duration
	anchor    string
	sbsd      map[string]int
	www       []string
	lookups   []int
	otp       []int // gofast flow --otp: status of the e-mail OTP request (passcode); 200/201 = sent, 403 = halted
	regs      []int
	// gofast flow only (a HAR does not carry them): 1 + the grid_pool session replayed, posts that fell back
	// from grid_clone to the generator, and the www challenge verdict ("2" accepted, "3" refused, "-" none).
	flow     bool
	clone    int
	fallback int
	sbsdWWW  string
}

func (s *clearSession) provider() string {
	best, n := "?", 0
	for k, v := range s.origins {
		if v > n {
			best, n = k, v
		}
	}
	return best
}

func runHarClear(args []string) error {
	showWWW := false
	var paths []string
	for _, a := range args {
		switch a {
		case "--www":
			showWWW = true
		default:
			if strings.HasPrefix(a, "--") {
				return fmt.Errorf("harclear: unknown flag %q (want [--www] <file.har> ...)", a)
			}
			paths = append(paths, a)
		}
	}
	if len(paths) == 0 {
		return fmt.Errorf("usage: gofast harclear [--www] <file.har> [more.har ...]")
	}
	var all []*clearSession
	for _, p := range paths {
		ss, err := gradeHar(p)
		if err != nil {
			return err
		}
		printSessions(p, ss, showWWW)
		all = append(all, ss...)
	}
	printClearTotals(all)
	return nil
}

func gradeHar(path string) ([]*clearSession, error) {
	var entries []clearEntry
	if err := streamHarEntries(path, func(e *harEntry) {
		if c, ok := slimEntry(e); ok {
			entries = append(entries, c)
		}
	}); err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })

	// Pass 1: who produced which body. Sensor bodies and SBSD bodies are matched byte for byte against
	// what each provider call returned.
	sensorFrom := map[string]string{}
	sbsdFrom := map[string]string{}
	for _, e := range entries {
		if e.method != "POST" || e.respBody == "" {
			continue
		}
		var r struct {
			SensorData  string `json:"sensor_data"`
			SensorData2 string `json:"sensorData"`
			Payload     string `json:"payload"` // hyper
			Body        string `json:"body"`
			LevelName   string `json:"levelName"`
			Data        struct {
				SensorData string `json:"sensor_data"`
				Body       string `json:"body"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(e.respBody), &r) != nil {
			continue
		}
		who := providerName(e.host)
		for _, sd := range []string{r.SensorData, r.SensorData2, r.Payload, r.Data.SensorData} {
			if sd != "" {
				sensorFrom[sd] = who
			}
		}
		for _, b := range []string{r.Body, r.Data.Body} {
			if b != "" {
				if who == "ours" && r.LevelName != "" {
					sbsdFrom[b] = "ours:" + strings.Fields(r.LevelName)[0]
				} else {
					sbsdFrom[b] = who
				}
			}
		}
	}

	// Pass 2: sessions.
	var sessions []*clearSession
	var cur *clearSession
	var pendingWWW []string
	var pendingAnchor *time.Time // anchorMs of the latest first-call to our /sensor
	pendingAnchorSeen := false
	sawAuthorize := false
	open := func(at time.Time) {
		cur = &clearSession{har: path, idx: len(sessions) + 1, start: at, scriptGet: map[string]time.Time{},
			origins: map[string]int{}, sbsd: map[string]int{}, www: pendingWWW}
		pendingWWW = nil
		sessions = append(sessions, cur)
	}
	for _, e := range entries {
		switch {
		case e.method == "GET" && isAccounts(e.host) && e.path == "/authorize":
			sawAuthorize = true
			open(e.at)
			continue
		case e.method == "GET" && strings.Contains(e.host, "ipify"):
			// older HARs (merged.har) have no /authorize: the app's IP check starts each flow
			cur = nil
			continue
		case e.method == "GET" && cur != nil && isAccounts(e.host) && len(e.query) == 0:
			cur.scriptGet[e.path] = e.at
			continue
		}
		if e.method != "POST" {
			continue
		}

		// our /sensor: note whether a first call carried anchorMs
		if isProviderHost(e.host) && strings.HasSuffix(e.path, "/sensor") {
			var req struct {
				Context  string `json:"context"`
				AnchorMs int64  `json:"anchorMs"`
			}
			if json.Unmarshal([]byte(e.reqBody), &req) == nil && req.Context == "" {
				pendingAnchorSeen = true
				pendingAnchor = nil
				if !sawAuthorize && cur != nil && len(cur.posts) > 0 {
					// no /authorize in this HAR (older captures): a fresh sensor session is the only
					// boundary. With /authorize present this would split off the OTP page's sensor.
					cur = nil
				}
				if req.AnchorMs > 0 {
					t := time.UnixMilli(req.AnchorMs)
					pendingAnchor = &t
				}
			}
			continue
		}
		if isProviderHost(e.host) {
			continue
		}

		if strings.HasPrefix(e.reqBody, "{") {
			var m map[string]json.RawMessage
			if json.Unmarshal([]byte(e.reqBody), &m) == nil {
				if raw, ok := m["sensor_data"]; ok {
					var sd string
					json.Unmarshal(raw, &sd)
					state := abckState(e.setCookie["_abck"])
					if !isAccounts(e.host) {
						pendingWWW = append(pendingWWW, state)
						continue
					}
					if cur == nil {
						open(e.at)
					}
					if len(cur.posts) == 0 {
						cur.firstPost = e.at
						if t, ok := cur.scriptGet[e.path]; ok {
							cur.gap = e.at.Sub(t)
						}
						if d := sensor.DecodeV3(sd); d.OK {
							cur.ver = d.Section0
						}
						if pendingAnchorSeen {
							cur.anchor = "none"
							if pendingAnchor != nil {
								cur.anchor = "sent"
								if t, ok := cur.scriptGet[e.path]; ok {
									cur.anchor = fmt.Sprintf("%+.1fs", pendingAnchor.Sub(t).Seconds())
								}
							}
						}
					}
					pendingAnchorSeen = false
					who := sensorFrom[sd]
					if who == "" {
						who = "?"
					}
					cur.origins[who]++
					cur.posts = append(cur.posts, state)
					cur.timeline = append(cur.timeline, state)
					if state == "0" && cur.clearedAt == 0 {
						cur.clearedAt = len(cur.posts)
					}
					continue
				}
				if raw, ok := m["body"]; ok && len(m) == 1 && cur != nil && isAccounts(e.host) {
					var b string
					json.Unmarshal(raw, &b)
					who := sbsdFrom[b]
					if who == "" {
						who = "?"
					}
					cur.sbsd[who]++
					continue
				}
			}
		}
		if l := protectedLetter(e.path); l != "" && cur != nil {
			sent := e.sentAbck
			if sent == "" {
				sent = "-"
			}
			cur.timeline = append(cur.timeline, fmt.Sprintf("%s%d@%s", l, e.status, sent))
			switch l {
			case "L":
				cur.lookups = append(cur.lookups, e.status)
			case "R":
				cur.regs = append(cur.regs, e.status)
			}
		}
	}
	var kept []*clearSession
	for _, s := range sessions {
		if len(s.posts) > 0 {
			s.idx = len(kept) + 1
			kept = append(kept, s)
		}
	}
	return kept, nil
}

func countsString(m map[string]int) string {
	if len(m) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s×%d", k, m[k]))
	}
	return strings.Join(parts, ",")
}

func printSessions(path string, ss []*clearSession, showWWW bool) {
	fprintSessions(os.Stdout, path, ss, showWWW)
}

func fprintSessions(w io.Writer, path string, ss []*clearSession, showWWW bool) {
	fmt.Fprintf(w, "\n=== %s: %d accounts session(s)\n", path, len(ss))
	for _, s := range ss {
		cleared := "never"
		if s.clearedAt > 0 {
			cleared = fmt.Sprintf("p%d", s.clearedAt)
		}
		gap := "-"
		if s.gap > 0 {
			gap = fmt.Sprintf("%.1fs", s.gap.Seconds())
		}
		anchor := ""
		if s.anchor != "" {
			anchor = " anchor=" + s.anchor
		}
		extra := ""
		if s.flow {
			extra = fmt.Sprintf(" www-sbsd=%s", map[string]string{"": "no-challenge", "-": "no-bm_sc", "2": "accepted", "3": "REFUSED"}[s.sbsdWWW])
			if s.clone > 0 {
				extra += fmt.Sprintf(" clone=#%d", s.clone-1)
			}
			if s.fallback > 0 {
				extra += fmt.Sprintf(" FALLBACK=%d", s.fallback)
			}
		}
		fmt.Fprintf(w, "S%-3d %s %-6s ver=%-8s cleared=%-5s gap=%-5s%s sbsd=%s%s\n     %s\n",
			s.idx, s.start.Format("15:04:05"), s.provider(), verShort(s.ver), cleared, gap, anchor,
			countsString(s.sbsd), extra, strings.Join(s.timeline, " "))
		if showWWW && len(s.www) > 0 {
			fmt.Fprintf(w, "     www: %s\n", strings.Join(s.www, " "))
		}
	}
}

type clearTally struct {
	sessions, byP3, atAll, lookup200, lookupFirst200, reg204 int
	sbsdOK, sbsdSeen, fallback                               int
	otpSent, otpSeen                                         int // --otp: OTP requests sent (200/201) / attempted
}

func (t *clearTally) add(s *clearSession) {
	t.sessions++
	if s.sbsdWWW == "2" || s.sbsdWWW == "3" {
		t.sbsdSeen++
		if s.sbsdWWW == "2" {
			t.sbsdOK++
		}
	}
	if s.fallback > 0 {
		t.fallback++
	}
	if s.clearedAt > 0 {
		t.atAll++
		if s.clearedAt <= 3 {
			t.byP3++
		}
	}
	for i, st := range s.lookups {
		if st == 200 {
			t.lookup200++
			if i == 0 {
				t.lookupFirst200++
			}
			break
		}
	}
	for _, st := range s.regs {
		if st == 204 {
			t.reg204++
			break
		}
	}
	for _, st := range s.otp {
		t.otpSeen++
		if st == 200 || st == 201 {
			t.otpSent++
		}
	}
}

func printClearTotals(all []*clearSession) {
	byProv := map[string]*clearTally{}
	byVer := map[string]*clearTally{}
	for _, s := range all {
		p := s.provider()
		if byProv[p] == nil {
			byProv[p] = &clearTally{}
		}
		byProv[p].add(s)
		k := verShort(s.ver) + " " + p
		if byVer[k] == nil {
			byVer[k] = &clearTally{}
		}
		byVer[k].add(s)
	}
	// gofast flow runs add two columns: www SBSD challenge accepted/judged, and sessions where grid_clone
	// fell back to the generator on at least one post (PLAN.md Plan v3 S0).
	flowCols := len(all) > 0 && all[0].flow
	otpCols := false
	for _, s := range all {
		if len(s.otp) > 0 {
			otpCols = true
			break
		}
	}
	show := func(title string, m map[string]*clearTally) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Printf("\n%-18s %8s %8s %8s %10s %12s %8s", title, "sessions", "by p3", "at all", "lookup200", "1st-try 200", "reg204")
		if flowCols {
			fmt.Printf(" %8s %8s", "sbsd ok", "fallback")
		}
		if otpCols {
			fmt.Printf(" %8s", "otp sent")
		}
		fmt.Println()
		for _, k := range keys {
			t := m[k]
			fmt.Printf("%-18s %8d %8d %8d %10d %12d %8d", k, t.sessions, t.byP3, t.atAll, t.lookup200, t.lookupFirst200, t.reg204)
			if flowCols {
				fmt.Printf(" %8s %8d", fmt.Sprintf("%d/%d", t.sbsdOK, t.sbsdSeen), t.fallback)
			}
			if otpCols {
				fmt.Printf(" %8s", fmt.Sprintf("%d/%d", t.otpSent, t.otpSeen))
			}
			fmt.Println()
		}
	}
	show("provider", byProv)
	show("delivery provider", byVer)
}

// verShort is the first 8 characters of a section0, enough to tell deliveries apart.
func verShort(v string) string {
	if len(v) > 8 {
		return v[:8]
	}
	if v == "" {
		return "?"
	}
	return v
}
