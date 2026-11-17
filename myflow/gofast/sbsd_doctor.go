package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/sbsd"
)

// Tools for a new SBSD build that fails to learn (the loop of 10-26/27: 0f79, d7b9, the checksum seed):
//
//	gofast sbsd pull <build>     download the build's folder (script, reads, node values) from the hosted server
//	                             (AKM_REMOTE, AKM_ADMIN_TOKEN) into sbsdstatic/learned/<build>/
//	gofast sbsd doctor <build>   replay the whole static learn on that folder, step by step, plus the checksum
//	                             oracle on the template it makes; the first failing step is named with a hint
//	gofast sbsd regress          re-read every learned build with the current jsrun/ and compare each signal's
//	                             write site and features with the stored read: a fix for one build must not move others
//	gofast sbsd reference <b>... real bodies of the build from bypass.fast (current Chrome), as its reference
//	                             template; --push hands them to the hosted store (sbsd_reference.go)
//
// The server side is GET /debug/sbsd/<build>.zip (admin or this machine), linked from a failed attempt's drawer.

var sbsdBuildRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

func sbsdLearnedDir(id string) string { return filepath.Join(sbsdStaticDir(), "learned", id) }

// handleSbsdBundle serves a learned build's folder as a zip (the reads, not the doctor's scratch copy).
var handleSbsdBundle = sbsdBundleHandler(sbsdLearnedDir)

func sbsdBundleHandler(dirOf func(id string) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { sbsdServeBundle(w, r, dirOf) }
}

