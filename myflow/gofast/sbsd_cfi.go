package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gofast/akamai/config"
	"gofast/akamai/proc"
	"gofast/sbsd"
	"gofast/sensor"
)

// The SBSD checksum pair (RE_STATE 2026-10-16): two signals of every first post are computed from the session's bm_so,
// the epoch signal and a hash over all other signal values, so a template body carries the checksums of the session it
// was captured in. sbsdFixChecksums recomputes them for THIS session by running the build's own script in node
// (jsrun/sbsdrun.js, the oracle that reproduces Chrome's a7c7 pair exactly) with the clock pinned to the body's epoch,
// the session's bm_so as the cookie and the body itself as the template, then writes both values back.
//
// On by default for "fresh" and "device" bodies when the request has sbsd_o: `"cfi": false` on the request, or
// GOFAST_SBSD_CFI=0 on the server, sends the uncorrected body (the A/B control).

var sbsdEpochSignal = regexp.MustCompile(`^1[0-9]{12}$`)

type sbsdCfi struct {
	Chain1Key    string   `json:"chain1Key"`
	Chain1       string   `json:"chain1"`
	Chain2Key    string   `json:"chain2Key"`
	Chain2       string   `json:"chain2"`
	EpochKey     string   `json:"epochKey"`
	Cd           string   `json:"cd"` // the context's error markers; "" in Chrome
	SeedSelf     bool     `json:"seedSelfCheck"`
	SeedTemplate int64    `json:"seedTemplate"`
	Warnings     []string `json:"warnings"`
}

func sbsdCfiWanted(req sbsdExperimentRequest, level int) bool {
	if level != int(sbsd.LevelFresh) && level != int(sbsd.LevelDevice) {
		return false
	}
	if req.Cfi != nil {
		return *req.Cfi
	}
	return config.Get("GOFAST_SBSD_CFI") != "0"
}

// sbsdFixChecksums returns body with its two checksum signals recomputed for bmSo, plus what the oracle reported.
func sbsdFixChecksums(script []byte, scriptURL, pageURL, ua, bmSo, body string, transposeSeed int) (string, sbsdCfi, error) {
	if ua == "" {
		ua = flowUA
	}
	var info sbsdCfi
	if bmSo == "" {
		return "", info, fmt.Errorf("no sbsd_o (the bm_so cookie value) on the request")
	}
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		return "", info, err
	}
	plain, err := sbsd.Decode(body, cs, transposeSeed)
	if err != nil {
		return "", info, fmt.Errorf("decode: %w", err)
	}
	fp, err := sbsd.ParseFirstPost(plain)
	if err != nil {
		return "", info, err
	}
	var epoch string
	for _, kv := range fp.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) == nil && sbsdEpochSignal.MatchString(s) {
			if epoch != "" {
				return "", info, fmt.Errorf("two epoch-shaped signals; which one the context's clock is, is a guess")
			}
			epoch = s
		}
	}
	if epoch == "" {
		return "", info, fmt.Errorf("no epoch signal in the body")
	}

	dir, err := os.MkdirTemp("", "gofast-cfi-")
	if err != nil {
		return "", info, err
	}
	defer os.RemoveAll(dir)
	tmplFile := filepath.Join(dir, "template.json")
	if err := os.WriteFile(tmplFile, []byte(plain), 0o600); err != nil {
		return "", info, err
	}
	line, err := runSbsdOracle(script, ua, "SBSD_URL="+scriptURL, "SBSD_PAGE="+pageURL, "SBSD_COOKIE=bm_so="+bmSo,
		"SBSD_NOW="+epoch, "SBSD_TEMPLATE="+tmplFile)
	if err != nil {
		return "", info, err
	}
	var res struct {
		Cfi sbsdCfi `json:"cfi"`
	}
	if err := json.Unmarshal(line, &res); err != nil {
		return "", info, fmt.Errorf("oracle output: %w", err)
	}
	info = res.Cfi
	// refuse anything short of a full, self-consistent run: a wrong checksum is worse than the template's own
	switch {
	case !info.SeedSelf:
		return "", info, fmt.Errorf("oracle: the seed hash does not reproduce node's own seed (%v)", info.Warnings)
	case info.Cd != "":
		// Chrome's Cd is "" (a7c7, here.har): a marker means one of chain 1's environment tests failed in the mock and Cv
		// took the other branch, so both checksums are wrong (here.har's build read document.fonts/removeChild)
		return "", info, fmt.Errorf("oracle: an environment test failed in node (Cd=%q); the mock needs what it probed", info.Cd)
	case info.Chain1Key == "" || info.Chain2Key == "" || info.EpochKey == "":
		return "", info, fmt.Errorf("oracle: keys not found (chain1=%q chain2=%q epoch=%q)", info.Chain1Key, info.Chain2Key, info.EpochKey)
	}
	for _, v := range []string{info.Chain1, info.Chain2} {
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return "", info, fmt.Errorf("oracle: checksum %q is not an integer (bm_so not read?)", v)
		}
	}
	set := 0
	for i, kv := range fp.Signals {
		switch kv.Key {
		case info.Chain1Key:
			fp.Signals[i].Raw = sbsdSameKind(kv.Raw, info.Chain1)
			set++
		case info.Chain2Key:
			fp.Signals[i].Raw = sbsdSameKind(kv.Raw, info.Chain2)
			set++
		}
	}
	if set != 2 {
		return "", info, fmt.Errorf("the body lacks %s or %s", info.Chain1Key, info.Chain2Key)
	}
	return sbsd.Encode(fp.Marshal(), cs, transposeSeed), info, nil
}

