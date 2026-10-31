package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"

	"gofast/sensor"
)

// harcompare.go decodes the Akamai flow inside a HAR and compares two flows.
//
// It exists for one question: "another provider's session gets through and ours does not — what is
// different?". Given a HAR of each, it recovers each flow's OWN script and constants (akamai serves a
// different script, key and din/dvc per fetch, so a flow can only be decoded with the script it was
// served), decodes every sensor post into its field grid, and prints the request headers those posts and
// the protected request carried. With --vs it diffs the two flows post by post.
//
//	gofast harcompare --har theirs.har                 # decode one flow, print what it sent
//	gofast harcompare --har theirs.har --vs ours.har   # ...and diff it against another flow
//	gofast harcompare --har theirs.har --out dir       # also write each decoded grid as JSON

// harPreferHost picks which sensor endpoint to decode when a HAR has more than one. --host overrides.
var harPreferHost = "accounts"

type harFlow struct {
	name        string
	scriptPath  string
	scriptURL   string
	script      string
	data        sensor.ScriptData
	posts       []harPost
	protected   *harReq
	notes       []string
	sensorReqs  []harReq
	transportOK bool
}

type harPost struct {
	at     string
	status int
	abck   string // _abck state after this post: "0", "-1", or ""
	wire   string
	meta   string
	flat   map[string]string
	fields int
}

type harReq struct {
	method, url string
	status      int
	headers     [][2]string
	body        string
	respHeaders [][2]string
	respBody    string
}

type harFile struct {
	Log struct {
		Creator struct{ Name, Version string }
		Entries []struct {
			StartedDateTime string
			Request         struct {
				Method      string
				URL         string
				HTTPVersion string
				Headers     []struct{ Name, Value string }
				PostData    struct{ Text string }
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
	}
}

func harText(text, encoding string) string {
	if encoding == "base64" {
		if b, err := base64.StdEncoding.DecodeString(text); err == nil {
			return string(b)
		}
	}
	return text
}

// harBody returns a request body as text. powhttp stores some bodies as base64, others as-is.
func harBody(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		return t
	}
	if b, err := base64.StdEncoding.DecodeString(t); err == nil && len(b) > 0 && (b[0] == '{' || b[0] == '[') {
		return string(b)
	}
	return t
}

func loadHarFlow(path string) (*harFlow, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var h harFile
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f := &harFlow{name: path}
	entries := h.Log.Entries
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].StartedDateTime < entries[j].StartedDateTime })

	// 1. the sensor path: the POST whose body is {"sensor_data": ...}. A browser HAR can hold several
	// (www.zalando.pl and accounts.zalando.com each have their own script); the login flow is the accounts one.
	for _, e := range entries {
		if u, err := url.Parse(e.Request.URL); err == nil && e.Request.Method == "POST" &&
			strings.Contains(u.Host, harPreferHost) && strings.Contains(harBody(e.Request.PostData.Text), "sensor_data") {
			f.scriptPath = u.Host + u.Path
			break
		}
	}
	for _, e := range entries {
		if e.Request.Method != "POST" {
			continue
		}
		body := harBody(e.Request.PostData.Text)
		if !strings.Contains(body, "sensor_data") {
			continue
		}
		u, err := url.Parse(e.Request.URL)
		if err != nil {
			continue
		}
		if f.scriptPath == "" {
			f.scriptPath = u.Host + u.Path
		}
		if u.Host+u.Path != f.scriptPath {
			continue
		}
		var b struct {
			SensorData string `json:"sensor_data"`
		}
		if json.Unmarshal([]byte(body), &b) != nil || b.SensorData == "" {
			continue
		}
		p := harPost{at: e.StartedDateTime, status: e.Response.Status, wire: b.SensorData}
		for _, hd := range e.Response.Headers {
			if strings.EqualFold(hd.Name, "set-cookie") && strings.HasPrefix(hd.Value, "_abck=") {
				if parts := strings.Split(strings.SplitN(hd.Value, ";", 2)[0], "~"); len(parts) > 1 {
					p.abck = parts[1]
				}
			}
		}
		f.posts = append(f.posts, p)
		r := harReq{method: "POST", url: e.Request.URL, status: e.Response.Status}
		for _, hd := range e.Request.Headers {
			r.headers = append(r.headers, [2]string{hd.Name, hd.Value})
		}
		f.sensorReqs = append(f.sensorReqs, r)
		f.transportOK = f.transportOK || e.Request.HTTPVersion != ""
	}
	if len(f.posts) == 0 {
		return nil, fmt.Errorf("%s: no Akamai sensor POST found (a POST whose body carries sensor_data)", path)
	}

	// 2. the script: the GET of that same path.
	for _, e := range entries {
		if e.Request.Method != "GET" {
			continue
		}
		u, err := url.Parse(e.Request.URL)
		if err != nil || u.Host+u.Path != f.scriptPath {
			continue
		}
		if txt := harText(e.Response.Content.Text, e.Response.Content.Encoding); len(txt) > 50000 {
			f.script, f.scriptURL = txt, e.Request.URL
			break
		}
	}
	if f.script == "" {
		f.notes = append(f.notes, "the script was not in the HAR (GET of "+f.scriptPath+" has no body), so the sensors cannot be decoded")
	}

	// 3. the protected request: username-lookup or any later same-origin POST that is not the sensor path.
	for _, e := range entries {
		u, err := url.Parse(e.Request.URL)
		if err != nil || e.Request.Method != "POST" || strings.Contains(u.Host, "localhost") ||
			strings.Contains(u.Host, "bypass") || strings.Contains(u.Host, "hypersolutions") {
			continue
		}
		if u.Host+u.Path == f.scriptPath || !strings.Contains(u.Path, "/api/") {
			continue
		}
		r := &harReq{method: "POST", url: e.Request.URL, status: e.Response.Status,
			body: harBody(e.Request.PostData.Text), respBody: harText(e.Response.Content.Text, e.Response.Content.Encoding)}
		for _, hd := range e.Request.Headers {
			r.headers = append(r.headers, [2]string{hd.Name, hd.Value})
		}
		for _, hd := range e.Response.Headers {
			r.respHeaders = append(r.respHeaders, [2]string{hd.Name, hd.Value})
		}
		f.protected = r
		break
	}

	f.decode()
	return f, nil
}

