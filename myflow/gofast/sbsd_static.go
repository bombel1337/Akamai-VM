package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gofast/akamai/config"
	"gofast/akamai/proc"
	"gofast/sbsd"
)

// Plan v5 S4: learn a new SBSD build from its script alone — no provider, no browser.
//
//   constants  node runs the build's script (jsrun/sbsdrun.js, as for the checksums): its first post, encrypted with the
//              true transpose seed, and the plaintext it encrypted (the oracle's tap) leave exactly one seed; `ver` and
//              the signal prefix are read from that plaintext.
//   template   jsrun/sbsdvm.js (the VM's handlers and programs) + jsrun/sbsdstatic.js (the 120 signal names and what
//              each one reads) on the script, then jsrun/sbsdtemplate.py: names in the build's order, values from a
//              stored build's REAL template mapped by meaning (the donor: a real device on the same page), the 3 rotating
//              VM tests computed from their code on the donor's browser and the page, ver the build's own.
//
// Offline check (RE_STATE 10-19 S4): rebuilt from another build's template, the 14 templated builds agree with their
// real templates on 1421 of the 1422 device-independent signals (the 1: 79f7's own template is wrong there).
//
// On by default for unknown builds (GOFAST_SBSD_STATIC=0 turns it off): a build already in the static store is
// taken from there, else learned and kept in the main store. A build that cannot be read answers 422 naming why,
// unless GOFAST_SBSD_AUTOLEARN=1 is also set, in which case bypass.fast learns it as before (logged).
//
// Files: sbsdstatic/<build>.json are the static reads of the stored builds (the donors; a build learned from the
// provider gets its own in the background), sbsdstatic/vm/<ref>.json the reference build's VM dump (opcode numbering
// of the evaluator), sbsdstatic/learned/<build>/ the reads of statically learned builds (to add a page later).

const sbsdStaticRef = "3ee9ac728d6f"

// sbsdStaticOn: static learning of unknown builds is the default since S5 (10-19: 3 new builds, 37/37 lookups);
// GOFAST_SBSD_STATIC=0 turns it off.
func sbsdStaticOn() bool { return config.Get("GOFAST_SBSD_STATIC") != "0" }

func sbsdStaticDir() string {
	if v := config.Get("GOFAST_SBSD_STATIC_DIR"); v != "" {
		return v
	}
	return "sbsdstatic"
}

func sbsdPython() string {
	if v := config.Get("GOFAST_PYTHON"); v != "" {
		return v
	}
	return "python"
}

// The static store: builds learned statically for the S5 A/B (request `template: "static"`), kept apart from the
// main store so the same build keeps its bypass-learned template there for the control arm.
func openSbsdStaticStore() (*sbsd.Store, error) {
	p := config.Get("GOFAST_SBSD_STATIC_BUILDS")
	if p == "" {
		p = "sbsd_builds_static.json"
	}
	return openSharedStore(p)
}

// sbsdStaticMu serialises static learning per process: concurrent requests for one new build wait for the first.
var sbsdStaticMu sync.Mutex

// runJsrun runs a node tool of jsrun/ with args and extra environment.
func runJsrun(ctx context.Context, tool string, env []string, args ...string) error {
	p, err := filepath.Abs(filepath.Join(jsrunDirServe(), tool))
	if err != nil {
		return err
	}
	cmd := proc.Hidden(exec.CommandContext(ctx, "node", append([]string{p}, args...)...))
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = nil
	started := time.Now()
	if err := cmd.Run(); err != nil {
		// a tool the deadline killed says so: on Windows the kill is TerminateProcess(…, 1), which reads as a plain
		// "exit status 1" with nothing on stderr (c330, 11-08: sbsdstatic.js looping in the outer scope)
		if ctx.Err() != nil {
			return fmt.Errorf("%s: timed out after %s (%v): %s", tool, time.Since(started).Round(time.Second), ctx.Err(), stderrTail(stderr.String()))
		}
		return fmt.Errorf("%s: %w: %s", tool, err, stderrTail(stderr.String()))
	}
	return nil
}