// sbsdOracleTimeout is the budget for one sbsdrun.js run, on both the spawn and the warm-worker path.
const sbsdOracleTimeout = 30 * time.Second

// runSbsdOracle runs jsrun/sbsdrun.js on the script with the given SBSD_* environment and returns its SBSD= JSON.
//
// With GOFAST_NODE_WORKER=1 the run goes to the warm, persistent node host (sbsd_worker.go), which runs the same
// sbsdrun.js in a fresh worker thread — byte-identical output, no per-request node startup. When the flag is off, or
// the worker is unavailable/dies/hangs, it spawns `node sbsdrun.js` per request exactly as before.
func runSbsdOracle(script []byte, ua string, env ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "gofast-sbsdrun-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	scriptFile := filepath.Join(dir, "sbsd.js")
	if err := os.WriteFile(scriptFile, script, 0o600); err != nil {
		return nil, err
	}
	if ua == "" {
		ua = flowUA
	}
	// navigator.userAgentData of the UA's release, so node's answers describe the browser the body names
	if major := sensor.ChromeMajorOf(ua); major != "" {
		brands, ok1 := sensor.BrandsJSON(major, false)
		full, ok2 := sensor.BrandsJSON(major, true)
		if ver := sensor.ChromeFullVersion(major); ok1 && ok2 && ver != "" {
			env = append(env, "SBSD_BRANDS="+brands, "SBSD_FULL_VERSION_LIST="+full, "SBSD_UA_FULL_VERSION="+ver)
		}
	}

	if nodeWorkerEnabled() {
		stdout, stderr, retry, werr := sbsdOracleWorker.run(scriptFile, ua, env, sbsdOracleTimeout)
		if !retry {
			if werr != nil {
				return nil, fmt.Errorf("oracle (worker): %w: %s", werr, stderrTail(stderr))
			}
			return scanSbsdOracleOut([]byte(stdout), stderr)
		}
		// retry: the worker was unhealthy for this request — fall through to a per-request spawn.
	}
	return runSbsdOracleSpawn(scriptFile, ua, dir, env)
}

// runSbsdOracleSpawn is the original per-request path: spawn `node sbsdrun.js` and read its SBSD= line.
func runSbsdOracleSpawn(scriptFile, ua, dir string, env []string) ([]byte, error) {
	oracle, err := filepath.Abs(filepath.Join(jsrunDirServe(), "sbsdrun.js"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sbsdOracleTimeout)
	defer cancel()
	cmd := proc.Hidden(exec.CommandContext(ctx, "node", oracle, scriptFile, ua))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("oracle: %w: %s", err, stderrTail(stderr.String()))
	}
	return scanSbsdOracleOut(out, stderr.String())
}

// scanSbsdOracleOut returns the JSON after the last SBSD= line in the oracle's stdout.
func scanSbsdOracleOut(out []byte, stderr string) ([]byte, error) {
	var line string
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "SBSD=") {
			line = strings.TrimPrefix(sc.Text(), "SBSD=")
		}
	}
	if line == "" {
		return nil, fmt.Errorf("oracle printed no SBSD= line: %.300s", stderr)
	}
	return []byte(line), nil
}