// decode reads the constants from the flow's script and decodes every post with them.
func (f *harFlow) decode() {
	if f.script != "" {
		st := sensor.ExtractStatic(f.script)
		if merged, _, err := sensor.CompleteVerLocally(f.script, st, "", ""); err == nil {
			st = merged
		}
		f.data = st.Data
		if st.Data.Key <= 0 && st.SeedCandidate > 0 {
			f.data.Key = st.SeedCandidate
			f.notes = append(f.notes, fmt.Sprintf("transpose seed %d is UNVERIFIED (static refused it alone)", st.SeedCandidate))
		}
		for _, n := range st.Notes {
			f.notes = append(f.notes, n)
		}
		if f.data.Key > 0 {
			for i := range f.posts {
				d := sensor.DecodeV3(f.posts[i].wire)
				if !d.OK {
					f.notes = append(f.notes, fmt.Sprintf("post %d: %s", i, d.Reason))
					continue
				}
				f.posts[i].meta = d.Meta
				flat, err := sensor.FlattenGrid(sensor.InvTransposeGrid(d.Plain, f.data.Key))
				if err != nil {
					f.notes = append(f.notes, fmt.Sprintf("post %d: grid does not parse with key %d (%v) — wrong key, or a provider that transposes differently", i, f.data.Key, err))
					continue
				}
				f.posts[i].flat, f.posts[i].fields = flat, len(flat)
			}
		}
	}
}