// sbsdStaticRead runs sbsdvm.js and sbsdstatic.js on a script into dir (vm.json, static.json), in parallel.
func sbsdStaticRead(ctx context.Context, scriptFile, dir string) error {
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs[0] = runJsrun(ctx, "sbsdvm.js", []string{"SBSDVM_WAIT_MS=3000"}, scriptFile, filepath.Join(dir, "vm.json"))
	}()
	go func() {
		defer wg.Done()
		errs[1] = runJsrun(ctx, "sbsdstatic.js", nil, scriptFile, filepath.Join(dir, "static.json"))
	}()
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// sbsdConstantsByNode reads a build's constants off node's own first post: the one transpose seed under which the
// post decodes to a plaintext the script encrypted. It also returns that post's signals: the script's own values,
// which stand in for a rotating test the emulator cannot run when the test reads nothing of the browser.
func sbsdConstantsByNode(script []byte, scriptURL string) (sbsd.Constants, map[string]json.RawMessage, error) {
	line, err := runSbsdOracle(script, "", "SBSD_URL="+scriptURL, "SBSD_FULL=1")
	if err != nil {
		return sbsd.Constants{}, nil, err
	}
	var res struct {
		Posts []struct {
			Body string `json:"body"`
		} `json:"posts"`
		Taps []struct {
			Full string `json:"full"`
		} `json:"taps"`
	}
	if err := json.Unmarshal(line, &res); err != nil {
		return sbsd.Constants{}, nil, fmt.Errorf("oracle output: %w", err)
	}
	plains := map[string]bool{}
	for _, t := range res.Taps {
		if strings.HasPrefix(t.Full, `{"ver":"`) {
			plains[t.Full] = true
		}
	}
	for _, p := range res.Posts {
		var wire struct {
			Body string `json:"body"`
		}
		if json.Unmarshal([]byte(p.Body), &wire) != nil || wire.Body == "" {
			continue
		}
		seeds, decoded, err := sbsd.LearnCandidates(scriptURL, wire.Body)
		if err != nil {
			continue
		}
		var hit []int
		var plain string
		for i, s := range seeds {
			if plains[decoded[i]] {
				hit = append(hit, s)
				plain = decoded[i]
			}
		}
		if len(hit) != 1 {
			continue
		}
		var doc struct {
			Ver     string                     `json:"ver"`
			Signals map[string]json.RawMessage `json:"signals"`
		}
		if err := json.Unmarshal([]byte(plain), &doc); err != nil || doc.Ver == "" {
			return sbsd.Constants{}, nil, fmt.Errorf("node's first post has no ver")
		}
		c := sbsd.Constants{TransposeSeed: hit[0], Ver: doc.Ver}
		for k := range doc.Signals {
			c.SignalsPrefix = k[:2]
			break
		}
		return c, doc.Signals, nil
	}
	return sbsd.Constants{}, nil, fmt.Errorf("no node post decodes under exactly one seed to a plaintext the script encrypted (%d posts, %d plaintexts)", len(res.Posts), len(plains))
}

// sbsdNodeSignals is where a learned build keeps node's signal values, beside its static read.
const sbsdNodeSignals = "node.json"

