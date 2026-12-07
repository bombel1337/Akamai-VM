package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/sbsd"
)

// `gofast sbsd` — tooling for the strictness ladder (plan step 1): how much of an SBSD body does the edge check?
//
//	gofast sbsd learn  --har flow.har [--store sbsd_builds.json]
//	    find every SBSD script build in a flow that has a real body (a browser's POST, or a solver's answer),
//	    recover its `ver` + transpose seed from those bodies, and remember the build.
//	gofast sbsd ladder --script script.js --url <script url with v=> [--level 0..4|all] [--store ...]
//	    print the bodies of a LIVE page load at each rung, to be POSTed to the printed postUrl.
//
// The store defaults to $GOFAST_SBSD_BUILDS, else sbsd_builds.json.

func sbsdStorePath() string {
	if p := config.Get("GOFAST_SBSD_BUILDS"); p != "" {
		return p
	}
	return "sbsd_builds.json"
}

// The server shares one Store per file (concurrent requests must Put into the same map). Keyed by path, so a
// changed GOFAST_SBSD_BUILDS (tests) gets its own store instead of whichever file was opened first.
var (
	sbsdStoresMu sync.Mutex
	sbsdStores   = map[string]*sbsd.Store{}
)

func openSharedStore(path string) (*sbsd.Store, error) {
	sbsdStoresMu.Lock()
	defer sbsdStoresMu.Unlock()
	if s, ok := sbsdStores[path]; ok {
		return s, nil
	}
	s, err := sbsd.OpenStore(path)
	if err != nil {
		return nil, err
	}
	sbsdStores[path] = s
	return s, nil
}

func openSbsdStore(path string) (*sbsd.Store, error) {
	if path != "" && path != sbsdStorePath() {
		return sbsd.OpenStore(path)
	}
	return openSharedStore(sbsdStorePath())
}

// sbsdMakeBody builds the body of one rung for a build, taking the other builds' names from the store for the
// renamed rung. ua is the client's browser ("" keeps the template's Chrome).
func sbsdMakeBody(st *sbsd.Store, b sbsd.Build, scriptURL, pageURL, ua string, level sbsd.Level, now time.Time) (string, error) {
	var other []string
	if level == sbsd.LevelRenamed {
		for _, o := range st.Others(b.ID) {
			if keys, err := sbsd.KeysOf(o); err == nil && len(keys) >= 120 {
				other = keys
				break
			}
		}
		if other == nil {
			return "", errors.New("the renamed rung needs a second learned build to borrow names from")
		}
	}
	return sbsd.BuildBodyFor(b, scriptURL, pageURL, ua, "", level, now, rand.New(rand.NewSource(now.UnixNano())), other)
}

func runSbsd(args []string) error {
	usage := errors.New("usage: gofast sbsd learn --har <flow.har|run dir> | sbsd check --har <flow.har> | sbsd inspect --har <flow.har> | sbsd diffref --har <flow.har> [--all] | sbsd import --from <store> [--builds id,id] [--static-from <dir>] [--store <target>] |sbsd ladder --script <file> --url <script url> [--level 0..4|all] | sbsd pull <build> | sbsd doctor <build> | sbsd regress | sbsd bodies --out <dir> <a.har>... | sbsd wred-pool --out <device_pool.json> [--store <builds.json>] <wred run dir|sbsd.har>... | --from-chrome <capturelive.json>...")
	if len(args) == 0 {
		return usage
	}
	if ok, err := runSbsdTool(args); ok {
		return err
	}
	if args[0] == "bodies" {
		return runSbsdBodies(args[1:])
	}
	if args[0] == "diffref" {
		return runSbsdDiffref(args[1:])
	}
	var har, script, scriptURL, storePath, level, from, builds, staticFrom string
	level = "all"
	for i := 1; i < len(args); i++ {
		next := func() (string, error) {
			i++
			if i >= len(args) {
				return "", fmt.Errorf("%s needs a value", args[i-1])
			}
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "--har":
			har, err = next()
		case "--script":
			script, err = next()
		case "--url":
			scriptURL, err = next()
		case "--level":
			level, err = next()
		case "--store":
			storePath, err = next()
		case "--from":
			from, err = next()
		case "--builds":
			builds, err = next()
		case "--static-from":
			staticFrom, err = next()
		default:
			return usage
		}
		if err != nil {
			return err
		}
	}
	st, err := openSbsdStore(storePath)
	if err != nil {
		return err
	}
	switch args[0] {
	case "learn":
		if har == "" {
			return usage
		}
		return sbsdLearnPath(st, har)
	case "check":
		if har == "" {
			return usage
		}
		return sbsdCheckHar(har)
	case "inspect":
		if har == "" {
			return usage
		}
		return sbsdInspectHar(st, har)
	case "ladder":
		if script == "" || scriptURL == "" {
			return usage
		}
		return sbsdLadder(st, script, scriptURL, level)
	case "import":
		if from != "" && staticFrom == "" {
			staticFrom = filepath.Join(filepath.Dir(from), "sbsdstatic")
		}
		if from == "" {
			return usage
		}
		return sbsdImport(st, from, builds, staticFrom)
	}
	return usage
}