func short(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func (f *harFlow) print() {
	fmt.Printf("\n=== %s\n", f.name)
	fmt.Printf("sensor path: %s   posts: %d   script: %d bytes\n", f.scriptPath, len(f.posts), len(f.script))
	if f.data.Ver != "" {
		fmt.Printf("script constants: ver=%s key=%d din=%d dvc=%s ajr=%v\n", f.data.Ver, f.data.Key, len(f.data.Din), f.data.Dvc, f.data.Ajr)
	}
	for _, n := range f.notes {
		fmt.Println("  note:", n)
	}
	for i, p := range f.posts {
		state := p.abck
		if state == "" {
			state = "-"
		}
		fmt.Printf("  post %d  status %d  _abck ~%s~  meta=%s  fields=%d\n", i, p.status, state, p.meta, p.fields)
	}
	if len(f.sensorReqs) > 0 {
		fmt.Println("  sensor POST request headers (first post):")
		for _, h := range f.sensorReqs[0].headers {
			v := h[1]
			if strings.EqualFold(h[0], "cookie") {
				var names []string
				for _, c := range strings.Split(v, ";") {
					names = append(names, strings.TrimSpace(strings.SplitN(c, "=", 2)[0]))
				}
				v = "[" + strings.Join(names, ", ") + "]"
			}
			fmt.Printf("    %-22s %s\n", h[0], short(v, 110))
		}
	}
	if r := f.protected; r != nil {
		fmt.Printf("  protected request: POST %s -> %d\n", r.url, r.status)
		if r.status >= 400 {
			for _, h := range r.respHeaders {
				fmt.Printf("    resp %-16s %s\n", h[0], short(h[1], 90))
			}
			fmt.Printf("    resp body: %s\n", short(r.respBody, 200))
		}
	}
}

// noisy fields differ between any two sessions and say nothing about whether a sensor is right.
var harNoisy = map[string]bool{
	"ver": true, "din.ran": true, "din.hal": true, "ffl": true, "mst.tid": true, "mst.sts": true,
	"mst.jsrf1": true, "mst.jsrf2": true, "mst.dvc": true, "ajr": true, "wsl": true, "mst.dd2": true,
}

func diffFlows(a, b *harFlow) {
	fmt.Printf("\n########  %s   vs   %s\n", a.name, b.name)
	n := len(a.posts)
	if len(b.posts) < n {
		n = len(b.posts)
	}
	for i := 0; i < n; i++ {
		pa, pb := a.posts[i], b.posts[i]
		fmt.Printf("\n--- post %d   meta A=%s B=%s   fields A=%d B=%d\n", i, pa.meta, pb.meta, pa.fields, pb.fields)
		if pa.flat == nil || pb.flat == nil {
			fmt.Println("    (one side did not decode)")
			continue
		}
		var keys []string
		seen := map[string]bool{}
		for k := range pa.flat {
			keys, seen[k] = append(keys, k), true
		}
		for k := range pb.flat {
			if !seen[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		same, noisy := 0, 0
		for _, k := range keys {
			va, oka := pa.flat[k]
			vb, okb := pb.flat[k]
			switch {
			case oka && okb && va == vb:
				same++
			case harNoisy[k]:
				noisy++
			case !okb:
				fmt.Printf("  ONLY IN A  %-14s %s\n", k, short(va, 90))
			case !oka:
				fmt.Printf("  ONLY IN B  %-14s %s\n", k, short(vb, 90))
			default:
				fmt.Printf("  DIFF       %-14s A=%s\n             %-14s B=%s\n", k, short(va, 90), "", short(vb, 90))
			}
		}
		fmt.Printf("  (%d identical, %d expected-noise differences hidden)\n", same, noisy)
	}
	// request headers of the first sensor POST
	if len(a.sensorReqs) > 0 && len(b.sensorReqs) > 0 {
		fmt.Println("\n--- sensor POST headers, A vs B")
		ha, hb := map[string]string{}, map[string]string{}
		var oa, ob []string
		for _, h := range a.sensorReqs[0].headers {
			ha[strings.ToLower(h[0])] = h[1]
			oa = append(oa, strings.ToLower(h[0]))
		}
		for _, h := range b.sensorReqs[0].headers {
			hb[strings.ToLower(h[0])] = h[1]
			ob = append(ob, strings.ToLower(h[0]))
		}
		if strings.Join(oa, "|") != strings.Join(ob, "|") {
			fmt.Printf("  HEADER ORDER differs:\n    A: %s\n    B: %s\n", strings.Join(oa, " "), strings.Join(ob, " "))
		} else {
			fmt.Println("  header order identical")
		}
		for k, va := range ha {
			if k == "cookie" || k == "content-length" {
				continue
			}
			if vb, ok := hb[k]; !ok {
				fmt.Printf("  only in A: %s\n", k)
			} else if va != vb {
				fmt.Printf("  DIFF %-20s A=%s\n       %-20s B=%s\n", k, short(va, 80), "", short(vb, 80))
			}
		}
		for k := range hb {
			if _, ok := ha[k]; !ok {
				fmt.Printf("  only in B: %s\n", k)
			}
		}
	}
}

func runHarCompare(args []string) error {
	var hars []string
	out := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--har", "--vs":
			i++
			if i >= len(args) {
				return fmt.Errorf("%s needs a path", args[i-1])
			}
			hars = append(hars, args[i])
		case "--host":
			i++
			if i >= len(args) {
				return fmt.Errorf("--host needs a substring of the sensor endpoint host")
			}
			harPreferHost = args[i]
		case "--out":
			i++
			if i >= len(args) {
				return fmt.Errorf("--out needs a directory")
			}
			out = args[i]
		default:
			return fmt.Errorf("usage: gofast harcompare --har <flow.har> [--vs <other.har>] [--out <dir>]")
		}
	}
	if len(hars) == 0 {
		return fmt.Errorf("usage: gofast harcompare --har <flow.har> [--vs <other.har>] [--out <dir>]")
	}
	var flows []*harFlow
	for _, p := range hars {
		f, err := loadHarFlow(p)
		if err != nil {
			return err
		}
		f.print()
		if err := providerCalls(p); err != nil {
			return err
		}
		flows = append(flows, f)
		if out != "" {
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			base := strings.TrimSuffix(strings.ReplaceAll(strings.ReplaceAll(p, "\\", "_"), "/", "_"), ".har")
			for i, po := range f.posts {
				if po.flat == nil {
					continue
				}
				b, _ := json.MarshalIndent(po.flat, "", " ")
				_ = os.WriteFile(fmt.Sprintf("%s/%s.post%d.json", out, base, i), b, 0o644)
			}
		}
	}
	if len(flows) >= 2 {
		diffFlows(flows[0], flows[1])
	}
	return nil
}

// providerCalls prints what was sent to a sensor provider (bypass.fast, hyper, this repo's own /sensor)
// and what came back, with the API key masked and long values (the script) reduced to their length.
// This is the "inputs we sent" half of a comparison: the sensor a provider returns is a function of them.
func providerCalls(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var h harFile
	if err := json.Unmarshal(raw, &h); err != nil {
		return err
	}
	fmt.Printf("\n=== provider calls in %s\n", path)
	n := 0
	for _, e := range h.Log.Entries {
		u, err := url.Parse(e.Request.URL)
		if err != nil || e.Request.Method != "POST" {
			continue
		}
		if !(strings.Contains(u.Host, "bypass") || strings.Contains(u.Host, "hypersolutions") || strings.Contains(u.Host, "localhost") || strings.Contains(u.Host, "127.0.0.1")) {
			continue
		}
		n++
		fmt.Printf("\n[%d] POST %s -> %d\n", n, e.Request.URL, e.Response.Status)
		for _, hd := range e.Request.Headers {
			ln := strings.ToLower(hd.Name)
			if strings.HasPrefix(ln, ":") || ln == "accept-encoding" || ln == "user-agent" {
				continue
			}
			v := hd.Value
			if ln == "x-api-key" || ln == "authorization" || strings.Contains(ln, "key") {
				v = "<masked>"
			}
			fmt.Printf("    hdr %-16s %s\n", hd.Name, short(v, 60))
		}
		dumpJSON("  req ", harBody(e.Request.PostData.Text))
		dumpJSON("  resp", harText(e.Response.Content.Text, e.Response.Content.Encoding))
	}
	if n == 0 {
		fmt.Println("(none — this HAR has no calls to a provider)")
	}
	return nil
}

func dumpJSON(label, body string) {
	var m map[string]any
	if json.Unmarshal([]byte(body), &m) != nil {
		fmt.Printf("    %s (not JSON) %s\n", label, short(body, 100))
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if len(v) > 120 {
				fmt.Printf("    %s %-16s <string, %d chars> %s\n", label, k, len(v), short(v, 40))
			} else {
				fmt.Printf("    %s %-16s %q\n", label, k, v)
			}
		default:
			b, _ := json.Marshal(v)
			fmt.Printf("    %s %-16s %s\n", label, k, short(string(b), 100))
		}
	}
}