// stderrTail is what a failed tool said went wrong. Python and node print the reason LAST, after the
// traceback: the last line ("ValueError: …") leads, then the frame that raised it, so any cut a caller makes
// to the end still keeps the reason.
func stderrTail(s string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" && strings.Trim(l, "^~ ") != "" { // drop the ^^^^ marker lines
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	// the reason gets most of the room: the frames only say where (10-27: a long reason lost its end to them)
	out := cut(lines[len(lines)-1], 600)
	if len(lines) > 1 {
		ctx := strings.Join(lines[max(0, len(lines)-4):len(lines)-1], " | ")
		out += " [at: " + cut(ctx, 200) + "]"
	}
	return out
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// sbsdStaticTemplates runs sbsdtemplate.py on a build's static read: the template of host (and, with allHosts, of
// every other page the donor has one for).
func sbsdStaticTemplates(ctx context.Context, readDir, ver, host string, allHosts bool) (map[string]string, string, error) {
	sd, err := filepath.Abs(sbsdStaticDir())
	if err != nil {
		return nil, "", err
	}
	tool, err := filepath.Abs(filepath.Join(jsrunDirServe(), "sbsdtemplate.py"))
	if err != nil {
		return nil, "", err
	}
	store, err := filepath.Abs(sbsdStorePath())
	if err != nil {
		return nil, "", err
	}
	out := filepath.Join(readDir, "template.json")
	args := []string{tool, "build", "--static", filepath.Join(readDir, "static.json"), "--vm", filepath.Join(readDir, "vm.json"),
		"--ver", ver, "--host", host, "--donors", sd, "--refvm", filepath.Join(sd, "vm", sbsdStaticRef+".json"),
		"--store", store, "--out", out}
	if allHosts {
		args = append(args, "--all-hosts")
	}
	// never the build's own real template (the main store may hold it: the A/B control arm)
	args = append(args, "--exclude", filepath.Base(readDir))
	node := filepath.Join(readDir, sbsdNodeSignals)
	if _, err := os.Stat(node); err == nil {
		args = append(args, "--node", node)
	}
	if ex := config.Get("GOFAST_SBSD_STATIC_EXCLUDE"); ex != "" { // tests: rebuild a stored build without itself
		for _, e := range strings.Split(ex, ",") {
			args = append(args, "--exclude", e)
		}
	}
	cmd := proc.Hidden(exec.CommandContext(ctx, sbsdPython(), args...)) // every path is absolute: cwd does not matter
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, "", fmt.Errorf("sbsdtemplate.py: %w: %s", err, stderrTail(stderr.String()))
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		return nil, "", err
	}
	var res struct {
		Donor     string            `json:"donor"`
		Bases     map[string]string `json:"bases"`
		FromNode  []string          `json:"fromNode"`
		NewTests  []string          `json:"newTests"`
		Overruled []string          `json:"overruled"`
		Warnings  []string          `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, "", fmt.Errorf("sbsdtemplate.py output: %w", err)
	}
	if len(res.Warnings) > 0 {
		return nil, "", fmt.Errorf("sbsdtemplate.py: %s", strings.Join(res.Warnings, "; "))
	}
	// Loud flag that Akamai may have shipped a new build format (11-12 plan, Part A#4): signals the donor pool has
	// never answered, or weak pairings the template had to rewrite. Both are silent today; a new build family shows
	// up here first. The triage is `gofast sbsd diffref --har <a bypass arm>` on the next A/B flow.
	if len(res.NewTests) > 0 || len(res.Overruled) > 0 {
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s %s: POSSIBLE AKAMAI CHANGE — %d new test(s), %d overruled signal(s) %v; triage with `gofast sbsd diffref --har <bypass arm>`\n",
			filepath.Base(readDir), host, len(res.NewTests), len(res.Overruled), cut(strings.Join(res.Overruled, ","), 80))
	}
	if _, ok := res.Bases[host]; !ok {
		return nil, "", fmt.Errorf("sbsdtemplate.py made no template for %s", host)
	}
	donor := res.Donor
	if len(res.FromNode) > 0 { // rotating tests the emulator could not run, taken from node's own run of the script
		donor += " (rotating " + strings.Join(res.FromNode, ",") + " from node)"
	}
	return res.Bases, donor, nil
}

// sbsdLearnStatic learns a build from its script: constants by node, templates for the request's page and every
// other page the donor covers. The static read is kept under sbsdstatic/learned/<build>/ for later pages.
func sbsdLearnStatic(script []byte, scriptURL string) (sbsd.Build, error) {
	readDir := filepath.Join(sbsdStaticDir(), "learned", sbsd.BuildID(string(script)))
	return sbsdLearnStaticIn(readDir, script, scriptURL, nil)
}

// sbsdStaticFormat names the template builder a static build was learned with. A build learned by an older one is
// learned again on its next request (sbsdStaticCurrent): v2 (10-27) encodes device values and answers in the build's
// codes, and a v1 template of an encoding build is refused at the hard challenge; v3 (10-27 night) also knows the
// four-character codes (d0e6's 2UIU, U5Tx), which v2 left as "true"/"false"; v4 (10-28) reads each build's own list
// separators (38e7: "^" "$" "!" where 3720 had "&" "$" "%"), which v3 assumed fixed — 38e7's challenge 0/4 vs 1/1;
// v5 (10-28) answers the audio rotating test "000" as Chrome does (node had no AudioContext and sent "e"), and lets
// node stand in for it when it reads only `arguments` (9fae: 422 "reads the browser (\")").
// v6 (10-29) answers the tests no donor has from node (3fbb/cf80: 126 signals), lets node overrule a weak donor
// pairing whose value has another form (cf80's challenge 0/5), and resolves AccentColor / the focus ring as Chrome.
// v7 (10-30) learns node's answers with the setCv hook hidden from Object.prototype's listings: the test that sends
// the extra names answered "setCv" where Chrome answers its code (3f25's AP496: "setCv", now "0" as bypass's 56c4).
// v8 (11-12) handles the new build family (www LOK5s57…, accounts wbaqP…) that assembles each LIST signal INLINE
// from this build's own codes joined by a per-signal separator, with no global separator constants — so restyle
// could not code the cross-build donor's plain value and the signal came out plain (the `encoding` class of
// `gofast sbsd diffref`). sbsdtemplate.py now prefers node's own answer (which ran THIS build, so it already has
// the codes + inline separator) for a non-source list signal, and re-joins the donor's items with node's separator
// when node could read only the separator (Hd851 "fine,fine" -> "fine$fine"). e95 encoding diffs 11 -> 2.
// v9 (11-13) un-crosses two signals of one Promise.all pair-group that share all features once the per-build VM
// bytecode is dropped as noise (sbsdcrossval.match): a group-consistency tie-break routes each slot to the donor
// slot its pair-mates went to, and an index tie-break for items the group lists in v[i] order. Fixes the static
// fallback's Hd302/Hd412 (google chrome <-> navigator hash) and 7814's sN231/sN775 (GPU descriptor <-> "48") swaps;
// same-family cross-build class-agreement 94.29% -> 94.35%. Only the fallback is affected (harvested builds serve
// their real template); the harvested e95/a75c/7814 are untouched.
const sbsdStaticFormat = "static v9"

// sbsdStaticCurrent reports whether a stored build is up to date: anything not learned statically is, and a static
// one is when the current builder made it.
func sbsdStaticCurrent(b sbsd.Build) bool {
	return !strings.HasPrefix(b.From, "static") || strings.HasPrefix(b.From, sbsdStaticFormat+":")
}

// sbsdMeta is what a learned build's folder keeps besides the reads: the script URL it was learned for (the cipher
// seed and the page come from it), so `gofast sbsd doctor` can replay the folder on its own.
const sbsdMeta = "meta.json"

// sbsdStage reports one step of a static learn: its name, how long it took and how it ended (doctor prints them).
type sbsdStage func(name string, took time.Duration, err error)

// sbsdLearnStaticIn learns a build into readDir, reporting each step to stage (nil: silent).
// sbsdTemplateEpochRetries bounds how many times a donor-mapped template whose epoch slot came out corrupt is
// remapped before the learn fails closed.
const sbsdTemplateEpochRetries = 3

// sbsdBasesHaveEpoch reports whether every page template carries a bare ms-epoch signal (^1[0-9]{12}$) — the one
// refreshTimes moves to now and sbsdFixChecksums feeds the oracle. A mapping that drops another signal's value
// into the epoch slot (see sbsdLearnStaticIn) fails this.
func sbsdBasesHaveEpoch(bases map[string]string) bool {
	if len(bases) == 0 {
		return false
	}
	for _, txt := range bases {
		fp, err := sbsd.ParseFirstPost(txt)
		if err != nil {
			return false
		}
		found := false
		for _, kv := range fp.Signals {
			var s string
			if json.Unmarshal(kv.Raw, &s) == nil && sbsdEpochSignal.MatchString(s) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func sbsdLearnStaticIn(readDir string, script []byte, scriptURL string, stage sbsdStage) (sbsd.Build, error) {
	started := time.Now()
	if stage == nil {
		stage = func(string, time.Duration, error) {}
	}
	id := sbsd.BuildID(string(script))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := os.MkdirAll(readDir, 0o755); err != nil {
		return sbsd.Build{}, err
	}
	scriptFile, err := filepath.Abs(filepath.Join(readDir, "script.js"))
	if err != nil {
		return sbsd.Build{}, err
	}
	if err := os.WriteFile(scriptFile, script, 0o644); err != nil {
		return sbsd.Build{}, err
	}
	if raw, err := json.Marshal(map[string]string{"scriptUrl": scriptURL}); err == nil {
		_ = os.WriteFile(filepath.Join(readDir, sbsdMeta), raw, 0o644)
	}
	absRead, _ := filepath.Abs(readDir)
	var c sbsd.Constants
	var nodeSignals map[string]json.RawMessage
	var cerr, rerr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		t := time.Now()
		c, nodeSignals, cerr = sbsdConstantsByNode(script, scriptURL)
		stage("constants (node)", time.Since(t), cerr)
	}()
	go func() {
		defer wg.Done()
		t := time.Now()
		rerr = sbsdStaticRead(ctx, scriptFile, absRead)
		stage("static read", time.Since(t), rerr)
	}()
	wg.Wait()
	if cerr != nil {
		return sbsd.Build{}, fmt.Errorf("constants: %w", cerr)
	}
	if rerr != nil {
		return sbsd.Build{}, fmt.Errorf("static read: %w", rerr)
	}
	if raw, err := json.Marshal(nodeSignals); err == nil && len(nodeSignals) > 0 {
		_ = os.WriteFile(filepath.Join(absRead, sbsdNodeSignals), raw, 0o644)
	}
	host := sbsd.HostOf(scriptURL)
	t := time.Now()
	bases, donor, err := sbsdStaticTemplates(ctx, absRead, c.Ver, host, true)
	stage("template", time.Since(t), err)
	if err != nil {
		return sbsd.Build{}, err
	}
	// The donor-mapping (sbsdtemplate.py) is occasionally non-deterministic and lands a wrong value in the epoch
	// slot — 2026-12-05 b9912733b3ca: Rp479=4272140767334 instead of the donor's 1794562560076, which made every
	// body built from it hard-fail "no epoch signal" until a re-learn happened to map it right. Validate here and
	// remap (cheap — no node re-read) until the epoch is a real ms stamp, so a corrupt mapping is never cached and
	// served; fail closed if it cannot be mapped cleanly.
	for attempt := 1; !sbsdBasesHaveEpoch(bases); attempt++ {
		if attempt > sbsdTemplateEpochRetries {
			return sbsd.Build{}, fmt.Errorf("static learn %s: mapped template has no ms-epoch signal after %d attempts (corrupt donor-mapping from %s)", id, sbsdTemplateEpochRetries, donor)
		}
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: mapped template missing a valid epoch (attempt %d/%d) — remapping\n", id, attempt, sbsdTemplateEpochRetries)
		bases, donor, err = sbsdStaticTemplates(ctx, absRead, c.Ver, host, true)
		if err != nil {
			return sbsd.Build{}, err
		}
	}
	b := sbsd.Build{
		ID: id, Constants: c, Base: bases[host], Bases: bases,
		LearnedAt: time.Now().UTC().Format(time.RFC3339),
		From:      sbsdStaticFormat + ": template mapped from " + donor,
	}
	hosts := make([]string, 0, len(bases))
	for h := range bases {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s LEARNED STATICALLY in %s: transposeSeed=%d ver=%s, templates %v from donor %s\n",
		id, time.Since(started).Round(time.Millisecond), c.TransposeSeed, c.Ver, hosts, donor)
	return b, nil
}

// sbsdStaticAddHost builds the template of another page for a statically learned build, from its kept static read.
func sbsdStaticAddHost(b sbsd.Build, scriptURL string) (sbsd.Build, error) {
	readDir, err := filepath.Abs(filepath.Join(sbsdStaticDir(), "learned", b.ID))
	if err != nil {
		return b, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host := sbsd.HostOf(scriptURL)
	bases, donor, err := sbsdStaticTemplates(ctx, readDir, b.Constants.Ver, host, false)
	if err != nil {
		return b, err
	}
	if b.Bases == nil {
		b.Bases = map[string]string{}
	}
	b.Bases[host] = bases[host]
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: static template for %s from donor %s\n", b.ID, host, donor)
	return b, nil
}

// sbsdStaticCacheDonor keeps the static read of a build learned from a real body, so its template can serve as a
// donor for later builds. Off the request path.
func sbsdStaticCacheDonor(script []byte, id string) {
	dst := filepath.Join(sbsdStaticDir(), id+".json")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	dir, err := os.MkdirTemp("", "gofast-sbsdstatic-")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	scriptFile := filepath.Join(dir, "script.js")
	if os.WriteFile(scriptFile, script, 0o600) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := runJsrun(ctx, "sbsdstatic.js", nil, scriptFile, filepath.Join(dir, "static.json")); err != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: static read for the donor cache: %v\n", id, err)
		return
	}
	raw, err := os.ReadFile(filepath.Join(dir, "static.json"))
	if err == nil {
		_ = os.MkdirAll(sbsdStaticDir(), 0o755)
		err = os.WriteFile(dst, raw, 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: donor cache: %v\n", id, err)
	}
}

// sbsdStaticLearnLocked learns an unknown build statically once, even under concurrent requests, and stores it.
func sbsdStaticLearnLocked(st *sbsd.Store, id string, script []byte, scriptURL string) (sbsd.Build, error) {
	sbsdStaticMu.Lock()
	defer sbsdStaticMu.Unlock()
	if b, ok := st.Get(id); ok && sbsdStaticCurrent(b) {
		return b, nil
	}
	b, err := sbsdLearnStatic(script, scriptURL)
	sbsdRecordFailure(id, err)
	if err != nil {
		// A new SBSD build that fail-closes here is invisible to the canary unless we count it: the
		// sensor path bumps newShapeCount via alertNewShape, but a static-learn refusal only lands in
		// failed.json. A rotation whose builds cannot learn (deterministic donor/shape mispairs — see
		// failed.json) silently halts protected actions until someone notices, so surface it on /healthz.
		sbsdLearnFailCount.Add(1)
		return b, err
	}
	if err := st.Put(b); err != nil {
		return b, err
	}
	sbsdCheckInBackground(st, b, script, scriptURL)
	return b, nil
}