// copyTree copies a directory recursively (files + subdirs), creating dst. Used to carry a donor's static read.
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

// sbsdImport merges real-body donors from one store into another (--store, default the main store). It is ADDITIVE:
// each build is Put, so the target keeps everything it already learned and gains (or has overwritten) only the
// named builds — the way harvested family donors reach a server whose store the deploy does not replace after the
// first install (the deploy seeds the store once; later deploys leave data/ alone). --builds <id,id> limits it to
// those builds; empty imports every real-body build from the source (static-learned builds are skipped — the
// target re-learns those itself under the current jsrun).
func sbsdImport(dst *sbsd.Store, from, builds, staticFrom string) error {
	src, err := sbsd.OpenStore(from)
	if err != nil {
		return err
	}
	// The donor's STATIC READ must also be present for the server's pick_donor to use it as a same-family donor
	// when it auto-learns a NEW (un-harvested) build of the family — without it, pick_donor skips the donor and
	// falls back to an old one, which is what makes a rotated build's static fallback worse (11-13 plan, Part C).
	// Copy <staticFrom>/learned/<id> -> <sbsdStaticDir()>/learned/<id> for each imported build, additively.
	staticDst := filepath.Join(sbsdStaticDir(), "learned")
	copyStaticRead := func(id string) string {
		if staticFrom == "" {
			return ""
		}
		s := filepath.Join(staticFrom, "learned", id)
		if fi, err := os.Stat(s); err != nil || !fi.IsDir() {
			return " (no static read shipped)"
		}
		if err := copyTree(s, filepath.Join(staticDst, id)); err != nil {
			return " (static read copy failed: " + err.Error() + ")"
		}
		return " +static-read"
	}
	want := map[string]bool{}
	for _, id := range strings.Split(builds, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	all := src.Others("") // every build in the source store
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	n := 0
	for _, b := range all {
		if len(want) > 0 && !want[b.ID] {
			continue
		}
		if strings.HasPrefix(b.From, "static") {
			fmt.Printf("  skip %s (static-learned; the target re-learns it)\n", b.ID)
			continue
		}
		had, existed := dst.Get(b.ID)
		if err := dst.Put(b); err != nil {
			return err
		}
		verb := "added"
		if existed {
			verb = "overwrote"
			if strings.HasPrefix(had.From, "static") {
				verb = "replaced a static"
			}
		}
		hosts := make([]string, 0, len(b.Bases))
		for h := range b.Bases {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		fmt.Printf("  %s %s  ver=%s  pages=%v%s\n", verb, b.ID, b.Constants.Ver, hosts, copyStaticRead(b.ID))
		n++
	}
	fmt.Printf("imported %d real-body donor(s) from %s\n", n, from)
	return nil
}

// ---- learn -------------------------------------------------------------------------------------------------

type sbsdBuildSamples struct {
	script  string
	samples []sbsd.Sample
	from    string
	via     []string // per sample: the solver's host, or "browser"
}

// sbsdLearnPath learns from one HAR, or — when path is a directory — from every bypass arm under it
// (`<dir>/*bypass*/sbsd.har`, as `flow --save-sensors` writes). Seeding the store with the real family bodies of
// a run is how the static learner gets a SAME-FAMILY donor, so a new build of the family carries its device
// signals re-encoded into the new build's codes (11-12 plan, Part B: works like the providers' harvested pools).
// Only bypass arms are taken — an `ours` body is this repo's own output, not a real device, so it must never
// become a donor (pick_donor would then pair a new build onto our own template).
func sbsdLearnPath(st *sbsd.Store, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return sbsdLearnHar(st, path)
	}
	hars, _ := filepath.Glob(filepath.Join(path, "*bypass*", "sbsd.har"))
	if len(hars) == 0 { // a single flow's own dir, or a dir of hars
		hars, _ = filepath.Glob(filepath.Join(path, "sbsd.har"))
	}
	if len(hars) == 0 {
		return fmt.Errorf("%s: no bypass sbsd.har found (looked for */sbsd.har under *bypass* arms)", path)
	}
	sort.Strings(hars)
	var firstErr error
	learned := 0
	for _, h := range hars {
		fmt.Printf("== %s\n", h)
		if err := sbsdLearnHar(st, h); err != nil {
			fmt.Printf("  %v\n", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		learned++
	}
	fmt.Printf("learned real-body donors from %d of %d bypass arm(s) in %s\n", learned, len(hars), path)
	if learned == 0 {
		return firstErr
	}
	return nil
}

func sbsdLearnHar(st *sbsd.Store, path string) error {
	builds, err := harSbsdSamples(path)
	if err != nil {
		return err
	}
	if len(builds) == 0 {
		return fmt.Errorf("%s: no SBSD body found (a POST of {\"body\":...} to a script path, or a solver call with script_url and a body)", path)
	}
	ids := make([]string, 0, len(builds))
	for id := range builds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	failed := 0
	for _, id := range ids {
		b := builds[id]
		fmt.Printf("build %s  %d bytes  %d real bod%s\n", id, len(b.script), len(b.samples), map[bool]string{true: "y", false: "ies"}[len(b.samples) == 1])
		built, err := sbsd.LearnBuild(b.script, b.samples, b.from, time.Now())
		if err != nil {
			fmt.Printf("  NOT LEARNED: %v\n", err)
			failed++
			continue
		}
		if err := st.Put(built); err != nil {
			return err
		}
		fmt.Printf("  transposeSeed=%d  ver=%s  signals prefix %q  -> %s\n", built.Constants.TransposeSeed, built.Constants.Ver, built.Constants.SignalsPrefix, sbsdStorePath())
		if !built.Settled() {
			fmt.Printf("  seed NOT certain: lookalikes %v decode these bodies too (rungs that change the piece count are refused until a body with another count settles it)\n", built.AltSeeds)
		}
	}
	if failed == len(ids) {
		return errors.New("no build could be learned")
	}
	return nil
}

// harSbsdSamples collects, per script build, the real bodies of a flow together with the script URL each was
// made for.
func harSbsdSamples(path string) (map[string]*sbsdBuildSamples, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var h harFile
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	entries := h.Log.Entries
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].StartedDateTime < entries[j].StartedDateTime })

	hostPath := func(raw string) (string, *url.URL) {
		u, err := url.Parse(raw)
		if err != nil {
			return "", nil
		}
		return u.Host + u.Path, u
	}
	type got struct{ url, text string }
	latest := map[string]got{} // newest GET of each path that carries v=
	out := map[string]*sbsdBuildSamples{}
	add := func(script, scriptURL, body, from, via string) {
		if script == "" || scriptURL == "" || body == "" {
			return
		}
		id := sbsd.BuildID(script)
		b := out[id]
		if b == nil {
			b = &sbsdBuildSamples{script: script, from: from}
			out[id] = b
		}
		b.samples = append(b.samples, sbsd.Sample{ScriptURL: scriptURL, Body: body})
		b.via = append(b.via, via)
	}

	for _, e := range entries {
		hp, u := hostPath(e.Request.URL)
		if u == nil {
			continue
		}
		reqBody := harBody(e.Request.PostData.Text)
		switch {
		case e.Request.Method == "GET" && u.Query().Get("v") != "":
			if txt := harText(e.Response.Content.Text, e.Response.Content.Encoding); txt != "" {
				latest[hp] = got{e.Request.URL, txt}
			}
		case e.Request.Method == "POST" && strings.HasPrefix(reqBody, "{"):
			var m map[string]json.RawMessage
			if json.Unmarshal([]byte(reqBody), &m) != nil {
				continue
			}
			if b, ok := m["body"]; ok && len(m) == 1 { // a browser's SBSD post
				var body string
				if json.Unmarshal(b, &body) != nil {
					continue
				}
				if g, ok := latest[hp]; ok {
					add(g.text, g.url, body, path+" (browser post)", "browser")
				}
				continue
			}
			// a solver call: {script_url, script?, ...} -> {body}
			var req struct {
				ScriptURL string `json:"script_url"`
				Script    string `json:"script"`
			}
			json.Unmarshal([]byte(reqBody), &req)
			if req.ScriptURL == "" {
				continue
			}
			var resp struct {
				Body string `json:"body"`
				Data struct {
					Body string `json:"body"`
				} `json:"data"`
			}
			json.Unmarshal([]byte(harText(e.Response.Content.Text, e.Response.Content.Encoding)), &resp)
			body := resp.Body
			if body == "" {
				body = resp.Data.Body
			}
			script := ""
			if req.Script != "" {
				if b, err := base64.StdEncoding.DecodeString(req.Script); err == nil {
					script = string(b)
				} else {
					script = req.Script
				}
			} else if shp, _ := hostPath(req.ScriptURL); shp != "" {
				script = latest[shp].text
			}
			add(script, req.ScriptURL, body, path+" (solver call)", u.Host)
		}
	}
	return out, nil
}