func sbsdServeBundle(w http.ResponseWriter, r *http.Request, dirOf func(id string) string) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/debug/sbsd/"), ".zip")
	if !sbsdBuildRe.MatchString(id) {
		http.Error(w, "want /debug/sbsd/<12 hex build id>.zip", http.StatusBadRequest)
		return
	}
	dir := dirOf(id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, "no learned folder for build "+id, http.StatusNotFound)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// the build as the server serves it (stored.json): its templates, which a real body may have made (autolearn),
	// to compare with the folder's static one
	if st, err := openSbsdStore(""); err == nil {
		if b, ok := st.Get(id); ok {
			if raw, err := json.MarshalIndent(b, "", " "); err == nil {
				if f, err := zw.Create("stored.json"); err == nil {
					f.Write(raw)
				}
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		f, err := zw.Create(e.Name())
		if err == nil {
			_, err = f.Write(raw)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := zw.Close(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="sbsd_`+id+`.zip"`)
	w.Write(buf.Bytes())
}

// runSbsdTool runs the pull / doctor / regress subcommands; ok false: not one of them.
func runSbsdTool(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "devices":
		return true, runSbsdDevices(args[1:])
	case "wred-pool":
		return true, runSbsdWredPool(args[1:])
	case "pull", "doctor", "regress", "reference":
	default:
		return false, nil
	}
	fs := flag.NewFlagSet("sbsd "+args[0], flag.ContinueOnError)
	refN := fs.Int("n", 2, "real bodies to ask bypass.fast for (reference)")
	refPush := fs.Bool("push", false, "also hand them to the hosted server's /sbsd as learn (reference)")
	home := fs.String("home", "", `data folder (default: serve's, e.g. akm\data beside akm\gofast.exe)`)
	from := fs.String("from", "", "hosted server URL (pull; default AKM_REMOTE)")
	scriptURL := fs.String("url", "", "script URL (doctor; default: the folder's meta.json)")
	page := fs.String("page", "", "page URL (doctor; default: the script's origin + /)")
	bmSo := fs.String("sbsd-o", sbsdSampleBmSo, "bm_so cookie value for the checksum step (doctor)")
	ua := fs.String("ua", "", "user agent for the checksum step, as the app sends it (doctor; default node's)")
	// flags may follow the build id (`doctor <build> --url …`): parse, take one positional, parse the rest
	var pos []string
	for rest := args[1:]; ; {
		if err := fs.Parse(rest); err != nil {
			return true, err
		}
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	// the tools run the jsrun/ being edited: the launch folder's, when it has one (the repo), else the home's
	if config.Get("GOFAST_JSRUN") == "" {
		if abs, err := filepath.Abs("jsrun"); err == nil {
			if _, err := os.Stat(filepath.Join(abs, "sbsdstatic.js")); err == nil {
				os.Setenv("GOFAST_JSRUN", abs)
			}
		}
	}
	if *home != "" {
		abs, err := filepath.Abs(*home)
		if err != nil {
			return true, err
		}
		os.Setenv("GOFAST_HOME", abs)
		// the install's .env (AKM_REMOTE, AKM_ADMIN_TOKEN) sits beside its data folder: akm\.env for akm\data
		if env := filepath.Join(filepath.Dir(abs), ".env"); config.Get("AKM_ENV_FILE") == "" {
			if _, err := os.Stat(env); err == nil {
				os.Setenv("AKM_ENV_FILE", env)
			}
		}
	}
	h, _, err := enterServeHome()
	if err != nil {
		return true, err
	}
	fmt.Printf("home %s, jsrun %s\n", h, jsrunDirServe())
	if *from == "" {
		*from = config.Get("AKM_REMOTE")
	}
	switch args[0] {
	case "pull":
		if len(pos) != 1 {
			return true, fmt.Errorf("usage: gofast sbsd pull <build> [--from https://akm.example]")
		}
		return true, sbsdPull(*from, pos[0])
	case "doctor":
		if len(pos) != 1 {
			return true, fmt.Errorf("usage: gofast sbsd doctor <build|folder> [--url <script url>] [--page <url>] [--sbsd-o <bm_so>]")
		}
		return true, sbsdDoctor(pos[0], *scriptURL, *page, *bmSo, *ua)
	case "reference":
		if len(pos) == 0 {
			return true, fmt.Errorf("usage: gofast sbsd reference <build>... [--n 2] [--push] [--home akm\\data]")
		}
		return true, sbsdReference(*from, pos, *refN, *refPush)
	default:
		return true, sbsdRegress()
	}
}

// ---- pull --------------------------------------------------------------------------------------------------

func sbsdPull(from, id string) error {
	if from == "" {
		return fmt.Errorf("no server: pass --from or set AKM_REMOTE")
	}
	if !sbsdBuildRe.MatchString(id) {
		return fmt.Errorf("%q is not a build id (12 hex characters)", id)
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(from, "/")+"/debug/sbsd/"+id+".zip", nil)
	if err != nil {
		return err
	}
	if tok := config.Get("AKM_ADMIN_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %.200s", req.URL, resp.StatusCode, raw)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	dir := sbsdLearnedDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range zr.File {
		name := filepath.Base(f.Name) // flat folder; never a path out of it
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
		fmt.Printf("  %-12s %8d bytes\n", name, len(data))
	}
	abs, _ := filepath.Abs(dir)
	fmt.Printf("build %s -> %s\nnext: gofast sbsd doctor %s\n", id, abs, id)
	return nil
}

// ---- doctor ------------------------------------------------------------------------------------------------

// a bm_so of the real shape (hex~YAAQ…~n): the checksum step only needs one the script can read
const sbsdSampleBmSo = "7E8BCD69D1A8B023BBEBC32FF5E274E04120E3ADD6FCA926606B3795715DA0AA~YAAQPyEVAliXuDuhAQAAH3s7Sgmwvc8UFyHjTFMl5cMMiyBDSFmfXdxIq8SsBZfdwgI2lkk8lfz8WhCVj61qw~2"

// sbsdHints maps a failure's text to where the fix usually is (each from a build that failed that way).
var sbsdHints = []struct{ match, hint string }{
	{"have no source", "the donor match missed signals. \"name array the reader dropped\": a decoder trap garbled strings, see sbsdstatic.js 2a/traps (d7b9). \"pair … no donor\": a new signal, map it in sbsdtemplate.py"},
	{"bodies named", "a rotating test points at a name that is no function in its VM program: sbsdstatic.js vmFunctionStrings / calledBinding (0f79)"},
	{"opcode not in the reference table", "the rotating test uses opcodes the evaluator lacks; node's value is used when the test reads nothing of the browser (sbsdtemplate.py node_values)"},
	{"reads the browser", "a rotating test the evaluator cannot run reads the browser, so node's value is no stand-in: teach sbsdeval.py its opcodes"},
	{"another shape than the script sends", "a signal's value is a list or object in this build where the donor has a plain value: build it from its parts in sbsdtemplate.py (nested_signals / node_tests, 66e9's array, f2b6's object)"},
	{"sent plain, the build encodes", "the template builder did not encode device values: sbsdstatic.js valueEncoders (encoders/roots) and sbsdtemplate.py Encoding"},
	{"in words where the build answers in codes", "test answers were not turned into the build's codes: sbsdtemplate.py restyle (codes_of / node fallback)"},
	{"seed hash", "the checksum oracle: sbsdrun.js swapInTemplate / setCv hook (the store the hash lists)"},
	{"Cd=", "an environment test failed in node's mock: add what it probed to sbsdrun.js's browser surface"},
	{"no node post decodes", "constants: node's posts did not decode, so the cipher or the mock changed (sbsdrun.js, sbsd/cipher)"},
	{"section0", "the static reader could not find the build's VM programs (sbsdvm.js)"},
}

func sbsdHint(err error) string {
	for _, h := range sbsdHints {
		if strings.Contains(err.Error(), h.match) {
			return h.hint
		}
	}
	return ""
}

func sbsdDoctor(arg, scriptURL, page, bmSo, ua string) error {
	dir := arg
	if st, err := os.Stat(arg); err != nil || !st.IsDir() {
		dir = sbsdLearnedDir(arg)
	}
	script, err := os.ReadFile(filepath.Join(dir, "script.js"))
	if err != nil {
		return fmt.Errorf("%w (gofast sbsd pull <build> fetches a server's folder)", err)
	}
	if scriptURL == "" {
		var meta struct {
			ScriptURL string `json:"scriptUrl"`
		}
		if raw, err := os.ReadFile(filepath.Join(dir, sbsdMeta)); err == nil {
			json.Unmarshal(raw, &meta)
		}
		if scriptURL = meta.ScriptURL; scriptURL == "" {
			return fmt.Errorf("%s has no %s (learned before 10-27): pass --url <the script's URL with ?v=…>", dir, sbsdMeta)
		}
	}
	if page == "" {
		page = "https://" + sbsd.HostOf(scriptURL) + "/"
	}
	id := sbsd.BuildID(string(script))
	work := filepath.Join(dir, "doctor") // a scratch copy: the folder's own reads stay as the server made them
	os.RemoveAll(work)
	fmt.Printf("build %s  script %d bytes\n  url  %s\n  work %s\n\n", id, len(script), scriptURL, work)

	ok := true
	stage := func(name string, took time.Duration, err error) {
		mark := "ok  "
		if err != nil {
			mark, ok = "FAIL", false
		}
		fmt.Printf("%s %-17s %6.1fs", mark, name, took.Seconds())
		if err != nil {
			fmt.Printf("  %v", err)
			if h := sbsdHint(err); h != "" {
				fmt.Printf("\n     hint: %s", h)
			}
		}
		fmt.Println()
		if name == "static read" && err == nil {
			sbsdStaticSummary(filepath.Join(work, "static.json"))
		}
	}
	b, err := sbsdLearnStaticIn(work, script, scriptURL, stage)
	if err != nil {
		if ok { // failed outside a step (I/O)
			return err
		}
		return fmt.Errorf("doctor: build %s does not learn", id)
	}
	t := time.Now()
	var ferr error
	if problems := sbsdFormatProblems(work, b); len(problems) > 0 {
		ferr = fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	stage("format", time.Since(t), ferr)
	t = time.Now()
	bodyUA := ua
	if bodyUA == "" {
		bodyUA = flowUA
	}
	body, err := sbsdMakeBody(nil, b, scriptURL, page, bodyUA, sbsd.LevelFresh, time.Now())
	var info sbsdCfi
	if err == nil {
		_, info, err = sbsdFixChecksums(script, scriptURL, page, ua, bmSo, body, b.Constants.TransposeSeed)
	}
	stage("checksums", time.Since(t), err)
	if err != nil {
		return fmt.Errorf("doctor: build %s learns, but its checksums fail", id)
	}
	fmt.Printf("     chain1 %s=%s chain2 %s=%s epoch %s", info.Chain1Key, info.Chain1, info.Chain2Key, info.Chain2, info.EpochKey)
	for _, w := range info.Warnings {
		fmt.Printf("\n     warning: %s", w)
	}
	if ferr != nil {
		return fmt.Errorf("\ndoctor: build %s learns, but its template's format is wrong", id)
	}
	fmt.Printf("\n\nbuild %s: every step passes (ver %s, seed %d, pages %d). Run `gofast sbsd regress` before deploying a fix.\n",
		id, b.Constants.Ver, b.Constants.TransposeSeed, len(b.Bases))
	return nil
}

// sbsdStaticSummary prints the static read's health: decoder failures and name arrays it had to drop are the
// early sign of a decoder trap (d7b9: 17 names garbled, reported later as "no source").
func sbsdStaticSummary(path string) {
	h, err := readStaticHealth(path)
	if err != nil {
		fmt.Printf("     static read: %v\n", err)
		return
	}
	enc := "values plain"
	if h.Encodes {
		enc = fmt.Sprintf("values encoded (page %s, worker %s)", h.shift(h.Encoders.Page), h.shift(h.Encoders.Worker))
	}
	fmt.Printf("     %d names (%s), %d strings decoded, %d failed, %d traps skipped, %d selectors folded, %d VM programs, %s\n",
		len(h.Names), h.Prefix, h.Decoded, h.Failed, h.Traps, h.Opaque, len(h.Programs), enc)
	for i, a := range h.Dropped {
		if i == 3 {
			fmt.Printf("     … %d dropped name arrays in all\n", len(h.Dropped))
			break
		}
		fmt.Printf("     DROPPED name array (a name in it did not decode?): %.160s\n", a)
	}
}

// ---- regress -----------------------------------------------------------------------------------------------

func sbsdRegress() error {
	dirs, _ := filepath.Glob(filepath.Join(sbsdStaticDir(), "learned", "*", "static.json"))
	sort.Strings(dirs)
	type result struct {
		id   string
		diff []string
		err  error
	}
	results := make([]result, len(dirs))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, f := range dirs {
		dir := filepath.Dir(f)
		results[i].id = filepath.Base(dir)
		if _, err := os.Stat(filepath.Join(dir, "script.js")); err != nil {
			results[i].err = fmt.Errorf("no script.js")
			continue
		}
		wg.Add(1)
		go func(i int, dir string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i].diff, results[i].err = sbsdRereadDiff(dir)
		}(i, dir)
	}
	wg.Wait()
	moved := 0
	for _, r := range results {
		switch {
		case r.err != nil:
			fmt.Printf("%s  error: %v\n", r.id, r.err)
		case len(r.diff) == 0:
			fmt.Printf("%s  same\n", r.id)
		default:
			moved++
			fmt.Printf("%s  CHANGED (%d signals)\n", r.id, len(r.diff))
			for _, l := range r.diff[:min(len(r.diff), 8)] {
				fmt.Printf("     %.220s\n", l)
			}
			if len(r.diff) > 8 {
				fmt.Printf("     …\n")
			}
		}
	}
	fmt.Printf("\n%d builds, %d read differently with the current jsrun/ (check each change is the intended one)\n", len(results), moved)
	return nil
}

// sbsdRereadDiff re-reads a learned build's script and returns the signal lines that differ from its stored read
// ("- " stored, "+ " now).
func sbsdRereadDiff(dir string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "gofast-regress-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	script, _ := filepath.Abs(filepath.Join(dir, "script.js"))
	out := filepath.Join(tmp, "static.json")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := runJsrun(ctx, "sbsdstatic.js", nil, script, out); err != nil {
		return nil, err
	}
	old, err := sbsdReadSignature(filepath.Join(dir, "static.json"))
	if err != nil {
		return nil, err
	}
	now, err := sbsdReadSignature(out)
	if err != nil {
		return nil, err
	}
	var diff []string
	all := map[string]bool{}
	for n := range old {
		all[n] = true
	}
	for n := range now {
		all[n] = true
	}
	for n := range all {
		o, w := old[n], now[n]
		var parts []string
		switch {
		case o == nil:
			parts = append(parts, "new signal")
		case w == nil:
			parts = append(parts, "GONE")
		}
		if p := setDiff("site", o.sites(), w.sites()); p != "" {
			parts = append(parts, p)
		}
		if p := setDiff("features", o.feats(), w.feats()); p != "" {
			parts = append(parts, p)
		}
		if len(parts) > 0 {
			diff = append(diff, n+": "+strings.Join(parts, "; "))
		}
	}
	sort.Strings(diff)
	return diff, nil
}

// sbsdSignal is what of one signal a static read reports that matters downstream: its write sites (kind + the
// expression) and the features found there.
type sbsdSignal struct{ site, feat map[string]bool }

func (s *sbsdSignal) sites() map[string]bool {
	if s == nil {
		return nil
	}
	return s.site
}

func (s *sbsdSignal) feats() map[string]bool {
	if s == nil {
		return nil
	}
	return s.feat
}

// setDiff says what was taken out of and put into a set ("" when nothing): `features -VM#1/2 -VMS:ROTATING +x`.
func setDiff(label string, old, now map[string]bool) string {
	var out []string
	for k := range old {
		if !now[k] {
			out = append(out, "-"+k)
		}
	}
	for k := range now {
		if !old[k] {
			out = append(out, "+"+k)
		}
	}
	if len(out) == 0 {
		return ""
	}
	sort.Slice(out, func(i, j int) bool { return out[i][1:] < out[j][1:] })
	for i, s := range out { // garbled decoder strings carry control characters
		out[i] = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return '?'
			}
			return r
		}, s)
	}
	if len(out) > 8 {
		out = append(out[:8], fmt.Sprintf("… %d in all", len(out)))
	}
	return label + " " + strings.Join(out, " ")
}

// sbsdReadSignature reads a static read's signals by name. A name in `names` without a write site still counts
// (with no sites), so a name that stops decoding shows as GONE.
func sbsdReadSignature(path string) (map[string]*sbsdSignal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	type item struct {
		Name     string   `json:"name"`
		Expr     string   `json:"expr"`
		Features []string `json:"features"`
	}
	var s struct {
		Names  []string `json:"names"`
		Direct []item   `json:"direct"`
		Pairs  []struct {
			Items []item `json:"items"`
		} `json:"pairs"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Error != "" {
		return nil, fmt.Errorf("%.200s", s.Error)
	}
	sig := map[string]*sbsdSignal{}
	get := func(n string) *sbsdSignal {
		if sig[n] == nil {
			sig[n] = &sbsdSignal{site: map[string]bool{}, feat: map[string]bool{}}
		}
		return sig[n]
	}
	for _, n := range s.Names {
		get(n)
	}
	add := func(kind string, it item) {
		g := get(it.Name)
		g.site[kind+" "+it.Expr] = true
		for _, f := range it.Features {
			g.feat[f] = true
		}
	}
	for _, it := range s.Direct {
		add("direct", it)
	}
	for _, p := range s.Pairs {
		for _, it := range p.Items {
			add("pair", it)
		}
	}
	return sig, nil
}