// sbsdSettleByNode finds an ambiguous build's true transpose seed from the script itself: under node it POSTs its
// own bodies, encrypted with the true seed, and the oracle's taps hold the plaintexts it encrypted. Exactly one
// candidate decodes a post to one of those plaintexts. (LearnBuild keeps the smallest candidate, which decodes to
// valid JSON with scrambled values — build 3ee9ac728d6f, 10-17: every body we built from it was refused.)
func sbsdSettleByNode(script []byte, scriptURL string, b sbsd.Build) (int, error) {
	cs, err := sbsd.CipherSeed(scriptURL)
	if err != nil {
		return 0, err
	}
	line, err := runSbsdOracle(script, "", "SBSD_URL="+scriptURL, "SBSD_FULL=1")
	if err != nil {
		return 0, err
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
		return 0, fmt.Errorf("oracle output: %w", err)
	}
	plains := map[string]bool{}
	for _, t := range res.Taps {
		if t.Full != "" {
			plains[t.Full] = true
		}
	}
	cands := append([]int{b.Constants.TransposeSeed}, b.AltSeeds...)
	hit := map[int]bool{}
	for _, p := range res.Posts {
		var wire struct {
			Body string `json:"body"`
		}
		if json.Unmarshal([]byte(p.Body), &wire) != nil || wire.Body == "" {
			continue
		}
		for _, s := range cands {
			if plain, err := sbsd.Decode(wire.Body, cs, s); err == nil && plains[plain] {
				hit[s] = true
			}
		}
	}
	if len(hit) != 1 {
		return 0, fmt.Errorf("node's posts matched %d of the candidate seeds %v (%d posts, %d taps)", len(hit), cands, len(res.Posts), len(plains))
	}
	for s := range hit {
		return s, nil
	}
	return 0, nil
}

// sbsdCfiCheckProvider is the per-build ground truth: a provider body was made for the request's sbsd_o and carries
// correct checksums, so blanking them and recomputing with the oracle must give the provider's body back. Run on
// every provider body the server takes in (autolearn, host templates); the verdict goes to stderr, and the inputs to
// <debug dir>/sbsd_cfi/<build>_<host>.* so a mismatch can be replayed offline (GOFAST_DEBUG_DUMP=0: no files).
func sbsdCfiCheckProvider(raw []byte, b sbsd.Build, providerBody string) (verdict string) {
	var in struct {
		Script    string `json:"script"`
		ScriptURL string `json:"script_url"`
		URL       string `json:"url"`
		UA        string `json:"ua"`
		SbsdO     string `json:"sbsd_o"`
	}
	if json.Unmarshal(raw, &in) != nil || in.SbsdO == "" {
		return
	}
	script, err := base64Decode(in.Script)
	if err != nil {
		return
	}
	host := sbsd.HostOf(in.ScriptURL)
	if !b.Settled() {
		// the body cannot be read yet; solveSbsd settles the build by node on its next request
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd cfi self-check build %s %s: skipped, transpose seed ambiguous\n", b.ID, host)
		return "AMBIGUOUS"
	}
	if config.Get("GOFAST_DEBUG_DUMP") != "0" {
		dir := filepath.Join(debugDumpDir(), "sbsd_cfi")
		if os.MkdirAll(dir, 0o755) == nil {
			stem := filepath.Join(dir, b.ID+"_"+host)
			os.WriteFile(stem+".js", script, 0o644)
			meta, _ := json.MarshalIndent(map[string]any{"script_url": in.ScriptURL, "url": in.URL, "ua": in.UA, "sbsd_o": in.SbsdO,
				"transposeSeed": b.Constants.TransposeSeed, "body": providerBody}, "", " ")
			os.WriteFile(stem+".json", meta, 0o644)
		}
	}
	cs, err := sbsd.CipherSeed(in.ScriptURL)
	if err != nil {
		return
	}
	plain, err := sbsd.Decode(providerBody, cs, b.Constants.TransposeSeed)
	if err != nil {
		return
	}
	fp, err := sbsd.ParseFirstPost(plain)
	if err != nil {
		return // not a first post
	}
	_, info, err := sbsdFixChecksums(script, in.ScriptURL, in.URL, in.UA, in.SbsdO, providerBody, b.Constants.TransposeSeed)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gofast serve: sbsd cfi self-check build %s %s: oracle FAILED: %v\n", b.ID, host, err)
		return "FAILED"
	}
	want := map[string]string{}
	for _, kv := range fp.Signals {
		var s string
		if json.Unmarshal(kv.Raw, &s) != nil {
			s = string(kv.Raw)
		}
		want[kv.Key] = s
	}
	verdict = "OK"
	if want[info.Chain1Key] != info.Chain1 || want[info.Chain2Key] != info.Chain2 {
		verdict = "MISMATCH"
	}
	fmt.Fprintf(os.Stderr, "gofast serve: sbsd cfi self-check build %s %s vs provider: %s (%s node=%s provider=%s, %s node=%s provider=%s, seed %d)\n",
		b.ID, host, verdict, info.Chain1Key, info.Chain1, want[info.Chain1Key], info.Chain2Key, info.Chain2, want[info.Chain2Key], info.SeedTemplate)
	return verdict
}

func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// sbsdSameKind writes v as a JSON string when the template held a string there (every real body does), else as a number.
func sbsdSameKind(old json.RawMessage, v string) json.RawMessage {
	if len(old) > 0 && old[0] == '"' {
		return sbsd.JSString(v)
	}
	return json.RawMessage(v)
}
