package sensor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"gofast/akamai/config"
	"gofast/akamai/proc"
)

// extract.go decodes the per-delivery section0 token out of the akamai script by RUNNING the script in
// Node (jsrun/extract_section0.js) with a mocked browser environment, and reading the value out of the
// instrumented capture. section0 is a static string baked into the script (RE_STATE cont.23), so this
// uses akamai's OWN decoder — robust to obfuscation rotation, no browser, no network.
//
// Requirements at runtime: `node` on PATH + the jsrun/ folder (extract_section0.js, instrument.js,
// node_modules). Point GOFAST_JSRUN at the jsrun dir if it isn't ./jsrun relative to the working dir.

var jsrunDir = func() string {
	if v := config.Get("GOFAST_JSRUN"); v != "" {
		return v
	}
	// ./jsrun relative to the WORKING directory first, then beside the executable. The second is what
	// makes `gofast serve` work when it is launched from somewhere else: node is now on the request path
	// for one class of delivery (localver.go), and "jsrun/akrun.js not found" would surface as a 422 about
	// section0 rather than as the path problem it is.
	if _, err := os.Stat(filepath.Join("jsrun", "akrun.js")); err == nil {
		return "jsrun"
	}
	if exe, err := os.Executable(); err == nil {
		beside := filepath.Join(filepath.Dir(exe), "jsrun")
		if _, err := os.Stat(filepath.Join(beside, "akrun.js")); err == nil {
			return beside
		}
	}
	return "jsrun"
}()

var (
	sec0Cache   sync.Map // scriptSHA256 -> section0 (decoding is deterministic per script delivery)
	sec0CacheMu sync.Mutex
)

// ExtractSection0 returns the section0 token decoded from the given akamai script source. Deterministic
// per delivery, so results are cached by script hash. ua is optional (used for the mock navigator).
func ExtractSection0(script, ua string) (string, error) {
	if script == "" {
		return "", fmt.Errorf("extract section0: empty script")
	}
	sum := sha256.Sum256([]byte(script))
	key := hex.EncodeToString(sum[:])
	if v, ok := sec0Cache.Load(key); ok {
		return v.(string), nil
	}
	// serialize misses so concurrent first-POSTs for the same script don't all spawn Node.
	sec0CacheMu.Lock()
	defer sec0CacheMu.Unlock()
	if v, ok := sec0Cache.Load(key); ok {
		return v.(string), nil
	}

	f, err := os.CreateTemp("", "aksrc-*.js")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		return "", err
	}
	f.Close()

	args := []string{filepath.Join(jsrunDir, "extract_section0.js"), f.Name()}
	if ua != "" {
		args = append(args, ua)
	}
	out, err := proc.Hidden(exec.Command("node", args...)).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("extract section0: node: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("extract section0: %w (is `node` on PATH and jsrun set up?)", err)
	}
	s0 := strings.TrimSpace(string(out))
	if len(s0) != 44 || !strings.HasSuffix(s0, "=") {
		return "", fmt.Errorf("extract section0: unexpected output %q", s0)
	}
	sec0Cache.Store(key, s0)
	return s0, nil
}

var seedCache sync.Map // scriptSHA256 -> transposeSeed (per-delivery baked constant, RE_STATE Session 7)

// ExtractSeed returns the per-delivery TRANSPOSE SEED for the akamai script, by RUNNING the script in a faithful
// Node runtime (jsrun/akrun.js) that survives akamai's env-detection, so akamai's OWN code builds real v3 sensors.
// akrun prints those sensors (`V3SENSORS=[...]`); we then DecodeWire one to recover the exact seed akamai used —
// version-agnostic and correct by construction. Cached per script hash (the seed is a per-delivery constant).
// bmsz supplies the cipher seed + cookie; abck (optional) gives akamai a real cookie to build against.
func ExtractSeed(script, bmsz, ua string) (int, error) {
	return ExtractSeedAbck(script, bmsz, ua, "")
}

// ExtractSeedAbck is ExtractSeed with an explicit _abck cookie (improves build fidelity).
func ExtractSeedAbck(script, bmsz, ua, abck string) (int, error) {
	if script == "" {
		return 0, fmt.Errorf("extract seed: empty script")
	}
	sum := sha256.Sum256([]byte(script))
	key := hex.EncodeToString(sum[:])
	if v, ok := seedCache.Load(key); ok {
		return v.(int), nil
	}
	sec0CacheMu.Lock()
	defer sec0CacheMu.Unlock()
	if v, ok := seedCache.Load(key); ok {
		return v.(int), nil
	}

	f, err := os.CreateTemp("", "akseed-*.js")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		return 0, err
	}
	f.Close()

	if ua == "" {
		ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"
	}
	cmd := proc.Hidden(exec.Command("node", filepath.Join(jsrunDir, "akrun.js"), f.Name(), ua, bmsz))
	cmd.Env = os.Environ()
	if abck != "" {
		cmd.Env = append(cmd.Env, "GOFAST_ABCK="+abck)
	}
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return 0, fmt.Errorf("extract seed: akrun: %s", tailStr(string(ee.Stderr), 300))
		}
		return 0, fmt.Errorf("extract seed: %w (is `node` on PATH and jsrun set up?)", err)
	}
	// akrun prints the real v3 sensors akamai's code built (`V3SENSORS=[...]`) AND the exact
	// split(":")->shuffle->join(":") token pairs (`SHUFPAIRS=[{pre,post},...]`).
	var line, pairsLine string
	for _, ln := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(ln, "V3SENSORS=") {
			line = strings.TrimPrefix(ln, "V3SENSORS=")
		} else if strings.HasPrefix(ln, "SHUFPAIRS=") {
			pairsLine = strings.TrimPrefix(ln, "SHUFPAIRS=")
		}
	}
	// PRIMARY: recover the seed from akamai's OWN shuffle pair. bruteSeedFromPair requires the FULL permutation of
	// pre->post to match, so it returns the EXACT wG akamai used. Bruting the built sensor (DecodeWire) instead only
	// enforces ver==section0 + valid-JSON, which admits smaller COLLISION seeds — RE_STATE S11cont3: the sensor-brute
	// returned 1394051 (a collision) while the pair-brute returns the real 7275061, the seed the live server expects.
	// So the pair-brute is the RELIABLE, content-independent, script-only seed source (no reference sensor needed).
	if pairsLine != "" {
		var pairs []struct{ Pre, Post string }
		if json.Unmarshal([]byte(pairsLine), &pairs) == nil {
			for _, p := range pairs {
				if s, ok := bruteSeedFromPair(p.Pre, p.Post); ok {
					seedCache.Store(key, s)
					return s, nil
				}
			}
		}
	}
	// FALLBACK (only if no usable shuffle pair): brute a built sensor. Less reliable — may return a collision seed.
	var sensors []string
	if line != "" {
		if e := json.Unmarshal([]byte(line), &sensors); e == nil {
			for _, sd := range sensors {
				if _, _, ts, ok := DecodeWire(sd); ok && ts > 0 {
					seedCache.Store(key, ts)
					return ts, nil
				}
			}
		}
	}
	if pairsLine == "" && line == "" {
		return 0, fmt.Errorf("extract seed: akrun produced no shuffle pair or v3 sensor (env-detection or build gate?)")
	}
	return 0, fmt.Errorf("extract seed: neither akamai's shuffle pair nor a built sensor recovered the seed")
}

// tailStr returns the last n chars of s.
func tailStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}