// ---- ladder ------------------------------------------------------------------------------------------------

func sbsdLadder(st *sbsd.Store, scriptFile, scriptURL, level string) error {
	raw, err := os.ReadFile(scriptFile)
	if err != nil {
		return err
	}
	id := sbsd.BuildID(string(raw))
	b, ok := st.Get(id)
	if !ok {
		return fmt.Errorf("build %s is not learned yet — run `gofast sbsd learn --har <a flow with a real body of this build>` first", id)
	}
	postURL, err := sbsd.PostURL(scriptURL)
	if err != nil {
		return err
	}
	levels := []sbsd.Level{sbsd.LevelReplay, sbsd.LevelFresh, sbsd.LevelFewer, sbsd.LevelScrambled, sbsd.LevelRenamed}
	if level != "all" {
		var n int
		if _, err := fmt.Sscanf(level, "%d", &n); err != nil || n < 0 || n > 4 {
			return fmt.Errorf("--level wants 0..4 or all, got %q", level)
		}
		levels = levels[n : n+1]
	}
	now := time.Now()
	for _, l := range levels {
		body, err := sbsdMakeBody(st, b, scriptURL, "", flowUA, l, now)
		if err != nil {
			fmt.Fprintf(os.Stderr, "level %d (%s): %v\n", int(l), l, err)
			continue
		}
		out, _ := json.Marshal(map[string]any{"level": int(l), "name": l.String(), "build": id, "postUrl": postURL, "body": body})
		fmt.Println(string(out))
	}
	return nil
}

