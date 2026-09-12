package sensor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAjrRecordEntries recovers the `ajr` preimage by recording what the script actually hashes.
//
// Why this run differs from TestAjrPreimage, which always skipped. That test sampled
// performance.getEntries() with `eval` AFTER the script ran and saw zero entries — so it concluded there
// was nothing to hash. But TestAjrVariesWithoutNewInput logged ajr's N as 0, 16, 8, 3 across four builds
// while the same `eval` reported 0 entries both before and after. The static read (RE_STATE cont.27) has
//
//	tWY = performance.getEntries(); if (tWY.length) { ...; VK7 = tWY.length; Np7 = Aj7(ZA(s0Y)); }
//
// and VK7 is exactly ajr's N. So the script saw 16/8/3 entries at the moments we measured 0: the buffer
// is drained between the hash and our sample. A post-hoc sample can therefore never see the input, which
// is why the earlier test skipped rather than failed — it was measuring the wrong instant, not proving
// the site dead.
//
// So record INSIDE the call. wred's `prelude` ("source run in the realm before the sensor script, for
// recorders", describe.json) installs a recorder over performance.getEntries/getEntriesByType/
// getEntriesByName, plus the clear* methods, keeping every array the script was handed. Then, for each
// post's emitted digest, rebuild the concatenation over each recorded array for every plausible
// (propA, separator, propB, numeric formatting) and compare. A sha256 match is proof of the preimage;
// nothing here is assumed, and a non-match is reported as a non-match.
//
//	WREDPAGE=<login url> go test ./sensor -run TestAjrRecordEntries -v -count=1 -timeout 20m
func TestAjrRecordEntries(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	id, err := w.Open("akamai", map[string]any{
		"page_url": page, "keep_payloads": true, "rounds": 3,
		"behaviour": true, "typed": "test.user@example.com", "live_xhr": false,
		"prelude": ajrRecorderPrelude,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer w.Call("close", map[string]any{}, id, 20*time.Second)

	raw, serr := w.Call("solve", map[string]any{"url": page, "rounds": 3, "post": false}, id, wredSolveTimeout)
	if serr != nil {
		t.Fatalf("solve: %v (%s)", serr, w.Stderr(12))
	}
	var solved struct {
		Posts []struct {
			Payload string `json:"payload"`
		} `json:"posts"`
	}
	_ = json.Unmarshal(raw, &solved)
	var payloads []string
	for _, p := range solved.Posts {
		if p.Payload != "" {
			payloads = append(payloads, p.Payload)
		}
	}
	if len(payloads) == 0 {
		t.Fatalf("no payloads (%s)", w.Stderr(12))
	}
	sd, _, derr := DeliveryFromPayloads(payloads)
	if derr != nil {
		t.Fatalf("delivery: %v", derr)
	}

	// The recorder's log. Read it out of the realm; if the realm is not shared with `eval` the prelude
	// also console.log'd each call, so fall back to wred's stderr rather than losing the run.
	calls := readRecorder(t, w, id)
	if len(calls) == 0 {
		t.Fatalf("recorder captured nothing — the prelude did not run, or performance is not reachable from it (%s)", w.Stderr(20))
	}
	t.Logf("recorded %d performance-API call(s) during the solve", len(calls))
	nonEmpty := 0
	for i, c := range calls {
		if len(c.Entries) > 0 {
			nonEmpty++
		}
		if i < 12 {
			t.Logf("  call[%d] %s -> %d entr(ies)", i, c.Fn, len(c.Entries))
		}
	}
	t.Logf("calls returning at least one entry: %d", nonEmpty)

	for pi, pl := range payloads {
		wantHex, n := ajrDigestOf(pl, sd.Key)
		if wantHex == "" {
			t.Logf("post%d: no ajr digest", pi)
			continue
		}
		t.Logf("post%d: N=%s digest=%s", pi, n, wantHex)
		if rec, desc := matchAjrPreimage(calls, wantHex); rec >= 0 {
			t.Logf("  *** MATCH against recorded call[%d]: %s", rec, desc)
			t.Logf("  the ajr preimage is now known by construction; implement it in sensor/ and re-verify")
			return
		}
		// N is VK7 = tWY.length, so the call that fed this post should have exactly N entries.
		if ni, e := strconv.Atoi(n); e == nil && ni > 0 {
			hit := false
			for ci, c := range calls {
				if len(c.Entries) == ni {
					hit = true
					t.Logf("  call[%d] has exactly N=%d entries but no (propA,sep,propB) combination hashes to the digest", ci, ni)
				}
			}
			if !hit {
				t.Logf("  NO recorded call returned N=%d entries — so VK7 is not this getEntries length after all", ni)
			}
		}
	}
	t.Logf("no preimage matched; the recorder data above is the evidence to narrow against next")
}

// ajrRecorderPrelude records every array the script is handed by the performance API.
//
// It keeps the data in three places on purpose: a realm global (read back by `eval`), a console line
// (realm-independent — RE_STATE cont.20 records that the sensor realm can be torn down before a later
// eval, and console was the channel that survived), and a per-call count. The wrappers copy their
// argument-less native result and return the ORIGINAL object, so the script sees exactly what it would
// have seen; the recorder never substitutes a value.
const ajrRecorderPrelude = `
(function(){
  try{
    var g = (typeof globalThis !== 'undefined') ? globalThis : this;
    if (g.__AJRREC) { return; }
    var rec = { calls: [] };
    g.__AJRREC = rec;
    var p = g.performance;
    if (!p) { try{ console.log('__AJRREC_NOPERF'); }catch(e){} return; }
    var snap = function(e){
      var o = {};
      var keys = ['name','entryType','startTime','duration','responseStart','responseEnd',
                  'requestStart','fetchStart','transferSize','encodedBodySize','decodedBodySize',
                  'nextHopProtocol','initiatorType','domainLookupStart','connectStart','connectEnd'];
      for (var i=0;i<keys.length;i++){
        try{ var v = e[keys[i]]; if (v !== undefined && v !== null) o[keys[i]] = (typeof v === 'number') ? v : String(v); }catch(err){}
      }
      return o;
    };
    var wrap = function(name){
      var orig = p[name];
      if (typeof orig !== 'function') { return; }
      var hooked = function(){
        var out = orig.apply(this, arguments);
        try{
          var arr = (out && typeof out.length === 'number') ? Array.prototype.slice.call(out) : [];
          var entry = { fn: name, n: arr.length, entries: [] };
          for (var i=0;i<arr.length;i++){ entry.entries.push(snap(arr[i])); }
          rec.calls.push(entry);
          console.log('__AJRREC ' + JSON.stringify(entry));
        }catch(err){}
        return out;
      };
      try{ Object.defineProperty(hooked, 'name', { value: name, configurable: true }); }catch(e){}
      try{ hooked.toString = function(){ return 'function ' + name + '() { [native code] }'; }; }catch(e){}
      try{ p[name] = hooked; }catch(e){}
    };
    wrap('getEntries'); wrap('getEntriesByType'); wrap('getEntriesByName');
    var mark = function(name){
      var orig = p[name];
      if (typeof orig !== 'function') { return; }
      var hooked = function(){
        try{ var entry = { fn: name, n: 0, entries: [] }; rec.calls.push(entry); console.log('__AJRREC ' + JSON.stringify(entry)); }catch(err){}
        return orig.apply(this, arguments);
      };
      try{ hooked.toString = function(){ return 'function ' + name + '() { [native code] }'; }; }catch(e){}
      try{ p[name] = hooked; }catch(e){}
    };
    mark('clearResourceTimings'); mark('clearMarks'); mark('clearMeasures');
    try{ console.log('__AJRREC_READY'); }catch(e){}
  }catch(e){ try{ console.log('__AJRREC_ERR ' + e); }catch(e2){} }
})();
`

type ajrEntry map[string]any

type ajrCall struct {
	Fn      string     `json:"fn"`
	N       int        `json:"n"`
	Entries []ajrEntry `json:"entries"`
}

// readRecorder pulls the recorder log out of the realm, falling back to the console lines wred logs.
func readRecorder(t *testing.T, w *Wred, id string) []ajrCall {
	t.Helper()
	raw, err := w.Call("eval", map[string]any{
		"expression": `(typeof globalThis.__AJRREC === 'undefined') ? '' : JSON.stringify(globalThis.__AJRREC.calls)`,
	}, id, 60*time.Second)
	if err == nil {
		var wrapped struct {
			Value json.RawMessage `json:"value"`
		}
		_ = json.Unmarshal(raw, &wrapped)
		var s string
		_ = json.Unmarshal(wrapped.Value, &s)
		if s != "" {
			var calls []ajrCall
			if json.Unmarshal([]byte(s), &calls) == nil && len(calls) > 0 {
				t.Logf("recorder read from the realm global")
				return calls
			}
		}
		t.Logf("realm global empty or unreachable — falling back to the console channel")
	} else {
		t.Logf("eval failed (%v) — falling back to the console channel", err)
	}

	var calls []ajrCall
	for _, line := range strings.Split(w.Stderr(400), "\n") {
		i := strings.Index(line, "__AJRREC {")
		if i < 0 {
			continue
		}
		var c ajrCall
		if json.Unmarshal([]byte(line[i+len("__AJRREC "):]), &c) == nil {
			calls = append(calls, c)
		}
	}
	if len(calls) > 0 {
		t.Logf("recorder read from the console channel")
	}
	return calls
}

// ajrDigestOf returns the hex digest carried by a payload's ajr field, and its N.
func ajrDigestOf(payload string, key int) (digestHex, n string) {
	d := DecodeV3(payload)
	if !d.OK {
		return "", ""
	}
	g := InvTransposeGrid(d.Plain, key)
	v, ok := GetGridField(g, "ajr")
	if !ok {
		return "", ""
	}
	parts := strings.SplitN(strings.Trim(v, `"`), "|", 3)
	if len(parts) > 1 {
		n = parts[1]
	}
	b, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil {
		return "", n
	}
	return string(b), n
}

// matchAjrPreimage searches the recorded calls for one whose entries, concatenated as the static read
// describes, hash to the target digest. Returns the call index and a description of the recipe.
func matchAjrPreimage(calls []ajrCall, wantHex string) (int, string) {
	props := []string{"name", "entryType", "startTime", "duration", "responseStart", "responseEnd",
		"requestStart", "fetchStart", "transferSize", "encodedBodySize", "decodedBodySize",
		"nextHopProtocol", "initiatorType"}
	seps := []string{"", "|", ",", ";", "-", "_", ":", " ", "/"}

	for ci, c := range calls {
		if len(c.Entries) == 0 {
			continue
		}
		for _, a := range props {
			for _, b := range props {
				for _, sep := range seps {
					for _, fmtA := range []int{0, 1, 2} {
						for _, fmtB := range []int{0, 1, 2} {
							var sb strings.Builder
							ok := true
							for _, e := range c.Entries {
								va, oka := ajrFieldString(e, a, fmtA)
								vb, okb := ajrFieldString(e, b, fmtB)
								if !oka || !okb {
									ok = false
									break
								}
								sb.WriteString(va)
								sb.WriteString(sep)
								sb.WriteString(vb)
							}
							if !ok {
								continue
							}
							sum := sha256.Sum256([]byte(sb.String()))
							if hex.EncodeToString(sum[:]) == wantHex {
								return ci, fmt.Sprintf("concat(%s, %q).concat(%s) numfmt=%d/%d over %d entries; preimage begins %.140s",
									a, sep, b, fmtA, fmtB, len(c.Entries), sb.String())
							}
						}
					}
				}
			}
		}
	}
	return -1, ""
}

// ajrFieldString renders one recorded field the way JS string concatenation would. Numbers get the three
// formattings a script could plausibly have applied (raw, truncated, rounded) so a numeric field is not
// missed on formatting alone.
func ajrFieldString(e ajrEntry, key string, format int) (string, bool) {
	v, ok := e[key]
	if !ok {
		return "", false
	}
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		switch format {
		case 1:
			return strconv.Itoa(int(t)), true
		case 2:
			return strconv.FormatFloat(t, 'f', 0, 64), true
		default:
			return strconv.FormatFloat(t, 'f', -1, 64), true
		}
	}
	return "", false
}