// ---- inspect -----------------------------------------------------------------------------------------------

// sbsdInspectHar decodes every real body of a flow under its build's learned constants and reports what the
// bodies are (first or later post) and which signals differ from one body to the next — the fields a generator
// has to vary per call, as opposed to the ones that are fixed for a build.
func sbsdInspectHar(st *sbsd.Store, path string) error {
	builds, err := harSbsdSamples(path)
	if err != nil {
		return err
	}
	for id, bs := range builds {
		b, ok := st.Get(id)
		if !ok {
			learned, err := sbsd.LearnBuild(bs.script, bs.samples, bs.from, time.Now())
			if err != nil {
				fmt.Printf("build %s: not learned: %v\n", id, err)
				continue
			}
			if err := st.Put(learned); err != nil {
				return err
			}
			b = learned
		}
		fmt.Printf("build %s  seed %d  ver %s  %d bodies\n", id, b.Constants.TransposeSeed, b.Constants.Ver, len(bs.samples))
		vals := map[string]map[string]int{}
		var firsts, laters int
		for i, s := range bs.samples {
			cs, err := sbsd.CipherSeed(s.ScriptURL)
			if err != nil {
				return err
			}
			plain, err := sbsd.Decode(s.Body, cs, b.Constants.TransposeSeed)
			if err != nil {
				fmt.Printf("  body %2d: does not decode: %v\n", i, err)
				continue
			}
			sh, err := sbsd.CheckShape(plain)
			if err != nil {
				fmt.Printf("  body %2d: shape: %v\n", i, err)
				continue
			}
			if !sh.First {
				laters++
				fmt.Printf("  body %2d: LATER post (s=t), %d chars\n", i, len(plain))
				continue
			}
			firsts++
			fp, err := sbsd.ParseFirstPost(plain)
			if err != nil {
				return err
			}
			for _, kv := range fp.Signals {
				if vals[kv.Key] == nil {
					vals[kv.Key] = map[string]int{}
				}
				vals[kv.Key][string(kv.Raw)]++
			}
		}
		fmt.Printf("  first posts: %d, later posts: %d\n", firsts, laters)
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		varying := 0
		for _, k := range keys {
			if len(vals[k]) > 1 {
				varying++
				ex := make([]string, 0, 3)
				for v := range vals[k] {
					if len(ex) < 3 {
						ex = append(ex, short(v, 28))
					}
				}
				fmt.Printf("  varies %s  (%d distinct of %d)  e.g. %s\n", k, len(vals[k]), firsts, strings.Join(ex, " | "))
			}
		}
		fmt.Printf("  %d of %d signals vary across the first posts\n", varying, len(keys))
	}
	return nil
}

// ---- check -------------------------------------------------------------------------------------------------

// sbsdCheckHar says WHO produced the SBSD bodies a flow actually posted, and what the edge answered. A flow in which
// the client still posts a provider's body proves nothing about bodies made here (2026-10-01: three runs of the
// ladder were posted with bypass.fast's bodies while this server's were generated and dropped).
func sbsdCheckHar(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var h harFile
	if err := json.Unmarshal(raw, &h); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// who answered the solver calls: a provider (bypass.fast, hyper) or this repo's own /sbsd-experiment
	provider, local := map[string]bool{}, map[string]bool{}
	localName := map[string]string{} // posted body -> what /sbsd-experiment said it was
	for _, e := range h.Log.Entries {
		if e.Request.Method != "POST" {
			continue
		}
		var req struct {
			ScriptURL string `json:"script_url"`
		}
		if json.Unmarshal([]byte(harBody(e.Request.PostData.Text)), &req) != nil || req.ScriptURL == "" {
			continue
		}
		var resp struct {
			Body      string `json:"body"`
			LevelName string `json:"levelName"`
		}
		json.Unmarshal([]byte(harText(e.Response.Content.Text, e.Response.Content.Encoding)), &resp)
		if resp.Body == "" {
			continue
		}
		localName[resp.Body] = resp.LevelName
		if u, err := url.Parse(e.Request.URL); err == nil && (strings.Contains(u.Host, "localhost") || strings.Contains(u.Host, "127.0.0.1")) {
			local[resp.Body] = true
		} else {
			provider[resp.Body] = true
		}
	}
	var fromProvider, fromLocal, unknown int
	status := map[int]int{}
	var perPost []string
	var bmsc []string // the state `bm_sc` moves to after the POST that carries ?t= (2 = accepted, 3 = rejected)
	for _, e := range h.Log.Entries {
		if e.Request.Method != "POST" {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(harBody(e.Request.PostData.Text)), &m) != nil || len(m) != 1 {
			continue
		}
		var body string
		if b, ok := m["body"]; !ok || json.Unmarshal(b, &body) != nil {
			continue
		}
		switch {
		case provider[body]:
			fromProvider++
		case local[body]:
			fromLocal++
		default:
			unknown++
		}
		status[e.Response.Status]++
		{ // the per-POST verdict: an accepted body makes the edge answer with a LONGER bm_s than a rejected one
			bmsLen, who := -1, "provider"
			for _, hd := range e.Response.Headers {
				if strings.EqualFold(hd.Name, "set-cookie") && strings.HasPrefix(hd.Value, "bm_s=") {
					bmsLen = len(strings.SplitN(hd.Value, ";", 2)[0]) - len("bm_s=")
				}
			}
			if n, ok := localName[body]; ok {
				who = n
			}
			if u, err := url.Parse(e.Request.URL); err == nil {
				q := ""
				if u.Query().Get("t") != "" {
					q = "?t"
				}
				perPost = append(perPost, fmt.Sprintf("  %-6s %-40s bm_s=%d", strings.Split(u.Host, ".")[0]+q, who, bmsLen))
			}
		}
		if u, err := url.Parse(e.Request.URL); err == nil && u.Query().Get("t") != "" {
			for _, hd := range e.Response.Headers {
				if strings.EqualFold(hd.Name, "set-cookie") && strings.HasPrefix(hd.Value, "bm_sc=") {
					bmsc = append(bmsc, strings.SplitN(strings.TrimPrefix(hd.Value, "bm_sc="), "~", 2)[0])
				}
			}
		}
	}
	fmt.Printf("%s: %d SBSD posts — %d are a PROVIDER's body (byte-identical to a bypass/hyper answer in this HAR), %d are this repo's /sbsd-experiment, %d from neither\n",
		path, fromProvider+fromLocal+unknown, fromProvider, fromLocal, unknown)
	fmt.Printf("  edge answers: %v\n", status)
	fmt.Println("  per POST (bm_s length: accepted bodies get the LONGER value — 1128/1132 vs 1120/1124 so far; none at all on a rejected ?t= POST):")
	for _, l := range perPost {
		fmt.Println(l)
	}
	fmt.Printf("  bm_sc after the ?t= post: %v   (2 = accepted, 3 = REJECTED; a browser and bypass.fast get 2, then 4 after the next page)\n", bmsc)
	if fromLocal == 0 && fromProvider > 0 {
		fmt.Println("  => every posted body is a provider's: this flow does NOT test bodies made by gofast")
	}
	return nil
}
